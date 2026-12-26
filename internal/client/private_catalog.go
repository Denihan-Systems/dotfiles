package client

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/Denihan-Systems/dotfiles/internal/terminal"
)

const privateCatalog = ".config/dotfiles/catalog.toml"
const syncConfig = ".config/dotfiles/config.toml"

// Keep trusted local recipes separate from Config. An incoming rules update
// rewrites Config and must never copy catalog entries into it.
type miseHandoff struct{ Tool, Command string }
type localCatalog struct {
	Handoffs   map[string]miseHandoff `toml:"handoffs"`
	Installers map[string]Installer   `toml:"installers"`
	Standalone map[string]string      `toml:"standalone"`
}

func privateText(home, path string) (string, error) {
	root, err := os.OpenRoot(home)
	if err != nil {
		return "", err
	}
	defer root.Close()
	f, err := readFile(root, path)
	if err != nil {
		return "", err
	}
	if f.Exists && f.Mode&0077 != 0 {
		return "", fmt.Errorf("expected private file ~/%s (chmod 600)", path)
	}
	return f.Text, nil
}

func readCatalog(home string) (localCatalog, error) {
	var local localCatalog
	raw, err := privateText(home, privateCatalog)
	if err != nil {
		return local, err
	}
	md, err := toml.Decode(raw, &local)
	if err != nil || len(md.Undecoded()) != 0 {
		return local, errors.New("invalid private catalog. Use [installers.NAME] and optional [standalone]")
	}
	for name, h := range local.Handoffs {
		if !packageName(name) || !safeCommand(h.Command) || !safeCommand(toolName(h.Tool)) {
			return local, fmt.Errorf("invalid mise handoff %q", name)
		}
	}
	return local, nil
}

func (l localCatalog) merge(c Config) (Config, error) {
	c.Standalone = maps.Clone(c.Standalone)
	c.Installers = maps.Clone(c.Installers)
	if c.Standalone == nil {
		c.Standalone = map[string]string{}
	}
	if c.Installers == nil {
		c.Installers = map[string]Installer{}
	}
	for name, x := range l.Installers {
		if _, ok := c.Installers[name]; ok {
			return c, fmt.Errorf("duplicate private installer %s", name)
		}
		c.Installers[name] = x
	}
	for name, cmd := range l.Standalone {
		if other, ok := c.Standalone[name]; ok && other != cmd {
			return c, fmt.Errorf("conflicting selection %s", name)
		}
		c.Standalone[name] = cmd
	}
	// Validate all recipes, including unselected ones. A selection must never
	// change which recipe or executable another label denotes.
	all := Config{Standalone: map[string]string{}, Installers: c.Installers}
	for _, p := range bundled.Tool {
		all.Standalone[p.Label] = p.Command
	}
	for name, x := range c.Installers {
		if !safeCommand(name) {
			return c, fmt.Errorf("invalid installer label %q", name)
		}
		all.Standalone[name] = x.Command
	}
	if _, err := all.providers(); err != nil {
		return c, err
	}
	_, err := c.providers()
	return c, err
}

func (e Engine) providers() (map[string]provider, error) {
	if e.catalog == nil {
		return e.Config.providers()
	}
	c, err := e.catalog.merge(e.Config)
	if err != nil {
		return nil, err
	}
	return c.providers()
}

func softwareConfig(home, path string) (Config, localCatalog, error) {
	host, err := boundHost(home)
	if err != nil {
		return Config{}, localCatalog{}, err
	}
	return localSoftware(home, path, host)
}

func localSoftware(home, path, host string) (Config, localCatalog, error) {
	var c Config
	if path == "" {
		path = filepath.Join(home, syncConfig)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) || path != filepath.Join(home, syncConfig) {
		var err error
		c, err = loadConfig(path)
		if err != nil {
			return c, localCatalog{}, err
		}
	}
	local, err := readCatalog(home)
	if err != nil {
		return c, local, err
	}
	if host != "" {
		c.Standalone = nil
	}
	c, err = local.merge(c)
	if err == nil && host != "" {
		w, readErr := readWorkstation(home, host)
		if readErr != nil {
			return c, local, readErr
		}
		err = w.selectTools(&c)
	}
	return c, local, err
}

func showEffective(home, path, query string) error {
	c, local, err := softwareConfig(home, path)
	if err != nil {
		return err
	}
	labels := maps.Clone(c.Standalone)
	for name, x := range c.Installers {
		labels[name] = x.Command
	}
	for _, p := range bundled.Tool {
		labels[p.Label] = p.Command
	}
	all := c
	all.Standalone = labels
	specs, err := all.providers()
	if err != nil {
		return err
	}
	for _, label := range slices.Sorted(maps.Keys(specs)) {
		p := specs[label]
		source := "missing recipe"
		if _, ok := bundled.byLabel[label]; ok {
			source = "bundled"
		} else if _, ok := local.Installers[label]; ok {
			source = "private catalog"
		} else if _, ok := c.Installers[label]; ok {
			source = "private config"
		}
		selection := "available"
		if _, ok := c.Standalone[label]; ok {
			selection = "selected"
		}
		destination := "PATH"
		if p.Path != "" {
			destination = "~/" + p.Path
		}
		update := "no updater"
		if p.hasUpdate() {
			update = "update " + p.Command
		} else if p.github != nil && p.github.VersionPrefix != "" {
			update = "update " + p.Command
		}
		line := fmt.Sprintf("%s = %q · %s · %s · %s · %s", label, p.Command, source, selection, destination, update)
		if strings.Contains(strings.ToLower(line), strings.ToLower(query)) {
			terminal.Say("  %s", line)
		}
	}
	return nil
}
