package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/Denihan-Systems/dotfiles/internal/maintenance"
	"github.com/Denihan-Systems/dotfiles/internal/protocol"
	"github.com/Denihan-Systems/dotfiles/internal/terminal"
)

const resumedEnv = "DOTFILES_RESUMED_VERSION"

func (c Config) releaseFile(suffix string, max int64, label string) (data []byte, err error) {
	origin := c.ReleaseEndpoint
	if origin == "" {
		origin = c.Endpoint
	}
	req, err := http.NewRequest("GET", origin+protocol.ReleaseRoute+suffix, nil)
	if err != nil {
		return nil, err
	}
	// The snapshot credential belongs only to the configured store.
	if origin == c.Endpoint {
		req.Header.Set("Authorization", "Bearer "+c.token())
	}
	transport := *client
	if suffix != "" {
		transport.Timeout = 2 * time.Minute
	}
	meter := terminal.StartDownload(label)
	defer func() { meter.Finish(err == nil) }()
	res, err := transport.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == 404 {
		return nil, errors.New("release unavailable on this server. Check the deployment or retry after rollout")
	}
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("release service returned HTTP %d", res.StatusCode)
	}
	return meter.Read(res, max)
}

func (e Engine) latestCLI() (manifest, error) {
	raw, err := e.releaseFile("", protocol.ManifestLimit, "")
	if err != nil {
		return manifest{}, err
	}
	return e.verifyRelease(raw)
}

func (e Engine) selfUpdate(check bool) error {
	m, err := e.latestCLI()
	if err != nil {
		return err
	}
	if !protocol.Newer(version, m.Version) {
		e.Say("  ✓ Installed %s · server offers %s", version, m.Version)
		return nil
	}
	if check {
		e.Say("  ↑ CLI %s → %s · minimum %s", version, m.Version, m.Minimum)
		return nil
	}
	lock, err := maintenance.Lock(e.Home)
	if err != nil {
		return err
	}
	defer lock.Close()
	return e.offerCLI(m, false)
}

// The store controls protocol compatibility even when an organization
// publishes its own signed CLI. Never use a store hint to select a mirror build.
func (e Engine) checkUpdate(h http.Header) error {
	latest, minimum := h.Get(protocol.LatestHeader), h.Get(protocol.MinimumHeader)
	override := e.ReleaseEndpoint != "" && e.ReleaseEndpoint != e.Endpoint
	if latest != "" || minimum != "" {
		if !protocol.ClientVersion(latest) || !protocol.ClientVersion(minimum) || protocol.Newer(latest, minimum) {
			return errors.New("invalid release headers")
		}
	}
	if !override && (latest == "" || !protocol.Newer(version, latest)) {
		return nil
	}
	required := minimum != "" && protocol.Newer(version, minimum)
	if e.Daemon || e.SkipUpdate || os.Getenv(resumedEnv) == version || (e.Dry && !override) {
		if required {
			return fmt.Errorf("CLI %s or newer required. Run dotfiles self-update", minimum)
		}
		if !override && !e.SkipUpdate {
			e.Say("  ↑ CLI %s available · run dotfiles self-update", latest)
		}
		return nil
	}
	m, err := e.latestCLI()
	if err == nil && !override && (m.Version != latest || m.Minimum != minimum) {
		err = errors.New("release changed during check")
	}
	if err != nil {
		if required {
			return err
		}
		e.Say("  ! Skipping optional update · %v", err)
		return nil
	}
	if required && protocol.Newer(m.Version, minimum) {
		return fmt.Errorf("store requires CLI %s or newer, release endpoint offers %s", minimum, m.Version)
	}
	if !protocol.Newer(version, m.Version) {
		return nil
	}
	if required && protocol.Newer(m.Minimum, minimum) {
		m.Minimum = minimum
	}
	if e.Dry {
		if protocol.Newer(version, m.Minimum) {
			return fmt.Errorf("CLI %s or newer required. Run dotfiles self-update", m.Minimum)
		}
		e.Say("  ↑ CLI %s available · run dotfiles self-update", m.Version)
		return nil
	}
	return e.offerCLI(m, true)
}

func (e Engine) offerCLI(m manifest, resume bool) error {
	required := protocol.Newer(version, m.Minimum)
	kind := "available"
	if required {
		kind = "required for compatibility"
	}
	e.Say("  ↑ CLI %s → %s · %s", version, m.Version, kind)
	if !e.Yes {
		fmt.Print("  Install the signed CLI update? [y/N] ")
		line, err := input.ReadString('\n')
		answer := strings.ToLower(strings.TrimSpace(line))
		if err != nil || answer != "y" && answer != "yes" {
			if required && resume {
				return errors.New("update declined. Sync stopped before applying changes")
			}
			e.Say("  · Keeping CLI %s", version)
			return nil
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	target := filepath.Join(e.Home, ".local/bin/dotfiles")
	old, err := os.Lstat(target)
	running, rerr := os.Stat(exe)
	if err != nil || rerr != nil || !old.Mode().IsRegular() || !os.SameFile(old, running) {
		return errors.New("self-update only replaces the running ~/.local/bin/dotfiles executable. Update other installations through their original installer")
	}
	if err = maintenance.CheckStandalone(e.Home, target); err != nil {
		return err
	}
	platform := runtime.GOOS + "-" + runtime.GOARCH
	hash, ok := m.Hashes[platform]
	if !ok {
		return fmt.Errorf("no verified binary for %s", platform)
	}
	data, err := e.releaseFile("/"+m.Version+"/"+platform, protocol.BinaryLimit, "dotfiles "+m.Version)
	if err != nil {
		return err
	}
	e.Say("  · Verifying checksum and CLI version…")
	if resume {
		if err = e.checkConfig(); err != nil {
			return err
		}
	} else if e.Path != "" {
		c, err := readConfig(e.Path, true)
		if err != nil || c.Key != e.Key || c.Signing != e.Signing || c.ReleasePublicKey != e.ReleasePublicKey || c.Endpoint != e.Endpoint || c.ReleaseEndpoint != e.ReleaseEndpoint {
			return errors.New("configuration changed. Retry self-update")
		}
	}
	var restart func() error
	if resume {
		restart = func() error {
			e.Say("  ✓ Installed %s · resuming %s", m.Version, os.Args[1])
			if err := os.Setenv(resumedEnv, m.Version); err != nil {
				return err
			}
			return syscall.Exec(target, os.Args, os.Environ())
		}
	}
	if err = replaceCLI(target, old, data, hash, m.Version, restart); err != nil {
		return err
	}
	e.Say("  ✓ Installed dotfiles %s", m.Version)
	return nil
}

// Stage and smoke-test beside the running program. Keep a hard link to the
// previous inode until exec succeeds so a failed restart can restore it.
func replaceCLI(target string, old os.FileInfo, data []byte, hash, next string, restart func() error) error {
	if !protocol.ClientVersion(next) || !protocol.Newer(version, next) || digest(data) != hash {
		return errors.New("invalid upgrade version or binary checksum")
	}
	dir := filepath.Dir(target)
	tmp, err := os.MkdirTemp(dir, ".dotfiles-upgrade-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	candidate := filepath.Join(tmp, "dotfiles")
	if err = publishExecutable(candidate, data); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, candidate, "version")
	cmd.Dir = tmp
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(out)) != "dotfiles "+next {
		return errors.New("replacement failed its version check. Current CLI kept")
	}
	now, err := os.Lstat(target)
	if err != nil || !now.Mode().IsRegular() || !os.SameFile(old, now) {
		return errors.New("CLI changed during update. Retry")
	}
	backup := filepath.Join(dir, ".dotfiles-rollback")
	link := filepath.Join(tmp, "previous")
	if err = os.Link(target, link); err != nil {
		return err
	}
	if err = os.Rename(link, backup); err != nil {
		return err
	}
	if err = os.Rename(candidate, target); err != nil {
		return err
	}
	if restart == nil {
		return nil
	}
	// Exec replaces the whole process and never runs deferred cleanup.
	os.Remove(tmp)
	if err = restart(); err != nil {
		if restore := os.Rename(backup, target); restore != nil {
			return fmt.Errorf("restart failed (%v). Restore %s manually: %w", err, backup, restore)
		}
		return fmt.Errorf("could not restart. Restored the previous CLI: %w", err)
	}
	return nil
}
