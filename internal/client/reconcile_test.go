package client

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReconcilePresence(t *testing.T) {
	empty, missing, edit := value{"", true}, value{}, value{"null", true}
	base := digest(nil)
	for _, tc := range []struct {
		local, remote   value
		ordinary, reset string
	}{
		{empty, missing, "removed", "incoming"},
		{missing, empty, "missing", "outgoing"},
		{edit, missing, "removed", "conflict"},
		{missing, edit, "missing", "conflict"},
		{empty, edit, "incoming", "incoming"},
		{edit, empty, "outgoing", "outgoing"},
		{missing, missing, "absent", "absent"},
		{edit, edit, "equal", "equal"},
	} {
		for optional, want := range map[bool]string{false: tc.ordinary, true: tc.reset} {
			if got := reconcile(base, tc.local, tc.remote, optional); got != want {
				t.Errorf("%+v reset=%t got %s", tc, optional, got)
			}
		}
	}
	if reconcile("", empty, edit, true) != "conflict" || reconcile("", empty, missing, true) != "outgoing" {
		t.Fatal("first sync lost an empty value")
	}
}

func TestNestedJSONReset(t *testing.T) {
	a, b, store := pair(t)
	const path = "prefs.json"
	const id = path + "#/editor/size"
	for _, e := range []*Engine{&a, &b} {
		e.Files = nil
		e.JSONSettings = map[string][]string{path: {"/editor/size", "editor.size", "/editor/theme"}}
		e.ResetSettings = []string{id}
		must(t, e.validate())
	}
	put(t, a, path, `{"editor":{"size":12},"editor.size":null}`)
	put(t, b, path, `{"editor":{"theme":"dark","private":9876543210987654321}}`)
	must(t, a.run())
	must(t, b.run())
	must(t, a.run())
	data, err := os.ReadFile(filepath.Join(b.Home, path))
	must(t, err)
	for _, want := range []string{`"editor.size": null`, `"size": 12`, `"private": 9876543210987654321`} {
		if !strings.Contains(string(data), want) {
			t.Fatal(string(data))
		}
	}
	put(t, b, path, strings.Replace(string(data), `"size": 12`, `"size": 17`, 1))
	put(t, a, path, `{"editor":{"theme":"dark"},"editor.size":null}`)
	a.Push, a.Daemon = true, true
	fails(t, a.run(), "interactive sync")
	a.Push, a.Daemon, a.Pull = false, false, true
	must(t, a.run())
	if store.head() != 2 {
		t.Fatal("pull published reset")
	}
	a.Pull = false
	must(t, a.run())
	fails(t, b.run(), "conflict")
	b.Resolve = map[string]string{id: "remote"}
	must(t, b.run())
	b.Resolve = nil
	must(t, b.run())
	data, err = os.ReadFile(filepath.Join(b.Home, path))
	must(t, err)
	if strings.Contains(string(data), `"size":`) || !strings.Contains(string(data), "9876543210987654321") || store.head() != 3 {
		t.Fatal(string(data))
	}
	a.Restore = "1"
	must(t, a.run())
	a.Restore = ""
	must(t, a.run())
	head, _, err := a.get(0)
	must(t, err)
	if head.Files[id] != "12" {
		t.Fatal("failed to republish restored key")
	}
	must(t, os.Remove(filepath.Join(a.Home, path)))
	fails(t, a.run(), "missing")
}

func TestFlatReset(t *testing.T) {
	a, b, store := pair(t)
	for _, e := range []*Engine{&a, &b} {
		e.Files = nil
		e.Settings = map[string][]string{"prefs": {"x", "y"}}
		e.ResetSettings = []string{"prefs#x"}
	}
	put(t, a, "prefs", "x = \ny = 1\n")
	put(t, b, "prefs", "# local\n")
	must(t, a.run())
	must(t, b.run())
	expect(t, b, "prefs", "# local\nx = \ny = 1\n")
	put(t, a, "prefs", "y = 1\n")
	must(t, a.run())
	must(t, b.run())
	must(t, b.run())
	expect(t, b, "prefs", "# local\ny = 1\n")
	if store.head() != 2 {
		t.Fatal("reset repeated")
	}
	put(t, a, "prefs", "")
	fails(t, a.run(), "missing")
}

func TestNestedJSONValidation(t *testing.T) {
	c := Config{Endpoint: "https://example.org", Key: generateKey()}
	for _, keys := range [][]string{{"a", "/a/b"}, {"/a/b", "a"}, {"/a/b", "/a/b/c"}, {"/a//b"}, {"/a"}, {"a/b"}} {
		c.JSONSettings = map[string][]string{"p": keys}
		if c.validate() == nil {
			t.Fatal(keys)
		}
	}
	c.JSONSettings = map[string][]string{"p": {"/a/b"}}
	c.ResetSettings = []string{"p#other"}
	fails(t, c.validate(), "reset setting")
	for _, data := range []string{`{"a":{"b":2,"b":3}}`, `{"a":null}`, `{"a":2}`, `{"a":[]}`, `{"a":{"b":{"token":"private-value"}}}`} {
		if _, err := c.project("p", file{Exists: true, Text: data}); err == nil {
			t.Fatal(data)
		}
	}
}

func TestResetRequiresCurrentRules(t *testing.T) {
	a, b, store := pair(t)
	configure := func(e *Engine, settings string) {
		e.Path = filepath.Join(e.Home, oldConfig)
		text := "endpoint=\"" + e.Endpoint + "\"\nkey=\"" + e.Key + "\"\nsync_config=true\nfiles=['.zshrc']\n" + settings
		put(t, *e, oldConfig, text)
		var err error
		e.Config, err = loadConfig(e.Path)
		must(t, err)
	}
	configure(&a, "reset_settings=['p#/editor/size']\n[json_settings]\np=['/editor/size']\n")
	configure(&b, "")
	put(t, a, "p", `{"editor":{"size":16}}`)
	must(t, a.run())
	b.ShareConfig = true
	must(t, b.run())
	b.ShareConfig = false
	var err error
	b.Config, err = loadConfig(b.Path)
	must(t, err)
	if len(b.ResetSettings) != 1 {
		t.Fatal("reset policy did not travel")
	}
	configure(&a, "")
	a.Drop = true
	must(t, a.run())
	b.Pull = true
	fails(t, b.run(), "current shared rules")
	b.Pull = false
	must(t, b.run())
	expect(t, b, "p", "{\n  \"editor\": {\n    \"size\": 16\n  }\n}\n")
	if store.head() != 2 {
		t.Fatal("stale rule republished a key")
	}
}
