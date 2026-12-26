package client

import (
	_ "embed"
	"fmt"
	"maps"
	"net/url"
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

// Catalog-only capabilities stay outside Installer, the private config schema.
type provider struct {
	Installer
	Label, Untap, Refresh string
	Shims, Setup          []string
	Manifest              *binaryManifest
	GlobalReport          string   `toml:"global_report"`
	QuietStages           []string `toml:"quiet_stages"`
	github                *githubSource
}

type softwareCatalog struct {
	Tool        []provider
	GitHub      map[string]*githubSource
	Maintenance maintenance.Plan
	Files       struct {
		Initial, Review, Generated []string
		MergeExtensions            []string `toml:"merge_extensions"`
	}
	byLabel map[string]provider
}

//go:embed catalog.toml
var catalogTOML string

var bundled = func() softwareCatalog {
	c, err := parseCatalog(catalogTOML)
	if err != nil {
		panic(fmt.Errorf("invalid software catalog: %w", err))
	}
	return c
}()

func parseCatalog(raw string) (softwareCatalog, error) {
	var c softwareCatalog
	meta, err := toml.Decode(raw, &c)
	if err != nil {
		return c, err
	}
	if unknown := meta.Undecoded(); len(unknown) != 0 {
		return c, fmt.Errorf("unknown fields: %v", unknown)
	}
	for cmd, source := range c.GitHub {
		if !safeCommand(cmd) || !source.valid() {
			return c, fmt.Errorf("invalid GitHub source for %s", cmd)
		}
	}
	c.byLabel = make(map[string]provider)
	claims := make(map[string]string)
	updates := make(map[string]bool)
	for i := range c.Tool {
		p := &c.Tool[i]
		p.Path = p.installPath()
		p.github = c.GitHub[p.Command]
		if !safeCommand(p.Label) || c.byLabel[p.Label].Label != "" {
			return c, fmt.Errorf("invalid or duplicate label %q", p.Label)
		}
		if err := p.prepare(); err != nil {
			return c, fmt.Errorf("%s: %w", p.Label, err)
		}
		if err := p.claim(p.Label, claims); err != nil {
			return c, err
		}
		if p.hasUpdate() {
			updates[p.Command] = true
		}
		c.byLabel[p.Label] = *p
	}
	for _, s := range slices.Concat(c.Maintenance.Before, c.Maintenance.After) {
		if s.Release {
			source := c.GitHub[s.Tool]
			if source == nil || source.VersionPrefix == "" || source.PathEnv != "" {
				return c, fmt.Errorf("missing or incompatible release source for %s", s.Tool)
			}
		}
		if err := validateStep(s, updates); err != nil {
			return c, err
		}
	}
	cleanup := make(map[string]bool)
	for _, s := range c.Maintenance.Cleanup {
		if s.Release || len(s.Checks) > 0 {
			return c, fmt.Errorf("invalid cleanup step %s", s.Name)
		}
		if err := validateStep(s, cleanup); err != nil {
			return c, err
		}
	}
	for _, pattern := range c.Files.Generated {
		if _, err := filepath.Match(pattern, ""); err != nil {
			return c, fmt.Errorf("invalid generated file pattern %q", pattern)
		}
	}
	return c, nil
}

func validateStep(s maintenance.Step, names map[string]bool) error {
	if !safeCommand(s.Name) || !safeCommand(s.Tool) || names[s.Name] {
		return fmt.Errorf("invalid or duplicate maintenance step %q", s.Name)
	}
	if s.Release && (len(s.Commands) > 0 || len(s.Checks) > 0) {
		return fmt.Errorf("release step %s cannot also run commands", s.Name)
	}
	if !s.Release && len(s.Commands) == 0 {
		return fmt.Errorf("missing commands for %s", s.Name)
	}
	if s.Probe != "" && !safeAction(s.Probe) {
		return fmt.Errorf("invalid probe for %s", s.Name)
	}
	names[s.Name] = true
	for _, action := range slices.Concat(s.Commands, s.Checks) {
		if !safeAction(action) {
			return fmt.Errorf("invalid arguments for %s", s.Name)
		}
	}
	return nil
}

func ownerRepo(s string) bool {
	owner, repo, ok := strings.Cut(s, "/")
	return ok && safeCommand(owner) && safeCommand(repo)
}

func (s githubSource) valid() bool {
	if !ownerRepo(s.Repo) || !safeCommand(s.assetName("1.2.3")) {
		return false
	}
	switch s.Kind {
	case "signed-pkg":
		return strings.HasSuffix(s.Asset, ".pkg") && len(s.Env) == 0 && s.PathEnv == ""
	case "sh":
		for _, flag := range s.Env {
			if !validFlag(flag) {
				return false
			}
		}
		return s.PathEnv == "" || !strings.Contains(s.PathEnv, "=") && validFlag(s.PathEnv+"=path")
	default:
		return false
	}
}

func (p *provider) prepare() error {
	// Each built-in must resolve to exactly one verified installation source.
	if p.Install != nil || p.UpdateCommand != nil || p.CheckCommand != nil {
		return fmt.Errorf("helper commands are private config only")
	}
	if p.Manifest != nil && p.github != nil {
		return fmt.Errorf("conflicting manifest and GitHub sources")
	}
	if p.github != nil {
		if p.github.Kind != "sh" || p.VersionPrefix != "" {
			return fmt.Errorf("invalid standalone release or duplicate version prefix")
		}
		p.VersionPrefix = p.github.VersionPrefix
	}
	if m := p.Manifest; m != nil {
		if !httpsURL(m.URL) || !httpsURL(m.Asset) || m.Key == "" || len(m.OS) == 0 || len(m.Arch) == 0 {
			return fmt.Errorf("invalid binary manifest")
		}
	}
	if err := p.validateRecipe(p.Label, p.github != nil || p.Manifest != nil); err != nil {
		return err
	}
	if p.Untap != "" && !ownerRepo(p.Untap) {
		return fmt.Errorf("invalid Homebrew tap %q", p.Untap)
	}
	if (len(p.Shims) > 0) != (p.Refresh != "") || p.Refresh != "" && !safeAction(p.Refresh) {
		return fmt.Errorf("shims require a refresh command")
	}
	if p.GlobalReport != "" && (!safeAction(p.GlobalReport) || slices.Contains(p.Check, p.GlobalReport)) {
		return fmt.Errorf("invalid or duplicate global report")
	}
	if !p.hasUpdate() && (len(p.QuietStages) > 0 || p.GlobalReport != "") {
		return fmt.Errorf("output options require an updater")
	}
	for _, shim := range p.Shims {
		if !safeCommand(shim) || shim == p.Command {
			return fmt.Errorf("invalid shim %q", shim)
		}
	}
	for _, action := range p.Setup {
		if !safeAction(action) {
			return fmt.Errorf("invalid setup command")
		}
	}
	return nil
}

func (c softwareCatalog) showCatalog() {
	steps := slices.Concat(c.Maintenance.Before, c.Maintenance.After)
	for _, p := range c.Tool {
		suffix := ""
		if p.hasUpdate() {
			suffix = "  ·  dotfiles update " + p.Command
		} else {
			for _, step := range steps {
				if step.Tool == p.Command {
					suffix = "  ·  dotfiles update " + step.Name
					break
				}
			}
		}
		terminal.Say("  %s = %q  →  ~/%s%s", p.Label, p.Command, p.Path, suffix)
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

func validFlag(v string) bool {
	return installerFlag(v) && !strings.HasPrefix(v, "BASH_") && !strings.HasPrefix(v, "LD_") && !strings.HasPrefix(v, "DYLD_")
}

func httpsURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}

func (x Installer) validate(label string) error {
	return x.validateRecipe(label, false)
}

func (x Installer) validateRecipe(label string, dynamicSource bool) error {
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
		if x.Script == "" || !validFlag(v) {
			return fmt.Errorf("invalid installer environment for %s", label)
		}
	}
	if !x.managed() && x.SHA256 == "" && x.Script == "" && x.Path == "" && x.VersionPrefix == "" && len(x.Brew) == 0 && x.hasUpdate() {
		return nil // Update an already installed tool on PATH.
	}
	if dynamicSource {
		if x.managed() || x.SHA256 != "" || x.Script != "" || len(x.Env) > 0 {
			return fmt.Errorf("conflicting download sources for %s", label)
		}
	} else if len(x.Install) == 0 {
		if !httpsURL(x.URL) || !validKey(x.SHA256) {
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

func (catalog softwareCatalog) loadUpdaters(home, path string) ([]maintenance.Updater, error) {
	var list []maintenance.Updater
	for _, p := range catalog.Tool {
		if p.hasUpdate() {
			u := p.updater(home)
			u.QuietStages, u.GlobalReport = p.QuietStages, p.GlobalReport
			list = append(list, u)
		}
	}
	c, _, err := softwareConfig(home, path)
	if err != nil {
		return nil, err
	}
	for _, label := range slices.Sorted(maps.Keys(c.Standalone)) {
		if p, ok := catalog.byLabel[label]; ok {
			path := filepath.Join(home, p.Path)
			if !p.hasUpdate() {
				list = append(list, maintenance.Updater{Command: p.Command, Path: path})
			}
			for i := range list {
				if list[i].Command == p.Command {
					list[i].Path = path
				}
			}
		}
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
		if !safeCommand(label) || !safeCommand(tool) {
			return nil, fmt.Errorf("invalid command for %s", label)
		}
		spec, known := bundled.byLabel[label]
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
			if x.hasUpdate() && (bundled.Maintenance.ReservedStep(x.Command) || slices.ContainsFunc(bundled.Tool, func(p provider) bool { return p.Command == x.Command })) {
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
		if err := spec.claim(label, owners); err != nil {
			return nil, err
		}
		result[label] = spec
	}
	return result, nil
}

func (p provider) claim(label string, owners map[string]string) error {
	for _, cmd := range append(slices.Clone(p.Shims), p.Command) {
		key := "command " + cmd
		if owner := owners[key]; owner != "" {
			return fmt.Errorf("invalid or duplicate provider claim %q (%s, %s)", key, owner, label)
		}
		owners[key] = label
	}
	for _, id := range p.Brew {
		kind, name, _ := strings.Cut(id, " ")
		if (kind != "formula" && kind != "cask") || !packageName(name) || owners[id] != "" {
			return fmt.Errorf("invalid or duplicate provider claim %q", id)
		}
		owners[id] = label
	}
	return nil
}
