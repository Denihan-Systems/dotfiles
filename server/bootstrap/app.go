package bootstrap

import (
	"errors"
	"net/url"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/middleware"

	"github.com/Denihan-Systems/dotfiles/server/routes"
	"github.com/Denihan-Systems/dotfiles/server/storage"
)

func Options(env *config.Env) (laravel.Options, error) {
	var opts laravel.Options
	if err := env.Err(); err != nil {
		return opts, err
	}
	if env.String("SERVER_HOST", "127.0.0.1") != "127.0.0.1" {
		return opts, errors.New("Tailscale Serve requires SERVER_HOST=127.0.0.1")
	}
	dir := env.String("DOTFILES_DATA", "")
	if dir == "" {
		return opts, errors.New("set DOTFILES_DATA to a private storage directory")
	}
	accounts, err := storage.Open(dir, env.String("DOTFILES_USERS", ""), env.String("DOTFILES_AUTH_SHA256", ""))
	if err != nil {
		return opts, err
	}
	api := routes.API{Accounts: accounts, AuthSocket: env.String("TAILNET_AUTH_SOCKET", ""), AccessFile: env.String("TAILNET_ACCESS_FILE", "")}
	if api.AccessFile != "" {
		if err := routes.ValidateAccess(api.AccessFile); err != nil {
			return opts, err
		}
	}
	if releases := env.String("DOTFILES_RELEASES", ""); releases != "" {
		api.Releases, err = routes.LoadBundle(releases)
		if err != nil {
			return opts, err
		}
	}
	return laravel.Options{
		Env: env,
		Configure: func(cfg *config.Config, env *config.Env) {
			cfg.Server.Host = "127.0.0.1"
			cfg.Server.Port = env.Int("SERVER_PORT", 18943)
			cfg.Filesystems.Disks = map[string]config.Disk{"local": config.LocalDisk{Root: dir}}
			cfg.Filesystems.Default = "local"
		},
		Routes: laravel.Routes{API: api.Register, APIPrefix: "/v1", Health: "/up"},
		Middleware: func(m *laravel.Middleware, cfg *config.Config) {
			m.Remove(middleware.SpoofMethods{}, middleware.HandleCORS{}, middleware.TrimStrings{}, middleware.ConvertEmptyStrings{})
			// Serve normally preserves the original Host. Also accept local probes.
			hosts := []string{"127.0.0.1", "localhost"}
			if u, err := url.Parse(cfg.App.URL); err == nil && u.Hostname() != "" {
				hosts = append(hosts, u.Hostname())
			}
			m.Replace(middleware.TrustHosts{Hosts: hosts})
			m.API.Prepend(api)
		},
	}, nil
}
