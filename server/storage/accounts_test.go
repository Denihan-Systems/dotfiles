package storage

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRejectUnsafeStores(t *testing.T) {
	digest := strings.Repeat("a", 64)
	record := `{"login":"one","auth_sha256":"` + digest + `"}`
	for _, users := range []string{"", "[]", "null", "invalid", "[{}]", "[" + record + "," + record + "]",
		"[" + record + "," + strings.Replace(record, "one", "two", 1) + "]",
		"[" + record + "," + strings.Replace(record, digest, strings.Repeat("b", 64), 1) + "]",
		"[" + strings.Replace(record, digest, "../dir", 1) + "]",
		"[" + strings.Replace(record, "}", `,"quota_byte":1}`, 1) + "]"} {
		if _, err := Open(t.TempDir(), users, ""); err == nil {
			t.Fatal("accepted invalid enrollment")
		}
	}
	users := "[" + record + "]"
	for _, name := range []string{"0.sealed", "01.sealed", "2.sealed", "other.sealed"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, name), make([]byte, 28), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(dir, users, digest); err == nil {
			t.Fatal("invalid history", name)
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "1.sealed"), make([]byte, 28), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, users, ""); err == nil {
		t.Fatal("unmapped flat history")
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "users")); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, users, digest); err == nil {
		t.Fatal("linked users directory")
	}
}

func TestConcurrentAppend(t *testing.T) {
	dir := t.TempDir()
	lock, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if f, err := Lock(dir); err == nil {
		f.Close()
		t.Fatal("second writer admitted")
	}
	h, err := openHistory(dir, Account{})
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 16)
	for i := range cap(results) {
		go func() { results <- h.Append(1, bytes.NewReader(bytes.Repeat([]byte{byte(i)}, 64))) }()
	}
	successes := 0
	for range cap(results) {
		switch err := <-results; err {
		case nil:
			successes++
		case ErrConflict:
		default:
			t.Fatal(err)
		}
	}
	list, err := os.ReadDir(dir)
	if err != nil || len(list) != 1 || successes != 1 || h.Head() != 1 {
		t.Fatal("non-atomic append", err)
	}
}
