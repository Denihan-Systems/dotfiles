package storage

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/Denihan-Systems/dotfiles/internal/protocol"
)

var (
	ErrConflict = errors.New("revision out of sequence")
	ErrInvalid  = errors.New("invalid sealed revision")
	ErrQuota    = errors.New("account quota exceeded")
)

type History struct {
	account Account
	dir     string
	mu      sync.Mutex
	head    int
	used    int64
}

func openHistory(dir string, a Account) (*History, error) {
	if a.Quota == 0 {
		a.Quota = 1 << 30
	}
	h := &History{account: a, dir: dir}
	list, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	count := 0
	for _, entry := range list {
		name, ok := strings.CutSuffix(entry.Name(), ".sealed")
		if !ok {
			continue
		}
		n, err := strconv.Atoi(name)
		if err != nil || n < 1 || strconv.Itoa(n) != name {
			return nil, ErrInvalid
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() < 28 || info.Size() > protocol.SnapshotLimit {
			return nil, ErrInvalid
		}
		count++
		h.head = max(h.head, n)
		h.used += charge(info.Size())
	}
	if count != h.head {
		return nil, errors.New("incomplete history")
	}
	return h, nil
}

// Charge at least a filesystem block to bound the number of small revisions.
func charge(size int64) int64 { return max(4096, size) }

func (h *History) Head() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.head
}

func (h *History) path(n int) string { return filepath.Join(h.dir, strconv.Itoa(n)+".sealed") }

func (h *History) File(n int) (string, error) {
	head := h.Head()
	if n == 0 {
		n = head
	}
	if n == 0 {
		return "", nil
	}
	if n < 1 || n > head {
		return "", os.ErrNotExist
	}
	return h.path(n), nil
}

// A single writer per account stages a bounded upload on the same filesystem.
// Only a complete, synced blob becomes visible. Link never replaces a revision.
func (h *History) Append(n int, body io.Reader) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if n != h.head+1 {
		return ErrConflict
	}
	f, err := os.CreateTemp(h.dir, ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	size, err := io.Copy(f, io.LimitReader(body, protocol.SnapshotLimit+1))
	if err != nil || size < 28 || size > protocol.SnapshotLimit {
		err = ErrInvalid
	} else if charge(size) > h.account.Quota-h.used {
		err = ErrQuota
	} else {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Link(f.Name(), h.path(n)); errors.Is(err, os.ErrExist) {
		return ErrConflict
	} else if err != nil {
		return err
	}
	h.head = n
	h.used += charge(size)
	d, err := os.Open(h.dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
