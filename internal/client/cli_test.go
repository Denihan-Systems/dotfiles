package client

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigCLI(t *testing.T) {
	a, _, _ := pair(t)
	t.Setenv("HOME", a.Home)
	path := filepath.Join(a.Home, ".config/dotfiles/config.toml")
	must(t, Run([]string{"init", "--endpoint", a.Endpoint}))
	if _, err := loadConfig(path); err != nil {
		t.Fatal(err)
	}
	if err := Run([]string{"init", "--endpoint", a.Endpoint}); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	put(t, a, ".config/dotfiles/config.toml", fmt.Sprintf("key = %q\nendpoint = %q\nfiles = [%q,%q]\n", a.Key, a.Endpoint, zed, software))
	put(t, a, zed, "hello")
	must(t, Run([]string{"packages", "add", "formula", "foo", "-n"}))
	must(t, Run([]string{"packages", "add", "formula", "foo"}))
	must(t, Run([]string{"push", "--yes"}))
	must(t, Run([]string{"history", "--limit", "1"}))
	must(t, Run([]string{"status", "-v", "--manual-packages"}))
	out := filepath.Join(a.Home, "copy")
	args := []string{"export", "--path", zed, "--revision", "1", "--out", out}
	must(t, Run(args))
	expect(t, a, "copy", "hello")
	if err := Run(args); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	fails(t, Run([]string{"sync", "--resolve", "remote:" + zed}), "no longer conflicted")
	must(t, os.Chmod(path, 0644))
	_, err := loadConfig(path)
	fails(t, err, "chmod")
}
func TestFakeBrew(t *testing.T) {
	a, _, _ := pair(t)
	a.Files = []string{software}
	a.Yes = true
	put(t, a, software, "Formula=['a','user/tap/b','voidzero-dev/vite-plus/vp','protonpass/tap/pass-cli']\nCask=['app','proton-pass-cli']\n")
	put(t, a, "bin/brew", "#!/bin/sh\ncase $1 in list) echo a;; install) echo \"$@\" >> \"$LOG\";; *) exit 2;; esac\n")
	must(t, os.Chmod(filepath.Join(a.Home, "bin/brew"), 0700))
	t.Setenv("PATH", filepath.Join(a.Home, "bin"))
	t.Setenv("LOG", filepath.Join(a.Home, "calls"))
	a.Dry = true
	must(t, a.packages([]string{"install"}))
	a.Dry = false
	must(t, a.packages([]string{"install"}))
	expect(t, a, "calls", "install --formula user/tap/b\ninstall --formula voidzero-dev/vite-plus/vp\ninstall --formula protonpass/tap/pass-cli\ninstall --cask app\ninstall --cask proton-pass-cli\n")
}
func TestConcurrentWriters(t *testing.T) {
	a, b, _ := pair(t)
	put(t, a, zed, "a")
	put(t, b, zed, "b")
	a.Yes = false
	a.Confirm = func() bool { must(t, b.run()); return true }
	fails(t, a.run(), "head changed")
	expect(t, a, zed, "a")
	fails(t, a.run(), "preexisting")
}
func TestConfigIdentity(t *testing.T) {
	a, _, _ := pair(t)
	for _, p := range []string{".gitconfig", ".zshrc", ".config/op/plugins.sh"} {
		if !validPath(p) {
			t.Fatal(p)
		}
	}
	if err := validateText("other", fmt.Sprintf("key = %q", a.Key)); err == nil {
		t.Fatal("accepted key")
	}
	a.Endpoint = "http://example.org"
	fails(t, a.validate(), "HTTPS")
	if !strings.Contains(summary("a\nb\nc", "a\nd\nc", true), "line 2") {
		t.Fatal("wrong change span")
	}
}
func TestInterruptedSync(t *testing.T) {
	a, b, _ := pair(t)
	put(t, a, zed, "a")
	put(t, a, ".zshrc", "b")
	must(t, a.run())
	b.Say = func(format string, args ...any) {
		if strings.Contains(format, "Applied") && args[0] == zed {
			put(t, b, ".zshrc", "raced")
		}
	}
	fails(t, b.run(), "changed during")
	state, err := b.load()
	must(t, err)
	if state.Base[zed] == "" || state.Base[".zshrc"] != "" || state.Applied != 0 {
		t.Fatal("wrong partial state")
	}
	expect(t, b, ".zshrc", "raced")
	must(t, os.Remove(filepath.Join(b.Home, ".zshrc")))
	must(t, b.run())
	expect(t, b, ".zshrc", "b")
}

func TestReviewMerge(t *testing.T) {
	a, b, _ := pair(t)
	put(t, a, ".zshrc", "alpha\nuntouched\nbeta\n")
	must(t, a.run())
	must(t, b.run())
	put(t, a, ".zshrc", "alpha\nuntouched\nremote\n")
	must(t, a.run())
	put(t, b, ".zshrc", "local\nuntouched\nbeta\n")
	out := filepath.Join(b.Home, "merged")
	must(t, b.merge(".zshrc", out))
	expect(t, b, "merged", "local\nuntouched\nremote\n")
	expect(t, b, ".zshrc", "local\nuntouched\nbeta\n")
	put(t, b, ".zshrc", "alpha\nuntouched\nconflict\n")
	fails(t, b.merge(".zshrc", out+"2"), "overlap")
	fails(t, b.merge(zed, out+"3"), "manual")
}
