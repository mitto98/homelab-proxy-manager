package secrets

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)) }

func TestKeyFileNameConstant(t *testing.T) {
	if KeyFileName != "secret.key" {
		t.Fatal(KeyFileName)
	}
}

func TestLoadOrCreateKeyCreates(t *testing.T) {
	dir := t.TempDir()
	key, err := LoadOrCreateKey(dir, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	if len(key) != 32 {
		t.Fatalf("size %d", len(key))
	}
	fi, err := os.Stat(filepath.Join(dir, KeyFileName))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 || !fi.Mode().IsRegular() || fi.Size() != 32 {
		t.Fatalf("mode %v size %d", fi.Mode(), fi.Size())
	}
	onDisk, _ := os.ReadFile(filepath.Join(dir, KeyFileName))
	if !bytes.Equal(onDisk, key) {
		t.Fatal("returned key differs from file")
	}
	if bytes.Equal(key, make([]byte, 32)) {
		t.Fatal("key is all zero")
	}
	// No temporary files left behind.
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("leftover files: %v", entries)
	}
}

func TestExistingKeyIsReusedNeverOverwritten(t *testing.T) {
	dir := t.TempDir()
	want := testKey(7)
	path := filepath.Join(dir, KeyFileName)
	if err := os.WriteFile(path, want, 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		got, err := LoadOrCreateKey(dir, quietLogger())
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatal("key changed")
		}
	}
	onDisk, _ := os.ReadFile(path)
	if !bytes.Equal(onDisk, want) {
		t.Fatal("file overwritten")
	}
}

func TestRestartKeepsOldCiphertextsReadable(t *testing.T) {
	dir := t.TempDir()
	s1, err := Open(dir, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	ct, _ := s1.Encrypt(purpose, []byte("v"))
	s2, err := Open(dir, quietLogger())
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s2.Decrypt(purpose, ct); err != nil || string(got) != "v" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestConcurrentFirstStartsShareOneKey(t *testing.T) {
	dir := t.TempDir()
	const n = 16
	keys := make([][]byte, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			keys[i], errs[i] = LoadOrCreateKey(dir, quietLogger())
		}()
	}
	close(start)
	wg.Wait()
	onDisk, err := os.ReadFile(filepath.Join(dir, KeyFileName))
	if err != nil {
		t.Fatal(err)
	}
	for i := range keys {
		if errs[i] != nil {
			t.Fatalf("caller %d: %v", i, errs[i])
		}
		if !bytes.Equal(keys[i], onDisk) {
			t.Fatalf("caller %d got a different key", i)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("leftover files: %v", entries)
	}
}

func TestWrongSizeFileIsAnErrorAndUntouched(t *testing.T) {
	for _, content := range [][]byte{{}, make([]byte, 31), make([]byte, 33)} {
		dir := t.TempDir()
		path := filepath.Join(dir, KeyFileName)
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := LoadOrCreateKey(dir, quietLogger())
		if err == nil || !strings.Contains(err.Error(), KeyFileName) {
			t.Fatalf("size %d: %v", len(content), err)
		}
		onDisk, _ := os.ReadFile(path)
		if !bytes.Equal(onDisk, content) {
			t.Fatal("wrong-size file was modified")
		}
	}
}

func TestDirectoryInPlaceOfKeyIsAnError(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, KeyFileName), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateKey(dir, quietLogger()); err == nil {
		t.Fatal("expected error")
	}
}

func TestUnreadableFileIsAnError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read any file")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, KeyFileName)
	if err := os.WriteFile(path, testKey(1), 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateKey(dir, quietLogger()); err == nil {
		t.Fatal("expected error")
	}
}

func TestMissingDirectoryIsAnError(t *testing.T) {
	if _, err := LoadOrCreateKey(filepath.Join(t.TempDir(), "nope"), quietLogger()); err == nil {
		t.Fatal("expected error")
	}
}

func TestPermissiveModeWarns(t *testing.T) {
	for _, mode := range []os.FileMode{0o640, 0o604, 0o644, 0o660} {
		dir := t.TempDir()
		path := filepath.Join(dir, KeyFileName)
		if err := os.WriteFile(path, testKey(3), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		log := slog.New(slog.NewTextHandler(&buf, nil))
		if _, err := LoadOrCreateKey(dir, log); err != nil {
			t.Fatalf("%v: must not refuse: %v", mode, err)
		}
		if !strings.Contains(buf.String(), "level=WARN") || !strings.Contains(buf.String(), KeyFileName) {
			t.Fatalf("%v: no warning logged: %q", mode, buf.String())
		}
	}
}

func TestStrictModeDoesNotWarn(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	for i := 0; i < 2; i++ { // create, then load
		if _, err := LoadOrCreateKey(dir, log); err != nil {
			t.Fatal(err)
		}
	}
	if buf.Len() != 0 {
		t.Fatalf("unexpected log output: %q", buf.String())
	}
}
