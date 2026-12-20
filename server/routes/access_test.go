package routes

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTailnetAccess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.json")
	if allowedLogin(path, "alice") || !allowedLogin("", "alice") {
		t.Fatal("missing vs disabled policy")
	}
	for _, tc := range []struct {
		data  string
		allow bool
	}{
		{`{"userid:123":"alice"}`, true},
		{`{"userid:123":"Alice"}`, false},
		{`{"userid:123":"alice","userid:456":"Alice"}`, false},
		{`{"userid:123":"alice","userid:123":"bob"}`, false},
		{`{"node:1":"alice"}`, false},
		{`{}`, false},
		{`null`, false},
		{"invalid", false},
	} {
		if err := os.WriteFile(path, []byte(tc.data), 0600); err != nil {
			t.Fatal(err)
		}
		if allowedLogin(path, "alice") != tc.allow || allowedLogin(path, "other") {
			t.Fatalf("policy %q", tc.data)
		}
	}
}
