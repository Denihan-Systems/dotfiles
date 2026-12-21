package client

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func t3Pair(t *testing.T) (Engine, Engine, *testStore) {
	a, b, store := pair(t)
	for _, e := range []*Engine{&a, &b} {
		e.Files = nil
		e.T3Code = true
		must(t, e.validate())
	}
	return a, b, store
}
func t3File(t *testing.T, e Engine, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(e.Home, path))
	must(t, err)
	return string(data)
}
func t3Head(t *testing.T, e Engine) map[string]string {
	t.Helper()
	r, _, err := e.get(0)
	must(t, err)
	return r.Files
}
func TestT3Overrides(t *testing.T) {
	a, b, store := t3Pair(t)
	put(t, a, t3Client, `{"wordWrap":false,"chatWidth":"comfortable","voiceMicrophones":[{"deviceId":"private"}],"onboardingCompletedAt":"local","language":"en","fontSizeCode":13.0,"browserRecordingFrameRate":60,"readAloud":{"speed":1.2,"environmentId":"private"}}`)
	put(t, a, t3Server, `{"defaultAutoPull":true,"idleCompaction":"onReturn","autoUpdateProviders":true,"storageCleanup":{"worktreeOnMerge":true},"providerInstances":{"claudeAgent":{"driver":"claudeAgent","enabled":false,"usageAccess":"allowed","config":{"token":"private"}}},"sidebarAutoSettleAfterDays":null,"disabledAgentMcpServers":["example"]}`)
	put(t, b, t3Server, `{"providerInstances":{"claudeAgent":{"driver":"claudeAgent","usageAccess":"denied","config":{"x":9876543210987654321}}},"secretProviders":{"local":true}}`)
	put(t, b, t3Client, `{"wordWrap":true,"readAloud":{"speed":1,"environmentId":"other"},"voiceMicrophone":"other","chatWidth":"wide"}`)
	must(t, a.run())
	want := map[string]string{
		t3Client + "#wordWrap": "false", t3Client + "#browserRecordingFrameRate": "60", t3Client + "#readAloud.speed": "1.2",
		t3Server + "#providerInstances.claudeAgent.enabled": "false", t3Server + "#defaultAutoPull": "true",
		t3Server + "#sidebarAutoSettleAfterDays": "null", t3Server + "#disabledAgentMcpServers": `["example"]`,
	}
	if got := t3Head(t, a); !maps.Equal(got, want) {
		t.Fatal(got)
	}
	must(t, b.run())
	must(t, a.run())
	for _, s := range []string{"9876543210987654321", "denied", "secretProviders", `"enabled": false`} {
		if !strings.Contains(t3File(t, b, t3Server), s) {
			t.Fatal(s)
		}
	}
	for _, s := range []string{`"voiceMicrophone": "other"`, `"environmentId": "other"`, `"speed": 1.2`, `"wordWrap": false`} {
		if !strings.Contains(t3File(t, b, t3Client), s) {
			t.Fatal(s)
		}
	}
	if !strings.Contains(t3File(t, a, t3Client), "wide") {
		t.Fatal("lost independent edit")
	}
	must(t, b.run())
	if store.head() != 2 {
		t.Fatal(store.head())
	}
	// Explicitly returning to defaults, and T3 removing server keys.
	put(t, a, t3Client, `{"wordWrap":true,"browserRecordingFrameRate":30,"chatWidth":"wide","readAloud":{"speed":1}}`)
	put(t, a, t3Server, `{}`)
	must(t, a.run())
	must(t, b.run())
	must(t, a.run())
	must(t, b.run())
	if got := t3Head(t, a); len(got) != 1 || got[t3Client+"#chatWidth"] != `"wide"` || store.head() != 3 {
		t.Fatal(got, store.head())
	}
	if got := t3File(t, b, t3Server); strings.Contains(got, "enabled") || !strings.Contains(got, "denied") {
		t.Fatal(got)
	}
	if got := t3File(t, b, t3Client); !strings.Contains(got, `"wordWrap": true`) || !strings.Contains(got, `"speed": 1`) {
		t.Fatal(got)
	}
}

func TestT3ConflictAndReset(t *testing.T) {
	a, b, store := t3Pair(t)
	id := t3Client + "#fontSizeCode"
	put(t, a, t3Client, `{"fontSizeCode":15}`)
	must(t, a.run())
	must(t, b.run())
	put(t, b, t3Client, `{"fontSizeCode":17}`)
	put(t, a, t3Client, `{"fontSizeCode":13}`)
	a.Daemon, a.Push = true, true
	fails(t, a.run(), "interactive sync")
	a.Daemon, a.Push = false, false
	must(t, a.run())
	fails(t, b.run(), "conflict")
	b.Resolve = map[string]string{id: "local"}
	must(t, b.run())
	b.Resolve = nil
	must(t, a.run())
	put(t, a, t3Client, `{"fontSizeCode":18}`)
	put(t, b, t3Client, `{"fontSizeCode":13}`)
	must(t, a.run())
	fails(t, b.run(), "conflict")
	b.Resolve = map[string]string{id: "local"}
	must(t, b.run())
	b.Resolve = nil
	must(t, a.run())
	if len(t3Head(t, a)) != 0 || store.head() != 5 {
		t.Fatal(store.head())
	}
	a.Restore = "1"
	must(t, a.run())
	if !strings.Contains(t3File(t, a, t3Client), "15") {
		t.Fatal("restore failed")
	}
	a.Restore = ""
	must(t, a.run())
	if t3Head(t, a)[id] != "15" {
		t.Fatal("restored override not republished")
	}
}

func TestT3LegacyMigration(t *testing.T) {
	a, b, store := pair(t)
	for _, e := range []*Engine{&a, &b} {
		e.Path = filepath.Join(e.Home, ".config/dotfiles/config.toml")
		put(t, *e, ".config/dotfiles/config.toml", fmt.Sprintf(`endpoint=%q
key=%q
files=["%s","other"]
review=["%s"]
sync_config=true
[json_settings]
"%s"=["wordWrap","sidebarRowLayoutSetAt","notificationMode"]
"%s"=["idleCompaction","projectSettingsFolded"]
`, e.Endpoint, e.Key, t3Keys, t3Keys, t3Client, t3Server))
		var err error
		e.Config, err = loadConfig(e.Path)
		must(t, err)
	}
	keys, err := renderT3Keys("")
	must(t, err)
	put(t, a, t3Keys, keys)
	put(t, a, "other", "untouched")
	put(t, a, t3Client, `{"wordWrap":true,"sidebarRowLayoutSetAt":"","notificationMode":"sound"}`)
	put(t, a, t3Server, `{"idleCompaction":"onReturn","projectSettingsFolded":true,"autoResumeLimitedThreads":true}`)
	must(t, a.run())
	must(t, b.run())
	put(t, a, t3Client, `{"wordWrap":false,"sidebarRowLayoutSetAt":"","notificationMode":"sound"}`)
	a.EnableT3 = true
	a.Dry = true
	must(t, a.run())
	if store.head() != 1 || strings.Contains(t3File(t, a, ".config/dotfiles/config.toml"), "t3_code") {
		t.Fatal("dry run wrote")
	}
	a.Dry = false
	must(t, a.run())
	a.EnableT3 = false
	a.Config, err = loadConfig(a.Path)
	must(t, err)
	if !a.T3Code || len(a.JSONSettings) != 0 || slices.Contains(a.Files, t3Keys) {
		t.Fatal("migration failed")
	}
	r := t3Head(t, a)
	delete(r, rulesID)
	if !maps.Equal(r, map[string]string{"other": "untouched", t3Client + "#wordWrap": "false", t3Client + "#notificationMode": `"sound"`, t3Server + "#autoResumeLimitedThreads": "true"}) {
		t.Fatal(r)
	}
	must(t, b.run())
	b.Config, err = loadConfig(b.Path)
	must(t, err)
	if !b.T3Code {
		t.Fatal("did not adopt")
	}
	expect(t, b, t3Keys, keys)
	if !strings.Contains(t3File(t, b, t3Client), `"wordWrap": false`) {
		t.Fatal("lost new override")
	}
	must(t, a.run())
	must(t, b.run())
	if store.head() != 2 {
		t.Fatal(store.head())
	}
}

func TestT3Shortcuts(t *testing.T) {
	a, b, store := t3Pair(t)
	defaults, err := renderT3Keys("")
	must(t, err)
	if len(t3Shortcuts) != 102 {
		t.Fatal(len(t3Shortcuts))
	}
	put(t, b, t3Keys, defaults)
	rules := slices.Clone(t3Shortcuts)
	rules[0].When = "false"
	rules[4].Key = "ctrl+shift+f10"
	rules = append(rules, t3Binding{"mod+k", "script.test.run", "!terminalFocus"})
	data, err := json.Marshal(rules)
	must(t, err)
	put(t, a, t3Keys, string(data))
	must(t, a.run())
	r := t3Head(t, a)
	if len(r) != 1 || strings.Contains(r[t3KeyDelta], "usage.period") || !strings.Contains(r[t3KeyDelta], "false") {
		t.Fatal(r)
	}
	must(t, b.run())
	var got []t3Binding
	must(t, json.Unmarshal([]byte(t3File(t, b, t3Keys)), &got))
	if !slices.Equal(got, rules) {
		t.Fatal("shortcut order changed")
	}
	put(t, b, t3Keys, defaults)
	must(t, b.run())
	must(t, a.run())
	expect(t, a, t3Keys, defaults)
	if len(t3Head(t, a)) != 0 || store.head() != 2 {
		t.Fatal("default shortcuts synced")
	}
}

func TestT3RejectUnsafe(t *testing.T) {
	a, _, store := t3Pair(t)
	put(t, a, t3Client, `{"wordWrap":false}`)
	must(t, a.run())
	must(t, os.Remove(filepath.Join(a.Home, t3Client)))
	fails(t, a.run(), "missing")
	for _, bad := range []string{`null`, `{"wordWrap":null}`, `{"wordWrap":1}`, `{"wordWrap":true,"wordWrap":false}`, `{"readAloud":{"speed":1,"speed":2}}`, `{"speechCustomWords":[{"term":"ok","aliases":[],"extra":"no"}]}`, `{"speechPostProcessingPrompt":{"customInstructions":"Bearer abcdefghijklmnopqrstuvwxyz"}}`} {
		put(t, a, t3Client, bad)
		if err := a.run(); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	if store.head() != 1 {
		t.Fatal("published bad data")
	}
	a.Files = []string{strings.ToUpper(t3Keys)}
	fails(t, a.validate(), "duplicate")
	a.Files = nil
	a.JSONSettings = map[string][]string{t3Client: {"wordWrap"}}
	fails(t, a.validate(), "invalid settings")
}

func TestT3AllDefaults(t *testing.T) {
	c := Config{T3Code: true, T3Automation: true}
	for _, path := range []string{t3Client, t3Server} {
		edits := map[string]string{}
		for k, v := range c.t3Defaults(path) {
			edits[path+"#"+k] = v
		}
		text, err := c.render(path, file{}, edits)
		must(t, err)
		got, err := c.project(path, file{Text: text, Exists: true})
		must(t, err)
		if len(got) > 0 {
			t.Fatal(got)
		}
	}
}

func TestT3NoOverrides(t *testing.T) {
	a, _, store := t3Pair(t)
	put(t, a, t3Client, `{"wordWrap":true,"fontSizeCode":13,"voiceMicrophone":"device"}`)
	put(t, a, t3Server, `{"projectSettingsFolded":true,"autoUpdateProviders":true}`)
	must(t, a.run())
	if store.head() != 0 {
		t.Fatal("published default values")
	}
}

func TestT3ReviewAndRecovery(t *testing.T) {
	a, b, store := t3Pair(t)
	put(t, a, t3Client, `{"fontSizeCode":16}`)
	put(t, a, t3Server, `{"defaultRuntimeMode":"auto","storageCleanup":{"worktreeOnMerge":true,"logsAfterDays":2},"providerInstances":{"claudeAgent":{"driver":"claudeAgent","enabled":false}}}`)
	a.T3Automation = true
	must(t, a.run())
	r := t3Head(t, a)
	if len(r) != 4 || r[t3Server+"#storageCleanup.worktreeOnMerge"] != "true" {
		t.Fatal(r)
	}
	b.Yes = false
	b.Confirm = func() bool {
		put(t, b, t3Client, `{"fontSizeCode":18}`)
		return true
	}
	fails(t, b.run(), "changed during sync")
	if store.head() != 1 {
		t.Fatal("published while stale")
	}
	b.Yes = true
	fails(t, b.run(), "conflict")
	b.Resolve = map[string]string{t3Client + "#fontSizeCode": "remote"}
	must(t, b.run())
	b.Resolve = nil
	if got := t3File(t, b, t3Server); strings.Contains(got, "storageCleanup") || !strings.Contains(got, `"driver": "claudeAgent"`) {
		t.Fatal(got)
	}
	put(t, b, t3Client, `{}`)
	fails(t, b.run(), "missing")
	must(t, os.Remove(filepath.Join(b.Home, t3Client)))
	b.Restore = "latest"
	must(t, b.run())
	b.Restore = ""
	must(t, b.run())
	if store.head() != 1 || !strings.Contains(t3File(t, b, t3Client), "16") {
		t.Fatal("missing file not recovered")
	}
	put(t, a, t3Server, `{"providerInstances":{"claudeAgent":{"driver":"other","enabled":false}}}`)
	fails(t, a.run(), "incompatible provider")
}

func TestT3ShortcutPatchOrder(t *testing.T) {
	rules := slices.Clone(t3Shortcuts)
	rules[0], rules[77] = rules[77], rules[0]
	rules = slices.Delete(rules, 25, 27)
	raw, err := json.Marshal(rules)
	must(t, err)
	m, err := projectT3Keys(file{Text: string(raw), Exists: true})
	must(t, err)
	if strings.Contains(m[t3KeyDelta], "command") {
		t.Fatal("reordered defaults uploaded")
	}
	output, err := renderT3Keys(m[t3KeyDelta])
	must(t, err)
	var got []t3Binding
	must(t, json.Unmarshal([]byte(output), &got))
	if !slices.Equal(got, rules) {
		t.Fatal("reorder failed")
	}
	for _, bad := range []string{`{}`, `{"base":"other"}`, fmt.Sprintf(`{"base":%q,"remove":[-1]}`, shortcutBase()), fmt.Sprintf(`{"base":%q,"add":[{"at":999}]}`, shortcutBase())} {
		if _, err = renderT3Keys(bad); err == nil {
			t.Fatal(bad)
		}
	}
	for _, bad := range []string{`[]`, `null`, `[{"key":"a","command":"b","when":true}]`, `[{"key":"a","command":"b","extra":1}]`} {
		if _, err = projectT3Keys(file{Text: bad, Exists: true}); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestT3MigrationRequiresVerifiedBase(t *testing.T) {
	e := Engine{Config: Config{T3Code: true}, Say: func(string, ...any) {}}
	head := Revision{Files: map[string]string{t3Client + "#wordWrap": "true", "unrelated": "keep"}}
	var p plan
	fails(t, e.retireT3Defaults(&p, &head, State{}), "unseen changes")
	if len(head.Files) != 2 || len(p.drop) != 0 {
		t.Fatal("unseen legacy value retired")
	}
	e.EnableT3 = true
	e.Drop = true
	_, err := e.prepareRules(head, State{})
	fails(t, err, "without --drop-untracked")
}

func TestT3ModelPreferencesAndConcurrentSettings(t *testing.T) {
	a, b, store := t3Pair(t)
	put(t, a, t3Server, `{"favorites":[{"provider":"codex","model":"example"}],"providerModelPreferences":{"codex":{"modelOrder":["example"],"hiddenModels":[]}}}`)
	put(t, b, t3Server, `{"favorites":null,"providerModelPreferences":null}`)
	put(t, b, t3Client, `{"favorites":[{"provider":"other","model":"legacy"}]}`)
	must(t, a.run())
	must(t, b.run())
	if got := t3Head(t, a); len(got) != 2 || got[t3Client+"#favorites"] != "" {
		t.Fatal(got)
	}
	put(t, a, t3Server, `{"favorites":[],"providerModelPreferences":{}}`)
	must(t, a.run())
	must(t, b.run())
	if got := t3File(t, b, t3Server); !strings.Contains(got, `"favorites": []`) || !strings.Contains(got, `"providerModelPreferences": {}`) {
		t.Fatal(got)
	}
	must(t, a.run())
	if store.head() != 2 {
		t.Fatal(store.head())
	}
}

func TestT3ConcurrentResetRemoteWins(t *testing.T) {
	a, b, store := t3Pair(t)
	put(t, a, t3Client, `{"chatWidth":"wide"}`)
	must(t, a.run())
	must(t, b.run())
	put(t, a, t3Client, `{"chatWidth":"comfortable"}`)
	put(t, b, t3Client, `{"chatWidth":"full"}`)
	a.Pull = true
	must(t, a.run())
	if store.head() != 1 {
		t.Fatal("pull pushed a reset")
	}
	a.Pull = false
	must(t, a.run())
	fails(t, b.run(), "conflict")
	b.Resolve = map[string]string{t3Client + "#chatWidth": "remote"}
	must(t, b.run())
	if !strings.Contains(t3File(t, b, t3Client), "comfortable") {
		t.Fatal("remote reset failed")
	}
	b.Resolve = nil
	must(t, a.run())
	must(t, b.run())
	if store.head() != 2 {
		t.Fatal(store.head())
	}
}

func TestT3CLI(t *testing.T) {
	a, b, store := pair(t)
	const cfg = ".config/dotfiles/config.toml"
	for _, e := range []Engine{a, b} {
		put(t, e, cfg, fmt.Sprintf("endpoint=%q\nkey=%q\n", e.Endpoint, e.Key))
	}
	t.Setenv("HOME", a.Home)
	preview := []string{"sync", "--t3-code", "--manual-packages", "-n"}
	must(t, Run(preview))
	if store.head() != 0 || strings.Contains(t3File(t, a, cfg), "t3_code") {
		t.Fatal("preview changed state")
	}
	must(t, Run([]string{"sync", "--t3-code", "--manual-packages", "--yes"}))
	if store.head() != 0 || !strings.Contains(t3File(t, a, cfg), "t3_code = true") {
		t.Fatal("empty store setup failed")
	}
	put(t, a, t3Client, `{"wordWrap":false,"language":"en","browserProfiles":[{"id":"private"}]}`)
	must(t, Run([]string{"sync", "--manual-packages", "--yes"}))
	t.Setenv("HOME", b.Home)
	must(t, Run([]string{"sync", "--t3-code", "--manual-packages", "--yes"}))
	expect(t, b, t3Client, "{\n  \"wordWrap\": false\n}\n")
	must(t, Run([]string{"sync", "--manual-packages", "--yes"}))
	if store.head() != 1 {
		t.Fatal(store.head())
	}
}

func TestT3LegacyShortcutChanges(t *testing.T) {
	a, _, store := pair(t)
	a.Path = filepath.Join(a.Home, ".config/dotfiles/config.toml")
	put(t, a, ".config/dotfiles/config.toml", fmt.Sprintf("endpoint=%q\nkey=%q\nfiles=[%q]\n", a.Endpoint, a.Key, t3Keys))
	var err error
	a.Config, err = loadConfig(a.Path)
	must(t, err)
	keys, err := renderT3Keys("")
	must(t, err)
	changed := strings.Replace(keys, "mod+b", "mod+shift+9", 1)
	put(t, a, t3Keys, changed)
	must(t, a.run())
	put(t, a, t3Keys, keys)
	a.EnableT3 = true
	fails(t, a.run(), "legacy shortcuts changed")
	put(t, a, t3Keys, changed)
	must(t, a.run())
	r := t3Head(t, a)
	if len(r) != 1 || !strings.Contains(r[t3KeyDelta], "mod+shift+9") || store.head() != 2 {
		t.Fatal(r)
	}
}
