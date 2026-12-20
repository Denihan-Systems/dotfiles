package routes

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"strconv"

	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"github.com/Denihan-Systems/dotfiles/internal/protocol"
	"github.com/Denihan-Systems/dotfiles/server/storage"
)

type API struct {
	Accounts   storage.Accounts
	AccessFile string
	AuthSocket string
	Releases   *Bundle
}

type historyKey struct{}

func (api API) Register(route *routing.Router, _ *config.Config) {
	route.Get("/release", api.manifest)
	route.Get("/release/{version}/{platform}", api.binary)
	revisions := route.Middleware(web.MiddlewareFunc(api.compatibility))
	revisions.Get("/{revision}", revision)
	revisions.Put("/{revision}", revision).Limits(web.Limits{Body: protocol.SnapshotLimit})
}

// Serve strips caller-supplied identity headers before adding its own. Only
// accept a single identity from the local proxy and require the matching token.
func (api API) Handle(r *web.Request, next web.Next) *web.Response {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	login, auth := r.Header.Values("Tailscale-User-Login"), r.Header.Values("Authorization")
	var history *storage.History
	if err == nil && host == "127.0.0.1" && len(login) == 1 && len(auth) == 1 {
		history = api.Accounts.Authenticate(login[0], auth[0])
	}
	if history == nil || !allowedLogin(api.AccessFile, login[0]) || !authorize(r.Context(), api.AuthSocket, login[0]) {
		return status(http.StatusUnauthorized).WithHeader("Cache-Control", "no-store")
	}
	ctx := context.WithValue(r.Context(), historyKey{}, history)
	return next(r.WithContext(ctx)).WithHeader("Cache-Control", "no-store")
}

func status(code int) *web.Response { return web.NoContent().WithStatus(code) }

func revision(r *web.Request) *web.Response {
	id := r.PathValue("revision")
	n, err := strconv.Atoi(id)
	if err != nil || n < 0 || id != strconv.Itoa(n) {
		return status(http.StatusNotFound)
	}
	history := r.Value(historyKey{}).(*storage.History)
	switch r.Method {
	case http.MethodGet:
		path, err := history.File(n)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return status(http.StatusNotFound)
		case err != nil:
			return web.Fail(err)
		case path == "":
			return web.NoContent()
		default:
			return web.File(path).WithHeader("Content-Type", "application/octet-stream")
		}
	case http.MethodPut:
		switch err := history.Append(n, r.Body); err {
		case nil:
			return web.NoContent()
		case storage.ErrConflict:
			return status(http.StatusConflict)
		case storage.ErrInvalid:
			return status(http.StatusBadRequest)
		case storage.ErrQuota:
			return status(http.StatusInsufficientStorage)
		default:
			return web.Fail(err)
		}
	default:
		return status(http.StatusMethodNotAllowed)
	}
}
