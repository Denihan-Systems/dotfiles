// Package maintenance runs installed software updaters and cache cleanup.
package maintenance

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Denihan-Systems/dotfiles/internal/terminal"
)

// Updater actions are argument lists for one executable. They never go
// through a shell. Only the local config and bundled catalog supply them.
type Updater struct {
	Command, Path string
	Update, Check []string
}

type LoadUpdaters func(home, path string) ([]Updater, error)

type step struct {
	name, tool       string
	commands, checks []string
	selfUpdater      bool
}

func (s step) label() string {
	if s.selfUpdater {
		return s.name + " (standalone)"
	}
	return s.name
}

var beforeStandalone = []step{
	{name: "tools", tool: "mise", commands: []string{"upgrade --global --minimum-release-age 0s --no-prune"}, checks: []string{"upgrade --global --minimum-release-age 0s --no-prune --dry-run"}},
	{name: "brew", tool: "brew", commands: []string{"update"}},
	{name: "formulae", tool: "brew", commands: []string{"upgrade --formula --yes"}, checks: []string{"outdated --formula --verbose"}},
	{name: "casks", tool: "brew", commands: []string{"upgrade --cask --yes"}, checks: []string{"outdated --cask --verbose"}},
	{name: "search", tool: "brew", commands: []string{"upgrade --cask --greedy --yes driceroland/tap/search"}, checks: []string{"outdated --cask --greedy --verbose driceroland/tap/search"}},
}
var afterStandalone = []step{
	{name: "laravel", tool: "laravel"},
	{name: "skills", tool: "skills", commands: []string{"update --global --yes"}},
	{name: "rust", tool: "rustup", commands: []string{"update"}, checks: []string{"check"}},
	{name: "container", tool: "container"},
}
var caches = []step{
	{name: "mise", tool: "mise", commands: []string{"cache prune"}},
	{name: "brew", tool: "brew", commands: []string{"cleanup"}},
	{name: "bun", tool: "bun", commands: []string{"pm cache rm"}},
	{name: "uv", tool: "uv", commands: []string{"cache prune"}},
	{name: "npm", tool: "npm", commands: []string{"cache verify"}},
}

// ReservedStep protects existing maintenance steps from local overrides.
func ReservedStep(name string) bool {
	for _, s := range slices.Concat(beforeStandalone, afterStandalone) {
		if name == s.name || name == s.tool {
			return true
		}
	}
	return false
}

func updateSteps(updaters []Updater) []step {
	list := slices.Clone(beforeStandalone)
	for _, u := range updaters {
		s := step{name: u.Command, tool: u.Command, commands: u.Update, checks: u.Check, selfUpdater: true}
		if u.Path != "" {
			s.tool = u.Path
		}
		// Refresh mise before upgrading the tools it manages.
		if u.Command == "mise" {
			list = slices.Insert(list, 0, s)
		} else {
			list = append(list, s)
		}
	}
	return append(list, afterStandalone...)
}

// ReleaseUpdater handles tools distributed as verified installer downloads.
type ReleaseUpdater func(home, name string, check, verbose bool) error

// PreviewPurge lists project artifacts without deleting them.
func PreviewPurge(home string) error {
	return step{tool: "mo"}.vendor(home, "purge --dry-run", true)
}

// Run plans and executes an update or cache cleanup.
func Run(home, command string, args []string, release ReleaseUpdater, load LoadUpdaters) error {
	list := caches
	var config string
	f := flag.NewFlagSet("dotfiles "+command, flag.ContinueOnError)
	var dry, check, yes, verbose, apply, cleanup, noCleanup bool
	f.BoolVar(&dry, "dry-run", false, "print the plan without running vendor commands")
	f.BoolVar(&dry, "n", false, "preview only")
	f.BoolVar(&verbose, "verbose", false, "show full command output")
	f.BoolVar(&verbose, "v", false, "show full command output")
	if command == "update" {
		f.StringVar(&config, "config", "", "private TOML config for custom update steps")
		f.BoolVar(&check, "check", false, "query supported vendor update checks without upgrading")
		f.BoolVar(&yes, "yes", false, "accepted for compatibility (updates already run without confirmation)")
		f.BoolVar(&yes, "y", false, "same as --yes")
		f.BoolVar(&cleanup, "cleanup", false, "clean caches after successful updates (default)")
		f.BoolVar(&noCleanup, "no-cleanup", false, "skip cache cleanup after updates")
	} else {
		f.BoolVar(&apply, "apply", false, "clean caches (default is a preview)")
	}
	f.Usage = func() {
		fmt.Fprintf(f.Output(), "Usage: dotfiles %s [STEP ...] [flags]\n", command)
		f.PrintDefaults()
	}
	var options, selected []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, "-") {
			options = append(options, arg)
			if (arg == "--config" || arg == "-config") && i+1 < len(args) {
				i++
				options = append(options, args[i])
			}
		} else {
			selected = append(selected, arg)
		}
	}
	parseErr := f.Parse(options)
	if parseErr != nil && !errors.Is(parseErr, flag.ErrHelp) {
		return parseErr
	}
	if command == "update" {
		updaters, err := load(home, config)
		if err != nil {
			return err
		}
		list = updateSteps(updaters)
	}
	var names []string
	for _, s := range list {
		names = append(names, s.name)
	}
	if errors.Is(parseErr, flag.ErrHelp) {
		fmt.Fprintf(f.Output(), "Steps: %s\n", strings.Join(names, ", "))
		return nil
	}
	if f.NArg() != 0 || slices.Contains(options, "--") {
		return errors.New("unexpected maintenance arguments")
	}
	if cleanup && noCleanup || apply && dry || check && (yes || cleanup || dry) {
		return errors.New("incompatible flags. See dotfiles help " + command)
	}
	cleanup = command == "update" && !check && !noCleanup
	for i, name := range selected {
		if !slices.Contains(names, name) || slices.Contains(selected[:i], name) {
			return fmt.Errorf("unknown or duplicate step %q. Choose from %s", name, strings.Join(names, ", "))
		}
	}
	if command == "cleanup" {
		dry = !apply
	}
	detailed := dry || check || verbose
	if detailed {
		terminal.Say("Dotfiles  ·  %s", command)
	}
	var plan []step
	for _, s := range list {
		if len(selected) > 0 && !slices.Contains(selected, s.name) {
			continue
		}
		path, err := exec.LookPath(s.tool)
		if err == nil && s.selfUpdater {
			if err = s.checkSelfUpdater(home, path); err != nil {
				if len(selected) > 0 {
					return err
				}
				if detailed {
					terminal.Say("  · %s skipped · %v", s.name, err)
				}
				continue
			}
		}
		if err == nil && s.name == "search" && !dry {
			// Search opts into self updates and is skipped by ordinary cask upgrades.
			probe := vendorCommand(home, s.tool, "list --cask --versions search")
			if detailed || len(selected) > 0 {
				probe.Stderr = os.Stderr
			}
			err = probe.Run()
		}
		if err != nil {
			if len(selected) > 0 {
				return fmt.Errorf("%s unavailable: %w", s.name, err)
			}
			if detailed {
				terminal.Say("  · %-10s skipped (unavailable)", s.label())
			}
			continue
		}
		plan = append(plan, s)
		if !detailed {
			continue
		}
		actions := s.commands
		if check {
			actions = s.checks
		}
		if s.name == "laravel" || s.name == "container" {
			action := "compare latest release"
			if !check {
				action += " and run verified vendor installer if newer"
			}
			terminal.Say("  → %-10s %s", s.name, action)
		} else if len(actions) == 0 {
			terminal.Say("  · %-10s no read-only check", s.label())
		} else {
			for _, a := range actions {
				terminal.Say("  → %-10s %s %s", s.label(), s.tool, a)
			}
		}
	}
	if cleanup && detailed {
		terminal.Say("  → Clean caches after all updates succeed")
	}
	if dry {
		terminal.Say("  Preview only. No commands executed.")
		return nil
	}
	if len(plan) == 0 {
		return errors.New("no available steps")
	}
	lock, err := Lock(home)
	if err != nil {
		return err
	}
	defer lock.Close()
	var failed []error
	for _, s := range plan {
		if check && len(s.checks) == 0 && len(s.commands) > 0 {
			continue
		}
		if detailed {
			terminal.Say("  … %s", s.label())
		}
		if err := s.run(home, check, verbose, release); err != nil {
			if !check {
				extra := ""
				if apply {
					extra = " --apply"
				}
				return fmt.Errorf("%s failed: %w. Retry with dotfiles %s %s -v%s", s.name, err, command, s.name, extra)
			}
			failed = append(failed, fmt.Errorf("%s: %w", s.name, err))
			continue
		}
		if detailed {
			terminal.Say("  ✓ %s", s.label())
		}
	}
	if err = errors.Join(failed...); err != nil {
		return err
	}
	if check {
		return nil
	}
	if apply {
		terminal.Say("  ✓ Cache cleanup complete")
		return nil
	}
	result := "Update complete"
	if cleanup {
		cleaned := false
		for _, s := range caches {
			if _, err := exec.LookPath(s.tool); err != nil {
				continue
			}
			if verbose {
				terminal.Say("  … clean %s", s.name)
			}
			if err := s.run(home, false, verbose, release); err != nil {
				return fmt.Errorf("updates succeeded. Retry dotfiles cleanup %s --apply -v: %w", s.name, err)
			}
			cleaned = true
		}
		if cleaned {
			result += " · cache cleanup complete"
		}
	}
	terminal.Say("  ✓ %s", result)
	return nil
}

func (s step) run(home string, check, verbose bool, release ReleaseUpdater) error {
	if s.name == "laravel" || s.name == "container" {
		return release(home, s.name, check, verbose)
	}
	actions := s.commands
	if check {
		actions = s.checks
	}
	for _, args := range actions {
		if err := s.vendor(home, args, check || verbose); err != nil {
			return err
		}
	}
	return nil
}

// CheckStandalone verifies a managed executable is inside the user's home
// and independent of any Homebrew installation.
func CheckStandalone(home, path string) error {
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

// A self-updater should never overwrite the copy managed by Homebrew.
// Homebrew itself remains free to upgrade that copy.
func (s step) checkSelfUpdater(home, path string) error {
	if filepath.IsAbs(s.tool) {
		return CheckStandalone(home, path)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if strings.Contains(real, "/Cellar/") || strings.Contains(real, "/Caskroom/") {
		return fmt.Errorf("%s is managed by Homebrew", path)
	}
	return nil
}

func vendorCommand(home, tool, args string) *exec.Cmd {
	cmd := exec.Command(tool, strings.Fields(args)...)
	cmd.Dir = home
	cmd.Env = append(cmd.Environ(), "HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_INSTALL_CLEANUP=1", "MISE_SELF_UPDATE_AUTO=false")
	return cmd
}

func (s step) vendor(home, args string, verbose bool) error {
	cmd := vendorCommand(home, s.tool, args)
	if s.selfUpdater {
		if err := s.checkSelfUpdater(home, cmd.Path); err != nil {
			return err
		}
	}
	if s.tool == "vp" && args == "outdated --global --format json" {
		cmd.Stderr = os.Stderr
		data, err := cmd.Output()
		return reportVP(data, err)
	}
	if err := terminal.RunCommand(cmd, s.name, verbose); err != nil {
		return fmt.Errorf("%s %s: %w", s.tool, args, err)
	}
	return nil
}

// Vite+ exits 1 both for available updates and for failures. Accept 1
// only with a nonempty, well-formed global package report.
func reportVP(data []byte, err error) error {
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return err
	}
	var pkgs map[string]struct{ Current, Latest, Dependent string }
	if json.Unmarshal(data, &pkgs) != nil || pkgs == nil || err != nil && len(pkgs) == 0 {
		return errors.New("Vite+ global update check failed")
	}
	for _, name := range slices.Sorted(maps.Keys(pkgs)) {
		p := pkgs[name]
		if p.Current == "" || p.Latest == "" || p.Dependent != "global" {
			return errors.New("invalid Vite+ package report")
		}
		terminal.Say("    %s · %s → %s", name, p.Current, p.Latest)
	}
	return nil
}
