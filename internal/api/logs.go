package api

import (
	"context"
	"errors"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
)

func (s *Server) GetLogSettings(ctx context.Context, _ GetLogSettingsRequestObject) (GetLogSettingsResponseObject, error) {
	v, err := s.store.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	return GetLogSettings200JSONResponse{TraefikLogLevel: LogSettingsTraefikLogLevel(v.TraefikLogLevel), AccessLog: v.AccessLog}, nil
}

func (s *Server) UpdateLogSettings(ctx context.Context, req UpdateLogSettingsRequestObject) (UpdateLogSettingsResponseObject, error) {
	level := string(req.Body.TraefikLogLevel)
	if err := model.ValidateLogLevel(level); err != nil {
		return UpdateLogSettings400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	var stored model.Settings
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) error {
		// Read-modify-write: only the log fields are editable here.
		cur, err := tx.GetSettings(ctx)
		if err != nil {
			return err
		}
		cur.TraefikLogLevel, cur.AccessLog = level, req.Body.AccessLog
		if err := tx.UpdateSettings(ctx, cur); err != nil {
			return err
		}
		stored = cur
		return nil
	})
	var ve *model.ValidationError
	if errors.As(err, &ve) {
		return UpdateLogSettings400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	if err != nil {
		return nil, err
	}
	return UpdateLogSettings200JSONResponse{
		Body:    LogSettings{TraefikLogLevel: LogSettingsTraefikLogLevel(stored.TraefikLogLevel), AccessLog: stored.AccessLog},
		Headers: UpdateLogSettings200ResponseHeaders{XTraefikRestarted: res.Restarted},
	}, nil
}
