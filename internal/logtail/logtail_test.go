package logtail

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func write(t *testing.T, path, s string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(s), 0o640); err != nil {
		t.Fatal(err)
	}
}

func appendTo(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string, after int64, max int) ([]string, int64) {
	t.Helper()
	lines, next, err := Read(path, after, max)
	if err != nil {
		t.Fatal(err)
	}
	return lines, next
}

func TestReadTailThenFollow(t *testing.T) {
	p := filepath.Join(t.TempDir(), "access.log")
	write(t, p, "one\ntwo\nthree\nfour\n")

	// A negative offset asks for the tail: the last max lines.
	lines, next := read(t, p, -1, 2)
	if want := []string{"three", "four"}; !reflect.DeepEqual(lines, want) {
		t.Fatalf("tail = %q, want %q", lines, want)
	}
	if next != 19 {
		t.Fatalf("next = %d, want 19 (the file size)", next)
	}

	// Nothing new yet.
	lines, next2 := read(t, p, next, 100)
	if len(lines) != 0 || next2 != next {
		t.Fatalf("no new data: got %q, next %d", lines, next2)
	}

	// A half-written line is not returned until its newline arrives.
	appendTo(t, p, "five\nsi")
	lines, next = read(t, p, next, 100)
	if want := []string{"five"}; !reflect.DeepEqual(lines, want) {
		t.Fatalf("follow = %q, want %q", lines, want)
	}
	appendTo(t, p, "x\n")
	lines, _ = read(t, p, next, 100)
	if want := []string{"six"}; !reflect.DeepEqual(lines, want) {
		t.Fatalf("follow after completing the line = %q, want %q", lines, want)
	}
}

// A file shorter than the offset was rotated or truncated: read it from the start.
func TestReadAfterTruncation(t *testing.T) {
	p := filepath.Join(t.TempDir(), "access.log")
	write(t, p, "a long first line that is gone\n")
	_, next := read(t, p, -1, 10)
	write(t, p, "new\n")
	lines, next := read(t, p, next, 10)
	if want := []string{"new"}; !reflect.DeepEqual(lines, want) || next != 4 {
		t.Fatalf("after truncation = %q next %d, want %q next 4", lines, next, want)
	}
}

// Traefik creates the file only when it has something to write.
func TestReadMissingFile(t *testing.T) {
	lines, next := read(t, filepath.Join(t.TempDir(), "nope.log"), -1, 10)
	if len(lines) != 0 || next != 0 {
		t.Fatalf("missing file: got %q next %d, want nothing and 0", lines, next)
	}
}

// Following returns at most max lines per call, the oldest first, so a client
// that polls catches up over several calls without losing lines.
func TestReadFollowIsBounded(t *testing.T) {
	p := filepath.Join(t.TempDir(), "access.log")
	write(t, p, "")
	appendTo(t, p, "1\n2\n3\n")
	lines, next := read(t, p, 0, 2)
	if want := []string{"1", "2"}; !reflect.DeepEqual(lines, want) || next != 4 {
		t.Fatalf("first page = %q next %d, want %q next 4", lines, next, want)
	}
	lines, _ = read(t, p, next, 2)
	if want := []string{"3"}; !reflect.DeepEqual(lines, want) {
		t.Fatalf("second page = %q, want %q", lines, want)
	}
}

func TestCapKeepsOnePreviousFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "access.log")
	write(t, p, "small\n")
	if err := Cap(p, 100); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "small\n" {
		t.Fatalf("under the cap the file changed: %q", b)
	}

	big := strings.Repeat("x", 99) + "\n"
	write(t, p, big+big)
	// Traefik keeps its file open with O_APPEND; it must keep writing to the
	// same (now empty) file after the cap.
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := Cap(p, 100); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p + ".1"); string(b) != big+big {
		t.Fatalf("previous file = %d bytes, want the old content", len(b))
	}
	if _, err := f.WriteString("after\n"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "after\n" {
		t.Fatalf("after the cap the file holds %q, want only the new line", b)
	}

	// A missing file is not an error: the access log may be off.
	if err := Cap(filepath.Join(dir, "missing.log"), 100); err != nil {
		t.Fatalf("missing file: %v", err)
	}
}
