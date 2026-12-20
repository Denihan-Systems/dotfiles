package routes

import (
	"io"
	"net"
	"net/http"
	"os"
	"testing"
)

func TestBroker(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "store-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := dir + "/auth.sock"
	if authorize(t.Context(), sock, "user") || !authorize(t.Context(), "", "user") {
		t.Fatal("unavailable vs opt-out")
	}
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.Method != "POST" || r.URL.Path != "/dotfiles/authorize" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Authorization") != "" {
			t.Error("invalid request")
		}
		switch string(b) {
		case `{"login":"user"}`:
			w.WriteHeader(204)
		case `{"login":"redirect"}`:
			http.Redirect(w, r, "/dotfiles/authorize", 307)
		case `{"login":"unexpected"}`:
			w.WriteHeader(200)
		default:
			w.WriteHeader(403)
		}
	})}
	go srv.Serve(l)
	defer srv.Close()
	for _, login := range []string{"user", "other", "redirect", "unexpected"} {
		if authorize(t.Context(), sock, login) != (login == "user") {
			t.Fatal(login)
		}
	}
}
