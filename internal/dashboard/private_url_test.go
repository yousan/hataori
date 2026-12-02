package dashboard

import (
	"context"
	"crypto/tls"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

// These fixtures exercise the shipped constructors and real HTTP accept-loop
// observation with an in-memory listener. They are not service payload captures
// and never resolve a name, bind a socket, or contact a supplied URL.
func privateURLFixture(t *testing.T, local *Local, web *Web) (*Server, func()) {
	t.Helper()
	ln := &setupMemoryListener{accepted: make(chan struct{}), closed: make(chan struct{})}
	s, err := Listen(Config{Local: local, Web: web, Bind: func(string, string) (net.Listener, error) {
		return ln, nil
	}}, func(string) (control.API, bool) {
		t.Fatal("URL matching called access authority")
		return nil, false
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, func() {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { s.Serve(ctx); close(done) }()
		t.Cleanup(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Error("memory listener did not stop")
			}
		})
		select {
		case <-ln.accepted:
		case <-time.After(5 * time.Second):
			t.Fatal("memory listener did not enter accept loop")
		}
	}
}

func TestPrivateURLRequiresObservedSelectedListener(t *testing.T) {
	for _, way := range []control.Way{control.WayLocal, control.WayWeb} {
		t.Run(string(way), func(t *testing.T) {
			route := PrivateURLRoute{Way: way, URL: "http://localhost:7466", Device: "instance"}
			local, web := &Local{Listen: "127.0.0.1:0"}, (*Web)(nil)
			if way == control.WayWeb {
				local, web = nil, &Web{Listen: "127.0.0.1:0", URL: "https://dashboard.example.test", TLS: &tls.Certificate{}}
				route.URL = web.URL
			}
			if err := new(Server).CheckPrivateURL(route); err == nil {
				t.Fatal("absent listener matched")
			}
			s, serve := privateURLFixture(t, local, web)
			if err := s.CheckPrivateURL(route); err == nil {
				t.Fatal("bound but unserved listener matched")
			}
			serve()
			if err := s.CheckPrivateURL(route); err != nil {
				t.Fatal(err)
			}
			for _, wrong := range []control.Way{"", "unknown", NativeWay} {
				r := route
				r.Way = wrong
				if err := s.CheckPrivateURL(r); err == nil {
					t.Fatalf("implicit or non-browser selection %q matched", wrong)
				}
			}
			r := route
			if way == control.WayLocal {
				r.Way = control.WayWeb
			} else {
				r.Way = control.WayLocal
			}
			if err := s.CheckPrivateURL(r); err == nil {
				t.Fatal("another listener's accept loop supplied readiness")
			}
			s.Close()
			if err := s.CheckPrivateURL(route); err == nil {
				t.Fatal("stopped listener matched")
			}
			if len(s.links) != 0 || len(s.grants) != 0 {
				t.Fatal("URL matching issued access")
			}
		})
	}
}

func TestPrivateURLLocalRoutes(t *testing.T) {
	s, serve := privateURLFixture(t, &Local{Listen: "127.0.0.1:0"}, nil)
	serve()
	for _, tc := range []struct {
		name, device, url, forward, proxy string
		ok                                bool
	}{
		{"instance", "instance", "http://127.0.0.1:7466", "", "", true},
		{"localhost alias", "instance", "http://LOCALHOST:7466/", "", "", true},
		{"wrong port", "instance", "http://localhost:7467", "", "", false},
		{"wrong loopback IP", "instance", "http://[::1]:7466", "", "", false},
		{"default port", "instance", "http://localhost", "", "", false},
		{"computer needs forward", "computer", "http://localhost:7466", "", "", false},
		{"computer forward", "computer", "http://localhost:9000", "127.0.0.1:7466", "", true},
		{"computer IPv6 client", "computer", "http://[::1]:9000", "localhost:7466", "", true},
		{"computer uppercase target", "computer", "http://localhost:9000", "LOCALHOST:7466", "", true},
		{"wrong forward port", "computer", "http://localhost:9000", "127.0.0.1:7467", "", false},
		{"wrong forward IP", "computer", "http://localhost:9000", "[::1]:7466", "", false},
		{"nonloopback forward", "computer", "http://localhost:9000", "192.0.2.1:7466", "", false},
		{"instance with forward", "instance", "http://localhost:7466", "127.0.0.1:7466", "", false},
		{"phone localhost", "phone", "http://localhost:7466", "", "", false},
		{"phone forward", "phone", "http://localhost:9000", "127.0.0.1:7466", "", false},
		{"unknown device", "", "http://localhost:7466", "", "", false},
		{"foreign Host", "instance", "http://dashboard.example.test:7466", "", "", false},
		{"TLS mismatch", "instance", "https://localhost:7466", "", "", false},
		{"proxy mismatch", "instance", "http://localhost:7466", "", "127.0.0.1", false},
		{"userinfo", "instance", "http://user:secret@localhost:7466", "", "", false},
		{"link fragment", "instance", "http://localhost:7466/#t=secret", "", "", false},
		{"query", "instance", "http://localhost:7466/?token=secret", "", "", false},
		{"path", "instance", "http://localhost:7466/api", "", "", false},
		{"opaque", "instance", "http:localhost:7466", "", "", false},
		{"malformed", "instance", "%", "", "", false},
		{"zero port", "instance", "http://localhost:0", "", "", false},
		{"large port", "instance", "http://localhost:65536", "", "", false},
		{"empty port", "instance", "http://localhost:", "", "", false},
		{"padded port", "instance", "http://localhost:07466", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := s.CheckPrivateURL(PrivateURLRoute{Way: control.WayLocal, URL: tc.url, Device: tc.device, ForwardTo: tc.forward, Proxy: tc.proxy})
			if (err == nil) != tc.ok {
				t.Fatalf("matched = %v, want %v", err == nil, tc.ok)
			}
			if err != nil && strings.Contains(err.Error(), "secret") {
				t.Fatal("diagnostic disclosed supplied URL material")
			}
		})
	}
}

func TestPrivateURLWebPolicy(t *testing.T) {
	for _, proxy := range []string{"", "127.0.0.1"} {
		t.Run("proxy="+proxy, func(t *testing.T) {
			web := &Web{Listen: "127.0.0.1:0", URL: "https://dashboard.example.test", Proxy: proxy}
			if proxy == "" {
				web.TLS = &tls.Certificate{}
			}
			s, serve := privateURLFixture(t, nil, web)
			serve()
			for _, tc := range []struct {
				url string
				ok  bool
			}{
				{"https://dashboard.example.test", true},
				{"https://DASHBOARD.example.test:443/", true},
				{"https://dashboard.example.test:8443", false},
				{"http://dashboard.example.test", false},
				{"https://other.example.test", false},
				{"https://localhost:7466", false},
				{"https://user:secret@dashboard.example.test", false},
			} {
				for _, device := range []string{"instance", "computer", "phone"} {
					r := PrivateURLRoute{Way: control.WayWeb, Device: device, URL: tc.url, Proxy: proxy}
					if err := s.CheckPrivateURL(r); (err == nil) != tc.ok {
						t.Fatalf("%s: %s matched=%v, want %v", device, tc.url, err == nil, tc.ok)
					}
				}
			}
			r := PrivateURLRoute{Way: control.WayWeb, Device: "phone", URL: web.URL, Proxy: "192.0.2.1"}
			if err := s.CheckPrivateURL(r); err == nil {
				t.Fatal("wrong proxy matched")
			}
			r.Proxy = proxy
			r.ForwardTo = "127.0.0.1:7466"
			if err := s.CheckPrivateURL(r); err == nil {
				t.Fatal("web route silently reinterpreted as SSH")
			}
			// Matching does not modify the serving guards. Exercise the real
			// handler separately: a compatible URL cannot excuse a hostile
			// Host, Origin or immediate proxy peer on an actual request.
			for _, mutate := range []func(*http.Request){
				func(r *http.Request) { r.Host = "other.example.test" },
				func(r *http.Request) { r.Header.Set("Origin", "https://other.example.test") },
				func(r *http.Request) { r.Header.Set("Origin", "http://dashboard.example.test") },
				func(r *http.Request) { r.Header.Set("Origin", "https://dashboard.example.test:8443") },
				func(r *http.Request) { r.Header.Set("Origin", "https://user@dashboard.example.test") },
			} {
				req := httptest.NewRequest("GET", web.URL, nil)
				req.RemoteAddr = "127.0.0.1:9000"
				mutate(req)
				w := httptest.NewRecorder()
				s.handler(s.web).ServeHTTP(w, req)
				if w.Code != http.StatusForbidden {
					t.Fatal("URL matching weakened Host/Origin guard")
				}
			}
			if proxy != "" {
				req := httptest.NewRequest("GET", web.URL, nil)
				req.RemoteAddr = "192.0.2.1:9000"
				w := httptest.NewRecorder()
				s.handler(s.web).ServeHTTP(w, req)
				if w.Code != http.StatusForbidden {
					t.Fatal("URL matching weakened proxy peer guard")
				}
			}
		})
	}
}

func TestPrivateURLWebLoopbackRemainsOnInstance(t *testing.T) {
	s, serve := privateURLFixture(t, nil, &Web{Listen: "127.0.0.1:0", URL: "https://localhost:7466", TLS: &tls.Certificate{}})
	serve()
	for _, device := range []string{"instance", "computer", "phone"} {
		err := s.CheckPrivateURL(PrivateURLRoute{Way: control.WayWeb, URL: "https://localhost:7466", Device: device})
		if (err == nil) != (device == "instance") {
			t.Fatalf("loopback web address reinterpreted for %s", device)
		}
	}
}
