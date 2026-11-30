//go:build unix

package secrets

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A FIFO in place of the key must be rejected without blocking on open.
func TestFIFOInPlaceOfKeyIsAnErrorNotAHang(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, KeyFileName), 0o600); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := LoadOrCreateKey(dir, quietLogger())
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("LoadOrCreateKey blocked on a FIFO")
	}
}
