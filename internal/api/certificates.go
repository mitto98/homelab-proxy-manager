package api

import (
	"context"
	"errors"
	"strings"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/secrets"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
)

// toCertificate maps a stored certificate to the API type. The type has no
// private key field, so no code path can return one.
func toCertificate(c model.CustomCertificate) CustomCertificate {
	return CustomCertificate{
		Id:             c.ID,
		Name:           c.Name,
		Domains:        c.Domains,
		CertificatePem: c.CertificatePEM,
		NotAfter:       c.NotAfter,
		AuthorityId:    c.AuthorityID,
		CreatedAt:      c.CreatedAt,
		UpdatedAt:      c.UpdatedAt,
	}
}

var certificateNotFound = Error{Error: "certificate not found"}

// certificateConflict maps the store's conflicts to the 409 body, and reports
// whether err was one.
func certificateConflict(err error) (CertificateConflict, bool) {
	var taken *store.CertificateNameTakenError
	var inUse *store.CertificateInUseError
	var uncovers *store.CertificateUncoversError
	switch {
	case errors.As(err, &taken):
		field := "name"
		return CertificateConflict{Error: taken.Error(), Field: &field}, true
	case errors.As(err, &inUse):
		return CertificateConflict{Error: inUse.Error(), Domains: &inUse.Domains}, true
	case errors.As(err, &uncovers):
		field := "certificatePem"
		return CertificateConflict{Error: uncovers.Error(), Field: &field, Domains: &uncovers.Domains}, true
	}
	return CertificateConflict{}, false
}

func (s *Server) ListCustomCertificates(ctx context.Context, _ ListCustomCertificatesRequestObject) (ListCustomCertificatesResponseObject, error) {
	cs, err := s.store.ListCertificates(ctx)
	if err != nil {
		return nil, err
	}
	out := make(ListCustomCertificates200JSONResponse, 0, len(cs))
	for _, c := range cs {
		out = append(out, toCertificate(c))
	}
	return out, nil
}

func (s *Server) GetCustomCertificate(ctx context.Context, req GetCustomCertificateRequestObject) (GetCustomCertificateResponseObject, error) {
	c, err := s.store.GetCertificate(ctx, req.Id)
	if errors.Is(err, store.ErrNotFound) {
		return GetCustomCertificate404JSONResponse(certificateNotFound), nil
	}
	if err != nil {
		return nil, err
	}
	return GetCustomCertificate200JSONResponse(toCertificate(c)), nil
}

// parseUpload validates the name, the chain and the key of an upload. The
// server's clock decides expiry.
func (s *Server) parseUpload(name, certPEM string, keyPEM string) (string, model.ParsedCertificate, error) {
	name = model.NormalizeCertificateName(name)
	if err := model.ValidateCertificateName(name); err != nil {
		return "", model.ParsedCertificate{}, err
	}
	p, err := model.ParseCertificate(certPEM, keyPEM, s.now())
	return name, p, err
}

func (s *Server) CreateCustomCertificate(ctx context.Context, req CreateCustomCertificateRequestObject) (CreateCustomCertificateResponseObject, error) {
	in := *req.Body
	if in.PrivateKey == nil || strings.TrimSpace(*in.PrivateKey) == "" {
		err := &model.ValidationError{Field: "privateKey", Message: "a private key is required"}
		return CreateCustomCertificate400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	name, parsed, err := s.parseUpload(in.Name, in.CertificatePem, *in.PrivateKey)
	if err != nil {
		return CreateCustomCertificate400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	var created model.CustomCertificate
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) (e error) {
		created, e = tx.CreateCertificate(ctx, name, parsed)
		return e
	})
	if c, ok := certificateConflict(err); ok {
		return CreateCustomCertificate409JSONResponse(c), nil
	}
	if err != nil {
		return nil, err
	}
	return CreateCustomCertificate201JSONResponse{Body: toCertificate(created),
		Headers: CreateCustomCertificate201ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}

func (s *Server) UpdateCustomCertificate(ctx context.Context, req UpdateCustomCertificateRequestObject) (UpdateCustomCertificateResponseObject, error) {
	in := *req.Body
	var updated model.CustomCertificate
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) error {
		if _, err := tx.GetCertificate(ctx, req.Id); err != nil {
			return err
		}
		// Without a new key the new certificate must match the stored one.
		var keyPEM string
		if in.PrivateKey != nil && strings.TrimSpace(*in.PrivateKey) != "" {
			keyPEM = *in.PrivateKey
		} else {
			stored, err := tx.CertificatePrivateKey(ctx, req.Id)
			if errors.Is(err, secrets.ErrAuthentication) || errors.Is(err, secrets.ErrMalformed) || errors.Is(err, secrets.ErrUnknownVersion) {
				return &model.ValidationError{Field: "privateKey", Message: "the stored private key cannot be read (was secret.key replaced?); upload the key again"}
			}
			if err != nil {
				return err
			}
			keyPEM = string(stored)
		}
		name, parsed, err := s.parseUpload(in.Name, in.CertificatePem, keyPEM)
		if err != nil {
			return err
		}
		updated, err = tx.UpdateCertificate(ctx, req.Id, name, parsed)
		return err
	})
	var invalid *model.ValidationError
	if errors.Is(err, store.ErrNotFound) {
		return UpdateCustomCertificate404JSONResponse(certificateNotFound), nil
	}
	if errors.As(err, &invalid) {
		return UpdateCustomCertificate400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	if c, ok := certificateConflict(err); ok {
		return UpdateCustomCertificate409JSONResponse(c), nil
	}
	if err != nil {
		return nil, err
	}
	return UpdateCustomCertificate200JSONResponse{Body: toCertificate(updated),
		Headers: UpdateCustomCertificate200ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}

func (s *Server) DeleteCustomCertificate(ctx context.Context, req DeleteCustomCertificateRequestObject) (DeleteCustomCertificateResponseObject, error) {
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) error { return tx.DeleteCertificate(ctx, req.Id) })
	if errors.Is(err, store.ErrNotFound) {
		return DeleteCustomCertificate404JSONResponse(certificateNotFound), nil
	}
	if c, ok := certificateConflict(err); ok {
		return DeleteCustomCertificate409JSONResponse(c), nil
	}
	if err != nil {
		return nil, err
	}
	return DeleteCustomCertificate204Response{Headers: DeleteCustomCertificate204ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}
