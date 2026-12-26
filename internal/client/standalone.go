package client

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Denihan-Systems/dotfiles/internal/maintenance"
)

type migration struct {
	label, path    string
	legacyLink     string
	shims          map[string]string
	spec           provider
	install, untap bool
	remove         []string
}

func (e Engine) pendingInstall(m migration) string {
	return filepath.Join(e.Home, ".local/state/dotfiles-v2", "install-"+digest([]byte(m.path))+".pending")
}

func (m migration) needed() bool {
	return m.install || m.untap || len(m.remove) > 0 || len(m.shims) > 0
}

func brewTapPresent(home, tap string) (bool, error) {
	cmd := exec.Command("brew", "tap")
	cmd.Dir = home
	out, err := cmd.Output()
	if err != nil {
		return false, fmt.Errorf("brew tap: %w", err)
	}
	return slices.Contains(strings.Fields(string(out)), tap), nil
}

func (e Engine) migrations(have packagesSet, verbose, focused bool) ([]migration, error) {
	specs, err := e.providers()
	if err != nil {
		return nil, err
	}
	var out []migration
	for _, label := range slices.Sorted(maps.Keys(specs)) {
		spec := specs[label]
		active, _ := exec.LookPath(spec.Command)
		if spec.Path == "" {
			if active == "" {
				e.Say("  ! %s missing · use the vendor installer or add a local installer", label)
			} else if real, _ := filepath.EvalSymlinks(active); strings.Contains(real, "/Cellar/") || strings.Contains(real, "/Caskroom/") {
				e.Say("  ! %s resolves to Homebrew · add a local installer for automatic migration", label)
			} else if verbose {
				e.Say("  · %s · %s", label, active)
			}
			continue
		}
		m := migration{label: label, path: filepath.Join(e.Home, spec.Path), spec: spec}
		for _, id := range spec.Brew {
			if have[id] {
				m.remove = append(m.remove, id)
			}
		}
		if _, err := os.Lstat(m.path); os.IsNotExist(err) {
			m.install = true
		} else if err := maintenance.CheckStandalone(e.Home, m.path); err != nil {
			if m.legacyLink = m.brewLink(); m.legacyLink == "" {
				return nil, fmt.Errorf("inspect %s before installing %s (unexpected link or executable): %w", m.path, label, err)
			}
			m.install = true
			e.Say("  · Replace Homebrew link ~/%s", spec.Path)
		}
		if len(spec.Shims) > 0 {
			m.shims = m.brewShims()
			if len(m.shims) > 0 {
				e.Say("  ↓ Replace old Homebrew links with standalone %s shims · %s", label, strings.Join(slices.Sorted(maps.Keys(m.shims)), ", "))
			}
		}
		if spec.Untap != "" && have != nil {
			m.untap, err = brewTapPresent(e.Home, spec.Untap)
			if err != nil {
				return nil, err
			}
		}
		// A failed helper can leave an executable at the destination. Recheck
		// it on standalone --apply, without running it during planning or sync.
		_, pendingErr := os.Lstat(e.pendingInstall(m))
		if pendingErr != nil && !os.IsNotExist(pendingErr) {
			return nil, pendingErr
		}
		verifyHelper := !m.install && (pendingErr == nil || focused && len(spec.Install) > 0)
		if m.install {
			e.Say("  ↓ Install standalone %s → ~/%s", label, spec.Path)
			if len(spec.Install) > 0 {
				e.Say("    Run %q", helperArgs(e.Home, spec.Install))
			}
		} else if verifyHelper {
			e.Say("  · Verify %s --version", m.path)
		} else if verbose {
			e.Say("  · Found %s (standalone) %s", label, m.path)
		}
		if !m.install && active != m.path {
			e.Say("  ! %s is shadowed or absent from PATH. Put ~/%s first and restart your shell", spec.Command, filepath.Dir(spec.Path))
		}
		for _, id := range m.remove {
			e.Say("  ↓ Verify standalone %s before removing Homebrew %s", label, id)
		}
		if m.untap {
			e.Say("  ↓ Untap %s after verification", spec.Untap)
		}
		if m.needed() || verifyHelper {
			out = append(out, m)
		}
	}
	return out, nil
}

func (e Engine) verifyStandalone(m migration) error {
	if err := maintenance.CheckStandalone(e.Home, m.path); err != nil {
		return err
	}
	if x := m.spec; x.Script == "" && x.SHA256 != "" {
		data, err := os.ReadFile(m.path)
		if err != nil || digest(data) != x.SHA256 {
			return fmt.Errorf("checksum mismatch at %s", m.path)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.path, "--version")
	cmd.Dir = e.Home
	cmd.Env = vendorEnv(e.Home, m.path)
	out, err := cmd.Output()
	if err != nil || len(out) == 0 || !strings.HasPrefix(string(out), m.spec.VersionPrefix) ||
		(m.label == "mise" && !stable.MatchString(strings.Split(strings.TrimSpace(string(out)), " ")[0])) {
		return fmt.Errorf("cannot verify %s --version", m.path)
	}
	return nil
}

// An untap may remove the formula and leave the vendor shim pointing
// at a missing Homebrew executable. Only accept exact known destinations.
// A working link still requires a matching installed formula.
func (m migration) brewLink() string {
	link, err := os.Readlink(m.path)
	if err != nil {
		return ""
	}
	real, err := filepath.EvalSymlinks(m.path)
	if os.IsNotExist(err) && m.missingBrewTarget(link) {
		return link
	}
	if err != nil || filepath.Base(real) != m.spec.Command {
		return ""
	}
	for _, id := range m.remove {
		if strings.HasPrefix(id, "formula ") && strings.Contains(real, "/Cellar/"+filepath.Base(strings.TrimPrefix(id, "formula "))+"/") {
			return link
		}
	}
	return ""
}

func (m migration) missingBrewTarget(link string) bool {
	if !filepath.IsAbs(link) {
		link = filepath.Join(filepath.Dir(m.path), link)
	}
	if filepath.Clean(link) != link || filepath.Base(link) != m.spec.Command {
		return false
	}
	for _, prefix := range []string{"/opt/homebrew", "/usr/local", "/home/linuxbrew/.linuxbrew"} {
		for _, id := range m.spec.Brew {
			name, ok := strings.CutPrefix(id, "formula ")
			if !ok {
				continue
			}
			token := filepath.Base(name)
			if link == filepath.Join(prefix, "bin", m.spec.Command) ||
				link == filepath.Join(prefix, "opt", token, "bin", m.spec.Command) {
				return true
			}
			if rest, ok := strings.CutPrefix(link, filepath.Join(prefix, "Cellar", token)+"/"); ok {
				release, exe, ok := strings.Cut(rest, "/")
				if ok && safeCommand(release) && (exe == "bin/"+m.spec.Command || exe == "libexec/"+m.spec.Command) {
					return true
				}
			}
		}
	}
	return false
}

// Only repair declared shims pointing at this tool’s Homebrew executable.
func (m migration) brewShims() map[string]string {
	found := map[string]string{}
	for _, name := range m.spec.Shims {
		shim := m
		shim.path = filepath.Join(filepath.Dir(m.path), name)
		if link := shim.brewLink(); link != "" {
			found[name] = link
		}
	}
	return found
}

func (e Engine) refreshShims(m migration) (err error) {
	dir := filepath.Dir(m.path)
	if err = independentDir(e.Home, dir); err != nil {
		return err
	}
	// The vendor installer may have repaired some links during setup.
	pending := m.brewShims()
	if len(pending) != 0 {
		var backup string
		backup, err = os.MkdirTemp(dir, ".dotfiles-shims-")
		if err != nil {
			return err
		}
		defer os.Remove(backup)
		for _, name := range slices.Sorted(maps.Keys(pending)) {
			path, saved := filepath.Join(dir, name), filepath.Join(backup, name)
			if current, readErr := os.Readlink(path); readErr != nil || current != pending[name] || current != m.shims[name] {
				return fmt.Errorf("%s link %s changed. Retry sync", m.label, path)
			}
			if err := os.Rename(path, saved); err != nil {
				return err
			}
			defer func() {
				if err != nil {
					if restore := os.Symlink(pending[name], path); restore != nil {
						err = fmt.Errorf("%w. Previous link saved at %s", err, saved)
						return
					}
				}
				os.Remove(saved)
			}()
		}
	}
	if err = runVendor(e.Home, m.path, strings.Fields(m.spec.Refresh), nil, nil); err != nil {
		return err
	}
	for name := range m.shims {
		if err = maintenance.CheckStandalone(e.Home, filepath.Join(dir, name)); err != nil {
			return fmt.Errorf("verify %s shim %s: %w", m.label, name, err)
		}
	}
	return nil
}

func (e Engine) replaceLink(m migration) error {
	if err := independentDir(e.Home, filepath.Dir(m.path)); err != nil {
		return err
	}
	if m.brewLink() != m.legacyLink {
		return errors.New("Homebrew link changed. Retry sync")
	}
	backup, err := os.MkdirTemp(filepath.Dir(m.path), ".dotfiles-link-")
	if err != nil {
		return err
	}
	defer os.Remove(backup)
	old := filepath.Join(backup, m.spec.Command)
	if err = os.Rename(m.path, old); err != nil {
		return err
	}
	if err = e.installStandalone(m); err == nil {
		err = e.verifyStandalone(m)
	}
	if err != nil {
		if restore := os.Symlink(m.legacyLink, m.path); restore != nil {
			return fmt.Errorf("%w. Saved the previous link in %s", err, old)
		}
	}
	if cleanup := os.Remove(old); cleanup != nil {
		return errors.Join(err, cleanup)
	}
	return err
}

func (e Engine) prepareStandalone(ms []migration) error {
	// Verify every replacement before uninstalling even one old package.
	for _, m := range ms {
		pending := e.pendingInstall(m)
		if m.install {
			if err := os.MkdirAll(filepath.Dir(pending), 0700); err != nil {
				return err
			}
			if err := atomicFile(pending, []byte("pending\n"), true); err != nil {
				return err
			}
		}
		if m.legacyLink != "" {
			if err := e.replaceLink(m); err != nil {
				return fmt.Errorf("Homebrew kept: %w", err)
			}
		} else if m.install {
			if _, err := os.Lstat(m.path); !os.IsNotExist(err) {
				return fmt.Errorf("%s changed. Retry sync", m.path)
			}
			if err := e.installStandalone(m); err != nil {
				return fmt.Errorf("%s install failed, Homebrew kept: %w", m.label, err)
			}
		}
		if err := e.verifyStandalone(m); err != nil {
			return fmt.Errorf("Homebrew kept: %w", err)
		}
		if m.spec.Refresh != "" {
			if err := e.refreshShims(m); err != nil {
				return fmt.Errorf("%s shim repair failed. Homebrew kept: %w", m.label, err)
			}
		}
		for _, action := range m.spec.Setup {
			if err := runVendor(e.Home, m.path, strings.Fields(action), nil, nil); err != nil {
				return fmt.Errorf("%s setup incomplete. Homebrew kept: %w", m.label, err)
			}
		}
		if err := os.Remove(pending); err != nil && !os.IsNotExist(err) {
			return err
		}
		e.Say("  ✓ Verified standalone %s", m.label)
	}
	return nil
}

func (e Engine) finishStandalone(ms []migration) error {
	for _, m := range ms {
		if err := maintenance.CheckStandalone(e.Home, m.path); err != nil {
			return fmt.Errorf("recheck %s after migration: %w", m.label, err)
		}
		if m.untap {
			if err := runBrew(e.Home, "untap "+m.spec.Untap); err != nil {
				return err
			}
		}
		e.Say("  ✓ %s ready · open a fresh login shell to refresh PATH", m.label)
	}
	return nil
}

func runBrew(home, action string) error {
	cmd := exec.Command("brew", strings.Fields(action)...)
	cmd.Dir = home
	cmd.Env = append(os.Environ(), "HOMEBREW_NO_AUTOREMOVE=1")
	cmd.Stdout, cmd.Stderr, cmd.Stdin = os.Stdout, os.Stderr, os.Stdin
	if err := cmd.Run(); err != nil {
		if name, ok := strings.CutPrefix(action, "install --cask "); ok {
			return fmt.Errorf("brew %s: %w. Check brew list --cask --full-name and brew info --cask %s for an existing app or stale receipt. Retry dotfiles sync after resolving it, or use dotfiles sync --manual-packages for files only", action, err, name)
		}
		return fmt.Errorf("brew %s: %w. Fix Homebrew and retry dotfiles sync", action, err)
	}
	return nil
}

// Focused repair also works before the first sync and without the tailnet.
func (e Engine) standalone(apply bool) error {
	if apply {
		lock, err := maintenance.Lock(e.Home)
		if err != nil {
			return err
		}
		defer lock.Close()
	}
	var have packagesSet
	var err error
	if _, lookupErr := exec.LookPath("brew"); lookupErr == nil {
		have, err = inventory(e.Home)
		if err != nil {
			return err
		}
	}
	ms, err := e.migrations(have, true, true)
	if err != nil {
		return err
	}
	if !apply || len(ms) == 0 {
		return nil
	}
	if !e.Yes && !e.Confirm() {
		return errors.New("cancelled")
	}
	if err = e.checkConfig(); err != nil {
		return err
	}
	return e.applyBrew(brewPlan{before: have, migrations: ms})
}
func (e Engine) removeMigrated(ms []migration) error {
	for _, m := range ms {
		for _, id := range m.remove {
			if err := runBrew(e.Home, "uninstall --"+id); err != nil {
				return err
			}
		}
	}
	return e.finishStandalone(ms)
}
