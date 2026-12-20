package client

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Fake brew keeps an independent requested inventory in each working directory.
func brewPair(t *testing.T) (Engine, Engine, *testStore) {
	a, b, store := pair(t)
	a.Files = []string{software}
	b.Files = a.Files
	put(t, a, "bin/brew", `#!/bin/sh
set -eu
file=${2:-}
file=${file#--}
case "$1" in
tap) if [ -f taps ]; then /bin/cat taps; fi;;
untap) echo "$@" >> calls; : > taps;;
list)
  test "$3" = --full-name
  if [ "$file" = formula ]; then test "$4" = --installed-on-request; fi
  /bin/cat "$file";;
install|uninstall)
  echo "$@" >> calls
  test ! -f fail
  test "$HOMEBREW_NO_AUTOREMOVE" = 1
  if [ "$1" = install ]; then echo "$3" >> "$file"
  else /usr/bin/grep -vxF "$3" "$file" > new || :; /bin/mv new "$file"; fi;;
*) exit 3;;
esac
`)
	must(t, os.Chmod(filepath.Join(a.Home, "bin/brew"), 0700))
	t.Setenv("PATH", filepath.Join(a.Home, "bin"))
	for _, e := range []Engine{a, b} {
		put(t, e, "formula", "tree-sitter-cli\n")
		put(t, e, "cask", "")
	}
	put(t, a, software, "Formula=['tree-sitter-cli']\nCask=[]\n")
	must(t, a.run())
	must(t, b.run())
	return a, b, store
}
func TestBrewSync(t *testing.T) {
	a, b, store := brewPair(t)
	put(t, a, "formula", "user/tap/demo\n")
	put(t, a, "cask", "app\n")
	var out strings.Builder
	a.Say = func(f string, args ...any) { fmt.Fprintf(&out, f, args...) }
	a.Dry = true
	must(t, a.run())
	if !strings.Contains(out.String(), "Uninstalled formula tree-sitter-cli") || store.head() != 1 {
		t.Fatal(out.String())
	}
	a.Dry = false
	must(t, a.run())
	must(t, b.run())
	must(t, b.run())
	expect(t, b, "calls", "install --cask app\nuninstall --formula tree-sitter-cli\ninstall --formula user/tap/demo\n")
	expect(t, b, "formula", "user/tap/demo\n")
	head, _, err := b.get(0)
	must(t, err)
	expect(t, a, software, head.Files[software])
	if store.head() != 2 {
		t.Fatal(store.head())
	}
}
func TestBrewPartialAndDisjoint(t *testing.T) {
	a, b, store := brewPair(t)
	put(t, a, "formula", "tree-sitter-cli\nabc\nlocal\n")
	put(t, b, "cask", "other\n")
	must(t, b.run())
	original := input
	defer func() { input = original }()
	input = bufio.NewReader(strings.NewReader("1\ny\n"))
	a.Yes = false
	a.Confirm = confirm
	must(t, a.run())
	must(t, a.run())
	must(t, b.run())
	expect(t, a, "cask", "other\n")
	expect(t, b, "formula", "tree-sitter-cli\nabc\n")
	if store.head() != 3 {
		t.Fatal(store.head())
	}
}
func TestBrewRetryAndManual(t *testing.T) {
	a, b, _ := brewPair(t)
	put(t, a, "formula", "")
	must(t, a.run())
	b.Manual = true
	must(t, b.run())
	expect(t, b, "formula", "tree-sitter-cli\n")
	b.Manual = false
	put(t, b, "fail", "")
	fails(t, b.run(), "retry dotfiles sync")
	must(t, os.Remove(filepath.Join(b.Home, "fail")))
	must(t, b.run())
	expect(t, b, "formula", "")
}
func TestBrewRejectsMalformed(t *testing.T) {
	for _, v := range []string{"", "Formula=['--force']", "Unknown=[]", "Cask=['test;cmd']", "Formula=['a','a']"} {
		if _, err := decodeSoftware(v); err == nil {
			t.Fatal(v)
		}
	}
}
func TestSyncRules(t *testing.T) {
	a, b, store := pair(t)
	for _, e := range []*Engine{&a, &b} {
		e.Path = filepath.Join(e.Home, ".config/dotfiles/config.toml")
		put(t, *e, ".config/dotfiles/config.toml", fmt.Sprintf("endpoint=%q\nkey=%q\nfiles=[%q]\n", e.Endpoint, e.Key, zed))
		var err error
		e.Config, err = loadConfig(e.Path)
		must(t, err)
		e.ShareConfig = true
	}
	put(t, a, zed, "old")
	must(t, a.run())
	must(t, b.run())
	head, _, err := a.get(0)
	must(t, err)
	if strings.Contains(head.Files[rulesID], a.Key) || strings.Contains(head.Files[rulesID], a.Endpoint) {
		t.Fatal("credentials shared")
	}
	for _, e := range []*Engine{&a, &b} {
		e.Config, err = loadConfig(e.Path)
		must(t, err)
		e.ShareConfig = false
	}
	put(t, a, ".config/dotfiles/config.toml", fmt.Sprintf("endpoint=%q\nkey=%q\nsync_config=true\nfiles=[%q,'.new']\n", a.Endpoint, a.Key, zed))
	put(t, a, ".new", "new")
	a.Config, err = loadConfig(a.Path)
	must(t, err)
	must(t, a.run())
	must(t, b.run())
	expect(t, b, ".new", "new")
	b.Config, err = loadConfig(b.Path)
	must(t, err)
	if !b.SyncConfig || len(b.Files) != 2 || b.Key != a.Key {
		t.Fatal("incorrect joined config")
	}
	must(t, b.run())
	if store.head() != 2 {
		t.Fatal(store.head())
	}
}
func TestNoProjectClean(t *testing.T) {
	home := fakeTools(t)
	must(t, Run([]string{"update", "--yes", "--no-cleanup"}))
	b, err := os.ReadFile(filepath.Join(home, "calls"))
	must(t, err)
	if strings.Contains(string(b), "cleanup") || strings.Contains(string(b), "cache") {
		t.Fatal("unexpected cleanup")
	}
}

func TestBrewLegacyRemovalAndLocalChoice(t *testing.T) {
	a, b, _ := brewPair(t)
	// Simulate an already paired Mac upgrading from the manifest-only client.
	state, err := b.load()
	must(t, err)
	state.Brew = nil
	must(t, b.save(state))
	put(t, a, "formula", "")
	must(t, a.run())
	must(t, b.run())
	expect(t, b, "formula", "")
	put(t, b, "formula", "extra\n")
	old := input
	defer func() { input = old }()
	input = bufio.NewReader(strings.NewReader("local\n"))
	b.Yes = false
	b.Confirm = confirm
	must(t, b.run())
	must(t, b.run())
	must(t, a.run())
	expect(t, a, "formula", "")
	expect(t, b, "formula", "extra\n")
}
func TestBrewCancellationAndRace(t *testing.T) {
	a, _, store := brewPair(t)
	a.Yes = false
	old := input
	defer func() { input = old }()
	put(t, a, "formula", "")
	input = bufio.NewReader(strings.NewReader("cancel\n"))
	fails(t, a.run(), "cancelled")
	input = bufio.NewReader(strings.NewReader("\n"))
	a.Confirm = func() bool { put(t, a, "formula", "new\n"); return true }
	fails(t, a.run(), "inventory changed")
	if store.head() != 1 {
		t.Fatal("unexpected upload")
	}
}
func TestFieldDiffRedactsValues(t *testing.T) {
	var out strings.Builder
	e := Engine{Say: func(f string, args ...any) { fmt.Fprintf(&out, f, args...) }}
	e.describe("↑", zed, "  \"font_size\": 15,", "  \"font_size\": 9999,", true)
	if !strings.Contains(out.String(), "font_size") || strings.Contains(out.String(), "9999") {
		t.Fatal(out.String())
	}
}

func TestHomebrewChoiceWithoutStandaloneRules(t *testing.T) {
	a, b, store := brewPair(t)
	// A tap or a vendor binary on PATH alone must never opt a user into migration.
	put(t, a, "taps", "voidzero-dev/vite-plus\n")
	for _, tool := range []string{"vp", "pass-cli"} {
		put(t, a, "bin/"+tool, "#!/bin/sh\nexit 1\n")
		must(t, os.Chmod(filepath.Join(a.Home, "bin", tool), 0700))
	}
	must(t, a.run())
	expect(t, a, "taps", "voidzero-dev/vite-plus\n")
	if store.head() != 1 {
		t.Fatal("unexpected package change")
	}
	// Share one explicitly and discover the other through installed receipts.
	must(t, a.packages([]string{"add", "formula", "voidzero-dev/vite-plus/vp"}))
	put(t, a, "formula", "tree-sitter-cli\nprotonpass/tap/pass-cli\n")
	must(t, a.run())
	must(t, b.run())
	must(t, a.run())
	must(t, b.run())
	expect(t, a, "calls", "install --formula voidzero-dev/vite-plus/vp\n")
	expect(t, b, "calls", "install --formula protonpass/tap/pass-cli\ninstall --formula voidzero-dev/vite-plus/vp\n")
	expect(t, a, "taps", "voidzero-dev/vite-plus\n")
	if store.head() != 2 {
		t.Fatal("package sync did not converge")
	}
}
