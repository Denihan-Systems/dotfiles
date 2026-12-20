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
	must(t, os.WriteFile(cfg, append([]byte("future_option = true\n"), original...), 0600))
	_, err = loadConfig(cfg)
	fails(t, err, "unknown config field")
	if out := run("", "self-update", "--yes"); !strings.Contains(out, "Downloaded ") || strings.ContainsAny(out, "\r\033") {
		t.Fatal(out)
	}
	expect(t, a, ".local/bin/dotfiles", candidateScript)
}
