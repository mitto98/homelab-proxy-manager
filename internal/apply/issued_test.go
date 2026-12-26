package apply

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/traefik"
)

func TestDeleteIssuedCertificate(t *testing.T) {
	ctx := context.Background()
	e := setup(t)
	e.create(t, "app.example.com")
	if err := os.WriteFile(e.a.ACMEPath(), []byte(`{"resolver-1":{"Certificates":[{"domain":{"main":"app.example.com"},"certificate":"eA=="}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, certs := traefik.ReadIssuedCertificates(e.a.ACMEPath())
	if len(certs) != 1 {
		t.Fatalf("certificates = %+v", certs)
	}
	before, content := e.ctrl.count(), e.read(t, e.staticPath())
	static, err := os.Stat(e.staticPath())
	if err != nil {
		t.Fatal(err)
	}

	if _, err := e.a.DeleteIssuedCertificate(ctx, "unknown"); !errors.Is(err, traefik.ErrNoSuchCertificate) || e.ctrl.count() != before {
		t.Errorf("unknown id: %v, %d restarts", err, e.ctrl.count()-before)
	}
	res, err := e.a.DeleteIssuedCertificate(ctx, certs[0].ID)
	if err != nil || !res.Restarted || e.ctrl.count() != before+1 {
		t.Fatalf("result %+v, error %v, %d restarts", res, err, e.ctrl.count()-before)
	}
	if status, left := traefik.ReadIssuedCertificates(e.a.ACMEPath()); status != traefik.ACMEOK || len(left) != 0 {
		t.Errorf("after: %s %+v", status, left)
	}
	// Traefik refuses an acme.json others can read.
	if fi, err := os.Stat(e.a.ACMEPath()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("acme.json: %v, %v, want mode 0600", fi, err)
	}
	// The systemd path unit only sees traefik.yml: it must have been replaced.
	if after, err := os.Stat(e.staticPath()); err != nil || os.SameFile(static, after) {
		t.Errorf("traefik.yml was not replaced (%v), so systemd would not restart Traefik", err)
	}
	if got := e.read(t, e.staticPath()); got != content {
		t.Errorf("traefik.yml changed:\n%s", got)
	}
}

func TestRestartTraefik(t *testing.T) {
	e := setup(t)
	e.create(t, "app.example.com")
	before, content := e.ctrl.count(), e.read(t, e.staticPath())
	static, err := os.Stat(e.staticPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := e.a.RestartTraefik(context.Background()); err != nil || e.ctrl.count() != before+1 {
		t.Fatalf("error %v, %d restarts", err, e.ctrl.count()-before)
	}
	// The systemd path unit only sees traefik.yml: it must have been replaced.
	if after, err := os.Stat(e.staticPath()); err != nil || os.SameFile(static, after) {
		t.Errorf("traefik.yml was not replaced (%v), so systemd would not restart Traefik", err)
	}
	if got := e.read(t, e.staticPath()); got != content {
		t.Errorf("traefik.yml changed:\n%s", got)
	}
}
