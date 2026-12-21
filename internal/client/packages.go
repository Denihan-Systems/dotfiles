package client

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/Denihan-Systems/dotfiles/internal/maintenance"
)

const software = ".config/workstation/software.toml"

type Software struct{ Formula, Cask []string }

var packageName = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9_.+-]*/[A-Za-z0-9][A-Za-z0-9_.+-]*/)?[A-Za-z0-9][A-Za-z0-9_.@+-]*$`).MatchString

func (e Engine) packages(args []string) error {
	if len(args) > 0 && !e.Dry {
		lock, err := maintenance.Lock(e.Home)
		if err != nil {
			return err
		}
		defer lock.Close()
	}
	specs, err := e.providers()
	if err != nil {
		return err
	}
	reserved := func(id string) bool {
		for _, spec := range specs {
			if slices.Contains(spec.Brew, id) {
				return true
			}
		}
		return false
	}
	if len(e.Standalone) > 0 {
		if err := e.standalone(false); err != nil {
			return err
		}
	}
	if !slices.Contains(e.Files, software) {
		if len(args) == 0 {
			return nil
		}
		return fmt.Errorf("add %q to files in your config first", software)
	}
	root, err := os.OpenRoot(e.Home)
	if err != nil {
		return err
	}
	defer root.Close()
	old, err := readFile(root, software)
	if err != nil {
		return err
	}
	var sw Software
	md, err := toml.Decode(old.Text, &sw)
	if err != nil || len(md.Undecoded()) > 0 {
		return errors.New("invalid software manifest")
	}
	for _, n := range append(slices.Clone(sw.Formula), sw.Cask...) {
		if !packageName(n) {
			return errors.New("invalid package name")
		}
	}
	if len(args) == 3 && (args[0] == "add" || args[0] == "remove") && packageName(args[2]) {
		names := &sw.Formula
		if args[1] == "cask" {
			names = &sw.Cask
		} else if args[1] != "formula" {
			return errors.New("expected formula or cask")
		}
		n := args[2]
		*names = slices.DeleteFunc(*names, func(v string) bool { return v == n })
		if args[0] == "add" {
			if reserved(args[1] + " " + n) {
				return fmt.Errorf("%s is managed as standalone. Run dotfiles sync", n)
			}
			*names = append(*names, n)
		}
		slices.Sort(*names)
		var buf bytes.Buffer
		if err = toml.NewEncoder(&buf).Encode(sw); err != nil {
			return err
		}
		e.Say("  %s %s %s · manifest only. Run sync to share", args[0], args[1], n)
		if e.Dry {
			return nil
		}
		return apply(root, software, old, buf.String(), old.executable())
	}
	if len(args) > 1 || len(args) == 1 && args[0] != "install" {
		return errors.New("see dotfiles packages --help")
	}
	var todo [][]string
	for _, kind := range []string{"formula", "cask"} {
		names := sw.Formula
		if kind == "cask" {
			names = sw.Cask
		}
		b, err := exec.Command("brew", "list", "--"+kind, "-1").Output()
		if err != nil {
			return fmt.Errorf("brew list --%s failed", kind)
		}
		have := strings.Fields(string(b))
		for _, name := range names {
			if reserved(kind + " " + name) {
				e.Say("  · Skip Homebrew %s · standalone takes priority. Run dotfiles sync", name)
				continue
			}
			if slices.Contains(have, filepath.Base(name)) || slices.Contains(have, name) {
				if e.Verbose {
					e.Say("  ✓ %s %s", kind, name)
				}
				continue
			}
			e.Say("  + Missing %s %s", kind, name)
			todo = append(todo, []string{"install", "--" + kind, name})
		}
	}
	e.Say("  Homebrew · %d formulae · %d casks · %d missing", len(sw.Formula), len(sw.Cask), len(todo))
	if len(args) == 0 || e.Dry || len(todo) == 0 {
		return nil
	}
	if !e.Yes && !e.Confirm() {
		return errors.New("cancelled")
	}
	if err = checkLocal(root, software, old); err != nil {
		return err
	}
	for _, a := range todo {
		cmd := exec.Command("brew", a...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err = cmd.Run(); err != nil {
			return err
		}
	}
	return nil
}
