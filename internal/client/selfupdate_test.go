package client

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Denihan-Systems/dotfiles/internal/protocol"
	"github.com/Denihan-Systems/dotfiles/server/routes"
)

const candidateScript = `#!/bin/sh
if [ "$1" = version ]; then echo 'dotfiles 9.0.0'; exit; fi
echo "resumed $DOTFILES_RESUMED_VERSION $*"
`

type releaseBundle struct {
	dir string
	raw []byte
}

func fixtureBundle(t *testing.T, c Config, latest, minimum string) *releaseBundle {
	t.Helper()
	dir := t.TempDir()
	m := manifest{Version: latest, Minimum: minimum, Hashes: map[string]string{}}
	for _, platform := range protocol.Platforms {
		m.Hashes[platform] = digest([]byte(candidateScript))
		must(t, os.WriteFile(filepath.Join(dir, "dotfiles-"+platform), []byte(candidateScript), 0600))
	}
	body, err := json.Marshal(m)
	must(t, err)
	signature, err := c.sshSignature(releaseNamespace, body, nil, true)
	must(t, err)
	raw, err := json.Marshal(envelope{Body: body, Signature: signature})
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, "release.json"), raw, 0600))
	return &releaseBundle{dir, raw}
}

func TestReleaseTrust(t *testing.T) {
	a, _, s := pair(t)
	a.Signing = testSigning(t)
	maintainer := a.Signing.PublicKey
	b := fixtureBundle(t, a.Config, version, "2.3.1")
	s.restart(t, b.dir)
	must(t, a.selfUpdate(false))
	_, err := a.verifyRelease([]byte(strings.Replace(string(b.raw), "2.3.1", "2.3.0", 1)))
	fails(t, err, "signature rejected")
	_, env, err := protocol.ParseRelease(b.raw)
	must(t, err)
	_, err = a.signature(env.Body, env.Signature, false)
	fails(t, err, "signature")
	a.Signing.Enabled = false
	fails(t, a.selfUpdate(true), "pinned")
	a.Signing.Enabled = true
	a.Signing = testSigning(t)
	fails(t, a.selfUpdate(true), "signature rejected")
	a.ReleasePublicKey = maintainer
	must(t, a.selfUpdate(true))
	a.Signing.Enabled = false
	must(t, a.selfUpdate(true))
	must(t, os.WriteFile(filepath.Join(b.dir, "dotfiles-linux-arm64"), []byte("modified"), 0600))
	_, err = routes.LoadBundle(b.dir)
	fails(t, err, "bad release artifact")
	for _, tc := range []struct {
		path, v string
		status  int
	}{
		{protocol.ReleaseRoute, "", 401}, {protocol.ReleaseRoute + "/1.0.0/linux-arm64", "test", 404},
		{protocol.ReleaseRoute + "/" + version + "/../release.json", "test", 404},
		{"/v1/0", "legacy", 204}, {"/v1/0", "2.2.9", 426}, {"/v1/0", "bogus", 426},
		{"/v1/0", "12.0.0", 204},
	} {
		r := httptest.NewRequest("GET", tc.path, nil)
		if tc.v != "" {
			r.Header.Set("Authorization", "Bearer "+a.token())
			if tc.v != "legacy" {
				r.Header.Set(protocol.ClientVersionHeader, tc.v)
			}
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("%+v returned %d", tc, w.Code)
		}
	}
}

func TestCLIPreflight(t *testing.T) {
	a, _, s := pair(t)
	a.Signing = testSigning(t)
	s.restart(t, fixtureBundle(t, a.Config, "9.0.0", "9.0.0").dir)
	put(t, a, zed, "unsynced")
	for _, o := range []Options{{Dry: true, Yes: true}, {SkipUpdate: true, Yes: true}, {Daemon: true, Yes: true}} {
		a.Options = o
		h := http.Header{}
		h.Set(protocol.LatestHeader, "9.0.0")
		h.Set(protocol.MinimumHeader, "9.0.0")
		fails(t, a.checkUpdate(h), "required")
	}
	prev := input
	defer func() { input = prev }()
	input = bufio.NewReader(strings.NewReader("n\n"))
	a.Options = Options{}
	fails(t, a.run(), "declined")
	if s.head() != 0 {
		t.Fatal("published before upgrade")
	}
	if _, err := os.Stat(a.statePath()); !os.IsNotExist(err) {
		t.Fatal("baseline changed")
	}
	a.Yes = true
	fails(t, a.run(), "only replaces")
	s.restart(t, fixtureBundle(t, a.Config, "9.0.0", "2.3.1").dir)
	a.Yes = false
	a.Confirm = func() bool { return true }
	input = bufio.NewReader(strings.NewReader("n\n"))
	must(t, a.run())
	if s.head() != 1 {
		t.Fatal("compatible sync did not proceed")
	}
	a.Yes = true
	a.SkipUpdate = true
	must(t, a.run())
	must(t, a.selfUpdate(true))
}

func TestCLIReplacement(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dotfiles")
	must(t, os.WriteFile(path, []byte("original"), 0755))
	old, err := os.Stat(path)
	must(t, err)
	data := []byte(candidateScript)
	hash := digest(data)
	fails(t, replaceCLI(path, old, data, "bad", "9.0.0", nil), "checksum")
	fails(t, replaceCLI(path, old, data, hash, "1.0.0", nil), "invalid upgrade")
	fails(t, replaceCLI(path, old, data, hash, "9.0.1", nil), "version check")
	fails(t, replaceCLI(path, old, data, hash, "9.0.0", func() error { return errors.New("simulated exec failure") }), "Restored")
	expect(t, Engine{Home: dir}, "dotfiles", "original")
	must(t, replaceCLI(path, old, data, hash, "9.0.0", nil))
	expect(t, Engine{Home: dir}, ".dotfiles-rollback", "original")
	expect(t, Engine{Home: dir}, "dotfiles", candidateScript)
	fails(t, replaceCLI(path, old, data, hash, "9.0.0", nil), "changed during")
}

// Exercise a real process replacement in a disposable HOME. No machine
// configuration, production service or GitHub credentials are involved.
func TestSyncResumesAfterUpgrade(t *testing.T) {
	a, _, s := pair(t)
	a.Signing = testSigning(t)
	s.restart(t, fixtureBundle(t, a.Config, "9.0.0", "9.0.0").dir)
	path := filepath.Join(a.Home, ".local/bin/dotfiles")
	must(t, os.MkdirAll(filepath.Dir(path), 0700))
	if out, err := exec.Command("go", "build", "-o", path, commandPath).CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	put(t, a, ".config/dotfiles/config.toml", fmt.Sprintf("endpoint = %q\nkey = %q\n[signing]\nenabled = true\npublic_key = %q\n", a.Endpoint, a.Key, a.Signing.PublicKey))
	run := func(answer string, args ...string) string {
		t.Helper()
		cmd := exec.Command(path, args...)
		cmd.Env = append(os.Environ(), "HOME="+a.Home)
		cmd.Stdin = strings.NewReader(answer)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		return string(out)
	}
	if out := run("", "self-update", "--check"); strings.Contains(out, "Downloading") {
		t.Fatal(out)
	}
	out := run("yes\n", "sync", "--sync-config", "--manual-packages")
	if !strings.Contains(out, "Downloading dotfiles 9.0.0") || !strings.Contains(out, "Verifying checksum") || strings.ContainsAny(out, "\r\033") {
		t.Fatal(out)
	}
	if !strings.Contains(out, "resumed 9.0.0 sync --sync-config --manual-packages") || s.head() != 0 {
		t.Fatal(out)
	}
	backup := filepath.Join(filepath.Dir(path), ".dotfiles-rollback")
	outcome, err := exec.Command(backup, "version").Output()
	must(t, err)
	if strings.TrimSpace(string(outcome)) != "dotfiles "+version {
		t.Fatal("invalid backup")
	}
	must(t, os.Rename(backup, path))
	cfg := filepath.Join(a.Home, ".config/dotfiles/config.toml")
	original, err := os.ReadFile(cfg)
	must(t, err)
	// A second installation uses a separately hosted release without
	// relying on store headers, credentials or downloads.
	s.restart(t, "")
	bundle := fixtureBundle(t, a.Config, "9.0.0", "2.3.1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("unexpected store credential")
		}
		switch r.URL.Path {
		case protocol.ReleaseRoute:
			w.Write(bundle.raw)
		case protocol.ReleaseRoute + "/9.0.0/" + runtime.GOOS + "-" + runtime.GOARCH:
			w.Write([]byte(candidateScript))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	extra := fmt.Sprintf("future_option = true\nrelease_endpoint = %q\n", server.URL)
	must(t, os.WriteFile(cfg, append([]byte(extra), original...), 0600))
	_, err = loadConfig(cfg)
	fails(t, err, "unknown config field")
	if out := run("", "self-update", "--yes"); !strings.Contains(out, "Downloaded ") || strings.ContainsAny(out, "\r\033") {
		t.Fatal(out)
	}
	expect(t, a, ".local/bin/dotfiles", candidateScript)
}

func TestReleaseEndpoint(t *testing.T) {
	a, _, s := pair(t)
	a.Signing = testSigning(t)
	bundle := fixtureBundle(t, a.Config, "8.0.0", "2.3.1")
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("sent store token to release server")
		}
		switch r.URL.Path {
		case protocol.ReleaseRoute:
			w.Write(bundle.raw)
		case protocol.ReleaseRoute + "/8.0.0/linux-arm64":
			w.Write([]byte(candidateScript))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mirror.Close()
	a.ReleaseEndpoint = mirror.URL
	must(t, a.validate())
	must(t, a.selfUpdate(true))
	data, err := a.releaseFile("/8.0.0/linux-arm64", protocol.BinaryLimit, "")
	must(t, err)
	if string(data) != candidateScript {
		t.Fatal("wrong binary")
	}
	// A store without release headers still checks the configured origin.
	fails(t, a.run(), "only replaces")
	if s.head() != 0 {
		t.Fatal("wrote before upgrade")
	}
	a.SkipUpdate = true
	put(t, a, zed, "local")
	must(t, a.run())
	a.SkipUpdate = false
	s.restart(t, fixtureBundle(t, a.Config, "9.0.0", "8.1.0").dir)
	fails(t, a.run(), "store requires CLI 8.1.0")
	a.ReleaseEndpoint = a.Endpoint
	must(t, a.selfUpdate(true))
	a.ReleaseEndpoint = mirror.URL
	mirror.Close()
	if a.selfUpdate(true) == nil {
		t.Fatal("fell back to store")
	}
	if a.run() == nil {
		t.Fatal("bypassed store minimum")
	}
}

func TestReleaseEndpointValidation(t *testing.T) {
	c := Config{Endpoint: "https://store.example.org", Key: generateKey()}
	for _, bad := range []string{"http://other.example", "https://user@other.example", "https://example.org/", "https://example.org?x", "https://example.org#fragment", "//example.org"} {
		c.ReleaseEndpoint = bad
		fails(t, c.validate(), "release_endpoint")
	}
	c.ReleaseEndpoint = "https://updates.example.org"
	must(t, c.validate())
	raw, err := json.Marshal(c.rules())
	must(t, err)
	if strings.Contains(string(raw), "updates.example.org") || strings.Contains(string(raw), "JSONSettings") {
		t.Fatal(string(raw))
	}
}
