package traefikupdate_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"sync"
	"syscall"
	"testing"

	tu "github.com/mitto98/homelab-proxy-manager/internal/traefikupdate"
)

// watch reports every change in dir to f, in order, until the test ends.
func watch(t *testing.T, dir string, f func(name string, mask uint32)) {
	t.Helper()
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		t.Skipf("inotify: %v", err)
	}
	file := os.NewFile(uintptr(fd), "inotify")
	if _, err := syscall.InotifyAddWatch(fd, dir, syscall.IN_CREATE|syscall.IN_MODIFY|syscall.IN_MOVED_TO); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 64<<10)
		for {
			n, err := file.Read(buf)
			if err != nil {
				return
			}
			for b := buf[:n]; len(b) >= syscall.SizeofInotifyEvent; {
				mask := binary.NativeEndian.Uint32(b[4:])
				size := syscall.SizeofInotifyEvent + int(binary.NativeEndian.Uint32(b[12:]))
				f(string(bytes.TrimRight(b[syscall.SizeofInotifyEvent:size], "\x00")), mask)
				b = b[size:]
			}
		}
	}()
	t.Cleanup(func() { file.Close(); <-done })
}

// active and update.json are replaced by rename, and the journal already says
// Restarting when active names the new version.
func TestAtomicWritesAndOrder(t *testing.T) {
	e := newEnv(t, "3.7.19")
	if err := os.MkdirAll(e.path(), 0o755); err != nil {
		t.Fatal(err)
	}
	e.publish("3.8.0")
	var mu sync.Mutex
	var journal []byte // as it was when active was first written
	seen := false
	written := map[string]bool{}
	watch(t, e.path(), func(name string, mask uint32) {
		if name != tu.ActiveFile && name != tu.JournalFile {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if mask&syscall.IN_MOVED_TO == 0 {
			t.Errorf("%s was written in place (inotify mask %#x), want a rename", name, mask)
		}
		written[name] = true
		if name == tu.ActiveFile && !seen {
			seen = true
			journal, _ = os.ReadFile(e.path(tu.JournalFile))
		}
	})
	restart := newGate(t)
	e.set(func() { e.onRestart = func(ctx context.Context, _ int) error { return restart.wait(ctx) } })
	r := e.start()
	r.update("3.8.0")
	await(t, "Restart", restart.reached)
	waitFor(t, "the write of active to be seen", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return seen
	})

	other := newEnv(t, "3.7.19")
	mu.Lock()
	write(t, other.path(tu.JournalFile), string(journal), 0o644)
	if !written[tu.JournalFile] {
		t.Error("the journal was not written")
	}
	mu.Unlock()
	if s := tu.New(other.cfg).Status(); s.Phase != tu.Restarting {
		t.Errorf("when active was written the journal said %q, want %q", s.Phase, tu.Restarting)
	}
	restart.release()
	r.finish(tu.Done)
}
