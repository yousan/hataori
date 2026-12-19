package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/yousan/hataori/internal/control"
)

const ConversationLimitPath = "/api/settings/conversation-limit"

func (s *Server) conversationLimit(w http.ResponseWriter, r *http.Request) {
	a, ok := api(r).(control.ConversationLimits)
	if !ok {
		http.Error(w, "limit unavailable", 501)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), actTimeout)
	defer cancel()
	var out control.ConversationLimit
	var err error
	if r.Method == http.MethodPost {
		var in struct {
			Scope   string `json:"scope"`
			Version string `json:"version"`
			Limit   *int   `json:"limit"`
			Confirm *int   `json:"confirm"`
		}
		http.NewResponseController(w).SetReadDeadline(time.Now().Add(bodyTimeout))
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
		d.DisallowUnknownFields()
		if d.Decode(&in) != nil || in.Limit == nil || in.Confirm == nil || d.Decode(new(any)) != io.EOF {
			http.Error(w, "invalid limit request", 400)
			return
		}
		if !s.acting(w, r) {
			return
		}
		out, err = a.SetConversationLimit(ctx, in.Scope, in.Version, *in.Limit, *in.Confirm)
	} else {
		out, err = a.ConversationLimit(ctx, r.URL.Query().Get("scope"))
	}
	switch {
	case errors.Is(err, control.ErrLimitConflict):
		http.Error(w, "limit changed; read it again", 409)
	case errors.Is(err, control.ErrLimitInvalid):
		http.Error(w, "invalid limit or confirmation", 400)
	case err != nil:
		s.apiError(w, err)
	default:
		writeJSON(w, out)
	}
}
