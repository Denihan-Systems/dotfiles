package client

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJSONSettingsSync(t *testing.T) {
	a, b, store := pair(t)
	const path = ".app/client-settings.json"
	for _, e := range []*Engine{&a, &b} {
		e.Files = nil
		e.JSONSettings = map[string][]string{path: {"width", "theme", "enabled", "options", "empty"}}
		e.Review = []string{path}
		must(t, e.validate())
	}
	put(t, a, path, `{"width":12345678901234567890,"theme":"dark","enabled":false,"options":{"sizes":[1, 2]},"empty":null,"local":{"token":"private-value"}}`)
	put(t, b, path, `{"theme":"light","microphone":"device-b","local":12345678901234567891}`)
	must(t, a.run())
	head, _, err := a.get(0)
	must(t, err)
	if len(head.Files) != 5 || head.Files[path+"#options"] != `{"sizes":[1,2]}` || head.Files[path+"#empty"] != "null" || head.Files[path+"#enabled"] != "false" {
		t.Fatal(head.Files)
	}
	fails(t, b.run(), "conflict")
	b.Resolve = map[string]string{path + "#theme": "remote"}
	must(t, b.run())
	b.Resolve = nil
	data, err := os.ReadFile(filepath.Join(b.Home, path))
	must(t, err)
	var got map[string]json.RawMessage
	must(t, json.Unmarshal(data, &got))
	if string(got["width"]) != "12345678901234567890" || string(got["local"]) != "12345678901234567891" || string(got["microphone"]) != `"device-b"` || string(got["theme"]) != `"dark"` {
		t.Fatal(string(data))
	}
	put(t, b, path, strings.Replace(string(data), `"dark"`, `"light"`, 1))
	put(t, a, path, `{"width":10,"theme":"dark","enabled":false,"options":{"sizes":[1,2]},"empty":null,"device":"only A"}`)
	a.Daemon = true
	fails(t, a.run(), "interactive sync")
	a.Daemon = false
	must(t, a.run())
	must(t, b.run())
	must(t, a.run())
	if store.head() != 3 {
		t.Fatal(store.head())
	}
	data, err = os.ReadFile(filepath.Join(a.Home, path))
	must(t, err)
	if !strings.Contains(string(data), "only A") || !strings.Contains(string(data), `"light"`) || strings.Contains(string(data), "device-b") {
		t.Fatal(string(data))
	}
	b.Restore = "1"
	must(t, b.run())
	data, err = os.ReadFile(filepath.Join(b.Home, path))
	must(t, err)
	if !strings.Contains(string(data), "device-b") || !strings.Contains(string(data), `"dark"`) {
		t.Fatal(string(data))
	}
}

func TestSharedJSONSelections(t *testing.T) {
	a, b, _ := pair(t)
	const config = ".config/dotfiles/config.toml"
	const path = ".app/settings.json"
	for _, e := range []*Engine{&a, &b} {
		e.Path = filepath.Join(e.Home, config)
		s := fmt.Sprintf("endpoint=%q\nkey=%q\n", e.Endpoint, e.Key)
		if e == &a {
			s += "[json_settings]\n'.app/settings.json'=['theme']\n"
		} else {
			s += "release_endpoint='https://updates.example.org'\n"
		}
		put(t, *e, config, s)
		var err error
		e.Config, err = loadConfig(e.Path)
		must(t, err)
		e.ShareConfig = true
		e.SkipUpdate = true
	}
	put(t, a, path, `{"theme":"dark","private":"device-a"}`)
	must(t, a.run())
	must(t, b.run())
	c, err := loadConfig(b.Path)
	must(t, err)
	if len(c.JSONSettings[path]) != 1 || c.ReleaseEndpoint != "https://updates.example.org" {
		t.Fatal("incorrect local or shared fields")
	}
	expect(t, b, path, "{\n  \"theme\": \"dark\"\n}\n")
	r, _, err := b.get(0)
	must(t, err)
	if strings.Contains(r.Files[rulesID], "updates.example.org") {
		t.Fatal("shared release host")
	}
}

func TestJSONSettingsValidation(t *testing.T) {
	c := Config{Endpoint: "https://example.org", Key: generateKey(), JSONSettings: map[string][]string{"p": {"visible"}}}
	for _, text := range []string{`null`, `[]`, `{"a":1,"a":2}`, `{"visible":1,"vis\u0069ble":2}`, `{}{}`, `{"visible":{"token":"secret-value"}}`} {
		if _, err := c.project("p", file{Text: text, Exists: true}); err == nil {
			t.Fatalf("accepted %s", text)
		}
	}
	if _, err := c.render("p", file{}, map[string]value{"p#visible": {`1,"other":true`, true}}); err == nil {
		t.Fatal("invalid remote JSON accepted")
	}
	c.JSONSettings["p"] = []string{"apiKey"}
	if _, err := c.project("p", file{Text: `{"apiKey":"private-value"}`, Exists: true}); err == nil {
		t.Fatal("shared a credential")
	}
	c.Settings = map[string][]string{"p": {"other"}}
	fails(t, c.validate(), "invalid settings")
	c.Settings = nil
	c.Files = []string{"p"}
	fails(t, c.validate(), "invalid settings")
}

func TestStopSharingJSONSettings(t *testing.T) {
	a, b, store := pair(t)
	const path = ".app/settings.json"
	const config = ".config/dotfiles/config.toml"
	configure := func(e *Engine, keys string) {
		e.Path = filepath.Join(e.Home, config)
		put(t, *e, config, fmt.Sprintf("endpoint=%q\nkey=%q\nsync_config=true\n[json_settings]\n%q=[%s]\n", e.Endpoint, e.Key, path, keys))
		var err error
		e.Config, err = loadConfig(e.Path)
		must(t, err)
		e.SkipUpdate = true
	}
	for _, e := range []*Engine{&a, &b} {
		configure(e, "'width','palette','optional'")
	}
	put(t, a, path, `{"width":80,"palette":"blue"}`)
	must(t, a.run())
	must(t, b.run())
	put(t, b, path, `{"width":80,"palette":"green"}`)
	configure(&a, "'width'")
	a.Drop = true
	for _, e := range []*Engine{&a, &b} {
		var output strings.Builder
		e.Say = func(format string, args ...any) { fmt.Fprintf(&output, format+"\n", args...) }
		must(t, e.run())
		for _, key := range []string{"palette", "optional"} {
			if !strings.Contains(output.String(), "Stop tracking ~/"+path+"#"+key+" (JSON)") {
				t.Fatal(output.String())
			}
		}
		if strings.Contains(output.String(), "Absent") || strings.Contains(output.String(), "#width") {
			t.Fatal(output.String())
		}
	}
	expect(t, b, path, `{"width":80,"palette":"green"}`)
	head, _, err := b.get(0)
	must(t, err)
	if _, ok := head.Files[path+"#palette"]; ok || head.Files[path+"#width"] != "80" || store.head() != 2 {
		t.Fatal(head.Files)
	}
}
