package client

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type mockVendor func(*http.Request) (*http.Response, error)

func (f mockVendor) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func mockDownload(t *testing.T, url, body string) {
	mockDownloads(t, map[string]string{url: body})
}

func mockDownloads(t *testing.T, responses map[string]string) {
	t.Helper()
	old := releaseClient
	t.Cleanup(func() { releaseClient = old })
	releaseClient = &http.Client{Transport: mockVendor(func(req *http.Request) (*http.Response, error) {
		body, ok := responses[req.URL.String()]
		if !ok {
			t.Fatalf("unexpected URL %s", req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
}

func TestViteMigration(t *testing.T) {
	a, _, s := brewPair(t)
	a.Standalone = map[string]string{"vite-plus": "vp"}
	put(t, a, "taps", "voidzero-dev/vite-plus\n")
	put(t, a, "formula", "tree-sitter-cli\nvoidzero-dev/vite-plus/vp\n")
	put(t, a, "bin/vp", "#!/bin/sh\nexit 7\n")
	must(t, os.Chmod(filepath.Join(a.Home, "bin/vp"), 0755))
	var out strings.Builder
	a.Say = func(f string, args ...any) { fmt.Fprintf(&out, f, args...) }
	a.Dry = true
	must(t, a.run())
	if !strings.Contains(out.String(), "Install standalone vite-plus") || !strings.Contains(out.String(), "before removing Homebrew") {
		t.Fatal(out.String())
	}
	a.Dry = false
	mockDownload(t, "https://vite.plus", "not the pinned vendor script")
	fails(t, a.run(), "checksum mismatch")
	if _, err := os.Stat(filepath.Join(a.Home, "calls")); !os.IsNotExist(err) {
		t.Fatal("removed a working package")
	}
	dest := bundled.byLabel["vite-plus"].Path
	put(t, a, dest, `#!/bin/sh
echo "$@" >> "$HOME/checks"
if [ "$1" = --version ]; then echo 'vp v1.11.0'; fi
`)
	must(t, os.Chmod(filepath.Join(a.Home, dest), 0755))
	must(t, a.run())
	must(t, a.run())
	expect(t, a, "checks", "--version\nenv setup --refresh\nenv install lts\nenv install bun@latest\n")
	expect(t, a, "calls", "uninstall --formula voidzero-dev/vite-plus/vp\nuntap voidzero-dev/vite-plus\n")
	if s.head() != 1 {
		t.Fatal("published the legacy formula")
	}
}

func TestCustomMigration(t *testing.T) {
	a, _, store := brewPair(t)
	a.Standalone = map[string]string{"example": "demo"}
	body := "#!/bin/sh\necho 'hello'\n"
	x := Installer{Command: "demo", URL: "https://example.org/demo", SHA256: digest([]byte(body)), Brew: []string{"formula user/tap/demo"}}
	a.Installers = map[string]Installer{"example": x}
	put(t, a, "formula", "tree-sitter-cli\nuser/tap/demo\n")
	mockDownload(t, x.URL, body)
	must(t, a.standalone(false))
	if _, err := os.Stat(filepath.Join(a.Home, ".local/bin/demo")); !os.IsNotExist(err) {
		t.Fatal("preview wrote files")
	}
	must(t, a.standalone(true))
	expect(t, a, ".local/bin/demo", body)
	expect(t, a, "calls", "uninstall --formula user/tap/demo\n")
	must(t, a.run())
	if store.head() != 1 {
		t.Fatal("unexpected upload")
	}
	x.URL = "http://example.org"
	a.Installers["example"] = x
	fails(t, a.validate(), "HTTPS")
}

func TestProviderClaims(t *testing.T) {
	a, _, _ := brewPair(t)
	a.Standalone = map[string]string{"proton-pass-cli": "pass-cli", "laravel": "laravel", "mise": "mise"}
	have := packagesSet{"formula protonpass/tap/pass-cli": true, "formula laravel/tap/laravel-cli": true, "formula mise": true, "cask proton-pass": true}
	plan, err := a.migrations(have, false, false)
	must(t, err)
	if len(plan) != 3 {
		t.Fatal(plan)
	}
	for _, m := range plan {
		if !m.install || len(m.remove) != 1 || !strings.HasPrefix(m.remove[0], "formula ") {
			t.Fatalf("unsafe plan %+v", m)
		}
	}
	a.Manual = true
	must(t, a.run())
}

func TestStandaloneRejectsBrewLink(t *testing.T) {
	a, _, _ := brewPair(t)
	a.Standalone = map[string]string{"mise": "mise"}
	put(t, a, "Cellar/mise/bin/mise", "#!/bin/sh\necho mise\n")
	must(t, os.MkdirAll(filepath.Join(a.Home, ".local/bin"), 0700))
	must(t, os.Symlink(filepath.Join(a.Home, "Cellar/mise/bin/mise"), filepath.Join(a.Home, ".local/bin/mise")))
	fails(t, a.run(), "outside the standalone")
}

func TestPassAsset(t *testing.T) {
	hash := digest([]byte("test"))
	manifest := bundled.byLabel["proton-pass-cli"].Manifest
	url := "https://proton.me/download/pass-cli/2.8.2/pass-cli-macos-aarch64"
	raw := fmt.Sprintf(`{"formatVersion":1,"passCliVersions":{"version":"2.8.2","urls":{"macos":{"aarch64":{"url":%q,"hash":%q}}}}}`, url, hash)
	got, sha, err := manifest.resolve([]byte(raw), "darwin", "arm64")
	must(t, err)
	if got != url || sha != hash {
		t.Fatal(got, sha)
	}
	if _, _, err = manifest.resolve([]byte(raw), "darwin", "unknown"); err == nil {
		t.Fatal("unsupported platform accepted")
	}
	for _, bad := range []string{strings.Replace(raw, "proton.me", "other.org", 1), strings.Replace(raw, hash, "", 1), strings.Replace(raw, "2.8.2", "2.8.3", 1), "{}"} {
		if _, _, err = manifest.resolve([]byte(bad), "darwin", "arm64"); err == nil {
			t.Fatal("invalid asset accepted")
		}
	}
}

func TestFailedReplacementKeepsBrew(t *testing.T) {
	a, _, _ := brewPair(t)
	a.Standalone = map[string]string{"laravel": "laravel"}
	put(t, a, "formula", "tree-sitter-cli\nlaravel-cli\n")
	dest := bundled.byLabel["laravel"].Path
	put(t, a, dest, "#!/bin/sh\necho 'other tool'\n")
	must(t, os.Chmod(filepath.Join(a.Home, dest), 0755))
	fails(t, a.run(), "Homebrew kept")
	expect(t, a, "formula", "tree-sitter-cli\nlaravel-cli\n")
	fails(t, a.packages([]string{"add", "formula", "laravel-cli"}), "managed as standalone")
	if _, err := os.Stat(filepath.Join(a.Home, "calls")); !os.IsNotExist(err) {
		t.Fatal("brew called before verification")
	}
}

func TestStaleManifestConverges(t *testing.T) {
	a, _, s := brewPair(t)
	a.Standalone = map[string]string{"proton-pass-cli": "pass-cli"}
	put(t, a, "formula", "tree-sitter-cli\nprotonpass/tap/pass-cli\n")
	put(t, a, software, "Formula=['tree-sitter-cli','protonpass/tap/pass-cli']\nCask=[]\n")
	dest := bundled.byLabel["proton-pass-cli"].Path
	put(t, a, dest, "#!/bin/sh\necho 'Proton Pass CLI 2.8.2'\n")
	must(t, os.Chmod(filepath.Join(a.Home, dest), 0755))
	must(t, a.run())
	must(t, a.run())
	expect(t, a, "calls", "uninstall --formula protonpass/tap/pass-cli\n")
	head, _, err := a.get(0)
	must(t, err)
	if strings.Contains(head.Files[software], "pass-cli") || s.head() != 2 {
		t.Fatal("stale provider survived")
	}
}
func TestBrewLinkRollback(t *testing.T) {
	a, _, _ := brewPair(t)
	a.Standalone = map[string]string{"demo": "demo"}
	body := "#!/bin/sh\necho 'demo 1'\n"
	x := Installer{Command: "demo", URL: "https://example.org/demo", SHA256: digest([]byte(body)), Brew: []string{"formula demo"}}
	a.Installers = map[string]Installer{"demo": x}
	put(t, a, "formula", "tree-sitter-cli\ndemo\n")
	old := filepath.Join(a.Home, "Cellar/demo/1/bin/demo")
	put(t, a, "Cellar/demo/1/bin/demo", "previous")
	dest := filepath.Join(a.Home, ".local/bin/demo")
	must(t, os.MkdirAll(filepath.Dir(dest), 0700))
	must(t, os.Symlink(old, dest))
	mockDownload(t, x.URL, "tampered")
	fails(t, a.run(), "checksum mismatch")
	link, err := os.Readlink(dest)
	must(t, err)
	if link != old {
		t.Fatal("did not restore link")
	}
	mockDownload(t, x.URL, body)
	must(t, a.run())
	expect(t, a, ".local/bin/demo", body)
	expect(t, a, "Cellar/demo/1/bin/demo", "previous")
	expect(t, a, "calls", "uninstall --formula demo\n")
}

func TestRemovedHomebrewTargets(t *testing.T) {
	for label, link := range map[string]string{
		"vite-plus":       "/opt/homebrew/bin/vp",
		"proton-pass-cli": "/usr/local/opt/proton-pass-cli/bin/pass-cli",
		"laravel":         "/home/linuxbrew/.linuxbrew/Cellar/laravel-cli/1.0.1/bin/laravel",
		"mise":            "/opt/homebrew/bin/mise",
	} {
		m := migration{spec: bundled.byLabel[label]}
		if !m.missingBrewTarget(link) {
			t.Fatal(link)
		}
	}
	m := migration{spec: bundled.byLabel["vite-plus"]}
	for _, link := range []string{"/tmp/opt/homebrew/bin/vp", "/opt/homebrew/bin/vpx", "/opt/homebrew/Cellar/other/1/bin/vp", "/opt/homebrew/opt/random/bin/vp", "/usr/local/share/vp"} {
		if m.missingBrewTarget(link) {
			t.Fatal(link)
		}
	}
	fails(t, Run([]string{"sync", "pull"}), "dotfiles pull")
}

func TestNeoDanglingViteLinks(t *testing.T) {
	a, _, store := brewPair(t)
	a.Standalone = map[string]string{"vite-plus": "vp"}
	dest := bundled.byLabel["vite-plus"].Path
	bin := filepath.Join(a.Home, filepath.Dir(dest))
	must(t, os.MkdirAll(bin, 0700))
	link := "/opt/homebrew/Cellar/vp/0.0.0-test-missing/libexec/vp"
	for _, name := range []string{"vp", "node", "bun", "unrelated"} {
		must(t, os.Symlink(link, filepath.Join(bin, name)))
	}
	must(t, os.Symlink("/tmp/other-vendor/vp", filepath.Join(bin, "npm")))
	checkLink := func(name, expected string) {
		t.Helper()
		got, err := os.Readlink(filepath.Join(bin, name))
		must(t, err)
		if got != expected {
			t.Fatalf("%s = %s", name, got)
		}
	}
	a.Dry = true
	must(t, a.run())
	checkLink("vp", link)
	a.Dry = false
	mockDownload(t, "https://vite.plus", "changed installer")
	fails(t, a.run(), "checksum mismatch")
	checkLink("vp", link)
	checkLink("node", link)
	// The real installer may repair vp but leave old package-manager shims behind.
	must(t, os.Remove(filepath.Join(bin, "vp")))
	put(t, a, dest, `#!/bin/sh
set -eu
if [ "$1" = --version ]; then echo 'vp v1.11.1'; exit; fi
if [ "$2" = setup ]; then
  test ! -f "$HOME/fail"
  for tool in node bun; do /bin/ln -s "$0" "${0%/*}/$tool"; done
fi
`)
	must(t, os.Chmod(filepath.Join(bin, "vp"), 0755))
	put(t, a, "fail", "")
	fails(t, a.run(), "shim repair failed")
	checkLink("bun", link)
	checkLink("node", link)
	must(t, os.Remove(filepath.Join(a.Home, "fail")))
	must(t, a.run())
	must(t, a.run())
	checkLink("node", filepath.Join(bin, "vp"))
	checkLink("bun", filepath.Join(bin, "vp"))
	checkLink("unrelated", link)
	checkLink("npm", "/tmp/other-vendor/vp")
	if store.head() != 1 {
		t.Fatal("published local repair")
	}
	if _, err := os.Stat(filepath.Join(a.Home, "calls")); !os.IsNotExist(err) {
		t.Fatal("unexpected Homebrew changes")
	}
}
