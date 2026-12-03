package traefik

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFromName(t *testing.T) {
	for _, name := range []string{"", "none", " none "} {
		c, err := FromName(name)
		if err != nil {
			t.Fatalf("FromName(%q): %v", name, err)
		}
		if _, ok := c.(None); !ok {
			t.Errorf("FromName(%q) = %T, want None", name, c)
		}
		if err := c.Restart(context.Background()); err != nil {
			t.Errorf("None.Restart: %v", err)
		}
	}
	_, err := FromName("systemd")
	if err == nil || !strings.Contains(err.Error(), ControllerEnv) || !strings.Contains(err.Error(), `"systemd"`) {
		t.Errorf("FromName(unknown) = %v, want an error naming the variable and the value", err)
	}
}

// fakeS6Svc puts an executable named s6-svc first on PATH. The script receives
// the controller's arguments and the test reads them back from argsFile.
func fakeS6Svc(t *testing.T, script string) (argsFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args")
	body := "#!/bin/sh\n" + strings.ReplaceAll(script, "$ARGS", argsFile)
	if err := os.WriteFile(filepath.Join(dir, "s6-svc"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return argsFile
}

func TestS6RestartRunsS6SvcWithRestartFlag(t *testing.T) {
	args := fakeS6Svc(t, `printf '%s\n' "$@" > "$ARGS"`+"\n")
	c := NewS6("/run/service/traefik")
	if err := c.Restart(context.Background()); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	got, err := os.ReadFile(args)
	if err != nil {
		t.Fatalf("fake s6-svc was not run: %v", err)
	}
	if want := "-r\n/run/service/traefik\n"; string(got) != want {
		t.Errorf("s6-svc arguments = %q, want %q", got, want)
	}
}

func TestS6RestartErrorIncludesCommandOutput(t *testing.T) {
	fakeS6Svc(t, "echo 'supervisor not listening' >&2\nexit 111\n")
	err := NewS6("/run/service/traefik").Restart(context.Background())
	if err == nil {
		t.Fatal("Restart succeeded although s6-svc exited 111")
	}
	for _, want := range []string{"s6-svc", "/run/service/traefik", "supervisor not listening", "111"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestS6RestartMissingBinary(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // an empty directory: no s6-svc anywhere
	err := NewS6("/run/service/traefik").Restart(context.Background())
	if err == nil || !strings.Contains(err.Error(), "s6-svc") {
		t.Errorf("Restart = %v, want an error naming s6-svc", err)
	}
}

func TestS6RestartHonoursContextCancellation(t *testing.T) {
	// exec so the sleep is the process that gets killed, not a child of a shell.
	fakeS6Svc(t, "exec sleep 30\n")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := NewS6("/run/service/traefik").Restart(ctx)
	if err == nil {
		t.Fatal("Restart succeeded although the context expired")
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("Restart took %v after cancellation", elapsed)
	}
}

func TestFromNameS6(t *testing.T) {
	t.Setenv(S6ServiceDirEnv, "")
	c, err := FromName(" s6 ")
	if err != nil {
		t.Fatal(err)
	}
	s, ok := c.(*S6)
	if !ok {
		t.Fatalf("FromName(s6) = %T, want *S6", c)
	}
	if s.ServiceDir != DefaultS6ServiceDir {
		t.Errorf("ServiceDir = %q, want the default %q", s.ServiceDir, DefaultS6ServiceDir)
	}

	t.Setenv(S6ServiceDirEnv, "/run/service/other")
	c, err = FromName("s6")
	if err != nil {
		t.Fatal(err)
	}
	if got := c.(*S6).ServiceDir; got != "/run/service/other" {
		t.Errorf("ServiceDir = %q, want the value of %s", got, S6ServiceDirEnv)
	}
}
