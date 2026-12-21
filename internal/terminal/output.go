package terminal

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
)

// Say prints a formatted line to standard output.
func Say(format string, args ...any) { fmt.Printf(format+"\n", args...) }

// Status displays a transient line and returns a function to clear it.
func Status(name string, verbose bool) func() {
	if verbose || !liveTerminal() {
		return func() {}
	}
	fmt.Fprintf(os.Stderr, "  … %s", name)
	return func() { fmt.Fprint(os.Stderr, "\r\033[2K") }
}

// RunCommand streams verbose output or summarizes a maintenance command.
func RunCommand(cmd *exec.Cmd, name string, verbose bool) error {
	if verbose {
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		return cmd.Run()
	}

	label := name
	if len(cmd.Args) > 1 {
		label = strings.Join(cmd.Args[:2], " ")
	}
	clear := Status(label, false)
	log := maintenanceLog{codex: name == "codex"}
	// Sharing a writer makes os/exec serialize both streams. Many updaters
	// send routine progress to stderr and useful diagnostics to stdout.
	cmd.Stdout, cmd.Stderr = &log, &log
	err := cmd.Run()
	clear()
	log.finishLine()
	for _, line := range log.notices {
		fmt.Fprintf(os.Stderr, "  %s · %s\n", name, line)
	}
	if err != nil {
		for _, line := range log.tail {
			if !slices.Contains(log.notices, line) {
				fmt.Fprintf(os.Stderr, "  %s · %s\n", name, line)
			}
		}
	} else {
		for _, line := range log.changes {
			Say("  %s · %s", name, line)
		}
		if log.truncated {
			fmt.Fprintf(os.Stderr, "  %s · more details available with -v\n", name)
		}
	}
	return err
}

var (
	terminalEscape = regexp.MustCompile("\x1b" + `\[[0-?]*[ -/]*[@-~]`)
	noticeLine     = regexp.MustCompile(`(?i)\b(warn(ing)?|error|fatal|failed|failure|action required|restart required)\b`)
	versionChange  = regexp.MustCompile(`\d+\.\d+\S*\s*(→|->|=>)\s*v?\d+\.\d+`)
)

// Bound both individual lines and retained output, including progress bars
// that use carriage returns or never terminate their last line.
type maintenanceLog struct {
	codex                  bool
	line                   []byte
	notices, changes, tail []string
	truncated              bool
}

func (l *maintenanceLog) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexAny(p, "\r\n")
		if i < 0 {
			i = len(p)
		}
		l.line = append(l.line, p[:min(i, 2048-len(l.line))]...)
		if i == len(p) {
			break
		}
		l.finishLine()
		p = p[i+1:]
	}
	return n, nil
}

func (l *maintenanceLog) finishLine() {
	line := strings.TrimSpace(terminalEscape.ReplaceAllString(string(l.line), ""))
	l.line = l.line[:0]
	if line == "" || (l.codex && codexSuccess(line)) {
		return
	}
	l.tail = append(l.tail, line)
	if len(l.tail) > 5 {
		l.tail = l.tail[1:]
	}
	if noticeLine.MatchString(line) {
		l.notices = l.keep(l.notices, line)
	} else if versionChange.MatchString(line) {
		l.changes = l.keep(l.changes, line)
	}
}

func (l *maintenanceLog) keep(lines []string, line string) []string {
	if slices.Contains(lines, line) {
		return lines
	}
	if len(lines) == 5 {
		l.truncated = true
		return lines
	}
	return append(lines, line)
}

// Codex includes a "failure":null field on successful installer events.
// Filter before notice matching and before events can displace the error tail.
func codexSuccess(line string) bool {
	if !strings.HasPrefix(line, "{") {
		return false
	}
	var event struct {
		Stage, Outcome string
		Failure        json.RawMessage
	}
	return json.Unmarshal([]byte(line), &event) == nil &&
		(event.Stage == "installer_fetch" || event.Stage == "installer_run") &&
		event.Outcome == "succeeded" && string(event.Failure) == "null"
}
