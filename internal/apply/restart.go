package apply

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

// RestartTraefik restarts Traefik without changing its configuration, in every
// kind of installation. It does not wait for Traefik to be back up.
func (a *Applier) RestartTraefik(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	static, err := os.ReadFile(a.staticP)
	if err != nil {
		return err
	}
	return errors.Join(a.restartTraefik(ctx, static))
}

// restartTraefik replaces traefik.yml with static, its present content, and asks the
// controller: the systemd path unit restarts Traefik when that file changes (the
// controller does nothing there), s6 needs the controller. The caller holds a.mu.
// restartErr is the controller's error; err means the file was not replaced.
func (a *Applier) restartTraefik(ctx context.Context, static []byte) (restartErr, err error) {
	a.lastApply.Store(a.now().UnixNano())
	if err := a.replaceFile(filepath.Dir(a.staticP), StaticFile, static, fileMode); err != nil {
		return nil, err
	}
	return a.ctrl.Restart(ctx), nil
}
