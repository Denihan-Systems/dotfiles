package client

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func testSigning(t *testing.T) Signing {
	dir := t.TempDir()
	sock := filepath.Join(dir, "agent.sock")
	cmd := exec.Command("ssh-agent", "-a", sock, "-s")
	result, err := cmd.Output()
	must(t, err)
	t.Setenv("SSH_AUTH_SOCK", sock)
	pid := strings.Split(strings.Split(string(result), "SSH_AGENT_PID=")[1], ";")[0]
	t.Setenv("SSH_AGENT_PID", pid)
	t.Cleanup(func() { exec.Command("ssh-agent", "-k").Run() })
	key := filepath.Join(dir, "sign")
	must(t, exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-f", key, "-N", "").Run())
	must(t, exec.Command("ssh-add", key).Run())
	pub, err := os.ReadFile(key + ".pub")
	must(t, err)
	return Signing{true, strings.Join(strings.Fields(string(pub))[:2], " ")}
}
func TestSignedRoundTrip(t *testing.T) {
	a, b, _ := pair(t)
	a.Signing = testSigning(t)
	b.Signing = a.Signing
	must(t, a.validate())
	put(t, a, zed, "signed")
	must(t, a.run())
	must(t, b.run())
	expect(t, b, zed, "signed")
	b.Signing.Enabled = false
	fails(t, b.run(), "signed history")
	unsigned, err := b.seal(Revision{Number: 1, Files: map[string]string{}})
	must(t, err)
	_, err = a.open(unsigned)
	fails(t, err, "unsigned")
}

// CI passes the absolute build directory. The throwaway signature and key
// never enter the directory uploaded as release assets.
func TestBuiltRelease(t *testing.T) {
	dir := os.Getenv("DOTFILES_TEST_BUILD_DIR")
	if dir == "" {
		t.Skip("run after the four-platform build")
	}
	if !filepath.IsAbs(dir) {
		t.Fatal("expected an absolute build directory")
	}
	work := t.TempDir()
	sig := testSigning(t)
	for _, name := range []string{"dotfiles-darwin-arm64", "dotfiles-darwin-amd64", "dotfiles-linux-arm64", "dotfiles-linux-amd64", "SHA256SUMS"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		must(t, err)
		must(t, os.WriteFile(filepath.Join(work, name), b, 0600))
	}
	put(t, Engine{Home: work}, "test.toml", fmt.Sprintf("endpoint='https://example.test'\nkey='%s'\nrelease_public_key=%q\n", generateKey(), sig.PublicKey))
	cmd := exec.Command(filepath.Join(dir, "dotfiles-"+runtime.GOOS+"-"+runtime.GOARCH), "sign-release", "--config", filepath.Join(work, "test.toml"), "--dir", work)
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "HOME="+work)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	raw, err := os.ReadFile(filepath.Join(work, "release.json"))
	must(t, err)
	m, err := (Config{ReleasePublicKey: sig.PublicKey}).verifyRelease(raw)
	must(t, err)
	if m.Version != version || len(m.Hashes) != 4 {
		t.Fatal("wrong release")
	}
}
