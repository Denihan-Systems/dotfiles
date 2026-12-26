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
	for _, p := range bundled.Tool {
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
	p := bundled.byLabel["codex"]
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

func TestPrivateHelperCommands(t *testing.T) {
	a := Engine{Home: t.TempDir()}
	t.Setenv("HOME", a.Home)
	t.Setenv("PATH", filepath.Join(a.Home, "bin"))
	t.Setenv("PRIVATE_SENTINEL", "not for installers")
	put(t, a, "bin/demo", "#!/bin/sh\nexit 91\n")
	must(t, os.Chmod(filepath.Join(a.Home, "bin/demo"), 0700))
	put(t, a, ".config/dotfiles/demo helper", `#!/bin/sh
set -eu
test . -ef "$HOME"
test "$2" = 'literal $HOME; echo injected'
echo "$1" >> "$HOME/calls"
if [ "$1" = install ]; then
  test -z "${PRIVATE_SENTINEL:-}"
  printf '#!/bin/sh\necho "Demo 1.0"\n' > "$HOME/.local/bin/demo"
  chmod +x "$HOME/.local/bin/demo"
fi
`)
	must(t, os.Chmod(filepath.Join(a.Home, ".config/dotfiles/demo helper"), 0700))
	put(t, a, ".config/dotfiles/config.toml", fmt.Sprintf(`endpoint = "https://example.org"
key = %q
[standalone]
example = "demo"
[installers.example]
command = "demo"
version_prefix = "Demo "
install = ["~/.config/dotfiles/demo helper", "install", "literal $HOME; echo injected"]
update_command = ["~/.config/dotfiles/demo helper", "upgrade", "literal $HOME; echo injected"]
check_command = ["~/.config/dotfiles/demo helper", "check", "literal $HOME; echo injected"]
`, generateKey()))
	c, err := loadConfig(filepath.Join(a.Home, ".config/dotfiles/config.toml"))
	must(t, err)
	rules, err := json.Marshal(c.rules())
	must(t, err)
	if strings.Contains(string(rules), "helper") || strings.Contains(string(rules), "injected") {
		t.Fatal("shared private helper")
	}
	out, err := captureMaintenance(t, "standalone")
	must(t, err)
	if !strings.Contains(out, "demo helper") {
		t.Fatal(out)
	}
	if _, err := os.Stat(filepath.Join(a.Home, "calls")); !os.IsNotExist(err) {
		t.Fatal("preview executed helper")
	}
	for range 2 {
		must(t, Run([]string{"standalone", "--apply", "--yes"}))
	}
	out, err = captureMaintenance(t, "update", "demo", "-n")
	must(t, err)
	if !strings.Contains(out, "demo helper") || strings.Contains(out, "Clean caches") {
		t.Fatal(out)
	}
	expect(t, a, "calls", "install\n")
	must(t, Run([]string{"update", "demo", "--check"}))
	must(t, Run([]string{"update", "demo"}))
	expect(t, a, "calls", "install\ncheck\nupgrade\n")
	must(t, os.WriteFile(filepath.Join(a.Home, ".local/bin/demo"), []byte("#!/bin/sh\necho Wrong\n"), 0700))
	must(t, Run([]string{"standalone"}))
	fails(t, Run([]string{"standalone", "--apply", "--yes"}), "cannot verify")
	expect(t, a, "calls", "install\ncheck\nupgrade\n")
}

func TestInvalidHelperCommands(t *testing.T) {
	for _, x := range []Installer{
		{Command: "demo", Install: []string{}},
		{Command: "demo", Install: []string{"relative", "install"}},
		{Command: "demo", Install: []string{"~/../bin/helper"}},
		{Command: "demo", Install: []string{"~/bin/helper"}, URL: "https://example.org/installer"},
		{Command: "demo", Install: []string{"/bin/helper", "new\nline"}},
		{Command: "demo", UpdateCommand: []string{"/bin/helper"}, Update: []string{"upgrade"}},
		{Command: "demo", CheckCommand: []string{"/bin/helper"}},
		{Command: "demo", UpdateCommand: []string{"/bin/helper"}, CheckCommand: []string{"/bin/helper"}, Check: []string{"check"}},
	} {
		if x.validate("demo") == nil {
			t.Errorf("accepted %+v", x)
		}
	}
}

// No built-in label, step name or repository matches this fixture.
func TestCatalogReleaseLifecycle(t *testing.T) {
	c, err := parseCatalog(`
[[tool]]
label = "example"
command = "demo"
setup = ["init --local"]
[github.demo]
repo = "example/cli"
asset = "install-{version}.sh"
kind = "sh"
env = ["DEMO_NON_INTERACTIVE=1"]
version_prefix = "Demo "
[maintenance]
after = [{name = "example-release", tool = "demo", release = true}]
cleanup = [{name = "demo", tool = "demo", commands = ["cache prune"]}]
`)
	must(t, err)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", filepath.Join(home, ".local/bin"))
	a := Engine{Home: home, Say: func(string, ...any) {}}
	spec := c.byLabel["example"]
	m := migration{label: spec.Label, spec: spec, path: filepath.Join(home, spec.Path), install: true}
	const latest = "https://api.github.com/repos/example/cli/releases/latest"
	publish := func(v string) {
		script := fmt.Sprintf(`set -eu
test "$DEMO_NON_INTERACTIVE" = 1
/bin/cat > "$HOME/.local/bin/demo" <<'TOOL'
#!/bin/sh
if [ "$1" = --version ]; then echo "Demo %s"; else echo "$*" >> "$HOME/calls"; fi
TOOL
/bin/chmod +x "$HOME/.local/bin/demo"
`, v)
		mockDownloads(t, map[string]string{
			latest: fmt.Sprintf(`{"tag_name":"v%[1]s","assets":[{"name":"install-%[1]s.sh","digest":"sha256:%[2]s"}]}`, v, digest([]byte(script))),
			"https://github.com/example/cli/releases/download/v" + v + "/install-" + v + ".sh": script,
		})
	}
	publish("1.0.0")
	must(t, a.prepareStandalone([]migration{m}))
	expect(t, a, "calls", "init --local\n")
	publish("1.1.0")
	run := func(args ...string) error {
		return c.Maintenance.Run(home, "update", args, c.vendorRelease, c.loadUpdaters)
	}
	must(t, run("example-release", "--check"))
	must(t, run("-n"))
	expect(t, a, "calls", "init --local\n")
	data, err := os.ReadFile(m.path)
	must(t, err)
	if !strings.Contains(string(data), "Demo 1.0.0") {
		t.Fatal("preview or check changed installed version")
	}
	must(t, run())
	expect(t, a, "calls", "init --local\ncache prune\n")
	data, err = os.ReadFile(m.path)
	must(t, err)
	if !strings.Contains(string(data), "Demo 1.1.0") {
		t.Fatal("release did not upgrade")
	}
}

func TestInvalidBundledCatalog(t *testing.T) {
	const tool = `
[[tool]]
label = "example"
command = "demo"
update = ["upgrade"]
`
	const source = `
[github.demo]
repo = "example/cli"
asset = "install.sh"
kind = "sh"
version_prefix = "Demo "
`
	_, err := parseCatalog(tool + source)
	must(t, err)
	for name, raw := range map[string]string{
		"unknown field":     tool + `unknown_option = true` + source,
		"duplicate label":   tool + tool + source,
		"duplicate command": tool + strings.Replace(tool, "example", "other", 1) + source,
		"unknown kind":      strings.Replace(source, `kind = "sh"`, `kind = "unknown"`, 1),
		"unsafe asset":      strings.Replace(source, "install.sh", "../install.sh", 1),
		"missing release": `[maintenance]
after = [{name = "release", tool = "missing", release = true}]`,
		"duplicate step": tool + source + `[maintenance]
before = [{name = "demo", tool = "other", commands = ["update"]}]`,
		"unsafe shim": tool + `shims = ["../node"]
refresh = "refresh"` + source,
		"missing refresh": tool + `shims = ["node"]` + source,
		"unsafe tap":      tool + `untap = "--force"` + source,
		"insecure manifest": tool + `[tool.manifest]
url = "http://example.org/versions.json"
key = "versions"
asset = "https://example.org/{version}/{os}-{arch}"
os = { linux = "linux" }
arch = { amd64 = "amd64" }`,
		"unsafe environment":  source + `path_env = "BASH_ENV"`,
		"conflicting sources": tool + `url = "https://example.org/file"` + source,
	} {
		if _, err := parseCatalog(raw); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
}

func TestPrivateConfigRejectsCatalogOnlyOptions(t *testing.T) {
	home := t.TempDir()
	for _, option := range []string{`untap = "example/tap"`, `setup = ["init"]`, `manifest = {key = "example"}`, `quiet_stages = ["fetch"]`} {
		put(t, Engine{Home: home}, "config.toml", fmt.Sprintf(`endpoint = "https://example.org"
key = %q
[standalone]
demo = "demo"
[installers.demo]
command = "demo"
update = ["update"]
%s
`, generateKey(), option))
		_, err := loadConfig(filepath.Join(home, "config.toml"))
		fails(t, err, "unknown config field")
	}
}
