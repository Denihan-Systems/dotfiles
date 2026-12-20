// Package terminal formats CLI output and live progress.
package terminal

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Denihan-Systems/dotfiles/internal/protocol"
)

// Only asset transfers get a meter. Keep metadata probes and dry runs quiet.
type downloadMeter struct {
	out             io.Writer
	start           time.Time
	received, total atomic.Int64
	stop, stopped   chan struct{}
}

// StartDownload displays progress for a labeled asset. An empty label disables it.
func StartDownload(label string) *downloadMeter {
	if label == "" {
		return nil
	}
	return newMeter(os.Stderr, liveTerminal(), label)
}

func liveTerminal() bool {
	st, err := os.Stderr.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0 && os.Getenv("TERM") != "dumb"
}

func newMeter(w io.Writer, live bool, label string) *downloadMeter {
	p := &downloadMeter{out: w, start: time.Now()}
	fmt.Fprintf(w, "  ↓ Downloading %s\n", label)
	if live {
		p.stop, p.stopped = make(chan struct{}), make(chan struct{})
		p.draw(0, false)
		// Keep advancing elapsed time even while waiting for headers or a stalled read.
		go func() {
			defer close(p.stopped)
			ticker := time.NewTicker(125 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-p.stop:
					return
				case <-ticker.C:
					p.draw(time.Since(p.start), false)
				}
			}
		}()
	}
	return p
}

func (p *downloadMeter) Write(b []byte) (int, error) {
	p.received.Add(int64(len(b)))
	return len(b), nil
}

func (p *downloadMeter) Read(res *http.Response, max int64) ([]byte, error) {
	if p == nil {
		return protocol.Bounded(res.Body, max)
	}
	if res.ContentLength > max {
		return nil, fmt.Errorf("size limit exceeded")
	}
	p.total.Store(res.ContentLength)
	b, err := protocol.Bounded(io.TeeReader(res.Body, p), max)
	if err == nil && res.ContentLength > 0 && int64(len(b)) != res.ContentLength {
		return nil, io.ErrUnexpectedEOF
	}
	return b, err
}

func transferSize(n int64) string {
	if n >= 1<<20 {
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	}
	if n >= 1024 {
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	}
	return fmt.Sprintf("%d B", n)
}

func (p *downloadMeter) draw(elapsed time.Duration, finished bool) {
	n, total := p.received.Load(), p.total.Load()
	var status string
	switch {
	case total > 0:
		const width = 18
		percent := min(99, n*100/total)
		if finished {
			percent = 100
		}
		filled := int(percent) * width / 100
		status = fmt.Sprintf("[%s%s] %3d%%  %s / %s", strings.Repeat("█", filled), strings.Repeat("░", width-filled), percent, transferSize(n), transferSize(total))
	case n == 0 && !finished:
		status = "Connecting…"
	default:
		status = transferSize(n) + " received"
	}
	if elapsed >= 250*time.Millisecond && n > 0 {
		status += "  ·  " + transferSize(int64(float64(n)/elapsed.Seconds())) + "/s"
	}
	fmt.Fprintf(p.out, "\r\033[2K    %s  ·  %.1fs", status, elapsed.Seconds())
}

func (p *downloadMeter) Finish(success bool) {
	if p == nil {
		return
	}
	if p.stop != nil {
		close(p.stop)
		<-p.stopped
		if success {
			p.draw(time.Since(p.start), true)
			fmt.Fprintln(p.out)
			return
		}
		fmt.Fprint(p.out, "\r\033[2K")
	}
	verb := "Downloaded"
	if !success {
		verb = "Download stopped at"
	}
	fmt.Fprintf(p.out, "    %s %s in %.1fs\n", verb, transferSize(p.received.Load()), time.Since(p.start).Seconds())
}
