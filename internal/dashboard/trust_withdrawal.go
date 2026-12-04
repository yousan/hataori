package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/yousan/hataori/internal/control"
)

const TrustWithdrawalPath = "/api/settings/trust-withdrawal"

func (s *Server) trustWithdrawal(w http.ResponseWriter, r *http.Request) {
	a, ok := api(r).(control.TrustWithdrawals)
	if !ok {
		http.Error(w, "trust withdrawal unavailable", 501)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), actTimeout)
	defer cancel()
	var out any
	var err error
	if r.Method == http.MethodPost {
		var in struct {
			Scope   string `json:"scope"`
			Version string `json:"version"`
			ID      *int64 `json:"id"`
			Confirm *int64 `json:"confirm"`
		}
		http.NewResponseController(w).SetReadDeadline(time.Now().Add(bodyTimeout))
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
		d.DisallowUnknownFields()
		if d.Decode(&in) != nil || in.ID == nil || in.Confirm == nil || d.Decode(new(any)) != io.EOF {
			http.Error(w, "invalid trust withdrawal request", 400)
			return
		}
		if !s.acting(w, r) {
			return
		}
		out, err = a.WithdrawTrust(ctx, in.Scope, *in.ID, in.Version, *in.Confirm)
	} else {
		id, parseErr := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
		if parseErr != nil || id <= 0 {
			http.Error(w, "invalid trust record", 400)
			return
		}
		out, err = a.TrustWithdrawal(ctx, r.URL.Query().Get("scope"), id)
	}
	switch {
	case errors.Is(err, control.ErrTrustConflict):
		http.Error(w, "trust withdrawal changed; read it again", 409)
	case errors.Is(err, control.ErrTrustInvalid):
		http.Error(w, "invalid trust withdrawal or confirmation", 400)
	case err != nil:
		s.apiError(w, err)
	default:
		writeJSON(w, out)
	}
}
