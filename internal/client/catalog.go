package client

import (
	_ "embed"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/BurntSushi/toml"
	"github.com/Denihan-Systems/dotfiles/internal/maintenance"
	"github.com/Denihan-Systems/dotfiles/internal/terminal"
)

// Only the label and executable name are shared. Downloads, package removals
// and arguments must come from the bundled catalog or the private config.
type Installer struct {
	Command       string   `toml:"command"`
	Install       []string `toml:"install,omitempty"`
	UpdateCommand []string `toml:"update_command,omitempty"`
	CheckCommand  []string `toml:"check_command,omitempty"`
	URL           string   `toml:"url"`
	SHA256        string   `toml:"sha256"`
	Script        string   `toml:"script"`
	Env           []string `toml:"env"`
	Path          string   `toml:"path"`
	VersionPrefix string   `toml:"version_prefix"`
	Brew          []string `toml:"brew"`
	Update        []string `toml:"update"`
	Check         []string `toml:"check"`
}

type provider struct {
	Installer
	Label string `toml:"label"`
}

//go:embed catalog.toml
var catalogTOML string

var catalog, vendors = readCatalog()

func readCatalog() ([]provider, map[string]provider) {
	var doc struct{ Tool []provider }
	meta, err := toml.Decode(catalogTOML, &doc)
	if err != nil || len(meta.Undecoded()) != 0 {
		panic(fmt.Sprintf("invalid standalone catalog: %v %v", err, meta.Undecoded()))
	}
	index := make(map[string]provider)
	for i := range doc.Tool {
		p := &doc.Tool[i]
		p.Path = p.installPath()
		if p.Label == "" || index[p.Label].Label != "" {
			panic("empty or duplicate standalone label")
		}
		index[p.Label] = *p
	}
	return doc.Tool, index
}

func showCatalog() {
	for _, p := range catalog {
		terminal.Say("  %s = %q  →  ~/%s  ·  dotfiles update %s", p.Label, p.Command, p.Path, p.Command)
	}
}

var safeCommand = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.+-]*$`).MatchString

// Installer flags are literal, vendor-prefixed settings, never inherited
// variables, path overrides or shell initialization hooks.
var installerFlag = regexp.MustCompile(`^[A-Z][A-Z0-9]*_[A-Z0-9_]+=[A-Za-z0-9_.+-]+$`).MatchString
var safeAction = regexp.MustCompile(`^[a-zA-Z0-9_+./@=:-]+( [a-zA-Z0-9_+./@=:-]+)*$`).MatchString

// Helpers are explicitly selected in the private config. Never resolve
// their executable through the current project or the caller's PATH.
func helperArgs(home string, args []string) []string {
	if len(args) == 0 {
		return nil
	}
	argv := slices.Clone(args)
	if rel, ok := strings.CutPrefix(argv[0], "~/"); ok {
		argv[0] = filepath.Join(home, rel)
	}
	return argv
}

func (x Installer) hasUpdate() bool { return len(x.Update) > 0 || len(x.UpdateCommand) > 0 }
func (x Installer) managed() bool   { return x.URL != "" || len(x.Install) > 0 }

func (x Installer) validate(label string) error {
	for _, argv := range [][]string{x.Install, x.UpdateCommand, x.CheckCommand} {
		if argv == nil {
			continue
		}
		if len(argv) == 0 || !(filepath.IsAbs(argv[0]) || strings.HasPrefix(argv[0], "~/") && filepath.IsLocal(argv[0][2:])) || filepath.Clean(argv[0]) != argv[0] {
			return fmt.Errorf("%s: helper must start with an absolute executable path or ~/", label)
		}
		for _, arg := range argv {
			if strings.IndexFunc(arg, unicode.IsControl) >= 0 {
				return fmt.Errorf("invalid helper argument for %s", label)
			}
		}
	}
	if len(x.Install) > 0 && (x.Script != "" || x.URL != "" || x.SHA256 != "" || len(x.Env) > 0) {
		return fmt.Errorf("%s: choose either install or a pinned download", label)
	}
	if len(x.Update) > 0 && len(x.UpdateCommand) > 0 || len(x.Check) > 0 && len(x.CheckCommand) > 0 {
		return fmt.Errorf("duplicate update or check definition for %s", label)
	}

	if !safeCommand(x.Command) {
		return fmt.Errorf("invalid command for %s", label)
	}
	for _, action := range slices.Concat(x.Update, x.Check) {
		if !safeAction(action) {
			return fmt.Errorf("invalid arguments for %s. Use space-separated arguments without shell syntax", label)
		}
	}
	if (len(x.Check) > 0 || len(x.CheckCommand) > 0) && !x.hasUpdate() {
		return fmt.Errorf("check requires update for %s", label)
	}
	for _, v := range x.Env {
		if x.Script == "" || !installerFlag(v) || strings.HasPrefix(v, "BASH_") || strings.HasPrefix(v, "LD_") || strings.HasPrefix(v, "DYLD_") {
			return fmt.Errorf("invalid installer environment for %s", label)
		}
	}
	if !x.managed() && x.SHA256 == "" && x.Script == "" && x.Path == "" && x.VersionPrefix == "" && len(x.Brew) == 0 && x.hasUpdate() {
		return nil // Update an already installed tool on PATH.
	}
	if len(x.Install) == 0 {
		u, err := url.Parse(x.URL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !validKey(x.SHA256) {
			return fmt.Errorf("invalid local installer for %s. Supply an HTTPS URL and SHA-256", label)
		}
		if x.Script != "" && x.Script != "sh" && x.Script != "bash" {
			return fmt.Errorf("invalid script for %s. Choose sh or bash", label)
		}
	}
	if x.Path != "" && (!validPath(x.Path) || strings.Contains(x.Path, ":") || filepath.Base(x.Path) != x.Command || filepath.Base(filepath.Dir(x.Path)) != "bin") {
		return fmt.Errorf("invalid path for %s. Use a home-relative path ending in bin/%s", label, x.Command)
	}
	return nil
}

func (p Installer) installPath() string {
	if p.Path != "" {
		return p.Path
	}
	return filepath.Join(".local/bin", p.Command)
}

func (p Installer) updater(home string) maintenance.Updater {
	return maintenance.Updater{
		Command: p.Command, Update: p.Update, Check: p.Check,
		UpdateCommand: helperArgs(home, p.UpdateCommand),
		CheckCommand:  helperArgs(home, p.CheckCommand),
	}
}

func loadUpdaters(home, path string) ([]maintenance.Updater, error) {
	var list []maintenance.Updater
	for _, p := range catalog {
		if p.hasUpdate() {
			list = append(list, p.updater(home))
		}
	}
	if path == "" {
		path = filepath.Join(home, ".config/dotfiles/config.toml")
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			return list, nil
		}
	}
	c, err := loadConfig(path)
	if err != nil {
		return nil, err
	}
	for _, label := range slices.Sorted(maps.Keys(c.Standalone)) {
		if x, ok := c.Installers[label]; ok && x.hasUpdate() {
			u := x.updater(home)
			// A managed installer must update exactly the managed executable,
			// even when another program with the same name shadows it.
			if x.managed() {
				u.Path = filepath.Join(home, x.installPath())
			}
			list = append(list, u)
		}
	}
	return list, nil
}

func (c Config) providers() (map[string]provider, error) {
	result := map[string]provider{}
	owners := map[string]string{}
	for label, tool := range c.Standalone {
		if !safeCommand(tool) {
			return nil, fmt.Errorf("invalid command for %s", label)
		}
		spec, known := vendors[label]
		if !known {
			spec.Command = tool
		}
		if x, ok := c.Installers[label]; ok {
			if known {
				return nil, fmt.Errorf("cannot override catalog installer %s", label)
			}
			if err := x.validate(label); err != nil {
				return nil, err
			}
			if x.hasUpdate() && (maintenance.ReservedStep(x.Command) || slices.ContainsFunc(catalog, func(p provider) bool { return p.Command == x.Command })) {
				return nil, fmt.Errorf("reserved update step %q", x.Command)
			}
			spec.Installer = x
			if spec.managed() {
				spec.Path = x.installPath()
			}
		}
		if spec.Command != tool {
			return nil, fmt.Errorf("expected %q for %s", spec.Command, label)
		}
		for _, id := range append(slices.Clone(spec.Brew), "command "+tool) {
			kind, name, _ := strings.Cut(id, " ")
			if (kind != "formula" && kind != "cask" && id != "command "+tool) || !packageName(name) || owners[id] != "" {
				return nil, fmt.Errorf("invalid or duplicate provider claim %q", id)
			}
			owners[id] = label
		}
		result[label] = spec
	}
	return result, nil
}
