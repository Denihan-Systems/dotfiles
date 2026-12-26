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
func RunCommand(cmd *exec.Cmd, name string, verbose bool, quietStages ...string) error {
	return run(cmd, name, verbose, false, quietStages)
}

// RunCheck also keeps vendor-specific results that have no common format,
// such as Homebrew's list of outdated packages.
func RunCheck(cmd *exec.Cmd, name string, verbose bool) error {
	return run(cmd, name, verbose, true, nil)
}

func run(cmd *exec.Cmd, name string, verbose, check bool, quietStages []string) error {
	if verbose {
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		return cmd.Run()
	}

	clear := Status(name, false)
	log := maintenanceLog{quietStages: quietStages, check: check}
	// Sharing a writer makes os/exec serialize both streams. Many updaters
	// send routine progress to stderr and useful diagnostics to stdout.
	cmd.Stdout, cmd.Stderr = &log, &log
	err := cmd.Run()
	clear()
	log.finishLine()
	for _, line := range log.notices {
		fmt.Fprintf(os.Stderr, "  %s · %s\n", name, line)
	}
	for _, line := range log.changes {
		Say("  %s · %s", name, line)
	}
	if err != nil {
		for _, line := range log.tail {
			if !slices.Contains(log.notices, line) && !slices.Contains(log.changes, line) {
				fmt.Fprintf(os.Stderr, "  %s · %s\n", name, line)
			}
		}
	}
	if log.truncated {
		fmt.Fprintf(os.Stderr, "  %s · more details available with -v\n", name)
	}
	return err
}

var (
	terminalEscape = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\|$))|[\x00-\x08\x0b-\x1f\x7f]`)
	noticeLine     = regexp.MustCompile(`(?i)\b(warn(ing)?|error|fatal|failed|failure|action required|restart required|permission denied)\b`)
	emptyNotice    = regexp.MustCompile(`(?i)(?:\bno|(?:^|\s)0)\s+(?:failures?|errors?|warnings?|failed)\b|"(?:failure|error)"\s*:\s*null`)
	versionChange  = regexp.MustCompile(`(?i)\d+\.\d+\S*\s*(→|->|=>|\bto\b)\s*v?\d+\.\d+|^(?:==>\s+)?(?:updated|upgraded|installed|upgrading|successfully (?:installed|updated|upgraded))\b|\bwould install\b|^mise ✓\s+\S+@\S+`)
	progressLine   = regexp.MustCompile(`(?i)^(?:[⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏]|(?:mise )?[█░▓▒]+)|\b(?:downloading|extracting|fetching)\b.*\d+(?:\.\d+)?%`)
)

// Bound both individual lines and retained output, including progress bars
// that use carriage returns or never terminate their last line.
type maintenanceLog struct {
	quietStages            []string
	check                  bool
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
		ncopy := min(i, 2048-len(l.line))
		if ncopy < i {
			l.truncated = true
		}
		l.line = append(l.line, p[:ncopy]...)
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
	if line == "" || l.quietSuccess(line) {
		return
	}
	notice := noticeLine.MatchString(emptyNotice.ReplaceAllString(line, ""))
	if !notice && progressLine.MatchString(line) {
		return
	}
	if len(l.tail) == 0 || l.tail[len(l.tail)-1] != line {
		l.tail = append(l.tail, line)
		if len(l.tail) > 8 {
			l.tail = l.tail[1:]
		}
	}
	if notice {
		l.notices = l.keep(l.notices, line)
	} else if l.check || versionChange.MatchString(line) {
		l.changes = l.keep(l.changes, line)
	}
}

func (l *maintenanceLog) keep(lines []string, line string) []string {
	if slices.Contains(lines, line) {
		return lines
	}
	if len(lines) == 32 {
		l.truncated = true
		lines = lines[1:]
	}
	return append(lines, line)
}

// Some installers include a "failure":null field on successful events.
// Filter before notice matching and before events can displace the error tail.
func (l *maintenanceLog) quietSuccess(line string) bool {
	if len(l.quietStages) == 0 || !strings.HasPrefix(line, "{") {
		return false
	}
	var event struct {
		Stage, Outcome string
		Failure        json.RawMessage
	}
	return json.Unmarshal([]byte(line), &event) == nil &&
		slices.Contains(l.quietStages, event.Stage) &&
		event.Outcome == "succeeded" && string(event.Failure) == "null"
}
