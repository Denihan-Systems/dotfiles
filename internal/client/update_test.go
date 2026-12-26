package client

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Denihan-Systems/dotfiles/internal/maintenance"
	"github.com/Denihan-Systems/dotfiles/internal/protocol"
)

func fakeTools(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	must(t, os.Mkdir(bin, 0700))
	for _, tool := range []string{"brew", "mise", "vp", "pass-cli", "codex", "rustup", "skills", "mo", "uv", "bun", "npm"} {
		must(t, os.WriteFile(filepath.Join(bin, tool), []byte(`#!/bin/sh
set -eu
test "$PWD" = "$HOME"
echo "${0##*/} $*" >> "$HOME/calls"
if [ "${FAIL:-}" = "${0##*/}" ]; then exit 2; fi
if [ "$1" = outdated ] && [ "${0##*/}" = vp ]; then
 echo '{"pkg":{"current":"1","latest":"2","dependent":"global"}}'
 exit 1
fi
`), 0700))
	}
	t.Setenv("PATH", bin)
	t.Setenv("HOME", home)
	t.Setenv("FAIL", "")
	return home
}
func TestMaintenancePlan(t *testing.T) {
	home := fakeTools(t)
	out, err := captureMaintenance(t, "update", "tools", "-n")
	must(t, err)
	if !strings.Contains(out, "install --locked") || strings.Contains(out, "Clean caches") {
		t.Fatal(out)
	}
	must(t, Run([]string{"update", "-n"}))
	must(t, Run([]string{"cleanup"}))
	fails(t, Run([]string{"update", "--yes", "bad"}), "unknown")
	fails(t, Run([]string{"cleanup", "--apply", "-n"}), "incompatible")
	fails(t, Run([]string{"update", "tools", "--cleanup", "--no-cleanup"}), "incompatible")
	fails(t, Run([]string{"update", "--check", "--yes"}), "incompatible")
	if _, err := os.Stat(filepath.Join(home, "calls")); !os.IsNotExist(err) {
		t.Fatal("preview or invalid invocation ran a command")
	}
	must(t, Run([]string{"update", "pass-cli", "tools", "-y", "vp", "--no-cleanup"}))
	expect(t, Engine{Home: home}, "calls", `mise --no-hooks --no-env lock --global --check
mise --no-hooks --no-env install --locked
vp upgrade
vp env setup
vp env install lts
vp env install bun@latest
vp update --global --latest
pass-cli update --yes
`)
}
func TestFullUpdate(t *testing.T) {
	home := fakeTools(t)
	out, err := captureMaintenance(t, "update")
	must(t, err)
	if !strings.Contains(out, "✓ tools") || !strings.HasSuffix(strings.TrimSpace(out), "✓ Update complete · cache cleanup complete") {
		t.Fatal(out)
	}
	b, err := os.ReadFile(filepath.Join(home, "calls"))
	must(t, err)
	for _, v := range []string{"mise self-update", "brew update", "brew upgrade --formula", "brew upgrade --cask --yes", "skills update --global", "rustup update", "brew cleanup", "npm cache verify"} {
		if !strings.Contains(string(b), v) {
			t.Errorf("missing %s", v)
		}
	}
	if strings.Contains(string(b), "vp cache clean") || strings.Contains(string(b), "autoremove") || strings.Contains(string(b), "mise prune") {
		t.Error("unexpected tool removal")
	}
}

func captureMaintenance(t *testing.T, args ...string) (string, error) {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "output")
	must(t, err)
	defer file.Close()
	stdout, stderr := os.Stdout, os.Stderr
	defer func() { os.Stdout, os.Stderr = stdout, stderr }()
	os.Stdout, os.Stderr = file, file
	runErr := Run(args)
	data, err := os.ReadFile(file.Name())
	must(t, err)
	return string(data), runErr
}

func TestTargetedCleanup(t *testing.T) {
	for _, args := range [][]string{{"update", "tools"}, {"update", "tools", "--cleanup", "--yes"}} {
		home := fakeTools(t)
		must(t, Run(args))
		want := `mise --no-hooks --no-env lock --global --check
mise --no-hooks --no-env install --locked
`
		if len(args) > 2 {
			want += `mise cache prune
brew cleanup
bun pm cache rm
uv cache prune
npm cache verify
`
		}
		expect(t, Engine{Home: home}, "calls", want)
	}
}

func TestUpdateOutput(t *testing.T) {
	home := fakeTools(t)
	must(t, os.WriteFile(filepath.Join(home, "bin", "mise"), []byte(`#!/bin/sh
if [ "$3" = lock ]; then exit 0; fi
echo "routine stdout"
printf 'downloading 20%%\rdownloading 80%%\r\n' >&2
echo "pkg 1.0 -> 2.0"
printf '\033[33mWarning: restart needed\033[0m\n' >&2
echo "Warning: restart needed"
if [ "$FAIL" = mise ]; then
  echo "cannot write destination"
  printf "permission denied" >&2
  exit 2
fi
`), 0700))
	out, err := captureMaintenance(t, "update", "tools", "--no-cleanup")
	must(t, err)
	if strings.TrimSpace(out) != "tools · Warning: restart needed\n  tools · pkg 1.0 -> 2.0\n  ✓ tools\n  ✓ Update complete" {
		t.Fatal(out)
	}
	out, err = captureMaintenance(t, "update", "tools", "-v", "--no-cleanup")
	must(t, err)
	for _, want := range []string{"install --locked", "routine stdout", "downloading 20%"} {
		if !strings.Contains(out, want) {
			t.Fatal(out)
		}
	}
	t.Setenv("FAIL", "mise")
	out, err = captureMaintenance(t, "update", "tools")
	fails(t, err, "Retry with dotfiles update tools -v")
	if !strings.Contains(out, "cannot write destination") || !strings.Contains(out, "permission denied") || strings.Contains(out, "complete") {
		t.Fatal(out)
	}
}

func TestCleanupFailure(t *testing.T) {
	fakeTools(t)
	t.Setenv("FAIL", "uv")
	out, err := captureMaintenance(t, "update", "tools", "--cleanup")
	fails(t, err, "updates succeeded. Retry dotfiles cleanup uv --apply -v")
	if strings.Contains(out, "cleanup complete") {
		t.Fatal(out)
	}
}

func TestCurrentReleaseQuiet(t *testing.T) {
	home := fakeTools(t)
	must(t, os.WriteFile(filepath.Join(home, "bin", "laravel"), []byte("#!/bin/sh\necho 'Laravel CLI 1.2.3'\n"), 0700))
	mockDownload(t, "https://api.github.com/repos/laravel/cli-releases/releases/latest", `{"tag_name":"v1.2.3"}`)
	out, err := captureMaintenance(t, "update", "laravel", "--no-cleanup")
	must(t, err)
	if strings.TrimSpace(out) != "✓ laravel\n  ✓ Update complete" {
		t.Fatal(out)
	}
	out, err = captureMaintenance(t, "update", "laravel", "--check")
	must(t, err)
	if !strings.Contains(out, "installed 1.2.3 · latest 1.2.3") {
		t.Fatal(out)
	}
}

func TestUpdateFailure(t *testing.T) {
	home := fakeTools(t)
	t.Setenv("FAIL", "mise")
	fails(t, Run([]string{"update", "--yes", "--cleanup"}), "Retry with dotfiles update mise")
	b, err := os.ReadFile(filepath.Join(home, "calls"))
	must(t, err)
	if strings.Contains(string(b), "prune") || strings.Contains(string(b), "cleanup") {
		t.Fatal("cleanup ran on failure")
	}
	lock, err := maintenance.Lock(home)
	must(t, err)
	defer lock.Close()
	fails(t, Run([]string{"update", "--yes", "vp"}), "another operation")
}
func TestReadOnlyChecks(t *testing.T) {
	home := fakeTools(t)
	must(t, Run([]string{"update", "vp", "tools", "pass-cli", "--check"}))
	expect(t, Engine{Home: home}, "calls", `mise --no-hooks --no-env lock --global --check
mise --no-hooks --no-env install --locked --dry-run
vp upgrade --check
vp outdated --global --format json
`)
}

func TestReleaseValidation(t *testing.T) {
	data := []byte("test")
	r := release{}
	fails(t, r.asset("x", data), "SHA-256")
	r.Assets = append(r.Assets, struct{ Name, Digest string }{"x", "sha256:" + digest(data)})
	must(t, r.asset("x", data))
	fails(t, r.asset("x", []byte("modified")), "SHA-256")
	if !protocol.Newer("0.5.9", "0.5.10") || protocol.Newer("2.0.1", "2.0.1") || protocol.Newer("2.1.1", "2.1.0") || stable.MatchString("v1.2.3/evil") {
		t.Fatal("release version ordering")
	}
}
func TestNativeUpdateOwnership(t *testing.T) {
	home := fakeTools(t)
	// Existing user policy must pass through without extra package exclusions.
	for _, key := range []string{"HOMEBREW_FORBIDDEN_FORMULAE", "HOMEBREW_FORBIDDEN_CASKS", "HOMEBREW_NO_CLEANUP_FORMULAE"} {
		t.Setenv(key, "existing")
	}
	must(t, os.WriteFile(filepath.Join(home, "bin", "brew"), []byte(`#!/bin/sh
set -eu
test "$HOMEBREW_FORBIDDEN_FORMULAE" = existing
test "$HOMEBREW_FORBIDDEN_CASKS" = existing
test "$HOMEBREW_NO_CLEANUP_FORMULAE" = existing
echo "brew $*" >> "$HOME/calls"
`), 0700))
	for _, tool := range []string{"vp", "pass-cli", "codex"} {
		link := filepath.Join(home, "bin", tool)
		dest := filepath.Join(home, "Cellar", tool)
		must(t, os.MkdirAll(filepath.Dir(dest), 0700))
		must(t, os.Rename(link, dest))
		must(t, os.Symlink(dest, link))
		fails(t, Run([]string{"update", "--yes", tool}), "managed by Homebrew")
	}
	if _, err := os.Stat(filepath.Join(home, "calls")); !os.IsNotExist(err) {
		t.Fatal("updated a Homebrew executable")
	}
	must(t, Run([]string{"update", "--yes"}))
	calls, err := os.ReadFile(filepath.Join(home, "calls"))
	must(t, err)
	if !strings.Contains(string(calls), "brew upgrade --formula") || strings.Contains(string(calls), "vp upgrade") || strings.Contains(string(calls), "pass-cli update") || strings.Contains(string(calls), "codex update") {
		t.Fatal(string(calls))
	}
}

func TestCodexInstallerOutput(t *testing.T) {
	home := fakeTools(t)
	must(t, os.WriteFile(filepath.Join(home, "bin/codex"), []byte(`#!/bin/sh
echo '{"timestampMs":1797815697856,"processPid":58143,"stage":"installer_fetch","outcome":"succeeded","elapsedMs":369,"failure":null}' >&2
echo '{"stage":"installer_run","outcome":"succeeded","failure":null}'
if [ "$FAIL" = codex ]; then
  echo '{"stage":"installer_run","outcome":"failed","failure":"offline"}' >&2
  echo 'Warning: retry later'
  exit 1
fi
`), 0700))
	out, err := captureMaintenance(t, "update", "codex")
	must(t, err)
	if strings.TrimSpace(out) != "✓ codex (standalone)\n  ✓ Update complete" {
		t.Fatal(out)
	}
	out, err = captureMaintenance(t, "update", "codex", "-v")
	must(t, err)
	if !strings.Contains(out, "installer_fetch") || !strings.Contains(out, "installer_run") {
		t.Fatal(out)
	}
	t.Setenv("FAIL", "codex")
	out, err = captureMaintenance(t, "update", "codex")
	fails(t, err, "codex failed")
	if !strings.Contains(out, "offline") || !strings.Contains(out, "Warning: retry later") || strings.Contains(out, "succeeded") {
		t.Fatal(out)
	}
}

func TestUpdateCheckOutputAndScope(t *testing.T) {
	home := fakeTools(t)
	must(t, os.WriteFile(filepath.Join(home, "bin", "brew"), []byte(`#!/bin/sh
printf 'downloading 75%%\r\033[32mtool (1.0) < 2.0\033[0m\n'
`), 0700))
	out, err := captureMaintenance(t, "update", "formulae", "--check")
	must(t, err)
	if !strings.Contains(out, "formulae · tool (1.0) < 2.0") || strings.ContainsAny(out, "\x1b\r") || strings.Contains(out, "downloading") || strings.Contains(out, "brew outdated") {
		t.Fatal(out)
	}
	out, err = captureMaintenance(t, "update", "formulae", "-q")
	must(t, err)
	if strings.Contains(out, "✓ formulae") || strings.Contains(out, "cache cleanup") {
		t.Fatal(out)
	}
	fails(t, Run([]string{"update", "-q", "-v"}), "incompatible")
}

func TestSignedPackageRejectsUnverifiedDownload(t *testing.T) {
	home := fakeTools(t)
	must(t, os.WriteFile(filepath.Join(home, "bin", "container"), []byte("#!/bin/sh\necho 'container CLI version 1.2.3'\n"), 0700))
	mockDownloads(t, map[string]string{
		"https://api.github.com/repos/apple/container/releases/latest":                                     `{"tag_name":"v1.2.4","assets":[{"name":"container-1.2.4-installer-signed.pkg","digest":"sha256:invalid"}]}`,
		"https://github.com/apple/container/releases/download/v1.2.4/container-1.2.4-installer-signed.pkg": "unverified",
	})
	fails(t, Run([]string{"update", "container"}), "SHA-256")
	if _, err := os.Stat(filepath.Join(home, "Downloads", "container-1.2.4-installer-signed.pkg")); !os.IsNotExist(err) {
		t.Fatal("unverified package was saved")
	}
}
