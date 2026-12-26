package client

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Denihan-Systems/dotfiles/internal/maintenance"
)

func TestMiseActions(t *testing.T) {
	home := fakeTools(t)
	out, err := captureMaintenance(t, "help", "mise")
	must(t, err)
	if !strings.Contains(out, "nix-profile") {
		t.Fatal(out)
	}
	for _, args := range [][]string{{"bootstrap"}, {"tools", "--yes"}, {"nix-profile", "--apply", "brew"}, {"capture", "--apply"}} {
		if err := Run(append([]string{"mise"}, args...)); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "calls")); !os.IsNotExist(err) {
		t.Fatal("invalid arguments invoked mise")
	}
	lock, err := maintenance.Lock(home)
	must(t, err)
	fails(t, Run([]string{"mise", "tools", "--apply"}), "another operation")
	must(t, Run([]string{"mise", "tools"}))
	must(t, lock.Close())
	must(t, Run([]string{"mise", "tools", "--apply"}))
	must(t, Run([]string{"mise", "bump"}))
	must(t, Run([]string{"mise", "bump", "--apply"}))
	must(t, Run([]string{"mise", "nix-profile"}))
	must(t, Run([]string{"mise", "nix-profile", "--apply"}))
	want := `mise --no-hooks --no-env lock --global --check
mise --no-hooks --no-env install --locked --dry-run
mise --no-hooks --no-env lock --global --check
mise --no-hooks --no-env install --locked
mise --no-hooks --no-env lock --global --bump --dry-run
mise --no-hooks --no-env lock --global --bump
mise --no-hooks --no-env bootstrap packages apply --manager nix --dry-run
mise --no-hooks --no-env bootstrap packages apply --manager nix
`
	if runtime.GOOS == "darwin" {
		must(t, Run([]string{"mise", "macos"}))
		must(t, Run([]string{"mise", "macos", "--apply"}))
		want += "mise --no-hooks --no-env bootstrap macos defaults apply --dry-run\nmise --no-hooks --no-env bootstrap macos defaults apply\n"
	} else {
		fails(t, Run([]string{"mise", "macos", "--apply"}), "requires macOS")
		fails(t, Run([]string{"mise", "capture"}), "requires macOS")
	}
	expect(t, Engine{Home: home}, "calls", want)
	t.Setenv("FAIL", "mise")
	fails(t, Run([]string{"mise", "tools", "--apply"}), "--sidecars")
	expect(t, Engine{Home: home}, "calls", want+"mise --no-hooks --no-env lock --global --check\n")
}

func TestMiseFilesSyncWithoutBootstrap(t *testing.T) {
	a, b, store := pair(t)
	home := fakeTools(t)
	b.Home = home
	files := map[string]string{
		".config/mise/config.toml":                  "[settings]\nexperimental = true\n[tools]\n\"nix:jq\" = \"latest\"\n",
		".config/mise/mise.lock":                    "lockfile_version = 5\n",
		".config/mise/conf.d/desktop.toml":          "[bootstrap.settings.macos.defaults.\"com.apple.dock\"]\nautohide = true\n",
		".config/mise/locks/example/1/package.json": "{}\n",
	}
	a.Files = nil
	for path, text := range files {
		a.Files = append(a.Files, path)
		put(t, a, path, text)
	}
	b.Files = a.Files
	must(t, a.run())
	must(t, b.run())
	for path, text := range files {
		expect(t, b, path, text)
	}
	if _, err := os.Stat(filepath.Join(home, "calls")); !os.IsNotExist(err) {
		t.Fatal("file sync invoked mise")
	}
	must(t, Run([]string{"mise", "tools"}))
	expect(t, b, "calls", "mise --no-hooks --no-env lock --global --check\nmise --no-hooks --no-env install --locked --dry-run\n")
	if store.head() != 1 {
		t.Fatal("local preview changed history")
	}
}
