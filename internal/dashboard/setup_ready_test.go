package dashboard

import (
	"context"
	"github.com/yousan/hataori/internal/control"
	"net"
	"net/http"
	"net/url"
	"sync"
	"testing"
	"time"
)

// A memory-only listener exercises http.Server's real Serve/Close lifecycle
// without opening a socket, contacting a service or reading host metadata.
type setupMemoryListener struct {
	accepted, closed      chan struct{}
	acceptOnce, closeOnce sync.Once
}

func (l *setupMemoryListener) Accept() (net.Conn, error) {
	l.acceptOnce.Do(func() { close(l.accepted) })
	<-l.closed
	return nil, net.ErrClosed
}
func (l *setupMemoryListener) Close() error { l.closeOnce.Do(func() { close(l.closed) }); return nil }
func (l *setupMemoryListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 7466}
}

func TestSetupReadinessRequiresServingTheExactLocalListener(t *testing.T) {
	l := &setupMemoryListener{accepted: make(chan struct{}), closed: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &Server{local: &listener{listen: DefaultListen, ln: l, srv: &http.Server{}}, closing: make(chan struct{}), cancelRequests: func() {}}
	s.local.base, _ = url.Parse("http://127.0.0.1:7466")
	s.local.way = control.WayLocal
	s.links = map[[32]byte]link{}
	s.now = time.Now
	s.linkTTL = time.Minute
	if s.LocalReady(DefaultListen) {
		t.Fatal("bound but unserved listener was ready")
	}
	if _, err := s.NewReadyLink(ctx, "ada", control.WayLocal); err == nil {
		t.Fatal("bound but unserved listener minted a setup link")
	}

	if _, err := s.NewReadyLink(ctx, "ada", ""); err == nil {
		t.Fatal("default bound local listener minted a setup link")
	}
	done := make(chan struct{})
	go func() { s.Serve(ctx); close(done) }()
	<-l.accepted
	if !s.LocalReady(DefaultListen) || s.LocalReady("127.0.0.1:9000") {
		t.Fatal("wrong listener/readiness observation")
	}
	if got, err := s.NewReadyLink(ctx, "ada", control.WayLocal); err != nil || got == "" {
		t.Fatal("observed local server did not mint a private link")
	}

	s.Close()
	<-done
	if s.LocalReady(DefaultListen) {
		t.Fatal("stopped listener remained ready")
	}
	if _, err := s.NewReadyLink(ctx, "ada", control.WayLocal); err == nil {
		t.Fatal("stopped listener minted a setup link")
	}

	base, _ := url.Parse("https://dashboard.example")
	webOnly := &Server{web: &listener{way: control.WayWeb, base: base}, links: map[[32]byte]link{}, now: time.Now, linkTTL: time.Minute}
	for _, way := range []control.Way{"", control.WayWeb} {
		if got, err := webOnly.NewReadyLink(ctx, "ada", way); err != nil || got == "" {
			t.Fatal("web default/explicit selection changed")
		}
	}
	nativeOnly := &Server{serving: true}
	if nativeOnly.LocalReady(DefaultListen) {
		t.Fatal("native-only server claimed a loopback listener")
	}
}
