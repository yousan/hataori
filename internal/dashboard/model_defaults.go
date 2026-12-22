package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
)

const ModelDefaultsPath = "/api/model-defaults"

func (s *Server) modelDefaults(w http.ResponseWriter, r *http.Request) {
	service, ok := api(r).(control.ModelPreferences)
	if !ok {
		s.modelDefaultsError(w, control.ErrNotSupported)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), actTimeout)
	defer cancel()
	var view control.ModelPreferenceView
	var err error
	if r.Method == http.MethodGet {
		values := r.URL.Query()
		if len(values) != 1 || len(values["scope"]) != 1 || values.Get("scope") == "" {
			s.modelDefaultsError(w, control.ErrModelPreferenceInvalid)
			return
		}
		view, err = service.ModelPreferences(ctx, control.ModelTarget{Kind: control.ModelOrdinaryDefault, Scope: values.Get("scope")})
	} else {
		if !s.acting(w, r) {
			return
		}
		var change control.ModelPreferenceChange
		http.NewResponseController(w).SetReadDeadline(time.Now().Add(bodyTimeout))
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&change); err != nil {
			s.modelDefaultsError(w, control.ErrModelPreferenceInvalid)
			return
		}
		var extra any
		if err := decoder.Decode(&extra); err != io.EOF || change.Target.Kind != control.ModelOrdinaryDefault {
			s.modelDefaultsError(w, control.ErrModelPreferenceInvalid)
			return
		}
		view, err = service.SetModelPreferences(ctx, change)
	}
	if err != nil {
		s.modelDefaultsError(w, err)
		return
	}
	writeJSON(w, view)
}

// Responses expose no internal database/configuration error or partial view.
func (s *Server) modelDefaultsError(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	message := "model preferences could not be confirmed"
	switch {
	case errors.Is(err, control.ErrForbidden), errors.Is(err, core.ErrDisabled):
		code, message = http.StatusForbidden, "model preference operation refused"
	case errors.Is(err, control.ErrNotSupported):
		code, message = http.StatusNotImplemented, "model preferences are not supported"
	case errors.Is(err, control.ErrModelPreferenceInvalid):
		code, message = http.StatusBadRequest, "invalid model preference request"
	case errors.Is(err, control.ErrModelPreferenceConflict):
		code, message = http.StatusConflict, "model preferences changed; read them again"
	case errors.Is(err, control.ErrModelSelectionUnsupported):
		code, message = http.StatusUnprocessableEntity, "the adapter does not support this selection"
	case errors.Is(err, control.ErrModelSelectionUnknown):
		code, message = http.StatusServiceUnavailable, "the adapter cannot verify this selection"
	}
	http.Error(w, message, code)
}
