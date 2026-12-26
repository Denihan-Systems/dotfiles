package client

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func workstationHome(t *testing.T) Engine {
	t.Helper()
	e := Engine{Home: t.TempDir()}
	t.Setenv("HOME", e.Home)
	t.Setenv("PATH", filepath.Join(e.Home, "bin"))
	return e
}

func testProgram(t *testing.T, e Engine, name, script string) {
	t.Helper()
	put(t, e, "bin/"+name, "#!/bin/sh\nset -eu\n"+script)
	must(t, os.Chmod(filepath.Join(e.Home, "bin", name), 0700))
}

const demoRecipe = `[installers.example]
command="demo"
install=["~/bin/helper","install"]
version_prefix="Demo "
update=["upgrade"]
`

func TestOfflineCatalog(t *testing.T) {
	e := workstationHome(t)
	put(t, e, privateCatalog, "[standalone]\nexample='demo'\n"+demoRecipe)
	testProgram(t, e, "helper", `
echo "$1" >> calls
printf '#!/bin/sh\nif [ "$1" = --version ]; then echo "Demo 1"; else echo "$1" >> calls; fi\n' > .local/bin/demo
chmod +x .local/bin/demo
`)
	out, err := captureMaintenance(t, "catalog", "ExAmPlE")
	must(t, err)
	if !strings.Contains(out, "private catalog · selected · ~/.local/bin/demo · update demo") || strings.Contains(out, "helper") || strings.Contains(out, "codex") {
		t.Fatal(out)
	}
	out, err = captureMaintenance(t, "standalone", "--catalog", "--effective")
	must(t, err)
	if !strings.Contains(out, "bundled") || !strings.Contains(out, "example") {
		t.Fatal(out)
	}
	must(t, Run([]string{"standalone", "--apply", "--yes"}))
	must(t, Run([]string{"update", "demo"}))
	expect(t, e, "calls", "install\nupgrade\n")
	for _, bad := range []string{
		"[extra]\nbad=true",
		"[installers.codex]\ncommand='demo'\ninstall=['/bin/false']",
		"[installers.extra]\ncommand='node'\ninstall=['/bin/false']",
		"[installers.extra]\ncommand='demo'\ninstall=['/bin/false']\nbrew=['formula mise']",
		"[installers.extra]\ncommand='demo'\ninstall=['/bin/false']\nbrew=['command demo']",
	} {
		put(t, e, privateCatalog, bad)
		if err := Run([]string{"catalog"}); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	must(t, os.Chmod(filepath.Join(e.Home, privateCatalog), 0644))
	fails(t, Run([]string{"catalog"}), "private file")
	must(t, Run([]string{"standalone", "--catalog"}))
}

func TestWorkstationTwoHosts(t *testing.T) {
	a, b, store := brewPair(t)
	const spec = `[profiles.common]
formula=["tree-sitter-cli","shared"]
[hosts.neo]
profile="common"
cask=["editor"]
[hosts.pro]
profile="common"
formula=["other"]
`
	a.Files = []string{workstationFile, software}
	b.Files = a.Files
	put(t, a, workstationFile, spec)
	must(t, a.run())
	b.Manual = true
	must(t, b.run())
	b.Manual = false
	t.Setenv("HOME", b.Home)
	must(t, Run([]string{"plan", "--host", "pro"}))
	fails(t, Run([]string{"apply", "--host", "pro", "--yes"}), "mismatch")
	must(t, Run([]string{"host", "neo"}))
	put(t, b, "formula", "tree-sitter-cli\nlocal\n")
	must(t, b.run())
	before := store.head()
	must(t, Run([]string{"apply", "--yes"}))
	expect(t, b, "calls", "install --cask editor\ninstall --formula shared\n")
	must(t, b.run())
	if store.head() != before {
		t.Fatal("published local package drift")
	}
	put(t, b, "formula", "tree-sitter-cli\nlocal\n")
	must(t, Run([]string{"apply", "--yes"}))
	must(t, Run([]string{"apply", "--yes"}))
	expect(t, b, "calls", "install --cask editor\ninstall --formula shared\ninstall --formula shared\n")
	put(t, b, workstationFile, "[hosts.neo]\n")
	must(t, Run([]string{"apply", "--yes"}))
	expect(t, b, "formula", "tree-sitter-cli\nlocal\n")
	expect(t, b, "cask", "")
	expect(t, a, "formula", "tree-sitter-cli\n")
}

func TestWorkstationRecovery(t *testing.T) {
	_, e, _ := brewPair(t)
	t.Setenv("HOME", e.Home)
	t.Setenv("PATH", filepath.Join(e.Home, "bin")+":"+os.Getenv("PATH"))
	put(t, e, workstationFile, "[hosts.neo]\nstandalone=['example']\nformula=['added']\n")
	must(t, Run([]string{"host", "neo"}))
	fails(t, Run([]string{"apply", "--yes"}), "local install recipe")
	expect(t, e, "formula", "tree-sitter-cli\n")
	put(t, e, privateCatalog, demoRecipe+"brew=['formula tree-sitter-cli']\n")
	testProgram(t, e, "helper", `
echo helper >> actions
printf '#!/bin/sh\necho "Demo 1"\n' > .local/bin/demo
chmod +x .local/bin/demo
`)
	put(t, e, "fail", "")
	fails(t, Run([]string{"apply", "--yes"}), "brew install")
	expect(t, e, "formula", "tree-sitter-cli\n")
	must(t, os.Remove(filepath.Join(e.Home, "fail")))
	must(t, Run([]string{"apply", "--yes"}))
	expect(t, e, "formula", "added\n")
	expect(t, e, "actions", "helper\n")
	must(t, Run([]string{"apply", "--yes"}))
	expect(t, e, "calls", "install --formula added\ninstall --formula added\nuninstall --formula tree-sitter-cli\n")
}

func TestWorkstationOwnership(t *testing.T) {
	e := workstationHome(t)
	for _, bad := range []string{
		"profile='unknown'",
		"formula=['--bad']",
		"unknown=true",
		"standalone=['codex']\ncask=['codex']",
		"formula=['jq']\nexternal=['command jq']",
		"standalone=['vite-plus']\nexternal=['command node']",
		"darwin='.config/system#neo'\nmacos=true\nmise='.config/mise/config.toml'",
	} {
		put(t, e, workstationFile, "[hosts.neo]\n"+bad)
		if err := Run([]string{"plan", "--host", "neo"}); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestWorkstationMise(t *testing.T) {
	e := workstationHome(t)
	put(t, e, workstationFile, "[hosts.neo]\nmise='.config/mise/config.toml'\nnix_profile=true\n")
	put(t, e, miseConfig, "[tools]\n'nix:jq'='latest'\n")
	put(t, e, miseLock, "version=1")
	put(t, e, ".config/mise/locks/jq/1/uv.lock", "test")
	testProgram(t, e, "mise", `
echo "$@" >> queries
case "$*" in
*'lock --global --check') exit 0;;
*'lock --global --sidecars --json') echo '[{"sidecars":[{"path":".config/mise/locks/jq/1","exists":true}]}]';;
*'ls --global --json')
 installed=false; if [ -f installed ]; then installed=true; fi
 echo "{\"nix:jq\":[{\"version\":\"1\",\"install_path\":\"$HOME/tools\",\"active\":$installed,\"installed\":$installed}]}";;
*'install --locked') echo tools >> actions; : > installed;;
*'bootstrap packages status --json')
 state=missing; if [ -f profile ]; then state=installed; fi
 echo "{\"nix\":{\"available\":true,\"packages\":[{\"package\":\"rg\",\"state\":\"$state\"}]}}";;
*'bootstrap packages apply --manager nix') echo profile >> actions; : > profile;;
*) exit 9;;
esac`)
	must(t, Run([]string{"host", "neo"}))
	must(t, Run([]string{"plan"}))
	if _, err := os.Stat(filepath.Join(e.Home, "queries")); !os.IsNotExist(err) {
		t.Fatal("evaluated new configuration")
	}
	out, err := captureMaintenance(t, "plan", "--evaluate")
	must(t, err)
	if !strings.Contains(out, "uv.lock") || !strings.Contains(out, "nix:jq") {
		t.Fatal(out)
	}
	fails(t, reconcileWorkstation(e.Home, "neo", true, false, false, false, func() bool {
		put(t, e, miseLock, "version=2")
		return true
	}), "inputs changed")
	must(t, Run([]string{"apply", "--yes"}))
	must(t, Run([]string{"apply", "--yes"}))
	expect(t, e, "actions", "tools\nprofile\n")
	put(t, e, miseConfig, "[tools]\n'nix:jq'='latest'\n")
	put(t, e, workstationFile, "[hosts.neo]\nformula=['jq']\nmise='.config/mise/config.toml'\n")
	fails(t, Run([]string{"plan"}), "conflicting owners")
}

func TestWorkstationDarwin(t *testing.T) {
	e := workstationHome(t)
	put(t, e, workstationFile, "[hosts.neo]\ndarwin='.config/system#neo'\n")
	must(t, Run([]string{"host", "neo"}))
	if runtime.GOOS != "darwin" {
		must(t, Run([]string{"apply", "--yes"}))
		fails(t, Run([]string{"rollback"}), "macOS")
		return
	}
	put(t, e, ".config/system/flake.nix", "{}")
	fails(t, Run([]string{"plan"}), "flake.lock")
	put(t, e, ".config/system/flake.lock", "{}")
	put(t, e, ".config/system/private.txt", "private")
	const target = "/nix/store/01234567890123456789012345678901-darwin-system"
	testProgram(t, e, "nix", fmt.Sprintf(`
case "$*" in
*--no-update-lock-file*--no-write-lock-file*'#darwinConfigurations.neo.system'*) ;;
*) exit 2;; esac
echo %s`, target))
	testProgram(t, e, "darwin-rebuild", `
case "$1" in
--list-generations) if [ -f "$HOME/new" ]; then echo "2 now (current)"; else echo "1 before (current)"; fi;;
switch) test "$2" = --sudo; test "$5" = --flake; dir=${6#path:}; dir=${dir%#neo}
test -f "$dir/flake.lock" && test ! -f "$dir/private.txt" || exit 3
: > "$HOME/new";;
--switch-generation) test "$2" = 1; test "$3" = --sudo; /bin/rm "$HOME/new";;
*) exit 4;; esac`)
	m, err := inspectMachine(e.Home, "neo")
	must(t, err)
	m.darwin.current = func() (string, error) { return e.Home, nil }
	p, err := m.plan(workstationState{}, true, func(string, ...any) {})
	must(t, err)
	if p.system != target || p.generation != 1 {
		t.Fatal(p)
	}
	s := workstationState{Owned: packagesSet{}}
	fails(t, m.switchDarwin(p, &s, false, func() bool { return true }), "Removals deferred")
	fails(t, m.switchDarwin(p, &s, true, func() bool { return false }), "cancelled")
	// A fake switch cannot change the real OS. Never report success on mismatch.
	fails(t, m.switchDarwin(p, &s, true, func() bool { return true }), "differs from approved")
	must(t, rollbackDarwin(e.Home, "neo", func() bool { return true }))
	if _, err := os.Stat(filepath.Join(e.Home, "new")); !os.IsNotExist(err) {
		t.Fatal("rollback did not run")
	}
	m.darwin.current = func() (string, error) {
		if _, err := os.Stat(filepath.Join(e.Home, "new")); err == nil {
			return target, nil
		}
		return e.Home, nil
	}
	must(t, m.switchDarwin(p, &s, true, func() bool { return true }))
	if s.Previous != 1 || s.Generation != 2 {
		t.Fatal("wrong generations")
	}
	unchanged, err := m.plan(s, true, func(string, ...any) {})
	must(t, err)
	if unchanged.changed() {
		t.Fatal("already active generation would switch again")
	}
	must(t, rollbackDarwin(e.Home, "neo", func() bool { return true }))
}

func TestWorkstationMiseBootstrap(t *testing.T) {
	e := workstationHome(t)
	put(t, e, workstationFile, "[hosts.neo]\nstandalone=['mise']\nmise='.config/mise/config.toml'\n")
	put(t, e, miseConfig, "[tools]\nzig='1'\n")
	put(t, e, miseLock, "version=1\n")
	testProgram(t, e, "mise", "exit 42")
	script := `set -eu
cat > "$MISE_INSTALL_PATH" <<'MISE'
#!/bin/sh
case "$*" in
--version) echo "2026.12.18 macos-arm64";;
*'lock --global --check') exit 0;;
*'lock --global --sidecars --json') echo '[]';;
*'ls --global --json') echo '{"zig":[{"version":"1","installed":true,"active":true}]}';;
*) exit 10;;
esac
MISE
chmod +x "$MISE_INSTALL_PATH"
echo installed >> calls
`
	mockDownloads(t, map[string]string{
		"https://api.github.com/repos/jdx/mise/releases/latest":                fmt.Sprintf(`{"tag_name":"v2026.12.18","assets":[{"name":"install.sh","digest":"sha256:%s"}]}`, digest([]byte(script))),
		"https://github.com/jdx/mise/releases/download/v2026.12.18/install.sh": script,
	})
	must(t, Run([]string{"host", "neo"}))
	must(t, Run([]string{"apply", "--yes"}))
	must(t, Run([]string{"apply", "--yes"}))
	expect(t, e, "calls", "installed\n")
}

func TestWorkstationMacServices(t *testing.T) {
	e := workstationHome(t)
	put(t, e, workstationFile, "[profiles.common]\nmise='.config/mise/config.toml'\nmacos=true\n[hosts.neo]\nprofile='common'\nlaunch_agents=true\n")
	put(t, e, miseConfig, `[bootstrap.macos.launchd.agents.example]
 program="/usr/bin/true"
 [bootstrap.settings.macos.defaults."com.apple.dock"]
 autohide=true
`)
	testProgram(t, e, "mise", `
case "$5" in
defaults) echo '{"macos_defaults":{"available":true,"entries":[{"domain":"com.apple.dock","key":"autohide","state":"unset"}]}}';;
launchd-agents) echo '{"launchd":{"available":true,"agents":[{"name":"example","state":"missing"}]}}';;
*) exit 8;;
esac
if [ "$6" = status ];then test -f "$5";else echo "$5" >> calls; : > "$5";fi`)
	must(t, Run([]string{"host", "neo"}))
	must(t, Run([]string{"apply", "--yes"}))
	must(t, Run([]string{"apply", "--yes"}))
	if runtime.GOOS == "darwin" {
		expect(t, e, "calls", "defaults\nlaunchd-agents\n")
	} else if _, err := os.Stat(filepath.Join(e.Home, "calls")); !os.IsNotExist(err) {
		t.Fatal("unexpected Darwin action")
	}
}
