package client

import (
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"

	"github.com/Denihan-Systems/dotfiles/server/bootstrap"
)

// A loopback proxy like Serve. The CLI itself never sends identity headers.
type testStore struct {
	dir, auth string
	mu        sync.RWMutex
	app       *laravel.App
}

func (s *testStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("Tailscale-User-Login", "owner@example.test")
	s.app.ServeHTTP(w, r)
}

func (s *testStore) restart(t *testing.T, releases string) {
	t.Helper()
	opts, err := bootstrap.Options(config.NewEnv(map[string]string{
		"APP_ENV":              "testing",
		"DOTFILES_DATA":        s.dir,
		"DOTFILES_USERS":       `[{"login":"owner@example.test","auth_sha256":"` + s.auth + `"}]`,
		"DOTFILES_AUTH_SHA256": s.auth,
		"DOTFILES_RELEASES":    releases,
	}))
	must(t, err)
	opts.Logger = slog.New(slog.DiscardHandler)
	app, err := laravel.New(opts)
	must(t, err)
	t.Cleanup(func() { app.Close() })
	s.mu.Lock()
	defer s.mu.Unlock()
	s.app = app
}

func (s *testStore) head() int {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		panic(err)
	}
	n := 0
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) == ".sealed" {
			n++
		}
	}
	return n
}
