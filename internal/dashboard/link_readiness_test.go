package dashboard

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

func TestNewLinkRefusesAStoppedListenerWithoutMinting(t *testing.T) {
	s, err := Listen(Config{Local: &Local{Listen: "127.0.0.1:0"}}, only(noAPI{}), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	// Stop before Serve, as well as rejecting links after normal shutdown.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, way := range []control.Way{"", control.WayLocal, control.WayWeb} {
		if link, err := s.NewLink(context.Background(), "owner", way); err == nil || link != "" {
			t.Fatal("stopped listener advertised a usable link")
		}
	}
	if len(s.links) != 0 {
		t.Fatal("stopped listener minted a token")
	}
}

func TestNewLinkAndCloseSerializeAdmission(t *testing.T) {
	s := start(t, Config{})
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); s.NewLink(context.Background(), "owner", control.WayLocal) }()
	}
	s.Close()
	wg.Wait()
	if link, err := s.NewLink(context.Background(), "owner", control.WayLocal); err == nil || link != "" {
		t.Fatal("admission continued after close")
	}
}
