// Package storage owns the append-only, encrypted histories of enrolled users.
package storage

import (
	"crypto/subtle"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Denihan-Systems/dotfiles/internal/protocol"
)

type Account struct {
	Login  string `json:"login"`
	Digest string `json:"auth_sha256"`
	Quota  int64  `json:"quota_bytes,omitempty"`
}

type Accounts map[string]*History

// Open keeps the old flat history in place only with an explicit owner.
// New histories use a fixed-length directory name derived from the key, never
// a path component supplied by an HTTP client or a mutable login name.
func Open(root, users, legacyDigest string) (Accounts, error) {
	var entries []Account
	if users != "" {
		if err := json.Unmarshal([]byte(users), &entries, json.RejectUnknownMembers(true)); err != nil {
			return nil, errors.New("DOTFILES_USERS must be a JSON array of login, auth_sha256 and optional quota_bytes records")
		}
	}
	if legacyDigest != "" && !protocol.ValidKey(legacyDigest) {
		return nil, errors.New("invalid DOTFILES_AUTH_SHA256 for legacy history")
	}
	if len(entries) == 0 {
		return nil, errors.New("no enrolled users")
	}
	logins, digests := map[string]bool{}, map[string]bool{}
	for i, a := range entries {
		name := strings.ToLower(a.Login)
		if name == "" || strings.ContainsAny(name, " \t\r\n,") || !protocol.ValidKey(a.Digest) || a.Quota < 0 || logins[name] || digests[a.Digest] {
			return nil, fmt.Errorf("invalid or duplicate enrollment at entry %d", i+1)
		}
		logins[name], digests[a.Digest] = true, true
	}
	if err := directory(root); err != nil {
		return nil, err
	}
	if legacyDigest == "" {
		list, err := os.ReadDir(root)
		if err != nil {
			return nil, err
		}
		for _, f := range list {
			if strings.HasSuffix(f.Name(), ".sealed") {
				return nil, errors.New("flat history requires the original DOTFILES_AUTH_SHA256")
			}
		}
	}
	accounts := Accounts{}
	base := filepath.Join(root, "users")
	if err := directory(base); err != nil {
		return nil, err
	}
	for _, a := range entries {
		dir := root
		if a.Digest != legacyDigest {
			dir = filepath.Join(base, a.Digest)
			if err := directory(dir); err != nil {
				return nil, err
			}
		}
		h, err := openHistory(dir, a)
		if err != nil {
			return nil, err
		}
		accounts[a.Login] = h
	}
	return accounts, nil
}

func directory(path string) error {
	if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("expected a real storage directory")
	}
	return nil
}

func (a Accounts) Authenticate(login, auth string) *History {
	token, ok := strings.CutPrefix(auth, "Bearer ")
	if !ok || !protocol.ValidKey(token) {
		return nil
	}
	h := a[login]
	if h == nil || subtle.ConstantTimeCompare([]byte(protocol.Digest([]byte(token))), []byte(h.account.Digest)) != 1 {
		return nil
	}
	return h
}

// Lock excludes a second server with stale heads or quotas. The kernel
// releases this advisory directory lock when the server exits.
func Lock(root string) (*os.File, error) {
	if root == "" {
		return nil, errors.New("set DOTFILES_DATA to a private storage directory")
	}
	if err := directory(root); err != nil {
		return nil, err
	}
	f, err := os.Open(root)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("cannot lock DOTFILES_DATA for exclusive use: %w", err)
	}
	return f, nil
}
