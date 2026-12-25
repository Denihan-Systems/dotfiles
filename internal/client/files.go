package client

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

type file struct {
	Text   string
	Exists bool
	Mode   fs.FileMode
}

func (f file) executable() bool { return f.Mode&0100 != 0 }

func readFile(root *os.Root, p string) (file, error) {
	for dir := filepath.Dir(p); dir != "."; dir = filepath.Dir(dir) {
		info, e := root.Lstat(dir)
		if errors.Is(e, fs.ErrNotExist) {
			continue
		}
		if e != nil {
			return file{}, e
		}
		if !info.IsDir() {
			return file{}, fmt.Errorf("%s: linked or invalid parent", p)
		}
	}
	info, e := root.Lstat(p)
	if errors.Is(e, fs.ErrNotExist) {
		return file{}, nil
	}
	if e != nil {
		return file{}, e
	}
	if !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return file{}, fmt.Errorf("%s: linked or special file", p)
	}
	f, e := root.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return file{}, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !os.SameFile(info, st) {
		return file{}, fmt.Errorf("%s changed during read", p)
	}
	b, e := bounded(f, 1<<20)
	if e != nil {
		return file{}, fmt.Errorf("%s: %w", p, e)
	}
	return file{string(b), true, info.Mode().Perm()}, nil
}

// Project selected keys into independent resources. Reject ambiguous
// input so unrelated settings never get copied into a snapshot.
func (c Config) project(p string, f file) (map[string]string, error) {
	keys := c.settingKeys(p)
	values := map[string]string{}
	if !f.Exists {
		return values, nil
	}
	if len(keys) == 0 {
		values[p] = f.Text
	} else if c.JSONSettings[p] != nil {
		return projectJSON(p, f, keys)
	} else {
		for _, line := range strings.Split(f.Text, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "[") {
				return nil, fmt.Errorf("%s: sectioned input unsupported", p)
			}
			k, v, ok := strings.Cut(line, "=")
			k = strings.TrimSpace(k)
			if !ok || !slices.Contains(keys, k) {
				continue
			}
			id := p + "#" + k
			if _, seen := values[id]; seen {
				return nil, fmt.Errorf("%s: duplicate key", id)
			}
			values[id] = strings.TrimSpace(v)
		}
	}
	for id, v := range values {
		if e := validateText(id, v); e != nil {
			return nil, e
		}
	}
	return values, nil
}
func (c Config) render(p string, old file, values map[string]value) (string, error) {
	keys := c.settingKeys(p)
	if c.JSONSettings[p] != nil {
		return renderJSON(p, old, keys, values)
	}
	if len(keys) == 0 {
		return values[p].text, nil
	}
	text := old.Text
	for _, key := range keys {
		edit, ok := values[p+"#"+key]
		v := edit.text
		if !ok {
			continue
		}
		if strings.ContainsAny(v, "\r\n") {
			return "", errors.New("multiline setting rejected")
		}
		lines := strings.Split(text, "\n")
		found := false
		for i, line := range lines {
			k, _, ok := strings.Cut(line, "=")
			if ok && strings.TrimSpace(k) == key {
				if !edit.present {
					lines = slices.Delete(lines, i, i+1)
				} else {
					lines[i] = k + "= " + v
				}
				found = true
				break
			}
		}
		if found {
			text = strings.Join(lines, "\n")
		} else if edit.present {
			if text != "" && !strings.HasSuffix(text, "\n") {
				text += "\n"
			}
			text += key + " = " + v + "\n"
		}
	}
	return text, nil
}
func checkLocal(root *os.Root, p string, want file) error {
	got, e := readFile(root, p)
	if e != nil {
		return e
	}
	if got != want {
		return fmt.Errorf("%s changed during sync. Retry", p)
	}
	return nil
}
func apply(root *os.Root, p string, old file, text string, executable bool) error {
	if len(text) > 1<<20 {
		return errors.New("rendered file too large")
	}
	if e := root.MkdirAll(filepath.Dir(p), 0700); e != nil {
		return e
	}
	tmp := filepath.Join(filepath.Dir(p), ".dotfiles-"+generateKey()[:16])
	f, e := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer root.Remove(tmp)
	mode := fs.FileMode(0600)
	if old.Exists {
		mode = old.Mode &^ 0100
	}
	if executable {
		mode |= 0100
	}
	if _, e = f.WriteString(text); e == nil {
		e = f.Chmod(mode)
	}
	if e == nil {
		e = f.Sync()
	}
	if err := f.Close(); e == nil {
		e = err
	}
	if e != nil {
		return e
	}
	if e = checkLocal(root, p, old); e != nil {
		return e
	}
	if !old.Exists {
		if e = root.Link(tmp, p); e != nil {
			return e
		}
		if e = root.Remove(tmp); e != nil {
			return e
		}
	} else {
		if e = root.Rename(tmp, p); e != nil {
			return e
		}
	}
	return checkLocal(root, p, file{text, true, mode})
}
