//go:build !linux

package lock

import "errors"

// The project supports Linux only (see docs/architecture.md). Failing loudly is
// better than a Panel that silently runs without its single-instance guard.
func acquire(string) (func() error, error) {
	return nil, errors.New("the single-instance lock is implemented for Linux only")
}
