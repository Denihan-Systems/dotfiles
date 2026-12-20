// Command dotfiles syncs private configuration and maintains local software.
package main

import (
	"fmt"
	"os"

	"github.com/Denihan-Systems/dotfiles/internal/client"
)

func main() {
	if err := client.Run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "  ✗", err)
		os.Exit(1)
	}
}
