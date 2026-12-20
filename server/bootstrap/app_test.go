package bootstrap

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"

	"github.com/Denihan-Systems/dotfiles/internal/protocol"
)

const (
	alice = "alice@example.test"
	bob   = "bob@example.test"
)

func enrollment(login, token string, quota int) string {
	return fmt.Sprintf(`{"login":%q,"auth_sha256":%q,"quota_bytes":%d}`, login, protocol.Digest([]byte(token)), quota)
}

func boot(t *testing.T, dir, users, legacy string) http.Handler {
	t.Helper()
	opts, err := Options(config.NewEnv(map[string]string{
		"APP_ENV":              "production",
		"APP_URL":              "https://files.example.ts.net",
		"DOTFILES_DATA":        dir,
		"DOTFILES_USERS":       users,
		"DOTFILES_AUTH_SHA256": legacy,
	}))
	if err != nil {
		t.Fatal(err)
	}
	opts.Logger = slog.New(slog.DiscardHandler)
	app, err := laravel.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	return app
}

func request(method, path, login, token string, body []byte) *http.Request {
	r := httptest.NewRequest(method, "https://files.example.ts.net"+path, bytes.NewReader(body))
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("Tailscale-User-Login", login)
	r.Header.Set("Authorization", "Bearer "+token)
	return r
}

func check(t *testing.T, app http.Handler, r *http.Request, want int) []byte {
	t.Helper()
	w := httptest.NewRecorder()
	app.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s got %d, want %d", r.Method, r.URL.Path, w.Code, want)
	}
	if strings.HasPrefix(r.URL.Path, "/v1/") && w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("cacheable response")
	}
	return w.Body.Bytes()
}

func TestTailnetIsolation(t *testing.T) {
	dir := t.TempDir()
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	users := "[" + enrollment(alice, a, 0) + "," + enrollment(bob, b, 4096) + "]"
	app := boot(t, dir, users, "")
	check(t, app, request("GET", "/up", "", "", nil), 200)
	for _, path := range []string{"/v1/0", "/v1/1", "/v1/release", "/v1/release/2.4.2/linux-arm64"} {
		for _, tc := range []struct{ name, token string }{{alice, b}, {bob, a}, {"", a}, {"unregistered", b}, {alice, ""}} {
			check(t, app, request("GET", path, tc.name, tc.token, nil), 401)
		}
	}
	for _, key := range []string{"Tailscale-User-Login", "Authorization"} {
		r := request("GET", "/v1/0", alice, a, nil)
		r.Header.Add(key, r.Header.Get(key))
		check(t, app, r, 401)
		r.Header.Del(key)
		check(t, app, r, 401)
	}
	r := request("GET", "/v1/0", alice, a, nil)
	r.RemoteAddr = "100.64.0.1:12345"
	r.Header.Set("X-Forwarded-For", "127.0.0.1")
	check(t, app, r, 401)
	first := bytes.Repeat([]byte("A"), 28)
	second := bytes.Repeat([]byte("B"), 28)
	check(t, app, request("PUT", "/v1/1", bob, a, first), 401)
	check(t, app, request("PUT", "/v1/1", alice, a, first), 204)
	check(t, app, request("GET", "/v1/0", bob, b, nil), 204)
	check(t, app, request("GET", "/v1/1", bob, b, nil), 404)
	check(t, app, request("PUT", "/v1/1", bob, b, second), 204)
	check(t, app, request("PUT", "/v1/1", alice, a, second), 409)
	check(t, app, request("PUT", "/v1/3", alice, a, second), 409)
	app = boot(t, dir, users, "")
	check(t, app, request("PUT", "/v1/2", bob, b, second), 507)
	check(t, app, request("PUT", "/v1/2", alice, a, first), 204)
	for _, tc := range []struct {
		name, token string
		want        []byte
	}{{alice, a, first}, {bob, b, second}} {
		for _, path := range []string{"/v1/0", "/v1/1?login=alice@example.test"} {
			got := check(t, app, request("GET", path, tc.name, tc.token, nil), 200)
			if !bytes.Equal(got, tc.want) {
				t.Fatal("history crossed accounts")
			}
		}
	}
	app = boot(t, dir, "["+enrollment(alice, a, 0)+"]", "")
	check(t, app, request("GET", "/v1/0", bob, b, nil), 401)
}

func TestLegacyMigration(t *testing.T) {
	dir := t.TempDir()
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	legacy := protocol.Digest([]byte(a))
	users := "[" + enrollment(bob, b, 0) + "," + enrollment(alice, a, 0) + "]"
	old := bytes.Repeat([]byte{42}, 32)
	if err := os.WriteFile(filepath.Join(dir, "1.sealed"), old, 0600); err != nil {
		t.Fatal(err)
	}
	app := boot(t, dir, users, legacy)
	if got := check(t, app, request("GET", "/v1/0", alice, a, nil), 200); !bytes.Equal(got, old) {
		t.Fatal("missing owner history")
	}
	check(t, app, request("GET", "/v1/0", bob, b, nil), 204)
	check(t, app, request("PUT", "/v1/2", alice, a, old), 204)
	if _, err := os.Stat(filepath.Join(dir, "2.sealed")); err != nil {
		t.Fatal(err)
	}
	app = boot(t, dir, "["+enrollment(bob, b, 0)+"]", legacy)
	check(t, app, request("GET", "/v1/0", alice, a, nil), 401)
	check(t, app, request("GET", "/v1/1", bob, b, nil), 404)
}

func TestUploadBounds(t *testing.T) {
	a := strings.Repeat("a", 64)
	app := boot(t, t.TempDir(), "["+enrollment(alice, a, 0)+"]", "")
	data := make([]byte, protocol.SnapshotLimit+1)
	for _, id := range []string{"01", "-1", "+1", "abc"} {
		check(t, app, request("PUT", "/v1/"+id, alice, a, data[:28]), 404)
	}
	check(t, app, request("PUT", "/v1/1", alice, a, data[:27]), 400)
	check(t, app, request("PUT", "/v1/1", alice, a, data), 400)
	check(t, app, request("PUT", "/v1/1", alice, a, data[:protocol.SnapshotLimit]), 204)
	got := check(t, app, request("GET", "/v1/0", alice, a, nil), 200)
	if len(got) != protocol.SnapshotLimit {
		t.Fatal("snapshot truncated")
	}
}

func TestRejectPublicListener(t *testing.T) {
	_, err := Options(config.NewEnv(map[string]string{"SERVER_HOST": "0.0.0.0"}))
	if err == nil || !strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatal(err)
	}
}
