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

const WorkerEffortPath = "/api/settings/worker-effort"

func (s *Server) workerEffort(w http.ResponseWriter, r *http.Request) {
	a, ok := api(r).(control.WorkerEffortPreferences)
	if !ok {
		http.Error(w, "preference unavailable", 501)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), actTimeout)
	defer cancel()
	var out control.WorkerEffort
	var err error
	if r.Method == http.MethodPost {
		var in struct {
			Scope   string  `json:"scope"`
			Version string  `json:"version"`
			Effort  *string `json:"effort"`
		}
		http.NewResponseController(w).SetReadDeadline(time.Now().Add(bodyTimeout))
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
		d.DisallowUnknownFields()
		if d.Decode(&in) != nil || in.Effort == nil || d.Decode(new(any)) != io.EOF {
			http.Error(w, "invalid preference request", 400)
			return
		}
		if !s.acting(w, r) {
			return
		}
		out, err = a.SetWorkerEffort(ctx, in.Scope, in.Version, *in.Effort)
	} else {
		out, err = a.WorkerEffort(ctx, r.URL.Query().Get("scope"))
	}
	switch {
	case errors.Is(err, control.ErrPreferenceConflict):
		http.Error(w, "preference changed; read it again", 409)
	case errors.Is(err, control.ErrPreferenceInvalid):
		http.Error(w, "invalid effort", 400)
	case err != nil:
		s.apiError(w, err)
	default:
		writeJSON(w, out)
	}
}
