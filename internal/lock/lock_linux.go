//go:build linux

package lock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func acquire(dataDir string) (func() error, error) {
	// 0600 and O_RDWR: the Panel's own user must be able to reopen the file.
	f, err := os.OpenFile(filepath.Join(dataDir, FileName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrHeld
		}
		return nil, fmt.Errorf("lock %s: %w", FileName, err)
	}
	// Closing the descriptor releases the flock. The file itself stays: removing
	// it would let two processes lock two different inodes.
	return f.Close, nil
}
