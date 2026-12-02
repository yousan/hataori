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
type privateURLMemoryListener struct {
	*setupMemoryListener
	address net.Addr
}

func (l *privateURLMemoryListener) Addr() net.Addr { return l.address }

func privateURLFixture(t *testing.T, local *Local, web *Web, ip ...string) (*Server, func()) {
	t.Helper()
	address := net.IPv4(127, 0, 0, 1)
	if len(ip) != 0 {
		address = net.ParseIP(ip[0])
	}
	ln := &privateURLMemoryListener{
		setupMemoryListener: &setupMemoryListener{accepted: make(chan struct{}), closed: make(chan struct{})},
		address:             &net.TCPAddr{IP: address, Port: 7466},
	}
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
			route := PrivateURLRoute{Way: way, URL: "http://127.0.0.1:7466", Device: "instance"}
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
				t.Fatal("absent selected listener borrowed another listener's readiness")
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
		{"ambiguous localhost alias", "instance", "http://LOCALHOST:7466/", "", "", false},
		{"wrong port", "instance", "http://127.0.0.1:7467", "", "", false},
		{"wrong loopback IP", "instance", "http://[::1]:7466", "", "", false},
		{"default port", "instance", "http://127.0.0.1", "", "", false},
		{"computer needs forward", "computer", "http://localhost:7466", "", "", false},
		{"computer forward", "computer", "http://localhost:9000", "127.0.0.1:7466", "", true},
		{"computer IPv6 client", "computer", "http://[::1]:9000", "127.0.0.1:7466", "", true},
		{"ambiguous forward target", "computer", "http://localhost:9000", "localhost:7466", "", false},
		{"computer uppercase target", "computer", "http://localhost:9000", "LOCALHOST:7466", "", false},
		{"wrong forward port", "computer", "http://localhost:9000", "127.0.0.1:7467", "", false},
		{"wrong forward IP", "computer", "http://localhost:9000", "[::1]:7466", "", false},
		{"nonloopback forward", "computer", "http://localhost:9000", "192.0.2.1:7466", "", false},
		{"instance with forward", "instance", "http://127.0.0.1:7466", "127.0.0.1:7466", "", false},
		{"phone instance address", "phone", "http://127.0.0.1:7466", "", "", false},
		{"phone forward", "phone", "http://localhost:9000", "127.0.0.1:7466", "", false},
		{"unknown device", "", "http://127.0.0.1:7466", "", "", false},
		{"foreign Host", "instance", "http://dashboard.example.test:7466", "", "", false},
		{"TLS mismatch", "instance", "https://127.0.0.1:7466", "", "", false},
		{"proxy mismatch", "instance", "http://127.0.0.1:7466", "", "127.0.0.1", false},
		{"forward secret", "computer", "http://localhost:9000", "secret", "", false},
		{"userinfo", "instance", "http://user:secret@127.0.0.1:7466", "", "", false},
		{"link fragment", "instance", "http://127.0.0.1:7466/#t=secret", "", "", false},
		{"query", "instance", "http://127.0.0.1:7466/?token=secret", "", "", false},
		{"path", "instance", "http://127.0.0.1:7466/api", "", "", false},
		{"opaque", "instance", "http:127.0.0.1:7466", "", "", false},
		{"malformed", "instance", "%", "", "", false},
		{"zero port", "instance", "http://127.0.0.1:0", "", "", false},
		{"large port", "instance", "http://127.0.0.1:65536", "", "", false},
		{"empty port", "instance", "http://127.0.0.1:", "", "", false},
		{"padded port", "instance", "http://127.0.0.1:07466", "", "", false},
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
					err := s.CheckPrivateURL(r)
					if err != nil && strings.Contains(err.Error(), "secret") {
						t.Fatal("web diagnostic disclosed supplied URL material")
					}
					if (err == nil) != tc.ok {
						t.Fatalf("%s: %s matched=%v, want %v", device, tc.url, err == nil, tc.ok)
					}
				}
			}
			r := PrivateURLRoute{Way: control.WayWeb, Device: "phone", URL: web.URL}
			for _, bad := range []string{"", "192.0.2.1", "secret"} {
				if bad == proxy {
					continue
				}
				r.Proxy = bad
				if err := s.CheckPrivateURL(r); err == nil || strings.Contains(err.Error(), "secret") {
					t.Fatal("wrong/missing proxy matched or disclosed input")
				}
			}
			r.Proxy = proxy
			for _, target := range []string{"127.0.0.1:7466", "secret"} {
				r.ForwardTo = target
				if err := s.CheckPrivateURL(r); err == nil || strings.Contains(err.Error(), "secret") {
					t.Fatal("web route silently reinterpreted as SSH or disclosed input")
				}
			}
			// Matching does not modify the serving guards. Exercise the real
			// handler separately: a compatible URL cannot excuse a hostile
			// Host, Origin or immediate proxy peer on an actual request.
			valid := httptest.NewRequest("GET", web.URL, nil)
			valid.RemoteAddr = "127.0.0.1:9000"
			valid.Header.Set("Origin", web.URL)
			accepted := httptest.NewRecorder()
			s.handler(s.web).ServeHTTP(accepted, valid)
			// Passing transport guards still requires sign-in; no link or
			// session is issued just to exercise this positive control.
			if accepted.Code != http.StatusUnauthorized {
				t.Fatalf("unchanged valid request did not reach sign-in: %d", accepted.Code)
			}
			for _, mutate := range []func(*http.Request){
				func(r *http.Request) { r.Host = "other.example.test" },
				func(r *http.Request) { r.Header.Set("Origin", "https://other.example.test") },
				func(r *http.Request) { r.Header.Set("Origin", "http://dashboard.example.test") },
				func(r *http.Request) { r.Header.Set("Origin", "https://dashboard.example.test:8443") },
				func(r *http.Request) { r.Header.Set("Origin", "https://user@dashboard.example.test") },
			} {
				req := httptest.NewRequest("GET", web.URL, nil)
				req.RemoteAddr = "127.0.0.1:9000"
				req.Header.Set("Origin", web.URL)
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
				req.Header.Set("Origin", web.URL)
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
	for _, host := range []string{"localhost", "LOCALHOST.", "app.localhost", "127.0.0.1", "127.0.0.2", "[::1]", "127.1", "2130706433", "0177.0.0.1", "0x7f000001", "0.0.0.0", "[::]", "１２７.０.０.１", "ｌｏｃａｌｈｏｓｔ", "app。localhost"} {
		t.Run(host, func(t *testing.T) {
			raw := "https://" + host + ":7466"
			s, serve := privateURLFixture(t, nil, &Web{Listen: "127.0.0.1:0", URL: raw, TLS: &tls.Certificate{}})
			serve()
			for _, device := range []string{"instance", "computer", "phone"} {
				err := s.CheckPrivateURL(PrivateURLRoute{Way: control.WayWeb, URL: raw, Device: device})
				if (err == nil) != (device == "instance") {
					t.Fatalf("loopback web address reinterpreted for %s", device)
				}
			}
		})
	}
}

func TestPrivateURLLocalDestinationUsesObservedIP(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "::1", "127.0.0.2"} {
		t.Run(ip, func(t *testing.T) {
			s, serve := privateURLFixture(t, &Local{Listen: net.JoinHostPort(ip, "0")}, nil, ip)
			serve()
			for _, host := range []string{"127.0.0.1", "::1", "127.0.0.2", "localhost", "LOCALHOST"} {
				dest := net.JoinHostPort(host, "7466")
				// The shipped HTTP Host policy does not accept 127.0.0.2,
				// even though the bind policy accepts any loopback address.
				for _, r := range []PrivateURLRoute{
					{Way: control.WayLocal, Device: "instance", URL: "http://" + dest},
					{Way: control.WayLocal, Device: "computer", URL: "http://localhost:9000", ForwardTo: dest},
				} {
					want := host == ip && (r.Device == "computer" || ip == "127.0.0.1" || ip == "::1")
					if err := s.CheckPrivateURL(r); (err == nil) != want {
						t.Fatalf("%s destination %s matched=%v, want %v", r.Device, host, err == nil, want)
					}
				}
			}
		})
	}
}

func TestPrivateURLNativeListenerIsNotBrowserReadiness(t *testing.T) {
	ln := &setupMemoryListener{accepted: make(chan struct{}), closed: make(chan struct{})}
	s := &Server{native: &listener{way: NativeWay, native: &Native{Person: "owner"}, ln: ln, srv: &http.Server{}}, closing: make(chan struct{}), cancelRequests: func() {}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Serve(ctx); close(done) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("native memory listener did not stop")
		}
	})
	select {
	case <-ln.accepted:
	case <-time.After(5 * time.Second):
		t.Fatal("native memory listener did not serve")
	}
	for _, way := range []control.Way{NativeWay, control.WayLocal, control.WayWeb, ""} {
		if err := s.CheckPrivateURL(PrivateURLRoute{Way: way, Device: "instance", URL: "http://instance"}); err == nil {
			t.Fatal("native listener supplied browser readiness")
		}
	}
}
