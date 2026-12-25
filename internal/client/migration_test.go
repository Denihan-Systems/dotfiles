package client

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const oldConfig = ".config/dotfiles/config.toml"
const oldFile = ".t3/userdata/client-settings.json"
const oldKey = oldFile + "#size"
const oldShortcuts = ".t3/userdata/keybindings.json"
const oldRules = `{"T3Code":true,"T3Automation":true,"Files":[".zshrc"],"Review":[".t3/userdata/keybindings.json",".zshrc"],"Settings":null,"Discover":false,"Standalone":null}`

func migrationPair(t *testing.T) (Engine, Engine, *testStore) {
	t.Helper()
	a, b, store := pair(t)
	r := Revision{Number: 1, Files: map[string]string{rulesID: oldRules, oldKey: "14", oldShortcuts: "bindings", ".zshrc": "shared", "retired": "keep"}}
	hash, err := a.publish(r, func() error { return nil })
	must(t, err)
	for _, e := range []*Engine{&a, &b} {
		e.Path = filepath.Join(e.Home, oldConfig)
		put(t, *e, oldConfig, fmt.Sprintf("endpoint=%q\nkey=%q\nsync_config=true\nt3_code=true\nt3_automation=true\nfiles=['.zshrc']\nreview=['.t3/userdata/keybindings.json','.zshrc']\n", e.Endpoint, e.Key))
		put(t, *e, oldFile, "local, invalid JSON")
		put(t, *e, oldShortcuts, "local shortcuts")
		put(t, *e, ".zshrc", "pending")
		s := State{Head: hash, Received: 1, Applied: 1, Rules: digest([]byte(oldRules)), Base: map[string]string{}, Retired: map[string]string{"retired": r.resourceDigest("retired")}}
		for _, id := range []string{oldKey, oldShortcuts, ".zshrc"} {
			s.Base[id] = r.resourceDigest(id)
		}
		must(t, os.MkdirAll(filepath.Dir(e.statePath()), 0700))
		must(t, e.save(s))
	}
	return a, b, store
}

func TestMigrationTwoDevices(t *testing.T) {
	a, b, store := migrationPair(t)
	t.Setenv("HOME", a.Home)
	for _, cmd := range []string{"push", "pull", "sync", "restore", "daemon"} {
		fails(t, Run([]string{cmd}), "migrate")
	}
	must(t, Run([]string{"migrate", "-n"}))
	if store.head() != 1 {
		t.Fatal("preview published")
	}
	_, err := loadConfig(a.Path)
	fails(t, err, "migrate")
	before, _, err := a.get(1)
	must(t, err)
	must(t, Run([]string{"migrate", "--yes"}))
	head, _, err := a.get(0)
	must(t, err)
	if strings.Contains(head.Files[rulesID], "T3") || strings.Contains(head.Files[rulesID], ".t3") {
		t.Fatal("shared rules not cleaned")
	}
	before.Files[rulesID] = head.Files[rulesID]
	if !maps.Equal(head.Files, before.Files) {
		t.Fatal("first phase modified other resources")
	}
	for _, e := range []*Engine{&a, &b} {
		t.Setenv("HOME", e.Home)
		must(t, Run([]string{"migrate", "--yes"}))
		e.Config, err = loadConfig(e.Path)
		must(t, err)
		if len(e.Review) != 1 || e.Review[0] != ".zshrc" || !e.SyncConfig {
			t.Fatal("wrong selections")
		}
		s, err := e.load()
		must(t, err)
		if s.Base[oldKey] != "" || s.Retired[oldKey] == "" || s.Applied != 1 || s.Rules != digest([]byte(head.Files[rulesID])) {
			t.Fatal("bad migration state")
		}
	}
	if store.head() != 2 {
		t.Fatal("repeated migration published")
	}
	t.Setenv("HOME", a.Home)
	must(t, Run([]string{"migrate", "--prune", "-n"}))
	if store.head() != 2 {
		t.Fatal("preview pruned")
	}
	must(t, Run([]string{"migrate", "--prune", "--yes"}))
	must(t, Run([]string{"migrate", "--prune", "--yes"}))
	head, _, err = a.get(0)
	must(t, err)
	delete(before.Files, oldKey)
	delete(before.Files, oldShortcuts)
	if store.head() != 3 || !maps.Equal(head.Files, before.Files) {
		t.Fatal("incorrect prune")
	}
	original, _, err := a.get(1)
	must(t, err)
	if original.Files[oldKey] != "14" {
		t.Fatal("history rewritten")
	}
	for _, e := range []Engine{a, b} {
		expect(t, e, oldFile, "local, invalid JSON")
		expect(t, e, oldShortcuts, "local shortcuts")
		expect(t, e, ".zshrc", "pending")
	}
}

func TestMigrationGuards(t *testing.T) {
	a, _, store := migrationPair(t)
	run := func(confirm func() bool) error { return migrate(a.Home, a.Path, Options{}, true, a.Say, confirm) }
	fails(t, run(func() bool { return false }), "cancelled")
	raw, err := os.ReadFile(a.Path)
	must(t, err)
	fails(t, run(func() bool { put(t, a, oldConfig, string(raw)+"# changed\n"); return true }), "configuration changed")
	s, err := a.load()
	must(t, err)
	s.Base[oldKey] = digest([]byte("stale"))
	must(t, a.save(s))
	fails(t, run(func() bool { return true }), "unseen changes")
	if store.head() != 1 {
		t.Fatal("unsafe publish")
	}
	_, err = cleanRules(strings.Replace(oldRules, "T3Code", "Unknown", 1))
	fails(t, err, "noncanonical")
}

func TestMigrationRetryAfterPublication(t *testing.T) {
	a, _, store := migrationPair(t)
	raw, err := os.ReadFile(a.Path)
	must(t, err)
	old, err := a.load()
	must(t, err)
	run := func() error { return migrate(a.Home, a.Path, Options{Yes: true}, false, a.Say, nil) }
	must(t, run())
	// Simulate losing the response before either private file was replaced.
	put(t, a, oldConfig, string(raw))
	must(t, a.save(old))
	must(t, run())
	if store.head() != 2 {
		t.Fatal("duplicate publication")
	}
	_, err = loadConfig(a.Path)
	must(t, err)
}
