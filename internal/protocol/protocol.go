// Package protocol defines the wire format shared by the CLI and storage service.
package protocol

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
)

const SnapshotLimit = 8 << 20

var ValidKey = regexp.MustCompile("^[0-9a-f]{64}$").MatchString

type Envelope struct {
	Body      json.RawMessage
	Signature []byte
}

func Digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func Bounded(in io.Reader, max int64) ([]byte, error) {
	b, e := io.ReadAll(io.LimitReader(in, max+1))
	if int64(len(b)) > max {
		return nil, errors.New("size limit exceeded")
	}
	return b, e
}

const (
	ClientVersionHeader = "X-Dotfiles-Client"
	LatestHeader        = "X-Dotfiles-Release"
	MinimumHeader       = "X-Dotfiles-Minimum"

	ReleaseRoute  = "/v1/release"
	ManifestLimit = 16 << 10
	BinaryLimit   = 64 << 20
)

var ClientVersion = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`).MatchString
var Platforms = []string{"darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64"}

type Manifest struct {
	Version string
	Minimum string
	Hashes  map[string]string
}

func (m Manifest) validate() error {
	if !ClientVersion(m.Version) || !ClientVersion(m.Minimum) || Newer(m.Version, m.Minimum) || len(m.Hashes) != len(Platforms) {
		return errors.New("invalid release version, minimum or platform count")
	}
	for _, p := range Platforms {
		if !ValidKey(m.Hashes[p]) {
			return fmt.Errorf("invalid release digest for %s", p)
		}
	}
	return nil
}

func ReadLimited(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Bounded(f, max)
}

func ParseRelease(raw []byte) (Manifest, Envelope, error) {
	var m Manifest
	var env Envelope
	if len(raw) > ManifestLimit || json.Unmarshal(raw, &env) != nil || len(env.Signature) == 0 || json.Unmarshal(env.Body, &m) != nil {
		return m, env, errors.New("invalid release envelope")
	}
	return m, env, m.validate()
}

// Both inputs must be stable, three-part versions.
func Newer(current, latest string) bool {
	a, b := strings.Split(current, "."), strings.Split(latest, ".")
	for i := range a {
		left, e1 := strconv.Atoi(a[i])
		right, e2 := strconv.Atoi(b[i])
		if e1 != nil || e2 != nil {
			return false
		}
		if left != right {
			return left < right
		}
	}
	return false
}
