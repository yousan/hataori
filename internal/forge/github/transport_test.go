package github

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/forge"
)

func TestNewReadsOverHTTP1TLS(t *testing.T) {
	fixtures := newFake(t)
	permissionUnavailable := captureFile(t, "not-found")
	negotiated := make(chan string, 32)
	offered := make(chan []string, 32)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		negotiated <- r.TLS.NegotiatedProtocol
		if r.Method != http.MethodGet || r.Host != "api.github.com" || r.Header.Get("Authorization") != "Bearer letters_123" {
			t.Error("unexpected GitHub read request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fixture, ok := fixtures.captures["GET "+r.URL.RequestURI()]
		if !ok && strings.HasPrefix(r.URL.Path, "/repos/cli/cli/collaborators/") && strings.HasSuffix(r.URL.Path, "/permission") {
			// This transport capture has no verified repository permissions.
			fixture, ok = permissionUnavailable, true
		}
		if !ok {
			t.Errorf("uncaptured request: %s", r.URL.RequestURI())
			w.WriteHeader(http.StatusNotFound)
			return
		}
		for name, value := range fixture.Headers {
			w.Header().Set(name, value)
		}
		w.WriteHeader(fixture.Status)
		_, _ = w.Write(fixture.Body)
	}))
	server.EnableHTTP2 = true
	server.TLS = &tls.Config{NextProtos: []string{"h2", "http/1.1"}, GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		offered <- slices.Clone(hello.SupportedProtos)
		return nil, nil
	}}
	server.StartTLS()
	defer server.Close()

	// Keep the real API URL and authentication guard; route only the TCP
	// connection to the fixture server, with its certificate explicitly trusted.
	trust := x509.NewCertPool()
	trust.AddCert(server.Certificate())
	configure := func(transport *http.Transport) {
		transport.Proxy = nil
		transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", server.Listener.Addr().String())
		}
		transport.TLSClientConfig.RootCAs = trust
		transport.TLSClientConfig.ServerName = server.Certificate().DNSNames[0]
		t.Cleanup(transport.CloseIdleConnections)
	}

	// Prove this server selects h2 when offered, before exercising New.
	control := http.DefaultTransport.(*http.Transport).Clone()
	configure(control)
	req, err := http.NewRequest(http.MethodGet, apiBase+"/repos/cli/cli/pulls/14910", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer letters_123")
	response, err := (&http.Client{Transport: control}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if response.ProtoMajor != 2 || <-negotiated != "h2" || !slices.Contains(<-offered, "h2") {
		t.Fatal("fixture server did not select HTTP/2 when offered")
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "credential"), []byte("letters_123"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	f, err := New(root, []byte(`{"token_file":"credential"}`))
	if err != nil {
		t.Fatal(err)
	}
	c := f.(*client)
	transport := c.guard.inner.(*http.Transport)
	if transport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("factory disabled TLS certificate verification")
	}
	configure(transport)
	pull, err := c.Pull(context.Background(), forge.Repo{Owner: "cli", Name: "cli"}, 14910)
	var protos []string
	select {
	case protos = <-offered:
	default:
		t.Fatalf("GitHub pull read did not reach a TLS handshake: %v", err)
	}
	if err != nil {
		t.Fatalf("GitHub pull read (offered ALPN %v): %v", protos, err)
	}
	if !slices.Equal(protos, []string{"http/1.1"}) {
		t.Fatalf("offered ALPN %v, want only http/1.1", protos)
	}
	close(offered)
	for protos := range offered {
		if !slices.Equal(protos, []string{"http/1.1"}) {
			t.Errorf("offered ALPN %v, want only http/1.1", protos)
		}
	}
	if pull.Number != 14910 || pull.Title != "chore: regenerate triage workflows with gh-aw v1.0.1" || len(pull.Reviews.Items) != 3 || len(pull.Checks.Items.Items) != 10 {
		t.Fatalf("unexpected captured pull data: %+v", pull)
	}
	close(negotiated)
	for protocol := range negotiated {
		if protocol != "http/1.1" {
			t.Errorf("negotiated ALPN %q, want http/1.1", protocol)
		}
	}
}
