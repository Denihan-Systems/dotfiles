package maintenance

import (
	"errors"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

func TestPreferenceTypes(t *testing.T) {
	for _, tt := range []struct {
		key, kind, raw string
		want           any
	}{
		{"autohide", "boolean", "0", false},
		{"autohide", "boolean", "1", true},
		{"tilesize", "integer", "1", int64(1)},
		{"autohide-delay", "float", "0", 0.0},
		{"orientation", "string", "left", "left"},
		{"type", "string", "{{ env.HOME }}", nil},
		{"orientation", "string", "left\nother = 1", nil},
		{"autohide", "boolean", "2", nil},
		{"autohide", "string", "1", nil},
		{"tilesize", "integer", "0.01", nil},
		{"autohide-delay", "float", "NaN", nil},
		{"autohide-delay", "float", "+Inf", nil},
		{"tilesize", "dictionary", "{}", nil},
	} {
		if got := scalarPreference(tt.key, "Type is "+tt.kind, tt.raw); got != tt.want {
			t.Errorf("%+v: got %#v", tt, got)
		}
	}
}

func TestCaptureSelectedPreferences(t *testing.T) {
	status := []byte(`{"macos_defaults":{"available":true,"entries":[
		{"domain":"com.apple.dock","key":"orientation","state":"differs"},
		{"domain":"com.apple.dock","key":"tilesize","state":"unset"},
		{"domain":"com.apple.finder","key":"FXPreferredViewStyle","state":"set"}
	]}}`)
	var out strings.Builder
	err := preferenceTOML(&out, status, []string{"finder", "dock"}, func(p preference) (any, error) {
		switch p.Domain {
		case "com.apple.dock", "com.apple.finder", "NSGlobalDomain":
		default:
			t.Fatalf("unexpected domain %s", p.Domain)
		}
		switch p.Key {
		case "orientation", "tilesize", "FXPreferredViewStyle", "persistent-apps", "FXRecentFolders", "KeyRepeat":
			t.Fatalf("managed, excluded or unselected key: %s", p.Key)
		case "autohide":
			return false, nil
		case "com.apple.springing.delay":
			return 1.0, nil
		}
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Bootstrap struct {
			Settings struct {
				MacOS struct{ Defaults map[string]map[string]any }
			}
		}
	}
	if _, err = toml.Decode(out.String(), &doc); err != nil {
		t.Fatal(err)
	}
	d := doc.Bootstrap.Settings.MacOS.Defaults
	if len(d) != 2 || d["com.apple.dock"]["autohide"] != false || d["NSGlobalDomain"]["com.apple.springing.delay"] != 1.0 {
		t.Fatalf("unexpected TOML: %s", out.String())
	}
}

func TestCaptureFailsClosed(t *testing.T) {
	var out strings.Builder
	for _, status := range []string{"", "{}", "null", `{"macos_defaults":{"available":false}}`, `{"macos_defaults":{"available":true,"entries":[{}]}}`} {
		err := preferenceTOML(&out, []byte(status), nil, func(preference) (any, error) {
			t.Fatal("queried preferences with invalid status")
			return nil, nil
		})
		if err == nil {
			t.Errorf("accepted invalid status: %q", status)
		}
	}
	status := []byte(`{"macos_power":{"entries":[]},"macos_expect":{"entries":[]}}`)
	failure := errors.New("read failed")
	err := preferenceTOML(&out, status, nil, func(p preference) (any, error) {
		if p.Key == "autohide" {
			return true, nil
		}
		return nil, failure
	})
	if !errors.Is(err, failure) || out.Len() != 0 {
		t.Fatalf("partial capture %q, err %v", out.String(), err)
	}
	err = preferenceTOML(&out, status, nil, func(preference) (any, error) { return nil, nil })
	if err != nil || !strings.HasPrefix(out.String(), "# No additional") {
		t.Fatalf("empty capture %q, err %v", out.String(), err)
	}
}
