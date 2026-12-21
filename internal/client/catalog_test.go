package client

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCatalog(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	out, err := captureMaintenance(t, "standalone", "--catalog")
	must(t, err)
	c := Config{Standalone: map[string]string{}}
	for _, p := range catalog {
		c.Standalone[p.Label] = p.Command
		if !strings.Contains(out, fmt.Sprintf("%s = %q", p.Label, p.Command)) || !strings.Contains(out, "~/"+p.Path) {
			t.Fatal(out)
		}
		if p.URL != "" {
			must(t, p.validate(p.Label))
		}
	}
	_, err = c.providers()
	must(t, err)
	fails(t, Run([]string{"standalone", "--catalog", "--apply"}), "cannot be combined")
}

func TestCodexMigration(t *testing.T) {
	a, _, _ := brewPair(t)
	a.Standalone = map[string]string{"codex": "codex"}
	put(t, a, "cask", "codex\ncodex-app\n")
	p := vendors["codex"]
	if p.Script != "sh" || strings.Join(p.Env, " ") != "CODEX_NON_INTERACTIVE=1" {
		t.Fatal(p)
	}
	mockDownload(t, "https://chatgpt.com/codex/install.sh", "exit 42")
	fails(t, a.standalone(true), "checksum mismatch")
	dest := filepath.Join(a.Home, p.Path)
	real := ".codex/packages/standalone/current/bin/codex"
	put(t, a, real, "#!/bin/sh\necho 'another CLI'\n")
	must(t, os.Chmod(filepath.Join(a.Home, real), 0700))
	must(t, os.Symlink(filepath.Join(a.Home, real), dest))
	fails(t, a.standalone(true), "Homebrew kept")
	expect(t, a, "cask", "codex\ncodex-app\n")
	put(t, a, real, "#!/bin/sh\necho 'codex-cli 0.179.0'\n")
	must(t, a.standalone(true))
	must(t, a.standalone(true))
	expect(t, a, "calls", "uninstall --cask codex\n")
	expect(t, a, "cask", "codex-app\n")
}

func TestCodexUpdate(t *testing.T) {
	home := fakeTools(t)
	a := Engine{Home: home}
	out, err := captureMaintenance(t, "update", "codex", "-n")
	must(t, err)
	if !strings.Contains(out, "codex update") {
		t.Fatal(out)
	}
	out, err = captureMaintenance(t, "update", "codex", "--check")
	must(t, err)
	if !strings.Contains(out, "no read-only check") {
		t.Fatal(out)
	}
	if _, err := os.Stat(filepath.Join(home, "calls")); !os.IsNotExist(err) {
		t.Fatal("preview or check ran codex")
	}
	must(t, Run([]string{"update", "codex", "--no-cleanup"}))
	expect(t, a, "calls", "codex update\n")
	must(t, Run([]string{"update", "--no-cleanup"}))
	data, err := os.ReadFile(filepath.Join(home, "calls"))
	must(t, err)
	if strings.Count(string(data), "codex update\n") != 2 {
		t.Fatal(string(data))
	}
}

func TestLocalInstallerAndUpdates(t *testing.T) {
	a := Engine{Home: t.TempDir()}
	t.Setenv("HOME", a.Home)
	t.Setenv("PATH", filepath.Join(a.Home, "bin"))
	put(t, a, "bin/demo", "#!/bin/sh\nexit 93\n")
	must(t, os.Chmod(filepath.Join(a.Home, "bin/demo"), 0700))
	t.Setenv("OTHER_SECRET", "private")
	script := `set -eu
test "$DEMO_NON_INTERACTIVE" = 1
test -z "${OTHER_SECRET:-}"
cat > "$HOME/.demo/bin/demo" <<'DEMO'
#!/bin/sh
if [ "$1" = --version ]; then echo 'Demo 1.0'; exit; fi
echo "$@" >> "$HOME/calls"
DEMO
chmod +x "$HOME/.demo/bin/demo"
`
	config := fmt.Sprintf(`endpoint = "https://example.org"
key = %q
[standalone]
example = "demo"
[installers.example]
command = "demo"
url = "https://example.org/install.sh"
sha256 = %q
script = "sh"
env = ["DEMO_NON_INTERACTIVE=1"]
path = ".demo/bin/demo"
version_prefix = "Demo "
update = ["upgrade --yes", "plugins update"]
check = ["upgrade --check"]
`, generateKey(), digest([]byte(script)))
	put(t, a, ".config/dotfiles/config.toml", config)
	c, err := loadConfig(filepath.Join(a.Home, ".config/dotfiles/config.toml"))
	must(t, err)
	rules, err := json.Marshal(c.rules())
	must(t, err)
	if strings.Contains(string(rules), "upgrade") || strings.Contains(string(rules), "install.sh") || strings.Contains(string(rules), "DEMO_") {
		t.Fatal(string(rules))
	}
	mockDownload(t, "https://example.org/install.sh", script)
	must(t, Run([]string{"standalone", "--apply", "--yes"}))
	must(t, Run([]string{"update", "demo", "-n"}))
	must(t, Run([]string{"update", "demo", "--check"}))
	expect(t, a, "calls", "upgrade --check\n")
	must(t, Run([]string{"update", "--no-cleanup"}))
	expect(t, a, "calls", "upgrade --check\nupgrade --yes\nplugins update\n")
}

func TestUpdateOnlyConfig(t *testing.T) {
	a := Engine{Home: t.TempDir()}
	t.Setenv("HOME", a.Home)
	t.Setenv("PATH", filepath.Join(a.Home, "bin"))
	put(t, a, "bin/demo", "#!/bin/sh\necho \"$@\" >> \"$HOME/calls\"\n")
	must(t, os.Chmod(filepath.Join(a.Home, "bin/demo"), 0700))
	path := filepath.Join(a.Home, "custom.toml")
	put(t, a, "custom.toml", fmt.Sprintf(`endpoint = "https://example.org"
key = %q
[standalone]
example = "demo"
[installers.example]
command = "demo"
update = ["self-update"]
`, generateKey()))
	fails(t, Run([]string{"update", "demo", "-n"}), "unknown")
	must(t, Run([]string{"standalone", "--config", path, "--apply", "--yes"}))
	must(t, Run([]string{"update", "demo", "--config", path, "--no-cleanup"}))
	expect(t, a, "calls", "self-update\n")
	must(t, os.Chmod(path, 0644))
	fails(t, Run([]string{"update", "--config=" + path, "demo"}), "chmod")
}

func TestInvalidLocalRecipes(t *testing.T) {
	for _, x := range []Installer{
		{Command: "demo", Update: []string{"update; echo bad"}},
		{Command: "demo", Update: []string{""}},
		{Command: "demo", Check: []string{"check"}},
		{Command: "demo", Update: []string{"update"}, Brew: []string{"cask app"}},
		{Command: "demo", URL: "https://example.org", Script: "sh"},
		{Command: "demo", URL: "https://example.org", SHA256: generateKey(), Script: "zsh"},
		{Command: "demo", URL: "https://example.org", SHA256: generateKey(), Path: "../bin/demo"},
		{Command: "demo", URL: "https://example.org", SHA256: generateKey(), Script: "sh", Env: []string{"PATH=/tmp"}},
		{Command: "codex", Update: []string{"override"}},
		{Command: "tools", Update: []string{"override"}},
	} {
		c := Config{Standalone: map[string]string{"example": x.Command}, Installers: map[string]Installer{"example": x}}
		if _, err := c.providers(); err == nil {
			t.Errorf("accepted %+v", x)
		}
	}
}
