package apply

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/mitto98/homelab-proxy-manager/internal/traefik"
)

// DeleteIssuedCertificate removes one certificate from acme.json and restarts
// Traefik, which then requests a new one if a host still needs it (ADR 0003).
// It returns [traefik.ErrNoSuchCertificate] when the file does not hold it.
//
// The restart is not optional: Traefik reads the file only at start, serves
// what it has in memory and writes all of it back at the next issuance.
func (a *Applier) DeleteIssuedCertificate(ctx context.Context, id string) (Result, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	content, err := traefik.WithoutIssuedCertificate(a.acmeP, id)
	if err != nil {
		return Result{}, err
	}
	static, err := os.ReadFile(a.staticP)
	if err != nil {
		return Result{}, err
	}
	// Mode 0600: Traefik refuses the file with a looser one.
	if err := a.replaceFile(filepath.Dir(a.acmeP), ACMEFile, content, certFileMode); err != nil {
		return Result{}, err
	}
	a.lastApply.Store(a.now().UnixNano())
	// The systemd path unit watches traefik.yml, not acme.json, which Traefik
	// writes itself. Replacing the file with the same content fires it.
	if err := a.replaceFile(filepath.Dir(a.staticP), StaticFile, static, fileMode); err != nil {
		return Result{}, fmt.Errorf("%w (the certificate is deleted; restart Traefik to apply it)", err)
	}
	res := Result{Restarted: true}
	if err := a.ctrl.Restart(ctx); err != nil {
		res.RestartErr = err
		a.log.Error("restart traefik failed; it keeps serving the deleted certificate until its next start", "error", err)
	}
	return res, nil
}
