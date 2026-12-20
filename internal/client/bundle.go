package client

import (
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Denihan-Systems/dotfiles/internal/protocol"
)

const releaseNamespace = "dotfiles-cli-release-v1"

type manifest = protocol.Manifest

// Existing installations use the snapshot signing key for both purposes.
func (c Config) releaseSigner() Config {
	if c.ReleasePublicKey != "" {
		c.Signing = Signing{Enabled: true, PublicKey: c.ReleasePublicKey}
	}
	return c
}

// The maintainer signs only assets built from the same clean tagged commit
// as the running tool. Neither the signing key nor the config goes to CI.
func (c Config) signRelease(dir, minimum string) error {
	if dir == "" || !protocol.ClientVersion(minimum) || protocol.Newer(version, minimum) {
		return errors.New("provide --dir and a valid --minimum no higher than this version")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	rev, _, err := buildIdentity(self)
	if err != nil {
		return err
	}
	m := manifest{Version: version, Minimum: minimum, Hashes: map[string]string{}}
	var sums strings.Builder
	for _, p := range protocol.Platforms {
		name := "dotfiles-" + p
		path := filepath.Join(dir, name)
		commit, platform, err := buildIdentity(path)
		if err != nil || commit != rev || platform != p {
			return fmt.Errorf("unexpected source revision, platform or build metadata for %s", name)
		}
		b, err := protocol.ReadLimited(path, protocol.BinaryLimit)
		if err != nil {
			return err
		}
		m.Hashes[p] = digest(b)
		fmt.Fprintf(&sums, "%s  %s\n", m.Hashes[p], name)
	}
	expected, err := protocol.ReadLimited(filepath.Join(dir, "SHA256SUMS"), protocol.ManifestLimit)
	if err != nil || string(expected) != sums.String() {
		return errors.New("release assets do not match SHA256SUMS")
	}
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	sig, err := c.releaseSigner().sshSignature(releaseNamespace, body, nil, true)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(envelope{Body: body, Signature: sig})
	if err != nil {
		return err
	}
	if _, err = c.verifyRelease(raw); err != nil {
		return err
	}
	return atomicFile(filepath.Join(dir, "release.json"), raw, false)
}

func buildIdentity(path string) (string, string, error) {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	settings := map[string]string{}
	for _, s := range info.Settings {
		settings[s.Key] = s.Value
	}
	if info.Path != commandPath || settings["vcs.modified"] != "false" || len(settings["vcs.revision"]) != 40 {
		return "", "", errors.New("expected a clean dotfiles build with Git revision metadata")
	}
	return settings["vcs.revision"], settings["GOOS"] + "-" + settings["GOARCH"], nil
}

func (c Config) verifyRelease(raw []byte) (manifest, error) {
	m, env, err := protocol.ParseRelease(raw)
	if err != nil {
		return m, err
	}
	if _, err = c.releaseSigner().sshSignature(releaseNamespace, env.Body, env.Signature, false); err != nil {
		return m, errors.New("release signature rejected. Check the pinned release key")
	}
	return m, nil
}
