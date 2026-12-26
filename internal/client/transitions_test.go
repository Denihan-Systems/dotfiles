package client

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrivateTransition(t *testing.T) {
	a, b, s := brewPair(t)
	configure := func(e *Engine, extra string) {
		const cfg = ".config/dotfiles/config.toml"
		e.Path = filepath.Join(e.Home, cfg)
		put(t, *e, cfg, fmt.Sprintf("endpoint=%q\nkey=%q\nfiles=[%q]\nsync_config=true\n%s", e.Endpoint, e.Key, software, extra))
		var err error
		e.Config, err = loadConfig(e.Path)
		must(t, err)
	}
	configure(&a, "")
	configure(&b, "")
	must(t, a.run())
	must(t, b.run())
	configure(&a, `[standalone]
parser="tree-sitter"
[installers.parser]
command="tree-sitter"
install=["/usr/bin/false"]
brew=["formula tree-sitter-cli"]
`)
	before := s.head()
	fails(t, a.run(), "Homebrew kept")
	expect(t, a, "formula", "tree-sitter-cli\n")
	if s.head() != before+1 {
		t.Fatal("expected shared selection")
	}
	head, _, err := b.get(0)
	must(t, err)
	if !strings.Contains(head.Files[software], "tree-sitter-cli") {
		t.Error("private migration removed shared formula")
	}

	must(t, b.run())
	expect(t, b, "formula", "tree-sitter-cli\n")
}
func TestMiseTransition(t *testing.T) {
	for _, source := range []string{".config/mise/config.toml", ".config/mise/conf.d/team.toml"} {
		t.Run(source, func(t *testing.T) {
			a, b, _ := brewPair(t)
			a.Files = []string{software, source}
			b.Files = a.Files
			put(t, a, source, "[tools]\n'nix:tree-sitter-cli'='latest'\n")
			put(t, a, "formula", "")
			must(t, a.run())
			fails(t, b.run(), "--manual-packages")
			b.Manual = true
			must(t, b.run())
			b.Manual = false
			fails(t, b.run(), "mise tools --apply")
			expect(t, b, "formula", "tree-sitter-cli\n")
		})
	}
}
func TestShadowedBundledUpdater(t *testing.T) {
	a := Engine{Home: t.TempDir()}
	t.Setenv("HOME", a.Home)
	t.Setenv("PATH", filepath.Join(a.Home, "other")+":"+filepath.Join(a.Home, ".local/bin"))
	for _, dir := range []string{"other", ".local/bin"} {
		put(t, a, dir+"/codex", "#!/bin/sh\necho "+dir+" \"$@\" >> calls\n")
		must(t, os.Chmod(filepath.Join(a.Home, dir, "codex"), 0700))
	}
	put(t, a, ".config/dotfiles/config.toml", fmt.Sprintf("endpoint='https://example.org'\nkey='%s'\n[standalone]\ncodex='codex'\n", generateKey()))
	must(t, Run([]string{"update", "codex"}))
	expect(t, a, "calls", ".local/bin update\n")
}
func TestFailedBrewReplacement(t *testing.T) {
	a, b, _ := brewPair(t)
	put(t, a, "formula", "zreplacement\n")
	must(t, a.run())
	brew := filepath.Join(a.Home, "bin/brew")
	body, err := os.ReadFile(brew)
	must(t, err)
	put(t, a, "bin/brew", strings.Replace(string(body), "test ! -f fail", `test "$1" != install`, 1))
	fails(t, b.run(), "retry dotfiles sync")
	expect(t, b, "calls", "install --formula zreplacement\n")
	expect(t, b, "formula", "tree-sitter-cli\n")
}

func TestRetryAfterFailedHelper(t *testing.T) {
	a, _, s := pair(t)
	a.Standalone = map[string]string{"demo": "demo"}
	a.Installers = map[string]Installer{"demo": {Command: "demo", Install: []string{"~/helper"}, VersionPrefix: "Demo "}}
	put(t, a, "helper", `#!/bin/sh
printf '#!/bin/sh\nexit 1\n' > .local/bin/demo
chmod 700 .local/bin/demo
exit 1
`)
	must(t, os.Chmod(filepath.Join(a.Home, "helper"), 0700))
	t.Setenv("PATH", filepath.Join(a.Home, ".local/bin"))
	a.Files = []string{"sample"}
	put(t, a, "sample", "version")

	must(t, a.validate())
	fails(t, a.run(), "install failed")
	fails(t, a.run(), "cannot verify")
	state, err := a.load()
	must(t, err)
	if state.Applied == s.head() {
		t.Fatal("broken helper was accepted")
	}
	fails(t, a.standalone(true), "cannot verify")
}

func verifyFakeMise(t *testing.T, e Engine) {
	t.Helper()
	t.Setenv("HOME", e.Home)
	t.Setenv("PATH", filepath.Join(e.Home, "bin")+":"+os.Getenv("PATH"))
	put(t, e, "bin/mise", `#!/bin/sh
case "$3" in
lock|install) exit 0;;
ls) echo "{\"zig\":[{\"version\":\"1\",\"install_path\":\"$HOME/tools\",\"active\":true,\"installed\":true}],\"aqua:zls\":[{\"version\":\"1\",\"install_path\":\"$HOME/tools\",\"active\":true,\"installed\":true}]}";;
*) exit 8;;
esac
`)
	for _, path := range []string{"tools/bin/zig", "tools/bin/zls", "bin/mise"} {
		if path != "bin/mise" {
			put(t, e, path, "#!/bin/sh\nexit 0\n")
		}
		must(t, os.Chmod(filepath.Join(e.Home, path), 0700))
	}
	must(t, Run([]string{"mise", "tools", "--apply"}))
}

func TestMiseReceiptInvalidated(t *testing.T) {
	e := workstationHome(t)
	put(t, e, miseConfig, "[tools]\nzig='1'\n")
	put(t, e, miseLock, "version=1\n")
	put(t, e, privateCatalog, "[handoffs.old]\ntool='zig'\ncommand='zig'\n")
	ids := []string{"formula old"}
	fails(t, guardMise(e.Home, nil, ids), "mise tools --apply")
	verifyFakeMise(t, e)
	must(t, guardMise(e.Home, nil, ids))
	fails(t, guardMise(e.Home, map[string]string{miseLock: "version=2"}, ids), "mise tools --apply")
	must(t, os.Remove(filepath.Join(e.Home, "tools/bin/zig")))
	fails(t, guardMise(e.Home, nil, ids), "mise tools --apply")
}
