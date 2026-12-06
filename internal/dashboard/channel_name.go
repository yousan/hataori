package dashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/control"
)

const ChannelNamePath = "/api/settings/channel-name"

func (s *Server) channelName(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), actTimeout)
	defer cancel()
	a, ok := api(r).(control.ChannelNameSettings)
	if !ok {
		http.Error(w, "setting unavailable", http.StatusNotImplemented)
		return
	}
	var out control.ChannelName
	var err error
	if r.Method == http.MethodPost {
		var in struct {
			Scope   string  `json:"scope"`
			Version string  `json:"version"`
			Name    *string `json:"name"`
		}
		http.NewResponseController(w).SetReadDeadline(time.Now().Add(bodyTimeout))
		body, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
		if readErr != nil || !utf8.Valid(body) {
			http.Error(w, "invalid setting request", http.StatusBadRequest)
			return
		}
		d := json.NewDecoder(bytes.NewReader(body))
		d.DisallowUnknownFields()
		if d.Decode(&in) != nil || in.Name == nil || d.Decode(new(any)) != io.EOF {
			http.Error(w, "invalid setting request", http.StatusBadRequest)
			return
		}
		if !s.acting(w, r) {
			return
		}
		out, err = a.SetChannelName(ctx, in.Scope, in.Version, *in.Name)
	} else {
		out, err = a.ChannelName(ctx, r.URL.Query().Get("scope"))
	}
	switch {
	case errors.Is(err, control.ErrSettingInvalid):
		http.Error(w, "invalid channel name", http.StatusBadRequest)
	case errors.Is(err, control.ErrSettingConflict):
		http.Error(w, "setting changed; read it again", http.StatusConflict)
	case err != nil:
		s.apiError(w, err)
	default:
		writeJSON(w, out)
	}
}
