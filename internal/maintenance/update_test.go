package maintenance

import (
	"os/exec"
	"strings"
	"testing"
)

func TestInvalidVPReport(t *testing.T) {
	err := exec.Command("/bin/sh", "-c", "exit 1").Run()
	for _, text := range []string{"", "{}", "null", `{"error":"offline"}`, `{"bad":{}}`} {
		if got := reportVP([]byte(text), err); got == nil || !strings.Contains(got.Error(), "Vite+") {
			t.Errorf("invalid report %q: %v", text, got)
		}
	}
}
