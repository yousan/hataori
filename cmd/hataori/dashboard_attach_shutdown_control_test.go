package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/dashboard"
)

// This dedicated fixture uses the real dashboard attachment handler and
// shutdown, without a daemon, session host, terminal process or tmux. The
// attached-log barrier holds the handler just before its first answer so
// Close can make the shutdown signals ready before its event loop starts.
type attachShutdownLog struct {
	slog.Handler
	entered chan struct{}
	release chan struct{}
}

func (h *attachShutdownLog) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == "dashboard: terminal attached" {
		close(h.entered)
		<-h.release
	}
	return h.Handler.Handle(ctx, r)
}

type attachShutdownAPI struct {
	control.API
	setup context.Context
}

func (a *attachShutdownAPI) AttachTerminal(ctx context.Context, id control.ThreadID) (control.Attachment, error) {
	a.setup = ctx
	return control.Attachment{Socket: "controlled-terminal"}, nil
}

type attachShutdownTerminal struct {
	closed chan struct{}
	once   sync.Once
}

func (*attachShutdownTerminal) Input([]byte) error    { return nil }
func (*attachShutdownTerminal) Resize(int, int) error { return nil }
func (a *attachShutdownTerminal) Wait() error         { <-a.closed; return nil }
func (a *attachShutdownTerminal) Close() error {
	a.once.Do(func() { close(a.closed) })
	return nil
}

func TestDashboardAttachShutdownNotificationControl(t *testing.T) {
	t.Parallel()
	for i := -2; i < 16; i++ {
		name := "page-end-control"
		if i == -2 {
			name = "session-expiry-without-close"
		}
		if i >= 0 {
			name = string(rune('A' + i))
		}
		if !t.Run(name, func(t *testing.T) {
			h := &attachShutdownLog{Handler: slog.NewTextHandler(io.Discard, nil), entered: make(chan struct{}), release: make(chan struct{})}
			var release sync.Once
			unblock := func() { release.Do(func() { close(h.release) }) }
			defer unblock()
			api := &attachShutdownAPI{}
			term := &attachShutdownTerminal{closed: make(chan struct{})}
			cfg := dashboard.Config{Local: &dashboard.Local{Listen: "127.0.0.1:0"},
				AttachHost: func(socket string) (dashboard.TerminalInput, error) {
					if socket != "controlled-terminal" {
						t.Errorf("unexpected terminal: %q", socket)
					}
					return term, nil
				}}
			if i == -2 {
				// Use a real signed session deadline, not a canceled request
				// or a synthetic terminal-end signal. No server Close occurs.
				cfg.LocalSessionTTL = 3 * time.Second
			}
			s, err := dashboard.Listen(cfg, func(person string) (control.API, bool) { return api, person == "owner" }, slog.New(h))
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() { defer close(done); s.Serve(context.Background()) }()
			t.Cleanup(func() { unblock(); s.CloseAndWait(); <-done })
			link, err := s.NewLink(context.Background(), "owner", control.WayLocal)
			if err != nil {
				t.Fatal(err)
			}
			code, body, session := tryLink(t, &http.Client{}, link)
			if code != http.StatusOK || session == "" {
				t.Fatalf("sign in: %d %s", code, body)
			}
			base := link[:strings.Index(link, dashboard.SignInPath)]
			if _, m := startAttach(t, base, "invalid-session", 1); m.Refused != "not signed in" || m.Attached != nil {
				t.Fatalf("unauthenticated attachment: %+v", m)
			}
			if api.setup != nil {
				t.Fatal("unauthenticated attachment reached the terminal API")
			}
			ws, resp, err := dialAttach(t, base, true)
			if err != nil {
				t.Fatalf("dial: %v %v", resp, err)
			}
			if err := ws.WriteJSON(map[string]any{"session": session, "thread": 1}); err != nil {
				t.Fatal(err)
			}
			<-h.entered
			want := "ended"
			if i == -2 {
				want = "session ended"
			}
			if i >= 0 {
				want = "stopping"
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				// Setup has its own shutdown cancellation too. The actual
				// answer, not this wait alone, identifies the selected branch.
				<-api.setup.Done()
			}
			unblock()
			if m := readAttach(t, ws); m.Attached == nil {
				t.Fatalf("admitted attachment: %+v", m)
			}
			if i == -1 {
				if err := ws.WriteJSON(map[string]any{"end": true}); err != nil {
					t.Fatal(err)
				}
			}
			m := readAttach(t, ws)
			select {
			case <-term.closed:
			default:
				t.Fatal("shutdown notification preceded terminal closure")
			}
			if _, _, err := ws.ReadMessage(); err == nil {
				t.Fatal("attachment remained open after its shutdown notification")
			}
			if m.Ended != want {
				t.Fatalf("attachment end: %+v; want %s", m, want)
			}
			if i == -2 {
				// Expiry ends only this attachment; the server still serves.
				link, err := s.NewLink(context.Background(), "owner", control.WayLocal)
				if err != nil {
					t.Fatal(err)
				}
				if code, body, _ := tryLink(t, &http.Client{}, link); code != http.StatusOK {
					t.Fatalf("server after session expiry: %d %s", code, body)
				}
			}
		}) {
			return
		}
	}
}
