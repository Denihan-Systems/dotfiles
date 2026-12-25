package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Denihan-Systems/dotfiles/internal/maintenance"
)

// Only the migration reader knows the former application schema. Neither
// migration nor normal sync opens the retired application's files.
type legacyConfig struct {
	Config
	T3Code       *bool `toml:"t3_code"`
	T3Automation *bool `toml:"t3_automation"`
}

func retiredResource(id string) bool {
	path, _, _ := strings.Cut(id, "#")
	switch strings.ToLower(path) {
	case ".t3/userdata/client-settings.json", ".t3/userdata/settings.json", ".t3/userdata/keybindings.json":
		return true
	}
	return false
}

func (r *trackingRules) clean() bool {
	changed := false
	remove := func(id string) bool {
		if !retiredResource(id) {
			return false
		}
		changed = true
		return true
	}
	r.Files = slices.DeleteFunc(r.Files, remove)
	r.Review = slices.DeleteFunc(r.Review, remove)
	r.ResetSettings = slices.DeleteFunc(r.ResetSettings, remove)
	if len(r.ResetSettings) == 0 {
		r.ResetSettings = nil
	}
	for _, m := range []map[string][]string{r.Settings, r.JSONSettings} {
		for path := range m {
			if remove(path) {
				delete(m, path)
			}
		}
	}
	if len(r.JSONSettings) == 0 {
		r.JSONSettings = nil
	}
	return changed
}

func (c *legacyConfig) clean() bool {
	r := c.rules()
	changed := r.clean()
	c.setRules(r)
	return changed || c.T3Code != nil || c.T3Automation != nil
}

// Canonical comparison ensures no unknown fields are lost, including when a
// later client has added rules that this version does not understand.
func cleanRules(raw string) (string, error) {
	var old struct {
		T3Code       bool `json:",omitempty"`
		T3Automation bool `json:",omitempty"`
		trackingRules
	}
	if err := json.Unmarshal([]byte(raw), &old); err != nil {
		return "", errors.New("invalid shared tracking rules")
	}
	canonical, _ := json.Marshal(old)
	if string(canonical) != raw {
		return "", errors.New("noncanonical shared tracking rules")
	}
	old.clean()
	clean, _ := json.Marshal(old.trackingRules)
	return string(clean), nil
}

// Migrate the rules separately from pruning. A 2.9 one-way pull skips
// tracking rules and would interpret a disappeared override as a reset.
func migrate(home, path string, opt Options, prune bool, say func(string, ...any), confirm func() bool) error {
	if !opt.Dry {
		lock, err := maintenance.Lock(home)
		if err != nil {
			return err
		}
		defer lock.Close()
	}
	c, local, raw, err := decodeConfig(path, false)
	if err != nil {
		return err
	}
	if err = c.validate(); err != nil {
		return err
	}
	e := Engine{Config: c, Path: path, Home: home, Options: opt, Say: say}
	var encoded []byte
	if local {
		e.original = &c
		encoded, err = e.encodeRules()
		if err != nil {
			return err
		}
		say("  · Remove legacy T3 tracking from private config, keep application files")
	}
	s, err := e.load()
	if err != nil {
		return err
	}
	head, hash, err := e.get(0)
	if err != nil {
		return err
	}
	if err = e.verifyHistory(head, hash, s); err != nil {
		return err
	}
	next := Revision{Number: head.Number + 1, Parent: hash, Time: time.Now().UTC(), Files: maps.Clone(head.Files)}
	if rules, ok := head.Files[rulesID]; ok && (c.SyncConfig || prune) {
		clean, err := cleanRules(rules)
		if err != nil {
			return err
		}
		if clean != rules {
			if !c.SyncConfig || s.Rules != digest([]byte(rules)) {
				return errors.New("shared tracking rules changed or unpaired. Migrate from a paired device with current shared rules first")
			}
			say("  ↑ Remove only legacy T3 selections from shared tracking rules")
			next.Files[rulesID] = clean
			next.Changes = append(next.Changes, rulesID)
		}
		// A retry after publication can already see the cleaned rules. Never
		// accept a baseline for unrelated rule changes we have not applied.
		mine, _ := json.Marshal(c.rules())
		if c.SyncConfig && (string(mine) == clean || s.Rules == digest([]byte(rules))) {
			s.Rules = digest([]byte(clean))
		}
	}
	retained := 0
	for _, id := range slices.Sorted(maps.Keys(head.Files)) {
		if !retiredResource(id) {
			continue
		}
		if !prune {
			retained++
			continue
		}
		if err = verifyRetirement(head, s, id); err != nil {
			return err
		}
		say("  − Retire ~/%s from next snapshot only", id)
		delete(next.Files, id)
		next.setExecutable(id, false)
		next.Changes = append(next.Changes, "untrack "+id)
	}
	if prune && len(next.Changes) > 0 {
		say("  ! Only prune after every device has upgraded and migrated. Older clients can reset local settings.")
	}
	if retained > 0 {
		say("  · Keep %d inactive resources until every device is upgraded. Then preview migrate --prune -n", retained)
	}
	publish := len(next.Changes) > 0
	say("  Revision %d · %d snapshot changes", head.Number, len(next.Changes))
	if opt.Dry {
		say("  Preview only. No changes made.")
		return nil
	}
	if (publish || local) && !opt.Yes && !confirm() {
		return errors.New("cancelled. No changes made")
	}
	check := func() error {
		_, _, now, err := decodeConfig(path, false)
		if err != nil {
			return err
		}
		if !bytes.Equal(raw, now) {
			return errors.New("configuration changed. Retry migration")
		}
		return nil
	}
	if publish {
		hash, err = e.publish(next, check)
		if err != nil {
			return err
		}
		head = next
		s.Published = head.Number
	}
	if local {
		_, live, err := e.get(0)
		if err != nil {
			return err
		}
		if live != hash {
			return errors.New("head changed before apply. Retry migration")
		}
		if err = check(); err != nil {
			return err
		}
		if err = atomicFile(path, encoded, true); err != nil {
			return err
		}
	}
	if head.Number != 0 {
		s.Received, s.Head = head.Number, hash
		// Applied stays at the last full sync. Other resources may be pending.
		for id, v := range s.Base {
			if retiredResource(id) {
				if s.Retired == nil {
					s.Retired = map[string]string{}
				}
				s.Retired[id] = v
				delete(s.Base, id)
			}
		}
		for id := range s.Retired {
			if _, exists := head.Files[id]; retiredResource(id) && !exists {
				delete(s.Retired, id)
			}
		}
		if err = e.save(s); err != nil {
			return err
		}
	}
	say("  ✓ Migration complete")
	return nil
}

func verifyRetirement(head Revision, s State, id string) error {
	previous := s.Base[id]
	if previous == "" {
		previous = s.Retired[id]
	}
	if previous != head.resourceDigest(id) {
		return fmt.Errorf("%q has unseen changes. Review it before untracking", id)
	}
	return nil
}
