package client

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Denihan-Systems/dotfiles/internal/protocol"
)

const limit = protocol.SnapshotLimit

type Revision struct {
	Number  int
	Parent  string
	Time    time.Time
	Changes []string
	Files   map[string]string
}

// Keep markers in the encrypted file map so older clients carry them
// forward when publishing unrelated edits. '#' cannot occur in a path.
const executablePrefix = "#executable:"

func (r Revision) executable(path string) bool {
	return r.Files[executablePrefix+path] == "1"
}

func (r Revision) setExecutable(path string, enabled bool) {
	if enabled {
		r.Files[executablePrefix+path] = "1"
	} else {
		delete(r.Files, executablePrefix+path)
	}
}

// Preserve existing text-only baselines. NUL cannot occur in tracked text.
func resourceValue(text string, executable bool) string {
	if executable {
		return "\x00" + text
	}
	return text
}

func (r Revision) resourceDigest(id string) string {
	return digest([]byte(resourceValue(r.Files[id], r.executable(id))))
}

type envelope = protocol.Envelope

var digest = protocol.Digest
var bounded = protocol.Bounded

func derive(key, label string) []byte {
	raw, _ := hex.DecodeString(key)
	h := hmac.New(sha256.New, raw)
	h.Write([]byte("dotfiles/v1/" + label))
	return h.Sum(nil)
}
func (c Config) token() string { return hex.EncodeToString(derive(c.Key, "access")) }
func (c Config) aead() cipher.AEAD {
	b, _ := aes.NewCipher(derive(c.Key, "encryption"))
	a, _ := cipher.NewGCMWithRandomNonce(b)
	return a
}
func (c Config) signature(data, sig []byte, sign bool) ([]byte, error) {
	if !c.Signing.Enabled {
		if len(sig) > 0 {
			return nil, errors.New("signed history requires signing enabled")
		}
		return nil, nil
	}
	return c.sshSignature("dotfiles-v1", data, sig, sign)
}
func (c Config) sshSignature(namespace string, data, sig []byte, sign bool) ([]byte, error) {
	if !c.Signing.Enabled {
		return nil, errors.New("updates require a pinned signing key")
	}
	dir, e := os.MkdirTemp("", "dotfiles-sign-")
	if e != nil {
		return nil, e
	}
	defer os.RemoveAll(dir)
	key := filepath.Join(dir, "key.pub")
	var cmd *exec.Cmd
	if sign {
		if e = os.WriteFile(key, []byte(c.Signing.PublicKey+"\n"), 0600); e != nil {
			return nil, e
		}
		cmd = exec.Command("ssh-keygen", "-Y", "sign", "-n", namespace, "-f", key)
	} else {
		if len(sig) == 0 {
			return nil, errors.New("unsigned revision rejected")
		}
		if e = os.WriteFile(key, []byte("owner "+c.Signing.PublicKey+"\n"), 0600); e != nil {
			return nil, e
		}
		if e = os.WriteFile(key+".sig", sig, 0600); e != nil {
			return nil, e
		}
		cmd = exec.Command("ssh-keygen", "-Y", "verify", "-n", namespace, "-f", key, "-I", "owner", "-s", key+".sig")
	}
	cmd.Stdin = bytes.NewReader(data)
	result, e := cmd.Output()
	if e != nil {
		return nil, errors.New("SSH signature failed. Check the pinned key and SSH_AUTH_SOCK (ssh-add -l)")
	}
	return result, nil
}
func (c Config) seal(r Revision) ([]byte, error) {
	body, e := json.Marshal(r)
	if e != nil {
		return nil, e
	}
	if len(body) > limit/2 {
		return nil, errors.New("snapshot exceeds 4 MiB")
	}
	sig, e := c.signature(body, nil, true)
	if e != nil {
		return nil, e
	}
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	if e = json.NewEncoder(z).Encode(envelope{Body: body, Signature: sig}); e != nil {
		return nil, e
	}
	if e = z.Close(); e != nil {
		return nil, e
	}
	return c.aead().Seal(nil, nil, buf.Bytes(), nil), nil
}
func (c Config) open(b []byte) (Revision, error) {
	var r Revision
	raw, e := c.aead().Open(nil, nil, b, nil)
	if e != nil {
		return r, errors.New("cannot authenticate revision. Check config key")
	}
	z, e := gzip.NewReader(bytes.NewReader(raw))
	if e != nil {
		return r, e
	}
	defer z.Close()
	plain, e := protocol.Bounded(z, limit)
	if e != nil {
		return r, e
	}
	var env envelope
	if json.Unmarshal(plain, &env) != nil {
		return r, errors.New("invalid envelope")
	}
	if _, e = c.signature(env.Body, env.Signature, false); e != nil {
		return r, e
	}
	if json.Unmarshal(env.Body, &r) != nil || r.Number < 1 || r.Files == nil {
		return r, errors.New("invalid revision")
	}
	for id, value := range r.Files {
		if path, marker := strings.CutPrefix(id, executablePrefix); marker {
			if _, exists := r.Files[path]; !exists || !validPath(path) || value != "1" {
				return r, errors.New("invalid executable file marker")
			}
		}
	}
	return r, nil
}

var client = &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (c Config) request(n int, data []byte) ([]byte, error) {
	return c.requestChecked(n, data, nil)
}
func (c Config) requestChecked(n int, data []byte, check func(http.Header) error) ([]byte, error) {
	method := http.MethodGet
	if data != nil {
		method = http.MethodPut
	}
	req, e := http.NewRequest(method, fmt.Sprintf("%s/v1/%d", c.Endpoint, n), bytes.NewReader(data))
	if e != nil {
		return nil, e
	}
	req.Header.Set("Authorization", "Bearer "+c.token())
	req.Header.Set(protocol.ClientVersionHeader, version)
	res, e := client.Do(req)
	if e != nil {
		return nil, e
	}
	defer res.Body.Close()
	// Finish reading before an interactive prompt can outlive the HTTP timeout.
	var body []byte
	if res.StatusCode == 200 && data == nil {
		body, e = protocol.Bounded(res.Body, limit)
		if e != nil {
			return nil, e
		}
	}
	if check != nil && (res.StatusCode == 200 || res.StatusCode == 204 || res.StatusCode == 426) {
		if err := check(res.Header); err != nil {
			return nil, err
		}
	}
	switch res.StatusCode {
	case 426:
		return nil, errors.New("server requires a newer CLI. Run dotfiles self-update")
	case 200:
		if data == nil {
			return body, nil
		}
	case 204:
		if data != nil || n == 0 {
			return nil, nil
		}
	case 401:
		return nil, errors.New("store returned HTTP 401. Check the Tailscale login and registered server-key digest")
	case 507:
		return nil, errors.New("storage quota reached. Ask the server operator to increase it")
	case 409:
		return nil, errors.New("head changed. Run dotfiles sync -n again")
	}
	return nil, fmt.Errorf("store returned HTTP %d", res.StatusCode)
}
func (c Config) get(n int) (Revision, string, error) {
	return c.getChecked(n, nil)
}
func (c Config) getChecked(n int, check func(http.Header) error) (Revision, string, error) {
	b, e := c.requestChecked(n, nil, check)
	if e != nil {
		return Revision{}, "", e
	}
	if b == nil && n == 0 {
		return Revision{Files: map[string]string{}}, "", nil
	}
	r, e := c.open(b)
	if e == nil && n != 0 && r.Number != n {
		e = errors.New("wrong revision")
	}
	return r, digest(b), e
}

func atomicFile(path string, b []byte, replace bool) error {
	dir := filepath.Dir(path)
	f, e := os.CreateTemp(dir, ".pending-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(b); e == nil {
		e = f.Sync()
	}
	if err := f.Close(); e == nil {
		e = err
	}
	if e != nil {
		return e
	}
	if replace {
		e = os.Rename(f.Name(), path)
	} else {
		e = os.Link(f.Name(), path)
	}
	if e != nil {
		return e
	}
	d, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}
func generateKey() string { var key [32]byte; rand.Read(key[:]); return hex.EncodeToString(key[:]) }
