package client

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/Denihan-Systems/dotfiles/internal/terminal"
)

// Stage precisely the reviewed flake sources. Never copy a working tree,
// untracked credentials, a Git database or a symlink into the Nix store.
type darwinSystem struct {
	output  string
	files   map[string]string
	current func() (string, error)
}

func readDarwin(root *os.Root, ref string, inputs map[string]string) (*darwinSystem, error) {
	dir, name, ok := strings.Cut(ref, "#")
	if !ok || !validPath(dir) || !safeCommand(name) || strings.Contains(name, ".") || !strings.HasPrefix(dir, ".config/") {
		return nil, errors.New("darwin must be a local .config subdirectory followed by #host")
	}
	d := &darwinSystem{output: name, files: map[string]string{}, current: func() (string, error) { return filepath.EvalSymlinks("/run/current-system") }}
	size := 0
	err := fs.WalkDir(root.FS(), dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("unsupported flake input %s", path)
		}
		rel := strings.TrimPrefix(path, dir+"/")
		if !strings.HasSuffix(rel, ".nix") && rel != "flake.lock" {
			return nil
		}
		if !validPath(path) {
			return fmt.Errorf("invalid flake path %q", path)
		}
		f, err := readFile(root, path)
		if err != nil {
			return err
		}
		if err := validateText(path, f.Text); err != nil {
			return err
		}
		size += len(f.Text)
		if size > 4<<20 {
			return errors.New("flake inputs exceed 4 MiB")
		}
		inputs[path] = digest([]byte(f.Text))
		d.files[rel] = f.Text
		return nil
	})
	if err != nil {
		return nil, err
	}
	if d.files["flake.nix"] == "" || d.files["flake.lock"] == "" {
		return nil, errors.New("nix-darwin requires flake.nix and flake.lock")
	}
	return d, nil
}

func (d *darwinSystem) stage(fn func(string) error) error {
	dir, err := os.MkdirTemp("", "dotfiles-darwin-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	for p, text := range d.files {
		dest := filepath.Join(dir, p)
		if err = os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			return err
		}
		if err = os.WriteFile(dest, []byte(text), 0600); err != nil {
			return err
		}
	}
	return fn("path:" + dir)
}

var storePath = regexp.MustCompile(`^/nix/store/[a-z0-9]{32}-[a-zA-Z0-9+._?=-]+$`)

func (d *darwinSystem) resolve(dir string, build bool) (string, error) {
	args := []string{"eval", "--raw"}
	attr := ".outPath"
	if build {
		args = []string{"build", "--no-link", "--print-out-paths"}
		attr = ""
	}
	args = append(args, "--no-update-lock-file", "--no-write-lock-file", "--", dir+"#darwinConfigurations."+d.output+".system"+attr)
	cmd := exec.Command("nix", args...)
	cmd.Stderr = os.Stderr
	b, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("nix %s: %w", args[0], err)
	}
	path := strings.TrimSpace(string(b))
	if !storePath.MatchString(path) {
		return "", errors.New("unexpected nix-darwin output path")
	}
	return path, nil
}

func generation() (int, error) {
	raw, err := exec.Command("darwin-rebuild", "--list-generations").Output()
	if err != nil {
		return 0, fmt.Errorf("read nix-darwin generations: %w", err)
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		if strings.HasSuffix(strings.TrimSpace(line), "(current)") {
			n, err := strconv.Atoi(strings.Fields(line)[0])
			if err == nil && n > 0 {
				return n, nil
			}
		}
	}
	return 0, errors.New("cannot identify current nix-darwin generation")
}

func (d *darwinSystem) plan() (string, int, error) {
	gen, err := generation()
	if err != nil {
		return "", 0, err
	}
	current, err := d.current()
	if err != nil {
		return "", 0, err
	}
	var target string
	err = d.stage(func(dir string) error {
		var err error
		target, err = d.resolve(dir, false)
		return err
	})
	if current == target {
		target = ""
	}
	return target, gen, err
}

func rebuild(args ...string) error {
	cmd := exec.Command("darwin-rebuild", args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

func (m machine) switchDarwin(p machinePlan, s *workstationState, activate bool, ask func() bool) error {
	d := m.darwin
	return d.stage(func(dir string) error {
		built, err := d.resolve(dir, true)
		if err != nil {
			return err
		}
		if built != p.system {
			return errors.New("nix-darwin build differs from approved output")
		}
		if !activate {
			return errors.New("system built. Rerun dotfiles apply --activate to review activation. Removals deferred")
		}
		terminal.Say("  Activate %s with administrator privileges? Current generation %d", built, p.generation)
		if !ask() {
			return errors.New("activation cancelled")
		}
		if err = m.recheck(); err != nil {
			return err
		}
		if n, err := generation(); err != nil || n != p.generation {
			return errors.New("generation changed. Review a new plan")
		}
		s.Previous = p.generation
		s.Generation = 0
		s.Pending = "nix-darwin activation"
		if err = s.save(m.home, m.host); err != nil {
			return err
		}
		if err = rebuild("switch", "--sudo", "--no-update-lock-file", "--no-write-lock-file", "--flake", dir+"#"+d.output); err != nil {
			return err
		}
		current, err := d.current()
		if err != nil || current != built {
			return errors.New("activated system differs from approved build")
		}
		s.Generation, err = generation()
		if err != nil {
			return err
		}
		return s.save(m.home, m.host)
	})
}

func rollbackDarwin(home, host string, ask func() bool) error {
	if runtime.GOOS != "darwin" || host == "" {
		return errors.New("rollback requires a bound macOS host")
	}
	s, err := loadWorkstationState(home, host)
	if err != nil {
		return err
	}
	if s.Previous < 1 {
		return errors.New("no previous nix-darwin generation recorded")
	}
	n, err := generation()
	if err != nil {
		return err
	}
	if n != s.Generation && !(s.Generation == 0 && s.Pending == "nix-darwin activation") {
		return errors.New("system changed outside Dotfiles. Review generations manually")
	}
	terminal.Say("  Restore nix-darwin generation %d from %d with administrator privileges? Other software and files stay in place.", s.Previous, n)
	if !ask() {
		return errors.New("rollback cancelled")
	}
	if current, err := generation(); err != nil || current != n {
		return errors.New("generation changed during review")
	}
	if err = rebuild("--switch-generation", strconv.Itoa(s.Previous), "--sudo"); err != nil {
		return err
	}
	if current, err := generation(); err != nil || current != s.Previous {
		return errors.New("rollback verification failed")
	}
	s.Generation, s.Previous = s.Previous, 0
	s.Pending = ""
	s.Inputs = nil
	return s.save(home, host)
}
