package dashboard

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yousan/hataori/internal/control"
	hsession "github.com/yousan/hataori/internal/session"
)

// A stop refused because its turn is no longer running says so in a header,
// and no other refusal does: the page keeps that refusal through the late
// end of that turn (#1950).
func TestActAnswerMarksATurnNotRunning(t *testing.T) {
	s := &Server{}
	for _, c := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("stop: %w", hsession.ErrRefused), RefusedNotRunning},
		{control.ErrNotInterrupted, ""},
		{control.ErrForbidden, ""},
	} {
		w := httptest.NewRecorder()
		s.actAnswer(w, c.err)
		if w.Code != http.StatusConflict && w.Code != http.StatusForbidden {
			t.Fatalf("%v: status %d", c.err, w.Code)
		}
		if got := w.Header().Get(RefusedHeader); got != c.want {
			t.Fatalf("%v: %s %q, want %q", c.err, RefusedHeader, got, c.want)
		}
	}
}
