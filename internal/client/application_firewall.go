package client

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Paths are supplied by the CLI, never by the shared declaration.
type applicationFirewall struct {
	tool, sudo string
}

func (f applicationFirewall) enabled() (bool, error) {
	cmd := exec.Command(f.tool, "--getglobalstate")
	cmd.Env = append(cmd.Environ(), "LC_ALL=C")
	raw, err := cmd.Output()
	if err != nil {
		return false, fmt.Errorf("read macOS firewall state: %w", err)
	}
	state := strings.TrimSpace(string(raw))
	switch {
	case strings.HasSuffix(state, "(State = 0)"):
		return false, nil
	case strings.HasSuffix(state, "(State = 1)"), strings.HasSuffix(state, "(State = 2)"):
		// A stricter block-all policy already satisfies this request.
		return true, nil
	default:
		return false, errors.New("unexpected macOS firewall state")
	}
}

func (f applicationFirewall) enable() error {
	// Recheck after the prompt in case the user or a device policy intervened.
	if on, err := f.enabled(); err != nil || on {
		return err
	}
	cmd := exec.Command(f.sudo, "--", f.tool, "--setglobalstate", "on")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("enable macOS firewall: %w", err)
	}
	on, err := f.enabled()
	if err != nil {
		return err
	}
	if !on {
		return errors.New("macOS firewall is still disabled after activation")
	}
	return nil
}
