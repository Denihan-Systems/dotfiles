package maintenance

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
)

const miseHelp = `Usage: dotfiles mise ACTION [--apply]

  tools         Check global locks and install missing tools, including nix: tools
  bump          Re-resolve global tool versions and update the lockfile
  nix-profile   Apply only Nix profile packages (requires system Nix)
  macos         Apply the macOS defaults step, including configured host settings
  capture       Print additional macOS preferences as TOML (read-only)
                Optionally select groups: dock finder keyboard trackpad clock screenshots

All actions except capture preview by default. Use --apply to make changes.
Runs mise from HOME, independently of file sync. Review the mise config first.
`

func MiseCommand(home, args string) *exec.Cmd {
	cmd := vendorCommand(home, "mise", "--no-hooks --no-env "+args)
	cmd.Env = append(cmd.Env, "MISE_AUTO_INSTALL=false", "MISE_YES=false")
	cmd.Stderr = os.Stderr
	return cmd
}

// Mise runs one local operation. Never bootstrap a whole project on sync.
func Mise(home string, args []string, afterTools func() error) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Print(miseHelp)
		return nil
	}
	if (args[0] == "macos" || args[0] == "capture") && runtime.GOOS != "darwin" {
		return errors.New("this mise action requires macOS")
	}
	var action string
	switch args[0] {
	case "tools":
		action = "install --locked"
	case "bump":
		action = "lock --global --bump"
	case "nix-profile":
		action = "bootstrap packages apply --manager nix"
	case "macos":
		action = "bootstrap macos defaults apply"
	case "capture":
		return capturePreferences(home, args[1:], os.Stdout)
	default:
		return fmt.Errorf("unknown mise action %q. See dotfiles help mise", args[0])
	}
	switch {
	case len(args) == 1:
		action += " --dry-run"
	case len(args) == 2 && args[1] == "--apply":
		lock, err := Lock(home)
		if err != nil {
			return err
		}
		defer lock.Close()
	default:
		return errors.New("expected only --apply or no flags. See dotfiles help mise")
	}
	// An already installed tool can hide a missing dependency graph. Check
	// the whole global lock before relying on a preview or installing anything.
	if args[0] == "tools" {
		if err := runMise(home, "lock --global --check"); err != nil {
			return fmt.Errorf("%w. Check the shared mise.lock and its dependency files with mise lock --global --sidecars", err)
		}
	}
	if err := runMise(home, action); err != nil {
		return err
	}
	if args[0] == "tools" && len(args) == 2 {
		return afterTools()
	}
	return nil
}

func runMise(home, action string) error {
	cmd := MiseCommand(home, action)
	cmd.Stdin, cmd.Stdout = os.Stdin, os.Stdout
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("mise %s: %w", action, err)
	}
	return nil
}
