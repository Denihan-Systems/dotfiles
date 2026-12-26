package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/Denihan-Systems/dotfiles/internal/maintenance"
)

func (m machine) miseCommand(action string) *exec.Cmd {
	cmd := maintenance.MiseCommand(m.home, action)
	if m.config.Standalone["mise"] == "mise" {
		cmd.Path = filepath.Join(m.home, bundled.byLabel["mise"].Path)
		cmd.Args[0] = cmd.Path
		cmd.Err = maintenance.CheckStandalone(m.home, cmd.Path)
	}
	return cmd
}

func (m machine) runMise(action string) error {
	cmd := m.miseCommand(action)
	cmd.Stdin, cmd.Stdout = os.Stdin, os.Stdout
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("mise %s: %w", action, err)
	}
	return nil
}

func (m machine) planMise(say func(string, ...any)) ([]string, error) {
	var actions []string
	if len(m.mise.Tools) > 0 {
		if err := m.miseCommand("lock --global --check").Run(); err != nil {
			return nil, fmt.Errorf("global mise lock check failed: %w", err)
		}
		if err := m.sidecars(say); err != nil {
			return nil, err
		}
		list, err := listTools(m.miseCommand)
		if err != nil {
			return nil, err
		}
		missing := false
		for _, name := range slices.Sorted(maps.Keys(m.mise.Tools)) {
			tool := m.mise.Tools[name]
			versions := list[tool]
			if len(versions) == 0 {
				return nil, fmt.Errorf("mise did not resolve %s", tool)
			}
			for _, v := range versions {
				if !v.Installed {
					say("  + Install locked %s %s", tool, v.Version)
					missing = true
				}
			}
		}
		if missing {
			actions = append(actions, "install --locked")
		}
	}
	if m.spec.NixProfile {
		missing := false
		raw, err := m.miseCommand("bootstrap packages status --json").Output()
		if err != nil {
			return nil, err
		}
		var report struct {
			Nix struct {
				Available bool
				Packages  []struct{ Package, State string }
			}
		}
		if json.Unmarshal(raw, &report) != nil || !report.Nix.Available || report.Nix.Packages == nil {
			return nil, errors.New("Nix profile unavailable or missing declarations")
		}
		for _, pkg := range report.Nix.Packages {
			switch pkg.State {
			case "installed", "satisfied", "present":
			case "missing":
				say("  + Nix profile package %s", pkg.Package)
				missing = true
			default:
				return nil, fmt.Errorf("unknown Nix profile state for %s: %s", pkg.Package, pkg.State)
			}
		}
		if missing {
			actions = append(actions, "bootstrap packages apply --manager nix")
		}
	}
	if runtime.GOOS == "darwin" {
		for _, group := range []string{"defaults", "launchd-agents"} {
			if group == "defaults" && !m.spec.MacOS || group == "launchd-agents" && !m.spec.LaunchAgents {
				continue
			}
			prefix := "bootstrap macos " + group
			cmd := m.miseCommand(prefix + " status --missing --json")
			data, err := cmd.Output()
			if err != nil && (cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1) {
				return nil, fmt.Errorf("inspect macOS %s: %w", group, err)
			}
			var report map[string]struct {
				Available *bool
				Entries   []struct{ Domain, Key, State string }
				Agents    []struct{ Name, State string }
			}
			if json.Unmarshal(data, &report) != nil || report == nil {
				return nil, fmt.Errorf("invalid macOS %s report", group)
			}
			if group == "launchd-agents" && len(report["launchd"].Agents) == 0 {
				return nil, errors.New("no LaunchAgents resolved by mise")
			}
			for _, section := range slices.Sorted(maps.Keys(report)) {
				item := report[section]
				if item.Available != nil && !*item.Available {
					return nil, fmt.Errorf("unavailable macOS provider %s", section)
				}
				if err == nil {
					continue
				}
				for _, pref := range item.Entries {
					say("  · %s %s/%s · %s", section, pref.Domain, pref.Key, pref.State)
				}
				for _, agent := range item.Agents {
					say("  · LaunchAgent %s · %s", agent.Name, agent.State)
				}
			}
			if err != nil {
				say("  ↑ Apply macOS %s", group)
				actions = append(actions, prefix+" apply")
			}
		}
	}
	return actions, nil
}

func (m machine) sidecars(say func(string, ...any)) error {
	raw, err := m.miseCommand("lock --global --sidecars --json").Output()
	if err != nil {
		return fmt.Errorf("list mise sidecars: %w", err)
	}
	var locks []struct {
		Sidecars []struct {
			Path   string
			Exists bool
		}
	}
	if json.Unmarshal(raw, &locks) != nil || locks == nil {
		return errors.New("invalid mise sidecar inventory")
	}
	for _, lock := range locks {
		for _, dep := range lock.Sidecars {
			path := dep.Path
			if filepath.IsAbs(path) {
				path, err = filepath.Rel(m.home, path)
			}
			if err != nil || !dep.Exists || !validPath(path) || !strings.HasPrefix(path, ".config/mise/") {
				return errors.New("missing or external mise sidecar")
			}
			found := false
			for _, p := range slices.Sorted(maps.Keys(m.mise.Files)) {
				if strings.HasPrefix(p, path+"/") {
					found = true
					if !slices.Contains(m.config.Files, p) {
						say("  · Consider sharing %s", p)
					}
				}
			}
			if !found {
				return fmt.Errorf("unreadable mise sidecar %s", path)
			}
		}
	}
	return nil
}
