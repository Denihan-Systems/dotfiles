package client

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const helperPath = ".local/bin/test-helper"

func executablePair(t *testing.T) (Engine, Engine, *testStore) {
	t.Helper()
	a, b, store := pair(t)
	a.Files = []string{helperPath}
	b.Files = a.Files
	return a, b, store
}

func expectMode(t *testing.T, e Engine, path string, want os.FileMode) {
	t.Helper()
	st, err := os.Stat(filepath.Join(e.Home, path))
	must(t, err)
	if got := st.Mode().Perm(); got != want {
		t.Fatalf("%s mode = %03o, want %03o", path, got, want)
	}
}

func TestExecutableSync(t *testing.T) {
	a, b, store := executablePair(t)
	const script = "#!/bin/sh\nexit 0\n"
	put(t, a, helperPath, script)
	src, dst := filepath.Join(a.Home, helperPath), filepath.Join(b.Home, helperPath)
	must(t, os.Chmod(src, 0755))
	must(t, a.run())
	var log strings.Builder
	b.Say = func(f string, args ...any) { fmt.Fprintf(&log, f+"\n", args...) }
	b.Dry = true
	must(t, b.run())
	if _, err := os.Stat(dst); !os.IsNotExist(err) || !strings.Contains(log.String(), "↓ Owner execute u+x") {
		t.Fatalf("unexpected preview: %v, %s", err, log.String())
	}
	b.Dry = false
	must(t, b.run())
	expectMode(t, b, helperPath, 0700)
	expect(t, b, helperPath, script)
	must(t, os.Chmod(dst, 0750))
	must(t, b.run())
	if store.head() != 1 {
		t.Fatal("shared local group permissions")
	}

	must(t, os.Chmod(src, 0655))
	a.Push, a.Daemon = true, true
	fails(t, a.run(), "review")
	a.Daemon, a.Push, a.Pull = false, false, true
	must(t, a.run())
	if store.head() != 1 {
		t.Fatal("published permission change without foreground upload")
	}
	a.Pull = false
	must(t, a.run())
	b.Push = true
	must(t, b.run())
	expectMode(t, b, helperPath, 0750)
	b.Push = false
	log.Reset()
	must(t, b.run())
	if !strings.Contains(log.String(), "↓ Owner execute u-x") || strings.Contains(log.String(), "lines") {
		t.Fatal(log.String())
	}
	expectMode(t, b, helperPath, 0650)
	expect(t, b, helperPath, script)

	b.Restore = "1"
	must(t, b.run())
	expectMode(t, b, helperPath, 0750)
	b.Restore = "latest"
	fails(t, b.run(), "dirty")
	b.Restore = ""
	must(t, b.run())
	must(t, a.run())
	expectMode(t, a, helperPath, 0755)
	if store.head() != 3 {
		t.Fatal(store.head())
	}
}

func TestExecutableLegacyMigration(t *testing.T) {
	a, b, store := executablePair(t)
	// Simulate older clients with identical text-only baselines. The
	// original machine already has an executable, the other has mode 600.
	put(t, a, helperPath, "original")
	must(t, a.run())
	must(t, b.run())
	state, err := a.load()
	must(t, err)
	if state.Base[helperPath] != digest([]byte("original")) {
		t.Fatal("incompatible legacy baseline")
	}
	must(t, os.Chmod(filepath.Join(a.Home, helperPath), 0700))
	must(t, a.run())
	must(t, b.run())
	expectMode(t, b, helperPath, 0700)
	put(t, a, helperPath, "updated")
	must(t, a.run())
	must(t, b.run())
	expectMode(t, b, helperPath, 0700)
	expect(t, b, helperPath, "updated")
	b.Restore = "1"
	must(t, b.run())
	expectMode(t, b, helperPath, 0600)
	expect(t, b, helperPath, "original")
	if store.head() != 3 {
		t.Fatal(store.head())
	}
}

func TestExecutableConflictAndRecheck(t *testing.T) {
	a, b, store := executablePair(t)
	put(t, a, helperPath, "first")
	must(t, a.run())
	must(t, b.run())
	must(t, os.Chmod(filepath.Join(a.Home, helperPath), 0700))
	must(t, a.run())
	put(t, b, helperPath, "keep")
	fails(t, b.run(), "conflict")
	expectMode(t, b, helperPath, 0600)
	expect(t, b, helperPath, "keep")
	b.Resolve = map[string]string{helperPath: "remote"}
	must(t, b.run())
	expectMode(t, b, helperPath, 0700)
	expect(t, b, helperPath, "first")
	b.Resolve = nil
	path := filepath.Join(b.Home, helperPath)
	must(t, os.Chmod(path, 0600))
	b.Yes = false
	b.Confirm = func() bool { must(t, os.Chmod(path, 0700)); return true }
	fails(t, b.run(), "changed during sync")
	if store.head() != 2 {
		t.Fatal("published stale mode")
	}
}

func TestFirstSyncExecutableConflict(t *testing.T) {
	a, b, store := executablePair(t)
	put(t, a, helperPath, "same")
	put(t, b, helperPath, "same")
	must(t, os.Chmod(filepath.Join(a.Home, helperPath), 0700))
	must(t, a.run())
	fails(t, b.run(), "only the remote copy is executable")
	expectMode(t, b, helperPath, 0600)
	b.Resolve = map[string]string{helperPath: "remote"}
	must(t, b.run())
	expectMode(t, b, helperPath, 0700)
	if store.head() != 1 {
		t.Fatal("published while adopting remote permissions")
	}
}

func TestExecutableSettingsAndDrop(t *testing.T) {
	a, b, _ := executablePair(t)
	const pref = "prefs.conf"
	a.Settings = map[string][]string{pref: {"a"}}
	b.Settings = a.Settings
	put(t, a, pref, "a = one\n")
	put(t, a, helperPath, "script")
	for _, path := range []string{pref, helperPath} {
		must(t, os.Chmod(filepath.Join(a.Home, path), 0700))
	}
	must(t, a.run())
	must(t, b.run())
	expectMode(t, b, pref, 0600)
	must(t, os.Chmod(filepath.Join(b.Home, pref), 0740))
	put(t, a, pref, "a = two\n")
	must(t, a.run())
	must(t, b.run())
	expectMode(t, b, pref, 0740)
	a.Files, a.Drop = nil, true
	must(t, a.run())
	head, _, err := a.get(0)
	must(t, err)
	if len(head.Files) != 1 || head.Files[pref+"#a"] != "two" {
		t.Fatalf("stale executable metadata: %+v", head.Files)
	}
}

func TestInvalidExecutableMarkers(t *testing.T) {
	a, _, _ := executablePair(t)
	for _, files := range []map[string]string{
		{executablePrefix + helperPath: "1"},
		{helperPath: "script", executablePrefix + helperPath: "0755"},
		{"prefs#a": "value", executablePrefix + "prefs#a": "1"},
	} {
		data, err := a.seal(Revision{Number: 1, Files: files})
		must(t, err)
		_, err = a.open(data)
		fails(t, err, "invalid executable")
	}
}
