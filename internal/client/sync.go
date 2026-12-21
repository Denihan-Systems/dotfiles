package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Denihan-Systems/dotfiles/internal/maintenance"
)

type State struct {
	Received, Published, Applied int
	Head                         string
	Base                         map[string]string
	Retired                      map[string]string `json:",omitempty"`
	Seen                         map[string]bool
	Brew                         *brewState `json:",omitempty"`
	Rules                        string     `json:",omitempty"`
}
type Options struct {
	EnableT3                                    bool
	Dry, Yes, Push, Pull, Daemon, Verbose, Drop bool
	Manual, ShareConfig, SkipUpdate             bool
	Resolve                                     map[string]string
	Restore                                     string
}
type Engine struct {
	Config
	Home, Path string
	Options
	Say      func(string, ...any)
	Confirm  func() bool
	original *Config
}

func (e Engine) statePath() string {
	return filepath.Join(e.Home, ".local/state/dotfiles-v2", digest(derive(e.Key, "state"))[:24]+".json")
}
func (e Engine) load() (State, error) {
	var s State
	b, err := os.ReadFile(e.statePath())
	if errors.Is(err, fs.ErrNotExist) {
		return State{Base: map[string]string{}}, nil
	}
	if err != nil {
		return s, err
	}
	if json.Unmarshal(b, &s) != nil || s.Base == nil || s.Received < 1 || !validKey(s.Head) || s.Applied > s.Received || s.Published > s.Received {
		return s, errors.New("invalid baseline. Preserve it and inspect the state file")
	}
	for _, v := range s.Base {
		if !validKey(v) {
			return s, errors.New("invalid resource baseline")
		}
	}
	return s, nil
}
func (e Engine) save(s State) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if prev, err := os.ReadFile(e.statePath()); err == nil && bytes.Equal(prev, data) {
		return nil
	}
	return atomicFile(e.statePath(), data, true)
}
func (e Engine) run() error {
	if !e.Dry {
		lock, err := maintenance.Lock(e.Home)
		if err != nil {
			return err
		}
		defer lock.Close()
	}
	root, err := os.OpenRoot(e.Home)
	if err != nil {
		return err
	}
	defer root.Close()
	s, err := e.load()
	if err != nil {
		return err
	}
	if e.Daemon {
		if s.Received == 0 {
			return errors.New("sync once before starting the daemon")
		}
		if err = e.checkConfig(); err != nil {
			return fmt.Errorf("restart the daemon: %w", err)
		}
		changed, err := e.localChanges(root, s)
		if err != nil {
			return err
		}
		if !changed {
			return nil
		}
	}
	head, hash, err := e.getChecked(0, e.checkUpdate)
	if err != nil {
		return err
	}
	if err = e.verifyHistory(head, hash, s); err != nil {
		return err
	}
	rules, err := e.prepareRules(head, s)
	if err != nil {
		return err
	}
	if rules.apply {
		if _, err := e.encodeRules(); err != nil {
			return err
		}
	}
	p, err := e.plan(root, head, s)
	if err != nil {
		return err
	}
	if err = e.discover(root, &s); err != nil {
		return err
	}
	if len(p.problems) > 0 {
		return errors.New(strings.Join(p.problems, "\n  "))
	}
	if rules.publish {
		p.publish[rulesID] = rules.data
	}
	incoming := len(p.write)
	bp, err := e.planBrew(&p, &s)
	if err != nil {
		return err
	}
	outgoing := len(p.publish) + len(p.drop)
	if rules.incoming {
		incoming++
	}
	e.Say("  Revision %d · %d outgoing · %d incoming", head.Number, outgoing, incoming)
	if e.Dry {
		e.Say("  Preview only. No changes made.")
		return nil
	}
	if (outgoing+incoming+len(bp.actions)+len(bp.migrations) > 0 || rules.apply) && !e.Yes && !e.Confirm() {
		return errors.New("cancelled. No changes made")
	}
	if head.Number == 0 && outgoing == 0 && e.T3Code {
		// An entirely default T3 installation has no payload to initialize.
		if err := e.applyRules(rules, &s); err != nil {
			return err
		}
		e.Say("  No overrides to publish")
		return nil
	}
	if head.Number == 0 && outgoing == 0 {
		return errors.New("empty store. Run dotfiles push on the device with the files you want to share")
	}
	if err = bp.check(e.Home); err != nil {
		return err
	}
	if err = e.recheck(root, p); err != nil {
		return err
	}
	if outgoing > 0 {
		next := Revision{Number: head.Number + 1, Parent: hash, Time: time.Now().UTC(), Files: maps.Clone(head.Files)}
		for _, id := range slices.Sorted(maps.Keys(p.publish)) {
			next.Files[id] = p.publish[id]
			next.setExecutable(id, p.executable[id])
			next.Changes = append(next.Changes, id)
		}
		for _, id := range p.drop {
			delete(next.Files, id)
			next.setExecutable(id, false)
			next.Changes = append(next.Changes, "untrack "+id)
		}
		b, err := e.seal(next)
		if err != nil {
			return err
		}
		if _, err = e.open(b); err != nil {
			return err
		}
		if err = e.recheck(root, p); err != nil {
			return err
		}
		if _, err = e.request(next.Number, b); err != nil {
			return err
		}
		head = next
		hash = digest(b)
		s.Published = head.Number
		e.Say("  ↑ Published revision %d", head.Number)
	}
	if len(p.write)+len(bp.actions)+len(bp.migrations) > 0 || rules.apply {
		// Don't apply a plan made stale during review or signing.
		_, live, err := e.get(0)
		if err != nil {
			return err
		}
		if live != hash {
			return errors.New("head changed before apply. Retry sync")
		}
	}
	if err = e.applyRules(rules, &s); err != nil {
		return err
	}
	// A removed declaration must never leave a stale baseline that can
	// authorize overwriting a different file if the path is added again.
	for id := range s.Base {
		if !e.tracked(id) {
			if s.Retired == nil {
				s.Retired = map[string]string{}
			}
			s.Retired[id] = s.Base[id]
			delete(s.Base, id)
		}
	}
	for id := range s.Retired {
		if _, ok := head.Files[id]; !ok || e.tracked(id) {
			delete(s.Retired, id)
		}
	}
	s.Received = head.Number
	s.Head = hash
	if err = e.save(s); err != nil {
		return err
	}
	for _, path := range slices.Sorted(maps.Keys(p.local)) {
		before := p.local[path]
		if data, ok := p.write[path]; ok {
			if err = e.checkConfig(); err != nil {
				return err
			}
			if err = apply(root, path, before, data, p.executable[path]); err != nil {
				return err
			}
			e.Say("  ✓ Applied ~/%s", path)
		} else if err = checkLocal(root, path, before); err != nil {
			return err
		}
		for _, id := range e.ids(path) {
			if _, ok := p.baseline[id]; ok {
				if _, exists := head.Files[id]; exists {
					s.Base[id] = head.resourceDigest(id)
				} else {
					delete(s.Base, id)
				}
			}
		}
		if _, ok := p.write[path]; ok {
			if err = e.save(s); err != nil {
				return err
			}
		}
	}
	if err = e.applyBrew(bp); err != nil {
		return err
	}
	if bp.next != nil {
		s.Brew = bp.next
	}
	if !p.pending {
		s.Applied = head.Number
	}
	if err = e.save(s); err != nil {
		return err
	}
	if p.pending {
		e.Say("  Pending changes remain. Run dotfiles sync")
	} else {
		e.Say("  ✓ Revision %d verified", head.Number)
	}
	return nil
}

func (e Engine) verifyHistory(r Revision, hash string, s State) error {
	if r.Number < s.Received {
		return errors.New("server rolled back. Check service and local state")
	}
	if s.Received == 0 {
		return nil
	}
	for r.Number > s.Received {
		hash = r.Parent
		if r.Number == s.Received+1 {
			break
		}
		prev, h, err := e.get(r.Number - 1)
		if err != nil {
			return err
		}
		if hash != h {
			return errors.New("broken revision chain")
		}
		r = prev
	}
	if hash != s.Head {
		return errors.New("divergent revision history")
	}
	return nil
}
func (e Engine) checkConfig() error {
	if e.Path == "" {
		return nil
	}
	cfg, err := loadConfig(e.Path)
	if err != nil {
		return err
	}
	expected := e.Config
	if e.original != nil {
		expected = *e.original
	}
	if !reflect.DeepEqual(cfg, expected) {
		return errors.New("configuration changed. Retry sync")
	}
	return nil
}
func (e Engine) recheck(root *os.Root, p plan) error {
	if err := e.checkConfig(); err != nil {
		return err
	}
	for path, f := range p.local {
		if err := checkLocal(root, path, f); err != nil {
			return err
		}
	}
	return nil
}
func (e Engine) ids(path string) []string {
	keys := e.settingKeys(path)
	if len(keys) == 0 {
		return []string{path}
	}
	var ids []string
	for _, key := range keys {
		ids = append(ids, path+"#"+key)
	}
	return ids
}

type plan struct {
	legacyShortcuts          string
	local                    map[string]file
	executable               map[string]bool
	write, publish, baseline map[string]string
	problems, drop           []string
	pending                  bool
}

func direction(base string, l string, hasL bool, r string, hasR bool) string {
	switch {
	case !hasL && !hasR:
		return "absent"
	case !hasL && base != "":
		return "missing"
	case !hasL:
		return "incoming"
	case !hasR && base != "":
		return "removed"
	case !hasR:
		return "outgoing"
	case l == r:
		return "equal"
	case base == "":
		return "preexisting"
	case digest([]byte(l)) == base:
		return "incoming"
	case digest([]byte(r)) == base:
		return "outgoing"
	default:
		return "conflict"
	}
}
func (e Engine) paths() []string {
	paths := append(slices.Clone(e.Files), slices.Collect(maps.Keys(e.Settings))...)
	paths = append(paths, slices.Collect(maps.Keys(e.JSONSettings))...)
	if e.T3Code {
		paths = append(paths, t3Paths...)
	}
	slices.Sort(paths)
	return paths
}

// The session daemon only pushes. Skip network, decryption and SSH
// verification while the selected content and modes match the applied state.
func (e Engine) localChanges(root *os.Root, s State) (bool, error) {
	for _, path := range e.paths() {
		f, err := readFile(root, path)
		if err != nil {
			return false, err
		}
		data, err := e.project(path, f)
		if err != nil {
			return false, err
		}
		for _, id := range e.ids(path) {
			value, ok := data[id]
			value = resourceValue(value, id == path && f.executable())
			if ok && digest([]byte(value)) != s.Base[id] || !ok && s.Base[id] != "" {
				return true, nil
			}
		}
	}
	return false, nil
}
func (e Engine) tracked(id string) bool {
	path, key, setting := strings.Cut(id, "#")
	if setting {
		return slices.Contains(e.settingKeys(path), key)
	}
	return slices.Contains(e.Files, path)
}
func (e Engine) plan(root *os.Root, head Revision, s State) (plan, error) {
	p := plan{
		local: map[string]file{}, executable: map[string]bool{},
		write: map[string]string{}, publish: map[string]string{}, baseline: map[string]string{},
	}
	if e.Drop {
		if e.Daemon || e.Pull || e.Push || e.Restore != "" || s.Received == 0 || len(e.paths()) == 0 {
			return p, errors.New("drop requires a paired foreground sync with a nonempty selection")
		}
		for _, id := range slices.Sorted(maps.Keys(head.Files)) {
			if id == rulesID || strings.HasPrefix(id, executablePrefix) || e.tracked(id) {
				continue
			}
			previous := s.Base[id]
			if previous == "" {
				previous = s.Retired[id]
			}
			if previous != head.resourceDigest(id) {
				return p, fmt.Errorf("%q has unseen changes. Review it before untracking", id)
			}
			e.Say("  − Untrack ~/%s · keep local file and earlier history", id)
			p.drop = append(p.drop, id)
		}
	}
	if e.EnableT3 {
		if err := e.retireT3Defaults(&p, &head, s); err != nil {
			return p, err
		}
	}
	target := head
	if e.Restore != "" && e.Restore != "latest" {
		n, err := parseRevision(e.Restore)
		if err != nil || n > head.Number {
			return p, errors.New("invalid restore revision")
		}
		target, _, err = e.get(n)
		if err != nil {
			return p, err
		}
	}
	for _, path := range e.paths() {
		f, err := readFile(root, path)
		if err != nil {
			return p, err
		}
		p.local[path] = f
		// Settings-only edits always retain the destination file's mode.
		p.executable[path] = f.executable()
		values, err := e.project(path, f)
		if err != nil {
			return p, err
		}
		if path == t3Keys && p.legacyShortcuts != "" && values[t3KeyDelta] != p.legacyShortcuts {
			return p, errors.New("legacy shortcuts changed. Reconcile the original keybindings file before migration")
		}
		edits := map[string]string{}
		defaults := e.t3Defaults(path)
		for _, id := range e.ids(path) {
			l, hasL := values[id]
			r, hasR := head.Files[id]
			if err = validateText(id, r); err != nil {
				return p, err
			}
			localX, remoteX := id == path && f.executable(), head.executable(id)
			d := direction(s.Base[id], resourceValue(l, localX), hasL, resourceValue(r, remoteX), hasR)
			if defaults != nil {
				key := strings.TrimPrefix(id, path+"#")
				d, err = e.compareT3(path, key, defaults[key], f, s.Base[id], l, r, hasR)
				if err != nil {
					return p, err
				}
			}
			if e.Restore != "" {
				if d == "missing" || (defaults != nil && !f.Exists) {
					d = "incoming"
				}
				if d == "equal" || d == "incoming" || (defaults != nil && d == "absent") {
					v, ok := target.Files[id]
					if defaults != nil && v == defaults[strings.TrimPrefix(id, path+"#")] {
						v = ""
					}
					if ok || defaults != nil {
						if err = validateText(id, v); err != nil {
							return p, err
						}
						remoteX = target.executable(id)
						if (!hasL && defaults == nil) || v != l || localX != remoteX {
							d = "incoming"
							r = v
						} else {
							d = "equal"
						}
					} else {
						d = "absent"
					}
				} else if d == "outgoing" {
					d = "dirty"
				}
			}
			// A different mode on identical text or an existing JSON default
			// can be resolved in place without moving the file.
			if d == "preexisting" && (l == r || e.JSONSettings[path] != nil) {
				d = "conflict"
			}
			if e.Resolve[id] != "" && d != "conflict" {
				return p, fmt.Errorf("%s is no longer conflicted. Review again", id)
			}
			if d == "conflict" {
				switch e.Resolve[id] {
				case "local":
					d = "outgoing"
				case "remote":
					d = "incoming"
				}
			}
			// Automatic publication never removes an override, changes execution
			// policy, or replaces keyboard customizations without review.
			reviewT3 := defaults != nil && (l == "" || path == t3Keys || path == t3Server)
			if e.Daemon && d == "outgoing" && (reviewT3 || localX != remoteX || s.Base[id] == "" ||
				slices.Contains(e.Review, path) || strings.Contains(l, "tool_permissions") || strings.Contains(r, "tool_permissions")) {
				d = "review"
			}
			switch d {
			case "equal":
				p.baseline[id] = head.Files[id]
				if e.Verbose {
					e.Say("  ✓ Unchanged ~/%s", id)
				}
			case "absent":
				if defaults != nil {
					p.baseline[id] = ""
					continue
				}
				e.Say("  · Absent ~/%s", id)
			case "incoming":
				if e.Push {
					p.pending = true
					e.Say("  · Pending download ~/%s", id)
					continue
				}
				if defaults != nil && r == "" {
					e.Say("  ↓ Reset ~/%s to default", id)
				} else {
					e.describeResource("↓", id, l, r, hasL, localX, remoteX)
				}
				if id == path {
					p.executable[path] = remoteX
				}
				edits[id] = r
				p.baseline[id] = head.Files[id]
			case "outgoing":
				if e.Pull {
					p.pending = true
					e.Say("  · Pending upload ~/%s", id)
					continue
				}
				if defaults != nil && l == "" {
					e.Say("  ↑ Stop sharing ~/%s (reset)", id)
					p.drop = append(p.drop, id)
					p.baseline[id] = ""
					continue
				}
				e.describeResource("↑", id, r, l, hasR, remoteX, localX)
				p.publish[id] = l
				p.baseline[id] = l
			default:
				hint := map[string]string{
					"preexisting": "move the existing file to a backup outside the tracked path, then rerun pull",
					"conflict":    "merge manually, then sync --resolve local:" + id + " or choose --resolve remote:" + id,
					"missing":     "use restore latest to recover or remove the path from config",
					"removed":     "check history before re-adding the resource",
					"dirty":       "sync your local work before restoring",
					"review":      "run an interactive sync before auto-push",
				}[d]
				if d == "conflict" && localX != remoteX {
					side := "remote"
					if localX {
						side = "local"
					}
					hint = "only the " + side + " copy is executable by the owner. " + hint
				}
				p.problems = append(p.problems, fmt.Sprintf("%s ~/%s — %s", d, id, hint))
			}
		}
		if len(edits) > 0 {
			data, err := e.render(path, f, edits)
			if err != nil {
				return p, err
			}
			got, err := e.project(path, file{Text: data, Exists: true})
			if err != nil {
				return p, err
			}
			for k, v := range edits {
				if x, ok := got[k]; (!ok && defaults == nil) || x != v {
					return p, fmt.Errorf("%s: unsafe round trip", k)
				}
			}
			p.write[path] = data
		}
	}
	// A local override can replace a legacy default in the same revision.
	// Never drop the replacement after publishing it.
	if e.EnableT3 {
		p.drop = slices.DeleteFunc(p.drop, func(id string) bool { _, ok := p.publish[id]; return ok })
	}
	for id := range e.Resolve {
		if _, ok := p.publish[id]; !ok {
			if _, ok = p.baseline[id]; !ok {
				return p, fmt.Errorf("unknown resolution target %q", id)
			}
		}
	}
	return p, nil
}

func (e Engine) describeResource(arrow, id, before, after string, exists, beforeX, afterX bool) {
	if !exists || before != after {
		e.describe(arrow, id, before, after, exists)
	}
	if beforeX != afterX {
		change := "u-x"
		if afterX {
			change = "u+x"
		}
		e.Say("  %s Owner execute %s ~/%s", arrow, change, id)
	}
}

func verb(exists bool) string {
	if exists {
		return "Update"
	}
	return "Create"
}
func generatedConfig(path string) bool {
	dir, name := filepath.Split(path)
	switch path {
	case ".config/raycast/extensions", ".config/mise/locks",
		".config/herdr-app/mods", ".config/herdr-app/icons", ".config/herdr-app/frame",
		".config/herdr-app/data", ".config/herdr-app/telemetry", ".config/herdr-app/update-notes-media":
		return true
	}
	if dir == ".config/vite-plus/" && (name == "env" || strings.HasPrefix(name, "env.") || name == "vp.ps1") {
		return true
	}
	return strings.HasSuffix(name, "-cache") || strings.HasSuffix(name, ".bak") || strings.HasSuffix(name, ".lock") || strings.HasSuffix(name, "-receipt.json") ||
		slices.Contains([]string{"node_modules", "cache", "logs", "backups", "state", "tmp"}, name)
}

func (e Engine) discover(root *os.Root, s *State) error {
	// A bootstrap pull can run in a staging directory. Learn the real
	// machine’s existing files silently once it is in place.
	if !e.Discover || e.Daemon || (e.Pull && s.Received == 0) {
		return nil
	}
	count := 0
	seen := s.Seen
	for path := range seen {
		for dir := path; dir != "."; dir = filepath.Dir(dir) {
			if generatedConfig(dir) {
				delete(seen, path)
				break
			}
			if filepath.Dir(dir) == dir {
				break
			}
		}
	}
	first := seen == nil
	if first {
		seen = map[string]bool{}
	}
	err := fs.WalkDir(root.FS(), ".config", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
				return nil
			}
			return err
		}
		if p == ".config" {
			return nil
		}
		if generatedConfig(p) || !validPath(p) || strings.HasPrefix(d.Name(), ".") || strings.Count(p, "/") > 5 {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() && !seen[p] {
			if !first && !slices.Contains(e.Files, p) && e.settingKeys(p) == nil {
				count++
				if count <= 10 {
					e.Say("  + New file %q · add to files to share", p)
				}
			}
			seen[p] = true
		}
		return nil
	})
	if count > 10 {
		e.Say("  + %d more new files in ~/.config", count-10)
	}
	s.Seen = seen
	return err
}

// Describe the edited span without printing file contents or secret values.
func summary(old, next string, exists bool) string {
	if !exists {
		return fmt.Sprintf(" · %d bytes", len(next))
	}
	a, b := strings.Split(old, "\n"), strings.Split(next, "\n")
	line := 1
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		line++
		a = a[1:]
		b = b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a = a[:len(a)-1]
		b = b[:len(b)-1]
	}
	return fmt.Sprintf(" · line %d · %d → %d lines · %d → %d bytes", line, len(a), len(b), len(old), len(next))
}

func (e Engine) export(id, out string, n int) error {
	if id == "" || out == "" || n < 0 {
		return errors.New("provide --path RESOURCE --out NEW_FILE and an optional --revision N")
	}
	if id != rulesID && !e.tracked(id) {
		return errors.New("resource is not tracked")
	}
	s, err := e.load()
	if err != nil {
		return err
	}
	head, h, err := e.get(0)
	if err != nil {
		return err
	}
	if err = e.verifyHistory(head, h, s); err != nil {
		return err
	}
	if n > head.Number {
		return errors.New("revision does not exist")
	}
	if n > 0 {
		head, _, err = e.get(n)
		if err != nil {
			return err
		}
	}
	data, ok := head.Files[id]
	if !ok {
		return errors.New("resource absent from this revision")
	}
	if err = validateText(id, data); err != nil {
		return err
	}
	return atomicFile(out, []byte(data), false)
}
