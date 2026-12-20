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
	if len(log.notices) != 1 || log.notices[0] != "WARN: check settings" || !log.truncated || len(log.changes) != 5 || len(log.tail) != 5 || log.tail[4] != "pkg-99 1.0 → 1.1" {
		t.Fatalf("unexpected log %+v", log)
	}
}
