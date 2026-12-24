package api

import (
	"context"
	"errors"
	"log/slog"

	"github.com/mitto98/homelab-proxy-manager/internal/apply"
	"github.com/mitto98/homelab-proxy-manager/internal/render"
	"github.com/mitto98/homelab-proxy-manager/internal/traefik"
)

// acmeInfo is what the issued-certificates endpoint needs from the apply
// pipeline. *apply.Applier implements it; a test double need not.
type acmeInfo interface {
	// ACMEPath is where Traefik keeps acme.json.
	ACMEPath() string
	// DeleteIssuedCertificate removes a certificate from it and restarts Traefik.
	DeleteIssuedCertificate(ctx context.Context, id string) (apply.Result, error)
}

// ListIssuedCertificates reads acme.json, read-only and best effort. Whatever
// goes wrong with the file is an answer (status missing or unreadable), never an
// error: the file's format is not a public contract (docs/architecture.md 7.7).
func (s *Server) ListIssuedCertificates(ctx context.Context, _ ListIssuedCertificatesRequestObject) (ListIssuedCertificatesResponseObject, error) {
	out := IssuedCertificates{Status: IssuedCertificatesStatus(traefik.ACMEMissing), Certificates: []IssuedCertificate{}}
	info, ok := s.applier.(acmeInfo)
	if !ok {
		return ListIssuedCertificates200JSONResponse(out), nil
	}
	status, certs := traefik.ReadIssuedCertificates(info.ACMEPath())
	out.Status = IssuedCertificatesStatus(status)

	// Names are a convenience: if the resolvers cannot be listed the keys still
	// identify them, so this must not fail the request either.
	names := map[string]string{}
	if rs, err := s.store.ListResolvers(ctx); err != nil {
		slog.Warn("cannot list resolvers for the issued certificates", "error", err)
	} else {
		for _, r := range rs {
			names[render.ResolverName(r.ID)] = r.Name
		}
	}
	for _, c := range certs {
		item := IssuedCertificate{Id: c.ID, Resolver: c.Resolver, Main: c.Main, Sans: c.SANs, NotAfter: c.NotAfter}
		if n, ok := names[c.Resolver]; ok {
			item.ResolverName = &n
		}
		out.Certificates = append(out.Certificates, item)
	}
	return ListIssuedCertificates200JSONResponse(out), nil
}

// DeleteIssuedCertificate deletes a certificate from acme.json (ADR 0003).
func (s *Server) DeleteIssuedCertificate(ctx context.Context, req DeleteIssuedCertificateRequestObject) (DeleteIssuedCertificateResponseObject, error) {
	info, ok := s.applier.(acmeInfo)
	if !ok {
		return nil, errors.New("the applier cannot delete issued certificates")
	}
	res, err := info.DeleteIssuedCertificate(ctx, req.Id)
	if errors.Is(err, traefik.ErrNoSuchCertificate) {
		return DeleteIssuedCertificate404JSONResponse{
			Error: "Traefik no longer has this certificate; it may have been renewed. Reload the list."}, nil
	}
	if err != nil {
		return nil, err
	}
	return DeleteIssuedCertificate204Response{Headers: DeleteIssuedCertificate204ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}
