package api

import (
	"context"
	"errors"
	"strings"

	"github.com/mitto98/homelab-proxy-manager/internal/dnsprovider"
	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
)

// toDNSSettings is the only place a stored DNS configuration becomes an API
// value, and it copies names only: the API types have no field for a value, so
// no handler can return one by mistake.
func toDNSSettings(c model.DNSConfig, unreadable bool) DnsSettings {
	out := DnsSettings{Provider: c.Provider, CredentialsUnreadable: unreadable}
	out.Variables = make([]struct {
		Name string `json:"name"`
		Set  bool   `json:"set"`
	}, 0, len(c.Env))
	for _, n := range c.Names() {
		out.Variables = append(out.Variables, struct {
			Name string `json:"name"`
			Set  bool   `json:"set"`
		}{Name: n, Set: true})
	}
	return out
}

func (s *Server) GetDnsSettings(ctx context.Context, _ GetDnsSettingsRequestObject) (GetDnsSettingsResponseObject, error) {
	cfg, err := s.store.GetDNS(ctx)
	unreadable := errors.Is(err, store.ErrDNSUnreadable)
	if err != nil && !unreadable {
		return nil, err
	}
	return GetDnsSettings200JSONResponse(toDNSSettings(cfg, unreadable)), nil
}

func (s *Server) ListDnsProviders(context.Context, ListDnsProvidersRequestObject) (ListDnsProvidersResponseObject, error) {
	return ListDnsProviders200JSONResponse{Providers: dnsprovider.Names()}, nil
}

func (s *Server) UpdateDnsSettings(ctx context.Context, req UpdateDnsSettingsRequestObject) (UpdateDnsSettingsResponseObject, error) {
	in := req.Body
	provider := strings.TrimSpace(in.Provider)
	bad := func(field, msg string) (UpdateDnsSettingsResponseObject, error) {
		return UpdateDnsSettings400JSONResponse{ErrorJSONResponse(Error{Error: msg, Field: &field})}, nil
	}
	seen := map[string]bool{}
	for _, v := range in.Variables {
		if seen[v.Name] {
			return bad("variables", "the variable "+v.Name+" is listed twice")
		}
		seen[v.Name] = true
	}

	var stored model.DNSConfig
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) error {
		// A variable without a value keeps what is stored under its name. If
		// the stored values are unreadable there is nothing to keep, and the
		// user must type them again.
		cur, err := tx.GetDNS(ctx)
		if err != nil && !errors.Is(err, store.ErrDNSUnreadable) {
			return err
		}
		next := model.DNSConfig{Provider: provider, Env: make(map[string]string, len(in.Variables))}
		for _, v := range in.Variables {
			switch old, had := cur.Env[v.Name]; {
			case v.Value != nil:
				next.Env[v.Name] = *v.Value
			case had:
				next.Env[v.Name] = old
			default:
				return &model.ValidationError{Field: "variables", Message: "enter a value for " + v.Name + ": none is stored"}
			}
		}
		if err := tx.SetDNS(ctx, next); err != nil {
			return err
		}
		stored = next
		return nil
	})
	var ve *model.ValidationError
	if errors.As(err, &ve) {
		return UpdateDnsSettings400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	if err != nil {
		return nil, err
	}
	return UpdateDnsSettings200JSONResponse{Body: toDNSSettings(stored, false),
		Headers: UpdateDnsSettings200ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}
