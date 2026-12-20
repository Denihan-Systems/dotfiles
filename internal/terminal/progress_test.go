package terminal

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestProgressFrame(t *testing.T) {
	var out bytes.Buffer
	p := &downloadMeter{out: &out}
	p.total.Store(8 << 20)
	p.received.Store(4 << 20)
	p.draw(2*time.Second, false)
	for _, part := range []string{"█████████░░░░░░░░░", " 50%", "4.0 MiB / 8.0 MiB", "2.0 MiB/s", "2.0s"} {
		if !strings.Contains(out.String(), part) {
			t.Errorf("missing %s in %q", part, out.String())
		}
	}
	out.Reset()
	p.total.Store(-1)
	p.draw(4*time.Second, false)
	if strings.Contains(out.String(), "%") || !strings.Contains(out.String(), "4.0 MiB received") {
		t.Fatal(out.String())
	}
}

func TestTransferOutput(t *testing.T) {
	for _, tc := range []struct {
		name         string
		live         bool
		total, max   int64
		want, forbid string
		fail         bool
	}{
		{"tty", true, 5, 5, "100%", "stopped", false},
		{"pipe", false, 5, 5, "Downloaded 5 B", "\r", false},
		{"unknown", true, -1, 5, "5 B received", "%", false},
		{"truncated", true, 6, 6, "stopped at 5 B", "100%", true},
		{"too large", true, 6, 5, "stopped at 0 B", "100%", true},
		{"stream over limit", false, -1, 4, "stopped at 5 B", "\033", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			p := newMeter(&out, tc.live, "dotfiles 9.0.0")
			data, err := p.Read(&http.Response{Body: io.NopCloser(strings.NewReader("12345")), ContentLength: tc.total}, tc.max)
			p.Finish(err == nil)
			if tc.fail != (err != nil) || !tc.fail && string(data) != "12345" {
				t.Fatalf("%q %v", data, err)
			}
			s := out.String()
			if !strings.Contains(s, tc.want) || strings.Contains(s, tc.forbid) || !strings.HasSuffix(s, "\n") || strings.Count(s, "Downloading dotfiles 9.0.0") != 1 {
				t.Fatalf("%q", s)
			}
		})
	}
}
