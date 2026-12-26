// Package client implements the dotfiles CLI and sync engine.
package client

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Denihan-Systems/dotfiles/internal/maintenance"
	"github.com/Denihan-Systems/dotfiles/internal/terminal"
)

const version = "3.0.0"
const commandPath = "github.com/Denihan-Systems/dotfiles/cmd/dotfiles"

const help = `Dotfiles  ·  Encrypted configuration sync

Usage  dotfiles COMMAND [options]

Getting started
  init                 Create a private config for a new history (--endpoint URL)
  server-key           Print the digest to give your server operator
  doctor               Check configuration, software and sync state
  version              Show the installed CLI version

Sync and recovery
  sync                 Review and apply file and optional software changes
  migrate              Retire legacy tracking without syncing other files
  push | pull          Publish or receive only, leaving other edits pending
  status | diff        Preview the sync plan and report conflicts
  history              List recent changes (--limit 10)
  export               Save a verified resource for manual comparison
  restore [latest|N]   Recover missing files or stage an older revision locally
  daemon               Publish local changes until stopped (--interval 30s)

Workstation
  host [NAME]          Show or bind this machine to a declared host
  plan                 Inspect local drift (--host NAME, --evaluate)
  apply                Apply and verify the bound workstation
  rollback             Restore the previous nix-darwin generation

Software
  catalog [FILTER]     Search bundled and private recipes and selections
  mise                 Preview locked tools, Nix profiles or macOS settings and capture preferences
  packages             List, add, remove or install selected Homebrew packages
  standalone           List --catalog, check standalone tools or repair with --apply
  update [STEP ...]    Run updates without prompting (-n to preview, -v for full output)
  cleanup              Preview cache cleanup (--apply to run)
  purge                Preview project artifacts with Mole

CLI releases
  self-update          Check or install the signed CLI release (--check, --yes)
  sign-release         Sign release assets for a server (maintainers)

Use dotfiles COMMAND --help for flags. Config defaults to ~/.config/dotfiles/config.toml.
For an existing history, copy your original private config and preview with dotfiles pull -n.
`

func parseRevision(v string) (int, error) {
	n, e := strconv.Atoi(v)
	if n < 1 || e != nil {
		return 0, errors.New("expected a positive revision")
	}
	return n, nil
}

var input = bufio.NewReader(os.Stdin)

func confirm() bool {
	fmt.Print("  Apply this plan? [y/N] ")
	line, _ := input.ReadString('\n')
	return strings.EqualFold(strings.TrimSpace(line), "y")
}

// Run executes one dotfiles command with arguments excluding the program name.
func Run(args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" && len(args) == 1 {
		fmt.Print(help)
		return nil
	}
	if args[0] == "help" {
		args = []string{args[1], "--help"}
	}
	command := args[0]
	args = args[1:]
	if command == "sync" && len(args) > 0 && (args[0] == "pull" || args[0] == "push") {
		return fmt.Errorf("use dotfiles %s for one-way file sync or dotfiles sync for package and standalone changes", args[0])
	}
	if command == "version" || command == "--version" {
		terminal.Say("dotfiles %s", version)
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	switch command {
	case "plan", "apply", "host", "rollback":
		return workstationCommand(home, command, args)
	case "mise":
		var inputs miseInputs
		if len(args) == 2 && args[0] == "tools" && args[1] == "--apply" {
			inputs, err = readMiseInputs(home, nil)
			if err != nil {
				return err
			}
		}
		return maintenance.Mise(home, args, func() error { return (machine{home: home, mise: inputs}).recordMise() })
	case "update", "cleanup":
		return bundled.Maintenance.Run(home, command, args, bundled.vendorRelease, bundled.loadUpdaters)
	case "purge":
		if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
			terminal.Say("dotfiles purge · preview project artifacts with mo purge --dry-run")
			return nil
		}
		if len(args) != 0 {
			return errors.New("purge is preview-only and takes no arguments")
		}
		return maintenance.PreviewPurge(home)
	}
	var opt Options
	flags := flag.NewFlagSet("dotfiles "+command, flag.ContinueOnError)
	path := flags.String("config", filepath.Join(home, ".config/dotfiles/config.toml"), "private TOML config")
	var endpoint, dir, resource, output string
	var revision int
	var prune, merge, repair, check, listCatalog bool
	var minimum, search string
	var effective bool
	var interval time.Duration
	var limit int
	switch command {
	case "export":
		flags.BoolVar(&merge, "merge", false, "export a three-way text merge for review (requires diff3)")
		flags.StringVar(&resource, "path", "", "tracked resource, relative to HOME")
		flags.StringVar(&output, "out", "", "new file for the private copy")
		flags.IntVar(&revision, "revision", 0, "revision number (default latest)")
	case "init":
		flags.StringVar(&endpoint, "endpoint", "", "HTTPS origin for the new store")
	case "self-update":
		flags.BoolVar(&check, "check", false, "check for a signed CLI update without installing")
		flags.BoolVar(&opt.Yes, "yes", false, "install the verified CLI without prompting")
		flags.BoolVar(&opt.Yes, "y", false, "approve the update")
	case "sign-release":
		flags.StringVar(&dir, "dir", "", "directory containing the four GitHub release assets and SHA256SUMS")
		flags.StringVar(&minimum, "minimum", "2.3.1", "oldest supported client")
	case "history":
		flags.IntVar(&limit, "limit", 10, "maximum revisions to print")
	case "catalog", "standalone":
		flags.StringVar(&search, "search", "", "filter the effective catalog")
		if command == "catalog" {
			break
		}
		flags.BoolVar(&effective, "effective", false, "include private recipes and selections with --catalog")
		flags.BoolVar(&listCatalog, "catalog", false, "list supported standalone tools without loading a config")
		flags.BoolVar(&repair, "apply", false, "install and verify replacements before removing matching Homebrew packages")
		flags.BoolVar(&opt.Yes, "yes", false, "approve the repair plan (requires --apply)")
	case "server-key":
	case "daemon":
		flags.DurationVar(&interval, "interval", 30*time.Second, "time between checks (minimum 5s)")
	case "migrate":
		flags.BoolVar(&prune, "prune", false, "remove verified retired resources after upgrading all devices")
		flags.BoolVar(&opt.Dry, "n", false, "preview only")
		flags.BoolVar(&opt.Dry, "dry-run", false, "preview only")
		flags.BoolVar(&opt.Yes, "yes", false, "approve the migration")
	case "packages", "sync", "push", "pull", "restore", "status", "diff", "doctor":
		flags.BoolVar(&opt.Verbose, "v", false, "show unchanged paths")
		flags.BoolVar(&opt.Verbose, "verbose", false, "show unchanged paths")
		if command == "sync" || command == "push" || command == "pull" || command == "restore" {
			flags.BoolVar(&opt.SkipUpdate, "skip-update", false, "skip optional CLI updates for this command")
		}
		if command == "sync" || command == "diff" || command == "status" {
			flags.BoolVar(&opt.Manual, "manual-packages", false, "sync files without running Homebrew or standalone installers")
			flags.BoolVar(&opt.ShareConfig, "sync-config", false, "enable sharing tracking rules on this device")
		}
		if command == "sync" {
			flags.BoolVar(&opt.Drop, "drop-untracked", false, "remove previously synced, now untracked entries from the next snapshot only")
			opt.Resolve = map[string]string{}
			flags.Func("resolve", "local:PATH or remote:PATH (repeat for each conflict)", func(v string) error {
				choice, id, ok := strings.Cut(v, ":")
				if !ok || id == "" || (choice != "local" && choice != "remote") || opt.Resolve[id] != "" {
					return errors.New("expected local:PATH or remote:PATH, once per conflict")
				}
				opt.Resolve[id] = choice
				return nil
			})
		}
		if command == "restore" {
			opt.Restore = "latest"
			if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
				opt.Restore = args[0]
				args = args[1:]
			}
		}
		if command == "packages" || command == "sync" || command == "push" || command == "pull" || command == "restore" {
			flags.BoolVar(&opt.Dry, "n", false, "preview only")
			flags.BoolVar(&opt.Dry, "dry-run", false, "preview only")
			approval := "approve plan including signed CLI upgrades (conflicts still stop sync)"
			if command == "packages" {
				approval = "approve package plan"
			}
			flags.BoolVar(&opt.Yes, "yes", false, approval)
			flags.BoolVar(&opt.Yes, "y", false, "approve plan")
		}
	default:
		return fmt.Errorf("unknown command %q. Run dotfiles --help", command)
	}
	if command == "packages" {
		flags.Usage = func() {
			fmt.Println("dotfiles packages [flags] [add|remove|install] [formula|cask NAME]")
			flags.PrintDefaults()
		}
	}
	if command == "packages" {
		var words, options []string
		for i := 0; i < len(args); i++ {
			a := args[i]
			if strings.HasPrefix(a, "-") {
				options = append(options, a)
				if (a == "--config" || a == "-config") && i+1 < len(args) {
					i++
					options = append(options, args[i])
				}
			} else {
				words = append(words, a)
			}
		}
		args = append(options, words...)
	}
	if err = flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return nil
	} else if err != nil {
		return err
	}
	if command == "restore" && flags.NArg() == 1 && opt.Restore == "latest" {
		opt.Restore = flags.Arg(0)
	} else if command == "catalog" && flags.NArg() == 1 && search == "" {
		search = flags.Arg(0)
	} else if command != "packages" && flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if command == "catalog" {
		return showEffective(home, *path, search)
	}
	if (effective || search != "") && !listCatalog {
		return errors.New("use --catalog with --effective or --search")
	}
	if listCatalog {
		if repair || opt.Yes {
			return errors.New("--catalog cannot be combined with --apply or --yes")
		}
		if effective || search != "" {
			return showEffective(home, *path, search)
		}
		bundled.showCatalog()
		return nil
	}
	if command == "init" {
		return initConfig(*path, endpoint)
	}
	if command == "migrate" {
		return migrate(home, *path, opt, prune, terminal.Say, confirm)
	}
	c, err := readConfig(*path, command == "self-update")
	if command == "standalone" && os.IsNotExist(err) && *path == filepath.Join(home, syncConfig) {
		*path = ""
		err = nil
	}
	if err != nil {
		return err
	}
	if command == "server-key" {
		terminal.Say("%s", digest([]byte(c.token())))
		return nil
	}
	terminal.Say("Dotfiles  ·  %s", command)
	e := Engine{Config: c, Home: home, Path: *path, Options: opt, Say: terminal.Say, Confirm: confirm}
	switch command {
	case "standalone", "packages", "sync", "diff", "status", "doctor":
		host, err := boundHost(home)
		if err != nil {
			return err
		}
		if host != "" {
			e.Manual = true
			if command == "standalone" || command == "packages" {
				return errors.New("workstation owns software on this host. Use dotfiles plan or dotfiles apply")
			}
		}
		if !e.Manual && !e.ManualPackages || command == "standalone" || command == "packages" {
			local, err := readCatalog(home)
			if err != nil {
				return err
			}
			e.catalog = &local
		}
	}
	switch command {
	case "sign-release":
		return c.signRelease(dir, minimum)
	case "self-update":
		if check && opt.Yes {
			return errors.New("--check and --yes are incompatible")
		}
		return e.selfUpdate(check)
	case "export":
		if merge {
			if revision != 0 {
				return errors.New("merge uses the latest revision")
			}
			return e.merge(resource, output)
		}
		return e.export(resource, output, revision)
	case "standalone":
		if opt.Yes && !repair {
			return errors.New("--yes requires --apply")
		}
		return e.standalone(repair)
	case "packages":
		return e.packages(flags.Args())
	case "history":
		if limit < 1 {
			return errors.New("limit must be positive")
		}
		r, h, err := c.get(0)
		if err != nil {
			return err
		}
		s, err := e.load()
		if err != nil {
			return err
		}
		if err = e.verifyHistory(r, h, s); err != nil {
			return err
		}
		for ; r.Number > 0 && limit > 0; limit-- {
			terminal.Say("  %d · %s · %s", r.Number, r.Time.Local().Format(time.DateTime), strings.Join(r.Changes, ", "))
			if r.Number == 1 || limit == 1 {
				break
			}
			parent := r.Parent
			r, h, err = c.get(r.Number - 1)
			if err != nil {
				return err
			}
			if parent != h {
				return errors.New("broken history")
			}
		}
		return nil
	case "daemon":
		if interval < 5*time.Second {
			return errors.New("minimum interval is 5s")
		}
		e.Push = true
		e.Daemon = true
		e.Yes = true
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
		defer signal.Stop(stop)
		terminal.Say("  Auto-push every %s · Ctrl-C to stop", interval)
		previous := ""
		for {
			var out strings.Builder
			e.Say = func(f string, a ...any) { fmt.Fprintf(&out, f+"\n", a...) }
			if err = e.run(); err != nil {
				fmt.Fprintln(&out, "  ✗", err)
			}
			if out.String() != previous {
				previous = out.String()
				fmt.Print(previous)
			}
			select {
			case <-stop:
				return nil
			case <-time.After(interval):
			}
		}
	case "doctor":
		terminal.Say("  Config %s · signing %t", *path, c.Signing.Enabled)
		s, err := e.load()
		if err != nil {
			return err
		}
		terminal.Say("  Received %d · published %d · applied %d", s.Received, s.Published, s.Applied)
		if e.Manual {
			terminal.Say("  Software · check separately with dotfiles plan")
		} else if err = e.packages(nil); err != nil {
			terminal.Say("  ! %v", err)
		}
		e.Manual = true
		e.Dry = true
	case "status", "diff":
		e.Dry = true
	case "push":
		e.Push = true
	case "pull":
		e.Pull = true
	}
	return e.run()
}
