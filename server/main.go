package main

import (
	"fmt"
	"net/http"
	"os"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"

	"github.com/Denihan-Systems/dotfiles/server/bootstrap"
	"github.com/Denihan-Systems/dotfiles/server/storage"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "health" {
		client := http.Client{Timeout: 3 * time.Second}
		res, err := client.Get("http://127.0.0.1:" + config.ReadEnv(config.Root()).String("SERVER_PORT", "18943") + "/up")
		if err != nil {
			os.Exit(1)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		return
	}
	// Do not allow the framework's serve --host flag to expose trusted headers.
	if len(os.Args) > 1 && os.Args[1] != "route:list" && !(len(os.Args) == 2 && os.Args[1] == "serve") {
		fmt.Fprintln(os.Stderr, "usage: dotfiles-server [serve | route:list | health]")
		os.Exit(2)
	}
	env := config.ReadEnv(config.Root())
	if len(os.Args) == 1 || os.Args[1] == "serve" {
		lock, err := storage.Lock(env.String("DOTFILES_DATA", ""))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		defer lock.Close()
	}
	opts, err := bootstrap.Options(env)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	laravel.Run(opts)
}
