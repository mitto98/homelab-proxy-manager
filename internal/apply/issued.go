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
	// Read first, so that nothing is deleted when the restart could not follow.
	static, err := os.ReadFile(a.staticP)
	if err != nil {
		return Result{}, err
	}
	// Mode 0600: Traefik refuses the file with a looser one.
	if err := a.replaceFile(filepath.Dir(a.acmeP), ACMEFile, content, certFileMode); err != nil {
		return Result{}, err
	}
	restartErr, err := a.restartTraefik(ctx, static)
	if err != nil {
		return Result{}, fmt.Errorf("%w (the certificate is deleted; restart Traefik to apply it)", err)
	}
	if restartErr != nil {
		a.log.Error("restart traefik failed; it keeps serving the deleted certificate until its next start", "error", restartErr)
	}
	return Result{Restarted: true, RestartErr: restartErr}, nil
}
