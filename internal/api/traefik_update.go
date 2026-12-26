package api

import (
	"context"
	"errors"

	"github.com/mitto98/homelab-proxy-manager/internal/traefikupdate"
)

// TraefikUpdater is what the API needs from internal/traefikupdate.
// *traefikupdate.Updater implements it.
type TraefikUpdater interface {
	Status() traefikupdate.Status
	Update(ctx context.Context, version string) error
	Revert() error
}

// WithTraefikUpdater lets admins update Traefik. Without it the installation does
// not support that.
func WithTraefikUpdater(u TraefikUpdater) Option {
	return func(s *Server) { s.traefikUpdater = u }
}

func (s *Server) GetTraefikUpdate(ctx context.Context, _ GetTraefikUpdateRequestObject) (GetTraefikUpdateResponseObject, error) {
	return nil, errors.New("not implemented")
}

func (s *Server) StartTraefikUpdate(ctx context.Context, req StartTraefikUpdateRequestObject) (StartTraefikUpdateResponseObject, error) {
	return nil, errors.New("not implemented")
}

func (s *Server) RevertTraefikUpdate(ctx context.Context, _ RevertTraefikUpdateRequestObject) (RevertTraefikUpdateResponseObject, error) {
	return nil, errors.New("not implemented")
}
