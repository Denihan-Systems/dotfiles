package client

import (
	"os"
	"os/exec"
	"path/filepath"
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
