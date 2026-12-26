package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/Denihan-Systems/dotfiles/internal/maintenance"
)

const miseConfig = ".config/mise/config.toml"
const miseLock = ".config/mise/mise.lock"

type toolVersion struct {
	Version           string
	InstallPath       string `json:"install_path"`
	Installed, Active bool
}
type toolList map[string][]toolVersion

func listTools(command func(string) *exec.Cmd) (toolList, error) {
	var tools toolList
	raw, err := command("ls --global --json").Output()
	if err != nil {
		return nil, fmt.Errorf("mise ls: %w", err)
	}
	if json.Unmarshal(raw, &tools) != nil || tools == nil {
		return nil, errors.New("invalid mise tool inventory")
	}
	return tools, nil
}

type miseInputs struct {
	Files     map[string]string
	Tools     map[string]string
	Resources []string
}

func (in miseInputs) fingerprint() string {
	b, _ := json.Marshal(in.Files)
	return digest(b)
}

// Never evaluate mise configuration from sync. Include both unchanged files
// and prospective writes, including lock sidecars, in the local receipt.
func readMiseInputs(home string, writes map[string]string) (miseInputs, error) {
	in := miseInputs{Files: map[string]string{}, Tools: map[string]string{}}
	root, err := os.OpenRoot(home)
	if err != nil {
		return in, err
	}
	defer root.Close()
	paths := []string{miseConfig, miseLock}
	for _, dir := range []string{".config/mise/conf.d", ".config/mise/locks", ".config/mise/.mise/locks"} {
		err := fs.WalkDir(root.FS(), dir, func(path string, entry fs.DirEntry, err error) error {
			if path == dir && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			if !entry.Type().IsRegular() {
				return fmt.Errorf("linked or special mise input %s", path)
			}
			if dir != ".config/mise/conf.d" || strings.HasSuffix(path, ".toml") {
				paths = append(paths, path)
			}
			return nil
		})
		if err != nil {
			return in, err
		}
	}
	for p := range writes {
		if strings.HasPrefix(p, ".config/mise/.mise/locks/") || strings.HasPrefix(p, ".config/mise/locks/") || strings.HasPrefix(p, ".config/mise/conf.d/") && strings.HasSuffix(p, ".toml") {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	for _, p := range slices.Compact(paths) {
		data, ok := writes[p]
		if !ok {
			f, err := readFile(root, p)
			if err != nil {
				return in, err
			}
			if !f.Exists {
				continue
			}
			data = f.Text
		}
		in.Files[p] = digest([]byte(data))
		if p != miseConfig && !strings.HasPrefix(p, ".config/mise/conf.d/") {
			continue
		}
		var cfg struct {
			Tools     map[string]any
			Bootstrap struct {
				Packages map[string]any
				MacOS    struct {
					Launchd struct{ Agents map[string]any }
				}
				Settings struct {
					MacOS struct{ Defaults map[string]map[string]any }
				}
			}
		}
		if _, err := toml.Decode(data, &cfg); err != nil {
			return in, fmt.Errorf("cannot inspect %s", p)
		}
		for agent := range cfg.Bootstrap.MacOS.Launchd.Agents {
			in.Resources = append(in.Resources, "service "+agent)
		}
		for domain, settings := range cfg.Bootstrap.Settings.MacOS.Defaults {
			for key := range settings {
				in.Resources = append(in.Resources, "preference "+domain+"/"+key)
			}
		}
		for attr := range cfg.Bootstrap.Packages {
			if strings.HasPrefix(attr, "nix:") {
				in.Resources = append(in.Resources, "command "+toolName(attr))
			}
		}
		for tool := range cfg.Tools {
			name := toolName(tool)
			if other := in.Tools[name]; other != "" && other != tool {
				return in, fmt.Errorf("multiple mise providers for %s", name)
			}
			in.Tools[name] = tool
		}
	}
	return in, nil
}

func toolName(tool string) string {
	if _, attr, ok := strings.Cut(tool, ":"); ok {
		tool = attr
	}
	return filepath.Base(tool)
}

type miseReceipt struct {
	Inputs string
	Tools  toolList
}

func miseReceiptPath(home string) string {
	return filepath.Join(home, ".local/state/dotfiles-v2/mise.json")
}

func (m machine) recordMise() error {
	home, in := m.home, m.mise
	if len(in.Tools) == 0 {
		return nil
	}
	if in.Files[miseLock] == "" {
		return errors.New("missing global mise.lock")
	}
	tools, err := listTools(m.miseCommand)
	if err != nil {
		return err
	}
	now, err := readMiseInputs(home, nil)
	if err != nil {
		return err
	}
	if now.fingerprint() != in.fingerprint() {
		return errors.New("mise inputs changed during installation. Retry")
	}
	data, err := json.Marshal(miseReceipt{in.fingerprint(), tools})
	if err != nil {
		return err
	}
	return atomicFile(miseReceiptPath(home), data, true)
}

func guardMise(home string, writes map[string]string, retire []string) error {
	if len(retire) == 0 {
		return nil
	}
	in, err := readMiseInputs(home, writes)
	if err != nil {
		return err
	}
	catalog, err := readCatalog(home)
	if err != nil {
		return err
	}
	for _, id := range retire {
		name, ok := strings.CutPrefix(id, "formula ")
		if !ok {
			continue
		}
		formula := name
		name = filepath.Base(name)
		command := name
		tool := in.Tools[name]
		if tool == "" {
			tool = in.Tools[strings.TrimSuffix(name, "-cli")]
		}
		if h, ok := catalog.Handoffs[formula]; ok {
			if in.Tools[toolName(h.Tool)] != h.Tool {
				return fmt.Errorf("Homebrew kept: handoff for %s requires mise tool %s", formula, h.Tool)
			}
			tool, command = h.Tool, h.Command
		}
		if tool == "" {
			continue
		}
		var receipt miseReceipt
		raw, err := os.ReadFile(miseReceiptPath(home))
		if err == nil && json.Unmarshal(raw, &receipt) == nil && receipt.Inputs == in.fingerprint() && in.Files[miseLock] != "" {
			versions := receipt.Tools[tool]
			if len(versions) == 1 && versions[0].available(home, command) {
				continue
			}
		}
		return fmt.Errorf("Homebrew kept: %s is moving to %s. Run dotfiles sync --manual-packages, review the files, then dotfiles mise tools --apply and verify the replacement", name, tool)
	}
	return nil
}

func (v toolVersion) available(home, name string) bool {
	if !v.Installed || !v.Active || v.Version == "" || !filepath.IsAbs(v.InstallPath) {
		return false
	}
	for _, cmd := range []string{name, strings.TrimSuffix(name, "-cli")} {
		for _, dir := range []string{"bin", ""} {
			path := filepath.Join(v.InstallPath, dir, cmd)
			if maintenance.CheckStandalone(home, path) == nil {
				return true
			}
		}
	}
	return false
}
