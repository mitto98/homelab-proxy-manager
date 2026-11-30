// Package lock implements the single-instance lock of a data directory.
//
// The Panel holds an exclusive advisory lock on <data dir>/panel.lock for its
// whole life, taken before it opens the database. Restore takes the same lock,
// so "is the Panel running?" is answered by the kernel, never by probing a port.
// The kernel drops the lock when the process exits or crashes, so a stale lock
// file never blocks a start.
package lock

import (
	"errors"
	"fmt"
)

// FileName is the lock file's name in the data directory.
const FileName = "panel.lock"

// ErrHeld means another process holds the lock.
var ErrHeld = errors.New("data directory is locked by another process")

// Lock is a held lock. Release it with Close.
type Lock struct {
	release func() error
}

// Close releases the lock. It is safe to call more than once.
func (l *Lock) Close() error {
	if l == nil || l.release == nil {
		return nil
	}
	err := l.release()
	l.release = nil
	return err
}

// Acquire takes the lock of dataDir without waiting. When it is held it
// returns an error that wraps ErrHeld.
func Acquire(dataDir string) (*Lock, error) {
	rel, err := acquire(dataDir)
	if err != nil {
		if errors.Is(err, ErrHeld) {
			return nil, fmt.Errorf("%w: another Panel (or a restore) is using %s", ErrHeld, dataDir)
		}
		return nil, err
	}
	return &Lock{release: rel}, nil
}
