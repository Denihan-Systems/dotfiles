package terminal

import (
	"fmt"
	"strings"
	"testing"
)

func TestMaintenanceLogBounds(t *testing.T) {
	var log maintenanceLog
	for range 100 {
		fmt.Fprint(&log, strings.Repeat("x", 4096))
	}
	if len(log.line) > 2048 {
		t.Fatal("unbounded partial line")
	}
	fmt.Fprint(&log, "\r\x1b[3")
	fmt.Fprint(&log, "1mWARN: check settings\x1b[0m\n")
	for i := range 100 {
		fmt.Fprintf(&log, "pkg-%d 1.0 → 1.1\n", i)
	}
	if len(log.notices) != 1 || log.notices[0] != "WARN: check settings" || !log.truncated || len(log.changes) != 32 || len(log.tail) != 8 || log.tail[7] != "pkg-99 1.0 → 1.1" {
		t.Fatalf("unexpected log %+v", log)
	}
}

func TestMaintenanceFiltering(t *testing.T) {
	var log maintenanceLog
	fmt.Fprint(&log, "0 failed, 0 warnings\r{\"failure\":null}\n")
	fmt.Fprint(&log, "==> Upgrading demo\n  demo 1.2.3 to 1.2.4\n")
	fmt.Fprint(&log, "\x1b]8;;https://example.org\x07Updated tool\x1b]8;;\x07\n")
	fmt.Fprint(&log, "mise ✓ cli@1.0.0  2s\n")
	for range 20 {
		fmt.Fprint(&log, "downloading 72%\rmise ████░░░░ 10s\r")
	}
	fmt.Fprint(&log, "\x1b[31mError: permission denied\x1b[0m\nError: permission denied")
	log.finishLine()
	if len(log.notices) != 1 || log.notices[0] != "Error: permission denied" || strings.Join(log.changes, "|") != "==> Upgrading demo|demo 1.2.3 to 1.2.4|Updated tool|mise ✓ cli@1.0.0  2s" || strings.Contains(strings.Join(log.tail, ""), "downloading") {
		t.Fatalf("unexpected output: %+v", log)
	}
}
