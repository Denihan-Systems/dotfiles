package client

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Denihan-Systems/dotfiles/internal/maintenance"
)

// Custom downloads are machine-local. Only the label and command are shared.
// A rule cannot authorize an arbitrary shell command or an arbitrary destination.
type Installer struct {
	Command string   `toml:"command"`
	URL     string   `toml:"url"`
	SHA256  string   `toml:"sha256"`
	Brew    []string `toml:"brew"`
}

type provider struct {
	command, path, version string
	brew                   []string
}

var vendors = map[string]provider{
	"vite-plus":       {"vp", ".local/share/vite-plus/bin/vp", "vp v", []string{"formula voidzero-dev/vite-plus/vp", "formula voidzero-dev/vite-plus/vite-plus", "formula voidzero-dev/vite-plus/vite-plus-cli", "formula vite-plus"}},
	"proton-pass-cli": {"pass-cli", ".local/bin/pass-cli", "Proton Pass CLI ", []string{"formula protonpass/tap/pass-cli", "formula pass-cli", "formula proton-pass-cli"}},
	"laravel":         {"laravel", ".laravel/bin/laravel", "Laravel CLI ", []string{"formula laravel/tap/laravel", "formula laravel/tap/laravel-cli", "formula laravel-cli", "formula laravel"}},
	"mise":            {"mise", ".local/bin/mise", "", []string{"formula mise"}},
}
var safeCommand = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.+-]*$`).MatchString

func (c Config) providers() (map[string]provider, error) {
	result := map[string]provider{}
	owners := map[string]string{}
	for label, tool := range c.Standalone {
		if !safeCommand(tool) {
			return nil, fmt.Errorf("invalid command for %s", label)
		}
		spec, known := vendors[label]
		if !known {
			spec = provider{command: tool}
		}
		if x, ok := c.Installers[label]; ok {
			u, err := url.Parse(x.URL)
			if known || err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !validKey(x.SHA256) || tool != x.Command {
				return nil, fmt.Errorf("invalid local installer for %s. Supply a matching command, HTTPS URL and SHA-256", label)
			}
			spec.path = filepath.Join(".local/bin", tool)
			spec.brew = x.Brew
		}
		if spec.command != tool {
			return nil, fmt.Errorf("expected %q for %s", spec.command, label)
		}
		for _, id := range append(slices.Clone(spec.brew), "command "+tool) {
			kind, name, _ := strings.Cut(id, " ")
			if (kind != "formula" && kind != "cask" && id != "command "+tool) || !packageName(name) || owners[id] != "" {
				return nil, fmt.Errorf("invalid or duplicate provider claim %q", id)
			}
			owners[id] = label
		}
		result[label] = spec
	}
	return result, nil
}

type migration struct {
	label, path    string
	legacyLink     string
	shims          map[string]string
	spec           provider
	install, untap bool
	remove         []string
}

func (m migration) needed() bool {
	return m.install || m.untap || len(m.remove) > 0 || len(m.shims) > 0
}

func independent(home, path string) error {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	base, err := filepath.EvalSymlinks(home)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(base, real)
	if err != nil || !filepath.IsLocal(rel) || strings.Contains(real, "/Cellar/") || strings.Contains(real, "/Caskroom/") {
		return fmt.Errorf("%s resolves outside the standalone installation. Keep Homebrew and inspect the link", path)
	}
	info, err := os.Stat(real)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
		return fmt.Errorf("expected an executable at %s", path)
	}
	return nil
}

func brewTapPresent(home string) (bool, error) {
	cmd := exec.Command("brew", "tap")
	cmd.Dir = home
	out, err := cmd.Output()
	if err != nil {
		return false, fmt.Errorf("brew tap: %w", err)
	}
	return slices.Contains(strings.Fields(string(out)), "voidzero-dev/vite-plus"), nil
}

func (e Engine) migrations(have packagesSet, verbose bool) ([]migration, error) {
	specs, err := e.providers()
	if err != nil {
		return nil, err
	}
	var out []migration
	for _, label := range slices.Sorted(maps.Keys(specs)) {
		spec := specs[label]
		active, _ := exec.LookPath(spec.command)
		if spec.path == "" {
			if active == "" {
				e.Say("  ! %s missing · use the vendor installer or add a local installer", label)
			} else if real, _ := filepath.EvalSymlinks(active); strings.Contains(real, "/Cellar/") || strings.Contains(real, "/Caskroom/") {
				e.Say("  ! %s resolves to Homebrew · add a local installer for automatic migration", label)
			} else if verbose {
				e.Say("  · %s · %s", label, active)
			}
			continue
		}
		m := migration{label: label, path: filepath.Join(e.Home, spec.path), spec: spec}
		for _, id := range spec.brew {
			if have[id] {
				m.remove = append(m.remove, id)
			}
		}
		if _, err := os.Lstat(m.path); os.IsNotExist(err) {
			m.install = true
		} else if err := independent(e.Home, m.path); err != nil {
			if m.legacyLink = m.brewLink(); m.legacyLink == "" {
				return nil, fmt.Errorf("inspect %s before installing %s (unexpected link or executable): %w", m.path, label, err)
			}
			m.install = true
			e.Say("  · Replace Homebrew link ~/%s", spec.path)
		}
		if label == "vite-plus" {
			m.shims = m.brewShims()
			if len(m.shims) > 0 {
				e.Say("  ↓ Replace old Homebrew links with standalone Vite+ shims · %s", strings.Join(slices.Sorted(maps.Keys(m.shims)), ", "))
			}
		}
		if label == "vite-plus" && have != nil {
			m.untap, err = brewTapPresent(e.Home)
			if err != nil {
				return nil, err
			}
		}
		if m.install {
			e.Say("  ↓ Install standalone %s → ~/%s", label, spec.path)
		} else if verbose {
			e.Say("  ✓ %s (standalone) %s", label, m.path)
		}
		if !m.install && active != m.path {
			e.Say("  ! %s is shadowed or absent from PATH. Put ~/%s first and restart your shell", spec.command, filepath.Dir(spec.path))
		}
		for _, id := range m.remove {
			e.Say("  ↓ Verify standalone %s before removing Homebrew %s", label, id)
		}
		if m.untap {
			e.Say("  ↓ Untap voidzero-dev/vite-plus after verification")
		}
		if m.needed() {
			out = append(out, m)
		}
	}
	return out, nil
}

func (e Engine) verifyStandalone(m migration) error {
	if err := independent(e.Home, m.path); err != nil {
		return err
	}
	if x, ok := e.Installers[m.label]; ok {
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
	if err != nil || len(out) == 0 || !strings.HasPrefix(string(out), m.spec.version) ||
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
	if err != nil || filepath.Base(real) != m.spec.command {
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
	if filepath.Clean(link) != link || filepath.Base(link) != m.spec.command {
		return false
	}
	for _, prefix := range []string{"/opt/homebrew", "/usr/local", "/home/linuxbrew/.linuxbrew"} {
		for _, id := range m.spec.brew {
			name, ok := strings.CutPrefix(id, "formula ")
			if !ok {
				continue
			}
			token := filepath.Base(name)
			if link == filepath.Join(prefix, "bin", m.spec.command) ||
				link == filepath.Join(prefix, "opt", token, "bin", m.spec.command) {
				return true
			}
			if rest, ok := strings.CutPrefix(link, filepath.Join(prefix, "Cellar", token)+"/"); ok {
				release, exe, ok := strings.Cut(rest, "/")
				if ok && safeCommand(release) && (exe == "bin/"+m.spec.command || exe == "libexec/"+m.spec.command) {
					return true
				}
			}
		}
	}
	return false
}

// Vite+ leaves old Node and package manager links in place even with
// --refresh. Restrict the repair to its own shim names and Homebrew vp.
func (m migration) brewShims() map[string]string {
	found := map[string]string{}
	for _, name := range strings.Fields("node npm npx pnpm pnpx pn pnx yarn yarnpkg bun bunx vpx vpr") {
		shim := m
		shim.path = filepath.Join(filepath.Dir(m.path), name)
		if link := shim.brewLink(); link != "" {
			found[name] = link
		}
	}
	return found
}

func (e Engine) refreshVite(m migration) (err error) {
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
				return fmt.Errorf("Vite+ link %s changed. Retry sync", path)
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
	if err = runVendor(e.Home, m.path, []string{"env", "setup", "--refresh"}, nil, nil); err != nil {
		return err
	}
	for name := range m.shims {
		if err = independent(e.Home, filepath.Join(dir, name)); err != nil {
			return fmt.Errorf("verify Vite+ shim %s: %w", name, err)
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
	old := filepath.Join(backup, m.spec.command)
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
		if m.label == "vite-plus" {
			if err := e.refreshVite(m); err != nil {
				return fmt.Errorf("Vite+ shim repair failed. Homebrew kept: %w", err)
			}
			for _, args := range [][]string{{"env", "install", "lts"}, {"env", "install", "bun@latest"}} {
				if err := runVendor(e.Home, m.path, args, nil, nil); err != nil {
					return fmt.Errorf("Vite+ setup incomplete. Homebrew kept: %w", err)
				}
			}
		}
		e.Say("  ✓ Verified standalone %s", m.label)
	}
	return nil
}

func (e Engine) finishStandalone(ms []migration) error {
	for _, m := range ms {
		if err := independent(e.Home, m.path); err != nil {
			return fmt.Errorf("recheck %s after migration: %w", m.label, err)
		}
		if m.untap {
			if err := runBrew(e.Home, "untap voidzero-dev/vite-plus"); err != nil {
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
	ms, err := e.migrations(have, true)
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
