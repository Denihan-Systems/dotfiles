package maintenance

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// Lock serializes software maintenance, CLI upgrades and sync writes for one home.
func Lock(home string) (*os.File, error) {
	path := filepath.Join(home, ".local/state/dotfiles-v2/maintenance.lock")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("another operation is running (%s)", filepath.Base(path))
	}
	return lock, nil
}
