package client

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/Denihan-Systems/dotfiles/internal/maintenance"
	"github.com/Denihan-Systems/dotfiles/internal/terminal"
)

const hostFile = ".config/dotfiles/host"
const workstationFile = ".config/workstation/workstation.toml"

type workstation struct {
	Profile                             string
	Formula, Cask, Standalone, External []string
	Mise, Darwin                        string
	MacOS                               bool
	Firewall                            *bool
	LaunchAgents                        bool `toml:"launch_agents"`
	NixProfile                          bool `toml:"nix_profile"`
}

func boundHost(home string) (string, error) {
	raw, err := privateText(home, hostFile)
	if err != nil {
		return "", err
	}
	name := strings.TrimSpace(raw)
	if name != "" && !safeCommand(name) {
		return "", errors.New("invalid local host binding")
	}
	return name, nil
}

func readWorkstation(home, name string) (workstation, error) {
	var file struct{ Profiles, Hosts map[string]workstation }
	var w workstation
	if !safeCommand(name) {
		return w, errors.New("select a workstation with dotfiles host NAME or preview with plan --host NAME")
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return w, err
	}
	defer root.Close()
	f, err := readFile(root, workstationFile)
	if err != nil {
		return w, err
	}
	if !f.Exists {
		return w, fmt.Errorf("missing ~/%s", workstationFile)
	}
	md, err := toml.Decode(f.Text, &file)
	if err != nil {
		return w, errors.New("invalid workstation TOML")
	}
	if fields := md.Undecoded(); len(fields) > 0 {
		return w, fmt.Errorf("unknown workstation field %q", fields[0])
	}
	w, ok := file.Hosts[name]
	if !ok {
		return w, fmt.Errorf("unknown workstation host %q", name)
	}
	if w.Profile != "" {
		base, ok := file.Profiles[w.Profile]
		if !ok || base.Profile != "" {
			return w, fmt.Errorf("unknown or nested profile %q", w.Profile)
		}
		w.Formula = slices.Concat(base.Formula, w.Formula)
		w.Cask = slices.Concat(base.Cask, w.Cask)
		w.Standalone = slices.Concat(base.Standalone, w.Standalone)
		w.External = slices.Concat(base.External, w.External)
		if w.Mise == "" {
			w.Mise = base.Mise
		}
		if w.Darwin == "" {
			w.Darwin = base.Darwin
		}
		w.MacOS = w.MacOS || base.MacOS
		if w.Firewall == nil {
			w.Firewall = base.Firewall
		}
		w.LaunchAgents = w.LaunchAgents || base.LaunchAgents
		w.NixProfile = w.NixProfile || base.NixProfile
	}
	if w.Mise != "" && w.Mise != miseConfig {
		return w, fmt.Errorf("mise must reference %s", miseConfig)
	}
	if (w.MacOS || w.NixProfile || w.LaunchAgents) && w.Mise == "" {
		return w, errors.New("macos, launch_agents and nix_profile require mise")
	}
	if w.Darwin != "" && w.MacOS {
		return w, errors.New("choose one owner for macOS settings, mise or nix-darwin")
	}
	if w.Darwin != "" && w.manageFirewall() {
		return w, errors.New("configure the firewall in nix-darwin or the workstation, not both")
	}
	return w, nil
}

func (w workstation) manageFirewall() bool {
	return w.Firewall != nil && *w.Firewall
}

func (w workstation) selectTools(c *Config) error {
	seen := map[string]bool{}
	for _, label := range w.Standalone {
		if seen[label] {
			return fmt.Errorf("duplicate workstation selection %q", label)
		}
		seen[label] = true
		if !safeCommand(label) {
			return fmt.Errorf("invalid standalone label %q", label)
		}
		if p, ok := bundled.byLabel[label]; ok {
			c.Standalone[label] = p.Command
		} else if x, ok := c.Installers[label]; ok {
			c.Standalone[label] = x.Command
		} else {
			c.Standalone[label] = label
		}
	}
	return nil
}

func workstationCommand(home, command string, args []string) error {
	flags := flag.NewFlagSet("dotfiles "+command, flag.ContinueOnError)
	var selected string
	var yes, evaluate, activate bool
	if command == "host" {
		flags.Usage = func() { terminal.Say("dotfiles host [NAME] · show or select a local workstation") }
	} else {
		flags.StringVar(&selected, "host", "", "workstation host (defaults to local binding)")
		if command == "plan" {
			flags.BoolVar(&evaluate, "evaluate", false, "evaluate reviewed mise and Nix inputs")
		}
		if command == "apply" {
			flags.BoolVar(&yes, "yes", false, "approve local changes and evaluation of reviewed inputs")
			flags.BoolVar(&activate, "activate", false, "offer privileged nix-darwin activation after building")
		}
	}
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return nil
	} else if err != nil {
		return err
	}
	if flags.NArg() > 0 && (command != "host" || flags.NArg() != 1) {
		return errors.New("unexpected workstation arguments")
	}
	if command != "plan" && !(command == "host" && flags.NArg() == 0) {
		lock, err := maintenance.Lock(home)
		if err != nil {
			return err
		}
		defer lock.Close()
	}
	host, err := boundHost(home)
	if err != nil {
		return err
	}
	if command == "host" {
		if flags.NArg() == 1 {
			host = flags.Arg(0)
			if _, err := readWorkstation(home, host); err != nil {
				return err
			}
			path := filepath.Join(home, hostFile)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				return err
			}
			if err := atomicFile(path, []byte(host+"\n"), true); err != nil {
				return err
			}
		}
		if host == "" {
			return errors.New("no local binding. Use dotfiles host NAME")
		}
		terminal.Say("  Host %s · sync manages files only", host)
		return nil
	}
	if selected != "" && command == "plan" {
		host = selected
	} else if selected != "" && selected != host {
		return errors.New("host mismatch. Select the local host with dotfiles host NAME first")
	}
	if command == "rollback" {
		return rollbackDarwin(home, host, confirm)
	}
	return reconcileWorkstation(home, host, command == "apply", yes, evaluate, activate, confirm)
}

// The local state owns only packages this workstation installed. Existing
// inventory and other hosts' state never grant removal rights.
type workstationState struct {
	Owned                packagesSet
	Inputs               map[string]string
	Pending              string
	Generation, Previous int
}

func workstationStatePath(home, host string) string {
	return filepath.Join(home, ".local/state/dotfiles-v2", "workstation-"+host+".json")
}
func loadWorkstationState(home, host string) (workstationState, error) {
	s := workstationState{Owned: packagesSet{}}
	data, err := os.ReadFile(workstationStatePath(home, host))
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if json.Unmarshal(data, &s) != nil || s.Owned == nil {
		return s, errors.New("invalid workstation state")
	}
	return s, nil
}
func (s workstationState) save(home, host string) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return atomicFile(workstationStatePath(home, host), b, true)
}

type machine struct {
	home, host string
	spec       workstation
	config     Config
	inputs     map[string]string
	mise       miseInputs
	darwin     *darwinSystem
	firewall   *applicationFirewall
}

func inspectMachine(home, host string) (machine, error) {
	m := machine{home: home, host: host, inputs: map[string]string{}}
	w, err := readWorkstation(home, host)
	if err != nil {
		return m, err
	}
	m.spec = w
	if runtime.GOOS == "darwin" && w.manageFirewall() {
		m.firewall = &applicationFirewall{tool: "/usr/libexec/ApplicationFirewall/socketfilterfw", sudo: "/usr/bin/sudo"}
	}
	c, _, err := localSoftware(home, "", host)
	if err != nil {
		return m, err
	}
	m.config = c
	root, err := os.OpenRoot(home)
	if err != nil {
		return m, err
	}
	defer root.Close()
	for _, p := range []string{hostFile, workstationFile, privateCatalog, syncConfig} {
		f, err := readFile(root, p)
		if err != nil {
			return m, err
		}
		if f.Exists {
			m.inputs[p] = digest([]byte(f.Text))
		}
	}
	if w.Mise != "" {
		m.mise, err = readMiseInputs(home, nil)
		if err != nil {
			return m, err
		}
		if m.mise.Files[miseConfig] == "" {
			return m, fmt.Errorf("missing ~/%s", miseConfig)
		}
		if len(m.mise.Tools) > 0 && m.mise.Files[miseLock] == "" {
			return m, errors.New("missing global mise.lock")
		}
		maps.Copy(m.inputs, m.mise.Files)
	}
	if runtime.GOOS == "darwin" && w.Darwin != "" {
		m.darwin, err = readDarwin(root, w.Darwin, m.inputs)
		if err != nil {
			return m, err
		}
	}
	return m, nil
}

func (m machine) recheck() error {
	now, err := inspectMachine(m.home, m.host)
	if err != nil {
		return err
	}
	if !maps.Equal(m.inputs, now.inputs) {
		return errors.New("workstation inputs changed. Review a new plan")
	}
	return nil
}

func (m machine) packages() (packagesSet, error) {
	specs, err := m.config.providers()
	if err != nil {
		return nil, err
	}
	owners := map[string]string{}
	want := packagesSet{}
	claim := func(id, owner string) error {
		if prev := owners[id]; prev != "" {
			return fmt.Errorf("conflicting owners for %s (%s and %s)", id, prev, owner)
		}
		owners[id] = owner
		return nil
	}
	for _, id := range m.spec.External {
		kind, name, _ := strings.Cut(id, " ")
		if !slices.Contains([]string{"command", "file", "formula", "cask", "service", "preference"}, kind) || name == "" || strings.ContainsAny(id, "\r\n") {
			return nil, fmt.Errorf("invalid external resource %q", id)
		}
		if err := claim(id, "external"); err != nil {
			return nil, err
		}
	}
	for _, path := range (Engine{Config: m.config}).paths() {
		if err := claim("file "+path, "sync"); err != nil {
			return nil, err
		}
	}
	for label, p := range specs {
		if p.Path == "" {
			return nil, fmt.Errorf("blocked: %s needs a local install recipe in ~/%s", label, privateCatalog)
		}
		if err := p.claim(label, owners); err != nil {
			return nil, err
		}
		if err := claim("file "+p.Path, label); err != nil {
			return nil, err
		}
	}
	if m.spec.manageFirewall() {
		if err := claim("preference com.apple.alf/globalstate", "firewall"); err != nil {
			return nil, err
		}
	}
	for _, resource := range m.mise.Resources {
		kind, _, _ := strings.Cut(resource, " ")
		if (kind == "service" && m.spec.LaunchAgents) || (kind == "preference" && m.spec.MacOS) || (kind == "command" && m.spec.NixProfile) {
			if err := claim(resource, "mise bootstrap"); err != nil {
				return nil, err
			}
		}
	}
	for name, tool := range m.mise.Tools {
		if err := claim("command "+name, "mise "+tool); err != nil {
			return nil, err
		}
	}
	for kind, names := range map[string][]string{"formula": m.spec.Formula, "cask": m.spec.Cask} {
		for _, name := range names {
			if !packageName(name) {
				return nil, fmt.Errorf("invalid %s %q", kind, name)
			}
			id := kind + " " + name
			if err := claim(id, "Homebrew"); err != nil {
				return nil, err
			}
			if kind == "formula" {
				if err := claim("command "+filepath.Base(name), "Homebrew"); err != nil {
					return nil, err
				}
			}
			want[id] = true
		}
	}
	return want, nil
}
