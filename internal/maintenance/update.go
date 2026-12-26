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

// Updater actions are arguments to the managed tool or explicit private
// helper commands. The runner never constructs a shell command line.
type Updater struct {
	QuietStages                 []string
	GlobalReport                string
	Command, Path               string
	Update, Check               []string
	UpdateCommand, CheckCommand []string
}

type LoadUpdaters func(home, path string) ([]Updater, error)

type Step struct {
	quietStages                 []string
	globalReport                string
	Name, Tool, Probe           string
	Release                     bool
	updateCommand, checkCommand []string
	Commands, Checks            []string
	selfUpdater, managed        bool
}

func (s Step) label() string {
	if s.selfUpdater {
		return s.Name + " (standalone)"
	}
	return s.Name
}

// Plan specifies the maintenance steps around the standalone updaters.
type Plan struct{ Before, After, Cleanup []Step }

// ReservedStep protects existing maintenance steps from local overrides.
func (defaults Plan) ReservedStep(name string) bool {
	for _, s := range slices.Concat(defaults.Before, defaults.After) {
		if name == s.Name || name == s.Tool {
			return true
		}
	}
	return false
}

func (defaults Plan) updateSteps(updaters []Updater) []Step {
	list := slices.Clone(defaults.Before)
	after := slices.Clone(defaults.After)
	for _, u := range updaters {
		if u.Path != "" {
			for _, group := range [][]Step{list, after} {
				for i := range group {
					if group[i].Tool == u.Command {
						group[i].Tool = u.Path
						group[i].managed = true
					}
				}
			}
		}
		if len(u.Update)+len(u.UpdateCommand) == 0 {
			continue
		}
		s := Step{
			Name: u.Command, Tool: u.Command, selfUpdater: true,
			Commands: u.Update, Checks: u.Check,
			quietStages: u.QuietStages, globalReport: u.GlobalReport,
			updateCommand: u.UpdateCommand, checkCommand: u.CheckCommand,
		}
		if u.GlobalReport != "" {
			s.Checks = append(slices.Clone(s.Checks), u.GlobalReport)
		}
		if u.Path != "" {
			s.Tool = u.Path
		}
		// Refresh mise before upgrading the tools it manages.
		if u.Command == "mise" {
			list = slices.Insert(list, 0, s)
		} else {
			list = append(list, s)
		}
	}
	return append(list, after...)
}

// ReleaseUpdater handles tools distributed as verified installer downloads.
type ReleaseUpdater func(home, name string, check, verbose bool) error

// PreviewPurge lists project artifacts without deleting them.
func PreviewPurge(home string) error {
	return Step{Tool: "mo"}.vendor(home, "purge --dry-run", false, true)
}

// Run plans and executes an update or cache cleanup.
func (defaults Plan) Run(home, command string, args []string, release ReleaseUpdater, load LoadUpdaters) error {
	list := defaults.Cleanup
	var config string
	f := flag.NewFlagSet("dotfiles "+command, flag.ContinueOnError)
	var dry, check, yes, verbose, quiet, apply, cleanup, noCleanup bool
	f.BoolVar(&dry, "dry-run", false, "print the plan without running vendor commands")
	f.BoolVar(&dry, "n", false, "preview only")
	f.BoolVar(&quiet, "quiet", false, "hide successful step labels, keep changes and warnings")
	f.BoolVar(&quiet, "q", false, "same as --quiet")
	f.BoolVar(&verbose, "verbose", false, "show full command output")
	f.BoolVar(&verbose, "v", false, "show full command output")
	if command == "update" {
		f.StringVar(&config, "config", "", "private TOML config for custom update steps")
		f.BoolVar(&check, "check", false, "query supported vendor update checks without upgrading")
		f.BoolVar(&yes, "yes", false, "accepted for compatibility (updates already run without confirmation)")
		f.BoolVar(&yes, "y", false, "same as --yes")
		f.BoolVar(&cleanup, "cleanup", false, "clean caches after successful updates (default for a full run)")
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
		list = defaults.updateSteps(updaters)
	}
	var names []string
	for _, s := range list {
		names = append(names, s.Name)
	}
	if errors.Is(parseErr, flag.ErrHelp) {
		fmt.Fprintf(f.Output(), "Steps: %s\n", strings.Join(names, ", "))
		return nil
	}
	if f.NArg() != 0 || slices.Contains(options, "--") {
		return errors.New("unexpected maintenance arguments")
	}
	if quiet && verbose || cleanup && noCleanup || apply && dry || check && (yes || cleanup || dry) {
		return errors.New("incompatible flags. See dotfiles help " + command)
	}
	cleanup = command == "update" && !check && !noCleanup && (cleanup || len(selected) == 0)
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
	var plan []Step
	for _, s := range list {
		if len(selected) > 0 && !slices.Contains(selected, s.Name) {
			continue
		}
		path, err := exec.LookPath(s.Tool)
		if err == nil && (s.selfUpdater || s.managed) {
			if err = s.checkSelfUpdater(home, path); err != nil {
				if len(selected) > 0 {
					return err
				}
				if detailed {
					terminal.Say("  · %s skipped · %v", s.Name, err)
				}
				continue
			}
		}
		if err == nil && s.Probe != "" && !dry {
			// Some steps require a specific installed package.
			probe := vendorCommand(home, s.Tool, s.Probe)
			if detailed || len(selected) > 0 {
				probe.Stderr = os.Stderr
			}
			err = probe.Run()
		}
		if err != nil {
			if len(selected) > 0 {
				return fmt.Errorf("%s unavailable: %w", s.Name, err)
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
		actions := s.Commands
		if check {
			actions = s.Checks
		}
		if check && !verbose {
			if !s.canCheck() {
				terminal.Say("  · %-10s no read-only check", s.label())
			}
			continue
		}
		if argv := s.external(check); len(argv) > 0 {
			terminal.Say("  → %-10s %s", s.label(), commandLine(argv))
		} else if s.Release {
			action := "compare latest release"
			if !check {
				action += " and run verified vendor installer if newer"
			}
			terminal.Say("  → %-10s %s", s.Name, action)
		} else if len(actions) == 0 {
			terminal.Say("  · %-10s no read-only check", s.label())
		} else {
			for _, a := range actions {
				terminal.Say("  → %-10s %s %s", s.label(), s.Tool, a)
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
		if check && !s.canCheck() {
			continue
		}
		if verbose {
			terminal.Say("  … %s", s.label())
		}
		if err := s.run(home, check, verbose, release); err != nil {
			if !check {
				extra := ""
				if apply {
					extra = " --apply"
				} else if config != "" {
					extra = fmt.Sprintf(" --config %q", config)
				}
				return fmt.Errorf("%s failed: %w. Retry with dotfiles %s %s -v%s", s.Name, err, command, s.Name, extra)
			}
			failed = append(failed, fmt.Errorf("%s: %w", s.Name, err))
			continue
		}
		if !quiet {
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
		for _, s := range defaults.Cleanup {
			if _, err := exec.LookPath(s.Tool); err != nil {
				continue
			}
			if verbose {
				terminal.Say("  … clean %s", s.Name)
			}
			if err := s.run(home, false, verbose, release); err != nil {
				return fmt.Errorf("updates succeeded. Retry dotfiles cleanup %s --apply -v: %w", s.Name, err)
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

func (s Step) canCheck() bool {
	return s.Release || len(s.Checks) > 0 || len(s.checkCommand) > 0
}

func (s Step) external(check bool) []string {
	if check {
		return s.checkCommand
	}
	return s.updateCommand
}

func commandLine(argv []string) string {
	out := slices.Clone(argv)
	for i, v := range out {
		if v == "" || strings.ContainsAny(v, " \\\"'") {
			out[i] = fmt.Sprintf("%q", v)
		}
	}
	return strings.Join(out, " ")
}

func (s Step) run(home string, check, verbose bool, release ReleaseUpdater) error {
	if argv := s.external(check); len(argv) > 0 {
		path, err := exec.LookPath(s.Tool)
		if err != nil {
			return err
		}
		if err = s.checkSelfUpdater(home, path); err != nil {
			return err
		}
		cmd := vendorArgs(home, argv[0], argv[1:])
		if err := s.output(cmd, check, verbose); err != nil {
			return err
		}
		return s.checkSelfUpdater(home, path)
	}
	if s.Release {
		return release(home, s.Tool, check, verbose)
	}
	actions := s.Commands
	if check {
		actions = s.Checks
	}
	for _, args := range actions {
		if err := s.vendor(home, args, check, verbose); err != nil {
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
func (s Step) checkSelfUpdater(home, path string) error {
	if filepath.IsAbs(s.Tool) {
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
	return vendorArgs(home, tool, strings.Fields(args))
}

func vendorArgs(home, tool string, args []string) *exec.Cmd {
	cmd := exec.Command(tool, args...)
	cmd.Dir = home
	cmd.Env = append(cmd.Environ(), "HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_INSTALL_CLEANUP=1", "MISE_SELF_UPDATE_AUTO=false")
	return cmd
}

func (s Step) output(cmd *exec.Cmd, check, verbose bool) error {
	if check && s.Name != "tools" {
		return terminal.RunCheck(cmd, s.Name, verbose)
	}
	return terminal.RunCommand(cmd, s.Name, verbose, s.quietStages...)
}

func (s Step) vendor(home, args string, check, verbose bool) error {
	cmd := vendorCommand(home, s.Tool, args)
	if s.Name == "tools" {
		cmd.Env = append(cmd.Env, "MISE_AUTO_INSTALL=false", "MISE_YES=false")
	}
	if s.selfUpdater || s.managed {
		if err := s.checkSelfUpdater(home, cmd.Path); err != nil {
			return err
		}
	}
	if check && s.globalReport != "" && args == s.globalReport {
		cmd.Stderr = os.Stderr
		data, err := cmd.Output()
		return reportGlobalPackages(s.Name, data, err)
	}
	if err := s.output(cmd, check, verbose); err != nil {
		return fmt.Errorf("%s %s: %w", s.Tool, args, err)
	}
	return nil
}

// Some updaters exit 1 for both available updates and failures. Accept 1
// only with a nonempty, well-formed global package report.
func reportGlobalPackages(tool string, data []byte, err error) error {
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return err
	}
	var pkgs map[string]struct{ Current, Latest, Dependent string }
	if json.Unmarshal(data, &pkgs) != nil || pkgs == nil || err != nil && len(pkgs) == 0 {
		return fmt.Errorf("%s global update check failed", tool)
	}
	for _, name := range slices.Sorted(maps.Keys(pkgs)) {
		p := pkgs[name]
		if p.Current == "" || p.Latest == "" || p.Dependent != "global" {
			return fmt.Errorf("invalid %s package report", tool)
		}
		terminal.Say("  %s · %s · %s → %s", tool, name, p.Current, p.Latest)
	}
	return nil
}
