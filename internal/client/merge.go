package client

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// A merge is always an offline review file. It cannot advance state, alter
// the live resource or sign the result. Never guess a missing ancestor.
func (e Engine) merge(path, out string) error {
	if !slices.Contains(e.Files, path) || out == "" {
		return errors.New("use --path with a tracked file and --out with a new filename")
	}
	ext := strings.ToLower(filepath.Ext(path))
	if !slices.Contains([]string{".txt", ".md", ".css", ".conf", ".ghostty", ".zshrc", ".zprofile", ".zshenv", ".bashrc"}, ext) || strings.HasPrefix(strings.ToLower(path), ".ssh/") {
		return errors.New("manual review required for this format. Use export without --merge")
	}
	s, err := e.load()
	if err != nil {
		return err
	}
	if s.Applied == 0 || s.Base[path] == "" {
		return errors.New("no verified common base")
	}
	r, h, err := e.get(0)
	if err != nil {
		return err
	}
	if err = e.verifyHistory(r, h, s); err != nil {
		return err
	}
	base, _, err := e.get(s.Applied)
	if err != nil {
		return err
	}
	ancestor, ok := base.Files[path]
	if !ok || base.resourceDigest(path) != s.Base[path] {
		return errors.New("common base unavailable. Compare manually")
	}
	root, err := os.OpenRoot(e.Home)
	if err != nil {
		return err
	}
	defer root.Close()
	local, err := readFile(root, path)
	if err != nil {
		return err
	}
	remote, ok := r.Files[path]
	if direction(s.Base[path], resourceValue(local.Text, local.executable()), local.Exists, resourceValue(remote, r.executable(path)), ok) != "conflict" {
		return errors.New("no concurrent edits to merge")
	}
	dir, err := os.MkdirTemp("", "dotfiles-merge-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	for name, data := range map[string]string{"local": local.Text, "base": ancestor, "remote": remote} {
		if err = validateText(path, data); err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			return err
		}
	}
	cmd := exec.Command("diff3", "-m", "local", "base", "remote")
	cmd.Dir = dir
	data, err := cmd.Output()
	if err != nil {
		return errors.New("diff3 unavailable or edits overlap. Compare manually")
	}
	if err = validateText(path, string(data)); err != nil {
		return err
	}
	if err = checkLocal(root, path, local); err != nil {
		return err
	}
	return atomicFile(out, data, false)
}
