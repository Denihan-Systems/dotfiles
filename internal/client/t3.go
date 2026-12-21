package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const (
	t3Client   = ".t3/userdata/client-settings.json"
	t3Server   = ".t3/userdata/settings.json"
	t3Keys     = ".t3/userdata/keybindings.json"
	t3KeyDelta = t3Keys + "#overrides"
)

var t3Paths = []string{t3Client, t3Server, t3Keys}

func (c Config) t3Path(path string) bool { return c.T3Code && slices.Contains(t3Paths, path) }

func (c Config) t3Defaults(path string) map[string]string {
	if !c.T3Code {
		return nil
	}
	switch path {
	case t3Client:
		return t3ClientDefaults
	case t3Server:
		if !c.T3Automation {
			return t3ServerDefaults
		}
		defs := maps.Clone(t3ServerDefaults)
		maps.Copy(defs, t3AutomationDefaults)
		return defs
	case t3Keys:
		return map[string]string{"overrides": "{}"}
	}
	return nil
}

// No serialized JSON value is the empty string. Absence is the inherited
// value and can be compared with the same three-way logic as an edit.
func t3Direction(base, local, remote string) string {
	if local == "" && remote == "" {
		return "absent"
	}
	if local == remote {
		return "equal"
	}
	unchanged := func(v string) bool { return v == "" && base == "" || v != "" && digest([]byte(v)) == base }
	if unchanged(local) {
		return "incoming"
	}
	if unchanged(remote) {
		return "outgoing"
	}
	return "conflict"
}

func (e Engine) compareT3(path, key, def string, f file, base, l, r string, hasR bool) (string, error) {
	id := path + "#" + key
	// A paired device may still have a baseline from the old JSON selector.
	if base == digest([]byte(def)) {
		base = ""
	}
	if hasR && (r == "" || r == def) {
		return "", fmt.Errorf("%s: unexpected shared default. Run sync --t3-code", id)
	}
	if base != "" && l == "" && e.Restore == "" {
		if !f.Exists {
			return "", fmt.Errorf("missing ~/%s. Recover it before syncing T3 Code", path)
		}
		// T3 materializes client defaults but omits server defaults.
		// A disappeared client field could be a rename or a partial file.
		if path == t3Client {
			obj, err := jsonObject(path, f)
			if err != nil {
				return "", err
			}
			raw, err := t3Read(obj, key)
			if err != nil || raw == nil {
				return "", fmt.Errorf("missing ~/%s. Review the client settings before syncing", id)
			}
		}
	}

	return t3Direction(base, l, r), nil
}

// Stage the change in memory. Use the same confirmation, stale config check,
// and atomic config write as adoption of tracking rules from another device.
func (e *Engine) prepareRules(head Revision, s State) (rulesPlan, error) {
	if !e.EnableT3 {
		return e.planRules(head, s)
	}
	if e.Drop || e.Daemon || e.Push || e.Pull || e.Restore != "" || e.Path == "" {
		return rulesPlan{}, errors.New("--t3-code requires a full sync without --drop-untracked")
	}
	original := e.Config
	e.T3Code = true
	e.Files = slices.DeleteFunc(slices.Clone(e.Files), func(p string) bool { return p == t3Keys })
	e.JSONSettings = maps.Clone(e.JSONSettings)
	for _, path := range []string{t3Client, t3Server} {
		for _, k := range e.JSONSettings[path] {
			if _, ok := e.t3Defaults(path)[k]; !ok && path+"#"+k != t3Folded && path+"#"+k != t3LayoutTime {
				return rulesPlan{}, fmt.Errorf("review existing selection %s#%s before switching to T3 Code overrides", path, k)
			}
		}
		delete(e.JSONSettings, path)
	}
	if len(e.JSONSettings) == 0 {
		e.JSONSettings = nil
	}
	if err := e.validate(); err != nil {
		return rulesPlan{}, err
	}
	p, err := e.planRules(head, s)
	if err != nil {
		return p, err
	}
	if !e.T3Code {
		return p, errors.New("shared rules changed. Reconcile before switching to T3 Code overrides")
	}
	if !original.T3Code {
		e.original = &original
		p.apply = true
		e.Say("  · Switch to portable T3 Code overrides. Review shortcuts and preference changes before applying")
	}
	return p, nil
}

const (
	t3Folded     = t3Server + "#projectSettingsFolded"
	t3LayoutTime = t3Client + "#sidebarRowLayoutSetAt"
)

// Retire only known legacy resources that this device has already verified.
// The planner verifies any custom legacy shortcuts against the local patch.
func (e Engine) retireT3Defaults(p *plan, head *Revision, s State) error {
	head.Files = maps.Clone(head.Files)
	for _, id := range slices.Sorted(maps.Keys(head.Files)) {
		path, key, _ := strings.Cut(id, "#")
		if !e.t3Path(path) {
			continue
		}
		value := head.Files[id]
		switch id {
		case t3Keys:
			delta, err := projectT3Keys(file{Text: value, Exists: true})
			if err != nil {
				return err
			}
			if len(delta) > 0 {
				// Check the exact local input again during the normal plan recheck.
				// Never retire a custom shortcut set based only on an old baseline.
				p.legacyShortcuts = delta[t3KeyDelta]
			}
		case t3Folded, t3LayoutTime:
		default:
			def, ok := e.t3Defaults(path)[key]
			if !ok || value != def {
				continue
			}
		}
		if s.Base[id] != head.resourceDigest(id) && s.Retired[id] != head.resourceDigest(id) {
			return fmt.Errorf("%s has unseen changes. Sync legacy rules before migration", id)
		}
		e.Say("  − Retire legacy ~/%s · keep local file and earlier history", id)
		p.drop = append(p.drop, id)
		delete(head.Files, id)
	}
	return nil
}

// Parse every traversed object with duplicate detection. Keep unknown
// siblings as raw JSON, including numbers too large for float64.
type t3Object = map[string]json.RawMessage

func t3Child(obj t3Object, key string) (t3Object, error) {
	raw, ok := obj[key]
	return jsonObject(key, file{Exists: ok, Text: string(raw)})
}

func t3Read(obj t3Object, key string) (json.RawMessage, error) {
	name, rest, nested := strings.Cut(key, ".")
	if !nested {
		return obj[name], nil
	}
	child, err := t3Child(obj, name)
	if err != nil {
		return nil, err
	}
	if name == "codex" || name == "claudeAgent" {
		if driver, ok := child["driver"]; obj[name] != nil && (!ok || string(driver) != `"`+name+`"`) {
			return nil, fmt.Errorf("incompatible provider %s", name)
		}
	}
	return t3Read(child, rest)
}

func t3Set(obj t3Object, key, value string) error {
	name, rest, nested := strings.Cut(key, ".")
	if !nested {
		if value == "" {
			delete(obj, name)
			return nil
		}
		obj[name] = json.RawMessage(value)
		return nil
	}
	child, err := t3Child(obj, name)
	if err != nil {
		return err
	}
	// The desktop decoder requires complete objects for these preferences.
	// Materialize defaults only on the receiving device.
	if obj[name] == nil && value != "" {
		switch name {
		case "readAloud":
			child = t3Object{"provider": json.RawMessage(`"off"`), "environmentId": json.RawMessage("null"), "model": json.RawMessage(`""`), "voice": json.RawMessage(`""`)}
			fallthrough
		case "speechPostProcessingPrompt":
			for k, v := range t3ClientDefaults {
				if leaf, ok := strings.CutPrefix(k, name+"."); ok {
					child[leaf] = json.RawMessage(v)
				}
			}
		case "claudeAgent", "codex":
			// Both are implicit built-in instances, enabled on a fresh installation.
			child["driver"] = json.RawMessage(`"` + name + `"`)
		}
	}
	if err = t3Set(child, rest, value); err != nil {
		return err
	}
	if len(child) == 0 {
		delete(obj, name)
		return nil
	}
	obj[name], err = json.Marshal(child)
	return err
}

func (c Config) projectT3(path string, f file) (map[string]string, error) {
	if path == t3Keys {
		return projectT3Keys(f)
	}
	obj, err := jsonObject(path, f)
	if err != nil {
		return nil, err
	}
	if path == t3Server && obj["idleCompaction"] == nil && obj["compactIdleThreads"] != nil && string(obj["compactIdleThreads"]) != "false" {
		return nil, errors.New("review legacy compactIdleThreads in T3 Code before syncing")
	}
	values := map[string]string{}
	for key, def := range c.t3Defaults(path) {
		id := path + "#" + key
		raw, err := t3Read(obj, key)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", id, err)
		}
		if raw == nil || (string(raw) == "null" && (key == "favorites" || key == "providerModelPreferences")) {
			continue
		}
		v, err := t3Value(key, def, raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", id, err)
		}
		if v == def {
			continue
		}
		if err := validateText(id, key+"="+v); err != nil {
			return nil, err
		}
		values[id] = v
	}
	return values, nil
}

func (c Config) renderT3(path string, f file, edits map[string]string) (string, error) {
	if path == t3Keys {
		return renderT3Keys(edits[t3KeyDelta])
	}
	obj, err := jsonObject(path, f)
	if err != nil {
		return "", err
	}
	for key, def := range c.t3Defaults(path) {
		v, ok := edits[path+"#"+key]
		if !ok {
			continue
		}
		// An empty model list suppresses re-import from legacy client data.
		if v == "" && (path == t3Client || key == "favorites" || key == "providerModelPreferences") {
			v = def
		}
		if err = t3Set(obj, key, v); err != nil {
			return "", err
		}
	}
	out, err := json.MarshalIndent(obj, "", "  ")
	if err != nil || len(out) >= 1<<20 {
		return "", fmt.Errorf("%s: invalid or oversized T3 Code preference file", path)
	}
	return string(out) + "\n", nil
}
