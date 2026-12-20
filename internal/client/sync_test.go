package client

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func fails(t *testing.T, e error, match string) {
	t.Helper()
	if e == nil || !strings.Contains(e.Error(), match) {
		t.Fatalf("wanted %q, got %v", match, e)
	}
}
func put(t *testing.T, e Engine, p, v string) {
	path := filepath.Join(e.Home, p)
	must(t, os.MkdirAll(filepath.Dir(path), 0700))
	must(t, os.WriteFile(path, []byte(v), 0600))
}
func expect(t *testing.T, e Engine, p, v string) {
	b, err := os.ReadFile(filepath.Join(e.Home, p))
	must(t, err)
	if string(b) != v {
		t.Fatalf("%s = %q, want %q", p, b, v)
	}
}

const zed = ".config/zed/settings.json"

func pair(t *testing.T) (Engine, Engine, *testStore) {
	c := Config{Key: generateKey(), Files: []string{zed, ".zshrc"}, Discover: true}
	s := &testStore{dir: t.TempDir(), auth: digest([]byte(c.token()))}
	s.restart(t, "")
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	c.Endpoint = srv.URL
	a := Engine{Home: t.TempDir(), Config: c, Options: Options{Yes: true}, Say: func(string, ...any) {}}
	b := a
	b.Home = t.TempDir()
	return a, b, s
}
func TestTwoHomes(t *testing.T) {
	a, b, s := pair(t)
	put(t, a, zed, "// hi\n{\"size\":14,}\n")
	put(t, a, ".zshrc", "v1")
	a.Dry = true
	must(t, a.run())
	if _, err := os.Stat(a.statePath()); !os.IsNotExist(err) || s.head() != 0 {
		t.Fatal("dry run mutated state")
	}
	a.Dry = false
	must(t, a.run())
	must(t, b.run())
	put(t, a, zed, "// hi\n{}\n")
	put(t, b, ".zshrc", "v2")
	must(t, b.run())
	must(t, a.run())
	must(t, b.run())
	must(t, a.run())
	expect(t, b, zed, "// hi\n{}\n")
	expect(t, a, ".zshrc", "v2")
	if s.head() != 3 {
		t.Fatal(s.head())
	}
	put(t, a, zed, "a")
	put(t, b, zed, "b")
	must(t, a.run())
	fails(t, b.run(), "conflict")
	expect(t, b, zed, "b")
	b.Resolve = map[string]string{zed: "local"}
	must(t, b.run())
	must(t, a.run())
	expect(t, a, zed, "b")
	must(t, os.Remove(filepath.Join(a.Home, zed)))
	fails(t, a.run(), "missing")
	a.Restore = "latest"
	must(t, a.run())
	expect(t, a, zed, "b")
	a.Restore = "1"
	must(t, a.run())
	expect(t, a, ".zshrc", "v1")
	if s.head() != 5 {
		t.Fatal("restore published")
	}
}
func TestFirstPull(t *testing.T) {
	a, b, _ := pair(t)
	put(t, a, zed, "cloud")
	put(t, a, ".zshrc", "original")
	must(t, a.run())
	put(t, b, zed, "keep")
	b.Pull = true
	fails(t, b.run(), "preexisting")
	expect(t, b, zed, "keep")
	if _, err := os.Stat(filepath.Join(b.Home, ".zshrc")); !os.IsNotExist(err) {
		t.Fatal("partial apply")
	}
	put(t, b, zed, "cloud")
	must(t, b.run())
	must(t, b.run())
	put(t, b, zed, "local")
	must(t, b.run())
	expect(t, b, zed, "local")
}
func TestRejectUnsafe(t *testing.T) {
	a, _, _ := pair(t)
	for _, p := range []string{"../a", "/a", "a/../b", ".config/gh/hosts.yml", ".config/op/plugins/gh.json", ".config/dotfiles/config.toml", ".ssh/id_ed25519", ".env", ".codex/config.toml"} {
		if validPath(p) {
			t.Errorf("accepted %s", p)
		}
	}
	for _, v := range []string{"token = abcdef", "-----BEGIN OPENSSH PRIVATE KEY-----", "\x00", strings.Repeat("a", 1<<20+1)} {
		put(t, a, zed, v)
		if err := a.run(); err == nil || strings.Contains(err.Error(), "abcdef") {
			t.Fatal("unsafe capture")
		}
	}
	must(t, os.Remove(filepath.Join(a.Home, zed)))
	must(t, os.Symlink("/etc/passwd", filepath.Join(a.Home, zed)))
	fails(t, a.run(), "linked")
	must(t, os.RemoveAll(filepath.Join(a.Home, ".config/zed")))
	must(t, os.Symlink(t.TempDir(), filepath.Join(a.Home, ".config/zed")))
	fails(t, a.run(), "parent")
}
func TestCancelAndRace(t *testing.T) {
	a, b, s := pair(t)
	put(t, a, zed, "one")
	a.Yes = false
	a.Confirm = func() bool { return false }
	fails(t, a.run(), "cancelled")
	a.Confirm = func() bool { put(t, a, zed, "two"); return true }
	fails(t, a.run(), "changed during")
	if s.head() != 0 {
		t.Fatal("published after edit")
	}
	a.Yes = true
	must(t, a.run())
	must(t, b.run())
	put(t, a, zed, "three")
	must(t, a.run())
	b.Yes = false
	b.Confirm = func() bool { put(t, b, zed, "unsaved"); return true }
	fails(t, b.run(), "changed during")
	expect(t, b, zed, "unsaved")
	b.Yes = true
	must(t, os.WriteFile(b.statePath(), []byte("{"), 0600))
	fails(t, b.run(), "invalid baseline")
}
func TestDiscoveryAndDaemon(t *testing.T) {
	a, b, _ := pair(t)
	put(t, a, zed, "a")
	put(t, a, ".zshrc", "a")
	var out strings.Builder
	a.Say = func(f string, v ...any) { fmt.Fprintf(&out, f, v...) }
	must(t, a.run())
	must(t, b.run())
	put(t, a, ".config/foo/settings", "token=private")
	put(t, a, ".config/herdr-app/mods/plugin/file.js", "ignored")
	put(t, a, ".config/herdr-app/icons/icon.png", "ignored")
	put(t, a, ".config/zed/settings.json.bak", "ignored")
	put(t, a, ".config/vite-plus/env.fish", "ignored")
	put(t, a, ".config/raycast/extensions/plugin/file.js", "ignored")
	put(t, a, ".config/raycast/node-compile-cache/hash", "ignored")
	must(t, a.run())
	must(t, a.run())
	if strings.Count(out.String(), "New file") != 1 || strings.Contains(out.String(), "private") {
		t.Fatal(out.String())
	}
	a.Daemon = true
	a.Push = true
	a.Review = []string{".zshrc"}
	put(t, a, zed, "new")
	must(t, a.run())
	must(t, b.run())
	expect(t, b, zed, "new")
	put(t, a, ".zshrc", "run")
	fails(t, a.run(), "review")
}
func TestStorage(t *testing.T) {
	a, _, s := pair(t)
	put(t, a, zed, "rare plaintext")
	must(t, a.run())
	b, err := os.ReadFile(filepath.Join(s.dir, "1.sealed"))
	must(t, err)
	if strings.Contains(string(b), "rare plaintext") {
		t.Fatal("plaintext on server")
	}
	_, err = a.request(1, b)
	fails(t, err, "head changed")
	b[0] ^= 1
	_, err = a.open(b)
	fails(t, err, "authenticate")
	s.restart(t, "")
	_, _, err = a.get(1)
	must(t, err)
	r := httptest.NewRecorder()
	s.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/v1/0", nil))
	if r.Code != 401 {
		t.Fatal("missing auth")
	}
	must(t, os.Remove(filepath.Join(s.dir, "1.sealed")))
	s.restart(t, "")
	fails(t, a.run(), "rolled back")
}
func TestKeys(t *testing.T) {
	a, b, _ := pair(t)
	a.Settings = map[string][]string{"example.conf": {"a", "b"}}
	b.Settings = a.Settings
	put(t, a, "example.conf", "a = 5\nb = 2\nunmanaged = 99\n")
	must(t, a.run())
	must(t, b.run())
	expect(t, b, "example.conf", "a = 5\nb = 2\n")
	put(t, b, "example.conf", "# hi\na = 5\nb = 3\n")
	put(t, a, "example.conf", "a = 6\nb = 2\n")
	must(t, a.run())
	must(t, b.run())
	expect(t, b, "example.conf", "# hi\na = 6\nb = 3\n")
}
func TestDirection(t *testing.T) {
	base := digest([]byte("old"))
	for _, c := range []struct{ l, r, want string }{{"old", "new", "incoming"}, {"new", "old", "outgoing"}, {"new", "new", "equal"}, {"x", "y", "conflict"}, {"", "old", "missing"}, {"old", "", "removed"}} {
		if d := direction(base, c.l, c.l != "", c.r, c.r != ""); d != c.want {
			t.Errorf("%v → %s", c, d)
		}
	}
}
func TestClientHasNoServer(t *testing.T) {
	fails(t, Run([]string{"serve"}), "unknown command")
}
func TestStagedDiscovery(t *testing.T) {
	a, b, _ := pair(t)
	put(t, a, zed, "first")
	must(t, a.run())
	b.Pull = true
	var out strings.Builder
	b.Say = func(f string, args ...any) { fmt.Fprintf(&out, f, args...) }
	must(t, b.run())
	put(t, b, ".config/herdr-app/settings.json", "preexisting")
	must(t, b.run())
	b.Pull = false
	put(t, b, ".config/herdr-app/keys.json", "new")
	must(t, b.run())
	if strings.Count(out.String(), "New file") != 1 || !strings.Contains(out.String(), "keys.json") {
		t.Fatal(out.String())
	}
}

func TestUntracking(t *testing.T) {
	a, b, s := pair(t)
	a.Settings = map[string][]string{"example.conf": {"key"}}
	put(t, a, "example.conf", "key = value\n")
	put(t, a, zed, "initial")
	put(t, a, ".zshrc", "keep")
	must(t, a.run())
	a.Files = []string{zed}
	a.Settings = nil
	a.Drop = true
	a.Dry = true
	must(t, a.run())
	if s.head() != 1 {
		t.Fatal("dry-run published")
	}
	a.Drop = false
	a.Dry = false
	must(t, a.run())
	if s.head() != 1 {
		t.Fatal("normal sync removed untracked entries")
	}
	a.Drop = true
	must(t, a.run())
	must(t, a.run())
	latest, _, err := a.get(0)
	must(t, err)
	if latest.Number != 2 || len(latest.Files) != 1 || latest.Files[zed] != "initial" {
		t.Fatalf("unexpected snapshot %+v", latest)
	}
	original, _, err := a.get(1)
	must(t, err)
	if original.Files[".zshrc"] != "keep" {
		t.Fatal("rewrote history")
	}
	expect(t, a, ".zshrc", "keep")
	expect(t, a, "example.conf", "key = value\n")
	b.Files = a.Files
	must(t, b.run())
	must(t, b.run())
	expect(t, b, zed, "initial")
	if _, err = os.Stat(filepath.Join(b.Home, ".zshrc")); !os.IsNotExist(err) {
		t.Fatal("restored untracked file")
	}
}
func TestUntrackingConcurrentChange(t *testing.T) {
	a, b, _ := pair(t)
	put(t, a, ".zshrc", "1")
	must(t, a.run())
	must(t, b.run())
	a.Files = []string{zed}
	a.Drop = true
	put(t, b, ".zshrc", "2")
	must(t, b.run())
	fails(t, a.run(), "unseen changes")
}
func TestDiscoverySkipsGeneratedLocks(t *testing.T) {
	a, _, _ := pair(t)
	put(t, a, zed, "1")
	must(t, a.run())
	var out strings.Builder
	a.Say = func(f string, args ...any) { fmt.Fprintf(&out, f, args...) }
	put(t, a, ".config/mise/mise.lock", "new")
	put(t, a, ".config/mise/locks/npm-cli/package.json", "{}")
	put(t, a, ".config/example.ini", "new")
	must(t, a.run())
	must(t, a.run())
	if strings.Contains(out.String(), "mise/") || strings.Count(out.String(), "example.ini") != 1 {
		t.Fatal(out.String())
	}
}

func TestIdleDaemonSkipsRemote(t *testing.T) {
	a, _, _ := pair(t)
	put(t, a, zed, "unchanged")
	must(t, a.run())
	a.Daemon = true
	a.Push = true
	a.Endpoint = "invalid://offline"
	must(t, a.run())
	put(t, a, zed, "changed")
	fails(t, a.run(), "unsupported protocol")
}
