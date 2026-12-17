package api

import (
	"context"
	"errors"
	"strings"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/secrets"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
)

// toAuthority maps a stored CA to the API type. The type has no private key
// field, so no code path can return one.
func toAuthority(a model.CertificateAuthority) CertificateAuthority {
	return CertificateAuthority{
		Id:             a.ID,
		Name:           a.Name,
		Subject:        a.Subject,
		CertificatePem: a.CertificatePEM,
		NotAfter:       a.NotAfter,
		CreatedAt:      a.CreatedAt,
		UpdatedAt:      a.UpdatedAt,
	}
}

var authorityNotFound = Error{Error: "certificate authority not found"}

// authorityConflict maps the store's conflicts to the 409 body.
func authorityConflict(err error) (AuthorityConflict, bool) {
	var taken *store.AuthorityNameTakenError
	var inUse *store.AuthorityInUseError
	switch {
	case errors.As(err, &taken):
		field := "name"
		return AuthorityConflict{Error: taken.Error(), Field: &field}, true
	case errors.As(err, &inUse):
		return AuthorityConflict{Error: inUse.Error(), Certificates: &inUse.Names}, true
	}
	return AuthorityConflict{}, false
}

// authorityKey reads a CA's key, turning an unreadable ciphertext (secret.key
// replaced) into a validation error.
func authorityKey(ctx context.Context, tx *store.Tx, id int64) ([]byte, error) {
	key, err := tx.AuthorityPrivateKey(ctx, id)
	if errors.Is(err, secrets.ErrAuthentication) || errors.Is(err, secrets.ErrMalformed) || errors.Is(err, secrets.ErrUnknownVersion) {
		return nil, &model.ValidationError{Field: "authorityId", Message: "the stored CA key cannot be read (was secret.key replaced?); upload the CA again"}
	}
	return key, err
}

func (s *Server) ListCertificateAuthorities(ctx context.Context, _ ListCertificateAuthoritiesRequestObject) (ListCertificateAuthoritiesResponseObject, error) {
	as, err := s.store.ListAuthorities(ctx)
	if err != nil {
		return nil, err
	}
	out := make(ListCertificateAuthorities200JSONResponse, 0, len(as))
	for _, a := range as {
		out = append(out, toAuthority(a))
	}
	return out, nil
}

func (s *Server) GetCertificateAuthority(ctx context.Context, req GetCertificateAuthorityRequestObject) (GetCertificateAuthorityResponseObject, error) {
	a, err := s.store.GetAuthority(ctx, req.Id)
	if errors.Is(err, store.ErrNotFound) {
		return GetCertificateAuthority404JSONResponse(authorityNotFound), nil
	}
	if err != nil {
		return nil, err
	}
	return GetCertificateAuthority200JSONResponse(toAuthority(a)), nil
}

func (s *Server) UploadCertificateAuthority(ctx context.Context, req UploadCertificateAuthorityRequestObject) (UploadCertificateAuthorityResponseObject, error) {
	in := *req.Body
	name := model.NormalizeCertificateName(in.Name)
	if err := model.ValidateCertificateName(name); err != nil {
		return UploadCertificateAuthority400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	var keyPEM string
	if in.PrivateKey != nil {
		keyPEM = *in.PrivateKey
	}
	parsed, err := model.ParseAuthority(in.CertificatePem, keyPEM, s.now())
	if err != nil {
		return UploadCertificateAuthority400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	var created model.CertificateAuthority
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) (e error) { created, e = tx.CreateAuthority(ctx, name, parsed); return })
	if c, ok := authorityConflict(err); ok {
		return UploadCertificateAuthority409JSONResponse(c), nil
	}
	if err != nil {
		return nil, err
	}
	return UploadCertificateAuthority201JSONResponse{Body: toAuthority(created),
		Headers: UploadCertificateAuthority201ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}

func (s *Server) GenerateCertificateAuthority(ctx context.Context, req GenerateCertificateAuthorityRequestObject) (GenerateCertificateAuthorityResponseObject, error) {
	in := *req.Body
	name := model.NormalizeCertificateName(in.Name)
	if err := model.ValidateCertificateName(name); err != nil {
		return GenerateCertificateAuthority400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	parsed, err := model.GenerateAuthority(in.CommonName, in.ValidityYears, s.now())
	if err != nil {
		return GenerateCertificateAuthority400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	var created model.CertificateAuthority
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) (e error) { created, e = tx.CreateAuthority(ctx, name, parsed); return })
	if c, ok := authorityConflict(err); ok {
		return GenerateCertificateAuthority409JSONResponse(c), nil
	}
	if err != nil {
		return nil, err
	}
	return GenerateCertificateAuthority201JSONResponse{Body: toAuthority(created),
		Headers: GenerateCertificateAuthority201ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}

func (s *Server) DeleteCertificateAuthority(ctx context.Context, req DeleteCertificateAuthorityRequestObject) (DeleteCertificateAuthorityResponseObject, error) {
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) error { return tx.DeleteAuthority(ctx, req.Id) })
	if errors.Is(err, store.ErrNotFound) {
		return DeleteCertificateAuthority404JSONResponse(authorityNotFound), nil
	}
	if c, ok := authorityConflict(err); ok {
		return DeleteCertificateAuthority409JSONResponse(c), nil
	}
	if err != nil {
		return nil, err
	}
	return DeleteCertificateAuthority204Response{Headers: DeleteCertificateAuthority204ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}

func (s *Server) DownloadCertificateAuthorityCertificate(ctx context.Context, req DownloadCertificateAuthorityCertificateRequestObject) (DownloadCertificateAuthorityCertificateResponseObject, error) {
	a, err := s.store.GetAuthority(ctx, req.Id)
	if errors.Is(err, store.ErrNotFound) {
		return DownloadCertificateAuthorityCertificate404JSONResponse(authorityNotFound), nil
	}
	if err != nil {
		return nil, err
	}
	return DownloadCertificateAuthorityCertificate200ApplicationxPemFileResponse{
		Body:          strings.NewReader(a.CertificatePEM),
		ContentLength: int64(len(a.CertificatePEM)),
	}, nil
}

func (s *Server) IssueCertificate(ctx context.Context, req IssueCertificateRequestObject) (IssueCertificateResponseObject, error) {
	in := *req.Body
	name := model.NormalizeCertificateName(in.Name)
	if err := model.ValidateCertificateName(name); err != nil {
		return IssueCertificate400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	var created model.CustomCertificate
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) error {
		a, err := tx.GetAuthority(ctx, req.Id)
		if err != nil {
			return err
		}
		key, err := authorityKey(ctx, tx, a.ID)
		if err != nil {
			return err
		}
		parsed, err := model.IssueCertificate(a.CertificatePEM, key, in.Domains, in.ValidityDays, s.now())
		if err != nil {
			return err
		}
		created, err = tx.CreateIssuedCertificate(ctx, name, a.ID, parsed)
		return err
	})
	var invalid *model.ValidationError
	if errors.Is(err, store.ErrNotFound) {
		return IssueCertificate404JSONResponse(authorityNotFound), nil
	}
	if errors.As(err, &invalid) {
		return IssueCertificate400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	if c, ok := certificateConflict(err); ok {
		return IssueCertificate409JSONResponse(c), nil
	}
	if err != nil {
		return nil, err
	}
	return IssueCertificate201JSONResponse{Body: toCertificate(created),
		Headers: IssueCertificate201ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}

func (s *Server) ReissueCertificate(ctx context.Context, req ReissueCertificateRequestObject) (ReissueCertificateResponseObject, error) {
	in := *req.Body
	var updated model.CustomCertificate
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) error {
		c, err := tx.GetCertificate(ctx, req.Id)
		if err != nil {
			return err
		}
		if c.AuthorityID == nil {
			return &model.ValidationError{Field: "authorityId", Message: "only a certificate signed by a certificate authority can be reissued; upload a new one instead"}
		}
		a, err := tx.GetAuthority(ctx, *c.AuthorityID)
		if err != nil {
			return err
		}
		key, err := authorityKey(ctx, tx, a.ID)
		if err != nil {
			return err
		}
		parsed, err := model.IssueCertificate(a.CertificatePEM, key, c.Domains, in.ValidityDays, s.now())
		if err != nil {
			return err
		}
		updated, err = tx.ReissueCertificate(ctx, c.ID, a.ID, parsed)
		return err
	})
	var invalid *model.ValidationError
	if errors.Is(err, store.ErrNotFound) {
		return ReissueCertificate404JSONResponse(certificateNotFound), nil
	}
	if errors.As(err, &invalid) {
		return ReissueCertificate400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	if err != nil {
		return nil, err
	}
	return ReissueCertificate200JSONResponse{Body: toCertificate(updated),
		Headers: ReissueCertificate200ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}
