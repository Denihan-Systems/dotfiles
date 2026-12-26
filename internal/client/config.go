package client

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/BurntSushi/toml"

	"github.com/Denihan-Systems/dotfiles/internal/protocol"
)

type Signing struct {
	Enabled   bool   `toml:"enabled"`
	PublicKey string `toml:"public_key"`
}
type Config struct {
	ReleaseEndpoint  string               `toml:"release_endpoint,omitempty"`
	ReleasePublicKey string               `toml:"release_public_key"`
	Installers       map[string]Installer `toml:"installers"`
	Endpoint         string               `toml:"endpoint"`
	Key              string               `toml:"key"`
	Files            []string             `toml:"files"`
	Review           []string             `toml:"review"`
	Discover         bool                 `toml:"discover"`
	SyncConfig       bool                 `toml:"sync_config"`
	ManualPackages   bool                 `toml:"manual_packages"`
	Signing          Signing              `toml:"signing"`
	Standalone       map[string]string    `toml:"standalone"`
	// Only the selected keys are shared. The rest of each file stays local.
	ResetSettings []string            `toml:"reset_settings,omitempty"`
	JSONSettings  map[string][]string `toml:"json_settings,omitempty"`
	Settings      map[string][]string `toml:"settings"`
}

var validKey = protocol.ValidKey
var validPublicKey = regexp.MustCompile("^ssh-ed25519 [A-Za-z0-9+/=]+$").MatchString
var simple = regexp.MustCompile("^[A-Za-z0-9_+.-]+$").MatchString
var sensitivePath = regexp.MustCompile(`(?i)(^|/)(\.env($|\.)|\.netrc|\.npmrc|\.aws|\.gnupg|\.git(/|$)|\.codex|\.config/dotfiles|\.local/state|\.config/op/(config|plugins/)|id_[^/]+|[^/]*(secret|history|credentials|token|password|cookie|session|hosts\.yml|\.pem$|\.key$|\.sqlite|\.db$))`)
var configKey = regexp.MustCompile(`(?im)^\s*key\s*=\s*["\x27]?[a-f0-9]{64}`)
var secret = regexp.MustCompile(`(?i)(-----BEGIN [^\n]*PRIVATE KEY|github_pat_|gh[pousr]_[a-z0-9]{20,}|sk-[a-z0-9_-]{20,}|AKIA[A-Z0-9]{16}|://[^/\s]+:[^/\s]+@|(?i:bearer)\s+[a-z0-9_.-]{12,}|(api[_-]?key|token|password|secret|private[_-]?key|authorization)["']?\s*[:=]\s*["']?[^$\s"'#]{3,})`)

func validateText(p, s string) error {
	if len(s) > 1<<20 || !utf8.ValidString(s) || strings.IndexByte(s, 0) >= 0 {
		return fmt.Errorf("%s: expected UTF-8 text up to 1 MiB", p)
	}
	if secret.MatchString(s) || configKey.MatchString(s) {
		return fmt.Errorf("%s: possible credential. Remove it or untrack the file", p)
	}
	return nil
}
func validPath(p string) bool {
	return strings.IndexFunc(p, unicode.IsControl) < 0 && fs.ValidPath(p) && p != "." && !strings.ContainsAny(p, "#\\\r\n\t\x00") && !sensitivePath.MatchString(p) && !strings.HasPrefix(p, "~") && (!strings.HasPrefix(strings.ToLower(p), ".ssh/") || p == ".ssh/config" || p == ".ssh/allowed_signers")
}
func validOrigin(origin string) bool {
	u, err := url.Parse(origin)
	return err == nil && u.Hostname() != "" && u.User == nil && origin == u.Scheme+"://"+u.Host &&
		(u.Scheme == "https" || (u.Scheme == "http" && u.Hostname() == "127.0.0.1"))
}

func (c Config) validate() error {
	if !validOrigin(c.Endpoint) {
		return errors.New("endpoint must be an HTTPS origin or http://127.0.0.1:PORT")
	}
	if c.ReleaseEndpoint != "" && !validOrigin(c.ReleaseEndpoint) {
		return errors.New("release_endpoint must be an HTTPS origin or http://127.0.0.1:PORT")
	}
	if !validKey(c.Key) {
		return errors.New("key must be 32 bytes in lowercase hex")
	}
	if c.Signing.Enabled && !validPublicKey(c.Signing.PublicKey) {
		return errors.New("set signing.public_key to an Ed25519 SSH public key without comment")
	}
	if c.ReleasePublicKey != "" && !validPublicKey(c.ReleasePublicKey) {
		return errors.New("set release_public_key to the maintainer’s Ed25519 SSH public key without comment")
	}
	paths := map[string]bool{}
	for _, p := range c.Files {
		if retiredResource(p) || !validPath(p) || paths[strings.ToLower(p)] {
			return fmt.Errorf("unsafe or duplicate file %q", p)
		}
		paths[strings.ToLower(p)] = true
	}
	for _, selections := range []map[string][]string{c.Settings, c.JSONSettings} {
		for p, keys := range selections {
			if retiredResource(p) || !validPath(p) || paths[strings.ToLower(p)] || len(keys) == 0 {
				return fmt.Errorf("invalid settings file %q", p)
			}
			paths[strings.ToLower(p)] = true
			seen := map[string]bool{}
			for _, k := range keys {
				if (!simple(k) && !(c.JSONSettings[p] != nil && nestedSelector(k))) || seen[k] {
					return fmt.Errorf("%s: invalid or duplicate setting", p)
				}
				if c.JSONSettings[p] != nil {
					for other := range seen {
						a, b := strings.TrimPrefix(k, "/"), strings.TrimPrefix(other, "/")
						if strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/") {
							return fmt.Errorf("%s: overlapping JSON settings", p)
						}
					}
				}
				seen[k] = true
			}
		}
	}
	resets := map[string]bool{}
	for _, id := range c.ResetSettings {
		path, key, ok := strings.Cut(id, "#")
		if !ok || !slices.Contains(c.settingKeys(path), key) || resets[id] {
			return fmt.Errorf("invalid or duplicate reset setting %q", id)
		}
		resets[id] = true
	}
	for _, p := range c.Review {
		if !slices.Contains(c.Files, p) && c.settingKeys(p) == nil {
			return fmt.Errorf("review path %q is not tracked. Remove it from review too or add it to files", p)
		}
	}
	for name, tool := range c.Standalone {
		if !simple(name) || !simple(tool) {
			return errors.New("standalone entries must map names to executable names")
		}
	}
	_, err := c.providers()
	return err
}
func (c Config) settingKeys(path string) []string {
	if keys := c.JSONSettings[path]; keys != nil {
		return keys
	}
	return c.Settings[path]
}

func loadConfig(path string) (Config, error) {
	return readConfig(path, false)
}

// Allow self-update to recover from fields introduced by a newer client.
// Still require private permissions, a valid endpoint, credentials and key.
func readConfig(path string, allowNewFields bool) (Config, error) {
	c, legacy, _, err := decodeConfig(path, allowNewFields)
	if err != nil {
		return c, err
	}
	if legacy && !allowNewFields {
		return c, errors.New("legacy tracking found. Preview dotfiles migrate -n before syncing")
	}
	return c, c.validate()
}
func decodeConfig(path string, allowNewFields bool) (Config, bool, []byte, error) {
	var disk legacyConfig
	var c Config
	st, e := os.Lstat(path)
	if e != nil {
		return c, false, nil, e
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 {
		return c, false, nil, errors.New("expected a private regular config file. Run chmod 600 on the config")
	}
	data, e := os.ReadFile(path)
	if e != nil {
		return c, false, nil, e
	}
	meta, e := toml.Decode(string(data), &disk)
	c = disk.Config
	if e != nil {
		return c, false, nil, errors.New("cannot parse TOML config. Check quoting and duplicate keys")
	}
	if !allowNewFields && len(meta.Undecoded()) > 0 {
		return c, false, nil, fmt.Errorf("unknown config field %q. Check spelling or run dotfiles self-update", meta.Undecoded()[0])
	}
	for _, p := range c.Files {
		if filepath.Clean(path) == filepath.Join(os.Getenv("HOME"), p) {
			return c, false, nil, errors.New("cannot track the private config")
		}
	}
	legacy := disk.clean()
	return disk.Config, legacy, data, nil
}
func initConfig(path, endpoint string) error {
	c := Config{Endpoint: endpoint, Key: generateKey(), Files: bundled.Files.Initial, Review: bundled.Files.Review}
	if e := c.validate(); e != nil {
		return e
	}
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	var selections strings.Builder
	if err := toml.NewEncoder(&selections).Encode(map[string][]string{"files": c.Files, "review": c.Review}); err != nil {
		return err
	}
	return atomicFile(path, []byte(fmt.Sprintf(`endpoint = %q
key = %q
discover = true
# release_endpoint = "https://updates.example.org" # optional signed release origin
# release_public_key = "ssh-ed25519 ..." # maintainer key for CLI updates
%s
[signing]
enabled = false
public_key = ""
`, endpoint, c.Key, selections.String())), false)
}
