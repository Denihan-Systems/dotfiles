package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// Reserved snapshot resource. Never interpret an uploaded config as client credentials.
const rulesID = "#tracking"

type trackingRules struct {
	Files, Review []string
	Settings      map[string][]string
	Discover      bool
	Standalone    map[string]string
	JSONSettings  map[string][]string `json:",omitempty"`
	ResetSettings []string            `json:",omitempty"`
}

func (c Config) rules() trackingRules {
	return trackingRules{
		Files: c.Files, Review: c.Review, Settings: c.Settings, Discover: c.Discover,
		Standalone: c.Standalone, JSONSettings: c.JSONSettings,
		ResetSettings: c.ResetSettings,
	}
}

func (c *Config) setRules(r trackingRules) {
	c.Files, c.Review, c.Settings, c.Discover, c.Standalone = r.Files, r.Review, r.Settings, r.Discover, r.Standalone
	c.JSONSettings, c.ResetSettings = r.JSONSettings, r.ResetSettings
}

type rulesPlan struct {
	data                     string
	publish, apply, incoming bool
}

func (e *Engine) planRules(head Revision, s State) (rulesPlan, error) {
	var p rulesPlan
	if !e.SyncConfig && !e.ShareConfig {
		return p, nil
	}
	if e.Daemon || e.Restore != "" || e.Pull || e.Push {
		// A removed selection must never be mistaken for an intentional reset
		// by a one-way command still using the previous rules.
		if len(e.ResetSettings) > 0 {
			local, _ := json.Marshal(e.rules())
			if head.Files[rulesID] != string(local) || s.Rules != digest(local) {
				return p, errors.New("reset settings require current shared rules. Review a full sync first")
			}
		}

		return p, nil
	}
	local, _ := json.Marshal(e.rules())
	remote, ok := head.Files[rulesID]
	p.data = string(local)
	original := e.Config
	if e.ShareConfig && !e.SyncConfig {
		p.apply = true
		e.SyncConfig = true
		e.Say("  · Enable tracking rule sync on this device")
	}
	d := direction(s.Rules, string(local), true, remote, ok)
	switch d {
	case "equal":
	case "outgoing":
		p.publish = true
		if ok {
			var old trackingRules
			if json.Unmarshal([]byte(remote), &old) == nil {
				e.describeRules(old, e.rules())
			}
		}
		e.Say("  ↑ Share tracking rules and standalone checks")
	case "incoming", "preexisting":
		if d == "preexisting" && !e.ShareConfig {
			return p, errors.New("different shared tracking rules. Review dotfiles sync --sync-config -n before joining with --sync-config")
		}
		var r trackingRules
		if json.Unmarshal([]byte(remote), &r) != nil {
			return p, errors.New("invalid shared tracking rules")
		}
		canonical, _ := json.Marshal(r)
		if string(canonical) != remote {
			return p, errors.New("noncanonical shared tracking rules")
		}
		e.setRules(r)
		if err := e.validate(); err != nil {
			return p, err
		}
		p.apply = true
		p.incoming = true
		p.data = remote
		e.describeRules(original.rules(), r)
		e.Say("  ↓ Adopt shared tracking rules and standalone checks")
	default:
		return p, errors.New("tracking rule conflict. Compare dotfiles export --path '#tracking' --out rules.json with your config and reconcile both selections")
	}
	if p.apply {
		e.original = &original
		if e.Path == "" {
			return p, errors.New("private config path required")
		}
	}
	return p, nil
}

// Validate the private file before publication, including in previews.
func (e Engine) encodeRules() ([]byte, error) {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(e.Config); err != nil {
		return nil, err
	}
	data := buf.Bytes()
	// Simply enabling sharing can keep the existing comments and layout.
	if e.SyncConfig && !e.original.SyncConfig && reflect.DeepEqual(e.original.rules(), e.rules()) {
		raw, err := os.ReadFile(e.Path)
		if err != nil {
			return nil, err
		}
		if !bytes.Contains(bytes.ToLower(raw), []byte("sync_config")) {
			data = append([]byte("sync_config = true\n"), raw...)
		}
	}
	var check Config
	if _, err := toml.Decode(string(data), &check); err != nil || !reflect.DeepEqual(check, e.Config) {
		return nil, errors.New("cannot safely round-trip the private TOML")
	}
	return data, nil
}
func (e *Engine) applyRules(p rulesPlan, s *State) error {
	if p.apply {
		data, err := e.encodeRules()
		if err != nil {
			return err
		}
		if err := e.checkConfig(); err != nil {
			return err
		}
		if err := atomicFile(e.Path, data, true); err != nil {
			return err
		}
		e.original = nil
	}
	if p.data != "" {
		s.Rules = digest([]byte(p.data))
	}
	return nil
}

var settingLine = regexp.MustCompile(`^\s*"?([A-Za-z_][A-Za-z_0-9.-]*)"?\s*[:=]\s*(.*)$`)

func fieldValues(text string) map[string]string {
	result := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		if match := settingLine.FindStringSubmatch(line); match != nil {
			result[match[1]] += match[2] + "\n"
		}
	}
	return result
}
func (e Engine) describe(arrow, id, before, after string, exists bool) {
	if id == software {
		old, err := decodeSoftware(before)
		if !exists {
			old, err = packagesSet{}, nil
		}
		next, err2 := decodeSoftware(after)
		if err == nil && err2 == nil {
			ids := changes(old, next)
			for _, name := range ids {
				op := "Unshare"
				if next[name] {
					op = "Share"
				}
				e.Say("  %s %s %s", arrow, op, name)
			}
			if len(ids) > 0 {
				return
			}
		}
	}
	e.Say("  %s %s ~/%s%s", arrow, verb(exists), id, summary(before, after, exists))
	if !exists || (!strings.HasSuffix(id, ".toml") && !strings.HasSuffix(id, ".json")) {
		return
	}
	a, b := fieldValues(before), fieldValues(after)
	keys := maps.Clone(a)
	maps.Copy(keys, b)
	var fields []string
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		if a[k] != b[k] {
			fields = append(fields, k)
		}
	}
	if len(fields) > 0 {
		if len(fields) > 10 {
			fields = append(fields[:10], fmt.Sprintf("+%d more", len(fields)-10))
		}
		e.Say("    Changed settings · %s", strings.Join(fields, ", "))
	}
}

func (e Engine) describeRules(a, b trackingRules) {
	if !slices.Equal(a.ResetSettings, b.ResetSettings) {
		for _, id := range a.ResetSettings {
			if !slices.Contains(b.ResetSettings, id) {
				e.Say("    Stop sharing resets for %s", id)
			}
		}
		for _, id := range b.ResetSettings {
			if !slices.Contains(a.ResetSettings, id) {
				e.Say("    Share resets for %s", id)
			}
		}
	}
	for _, p := range a.Files {
		if !slices.Contains(b.Files, p) {
			e.Say("    Stop tracking ~/%s", p)
		}
	}
	for _, p := range b.Files {
		if !slices.Contains(a.Files, p) {
			e.Say("    Track ~/%s", p)
		}
	}
	if !slices.Equal(a.Review, b.Review) {
		e.Say("    Change review list")
	}
	if !maps.Equal(a.Standalone, b.Standalone) {
		e.Say("    Change standalone tools")
	}
	e.describeSettings("flat", a.Settings, b.Settings)
	e.describeSettings("JSON", a.JSONSettings, b.JSONSettings)
	if a.Discover != b.Discover {
		e.Say("    Discovery enabled: %t", b.Discover)
	}
}

func (e Engine) describeSettings(format string, before, after map[string][]string) {
	describe := func(action string, from, to map[string][]string) {
		for _, path := range slices.Sorted(maps.Keys(from)) {
			for _, key := range from[path] {
				if !slices.Contains(to[path], key) {
					e.Say("    %s ~/%s#%s (%s)", action, path, key, format)
				}
			}
		}
	}
	describe("Stop tracking", before, after)
	describe("Track", after, before)
}
