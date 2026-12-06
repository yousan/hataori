package main

import (
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// The peer deliberately reads the request and withholds its response. This
// reproduces a transport timeout, not the unexplained historical Chrome stall.
func TestBrowserCDPTimeout1001(t *testing.T) {
	t.Parallel()
	const secret = "PRIVATE_COOKIE_CUSTOMER_CONTENT_1001"
	expr := `!!(document.querySelector('` + secret + `').textContent === "` + secret + `")`
	request := make(chan string, 1)
	released := make(chan struct{})
	defer close(released)
	target := "ws://owned.invalid/" + secret
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/json/list" {
			fmt.Fprintf(w, `[{"type":"page","webSocketDebuggerUrl":%q,"url":%q,"title":%q}]`, target, secret, secret)
			return
		}
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		var req struct {
			Method string
			Params struct{ Expression string }
		}
		if c.ReadJSON(&req) != nil {
			return
		}
		request <- req.Method + "\n" + req.Params.Expression
		<-released
	}))
	defer srv.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	output, err := os.CreateTemp(t.TempDir(), "output")
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	fmt.Fprintln(output, "DevTools listening on "+secret+"\n[ERROR:renderer] "+secret)
	process, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	recorder := &browserRecorder{message: make(chan string, 1)}
	b := &browser{t: recorder, conn: conn, commandTimeout: 50 * time.Millisecond,
		diagnostics: &browserDiagnostics{process: process, output: output, endpoint: srv.URL + "/json/list", target: target},
		events:      []cdpEvent{{Method: secret, Params: []byte(secret)}}}
	done := make(chan struct{})
	go func() { defer close(done); b.evaluate(expr, nil, false) }()
	select {
	case got := <-request:
		if got != "Runtime.evaluate\n"+expr {
			t.Fatalf("request changed: %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("peer did not read request")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("timeout diagnostics did not finish")
	}
	message := <-recorder.message
	for _, want := range []string{"DevTools Runtime.evaluate read: timeout; id=1", fmt.Sprintf("bytes=%d sha256=%x", len(expr), sha256.Sum256([]byte(expr))), "document.querySelector([literal]).textContent", "source: dashboard_cdp_timeout_1001_test.go:", "events retained=1", "owned browser process=running", "DevTools listening on=1", "ERROR:=1", "owned endpoint=responsive targets=1 pages=1 original-target-present=true"} {
		if !strings.Contains(message, want) {
			t.Errorf("missing %q in %s", want, message)
		}
	}
	if strings.Contains(message, secret) || strings.Contains(message, srv.URL) || strings.Contains(message, output.Name()) {
		t.Errorf("private data in diagnostic: %s", message)
	}
	// The report is captured with the output file still open and the peer still
	// alive; none of these test-owned resources has run its deferred cleanup.
	if _, err := output.Stat(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-released:
		t.Fatal("cleanup ran before diagnostic")
	default:
	}
}

func TestBrowserCDPDiagnosticBounds1001(t *testing.T) {
	t.Parallel()
	const secret = "PRIVATE_1001"
	for _, expr := range []string{`document.cookie === '` + secret + `'`, "`template ${" + secret + "}`", "/*" + secret + "*/ true", "//" + secret + "\ntrue", "/" + secret + "/.test(document.body.textContent)", secret + " + 123456789", `document["escaped\"` + secret + `"]`, strings.Repeat("document.", 1000)} {
		got := diagnosticExpression(expr)
		if strings.Contains(got, secret) || strings.Contains(got, "123456789") {
			t.Errorf("data leaked: %q", got)
		}
		if len(got) > 2060 {
			t.Errorf("unbounded expression: %d bytes", len(got))
		}
	}
	if got := diagnosticMethod(secret); got != "[unlisted method]" {
		t.Fatal(got)
	}
	output, err := os.CreateTemp(t.TempDir(), "output")
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	fmt.Fprint(output, secret+strings.Repeat("x", 8192)+"FATAL: "+secret)
	d := &browserDiagnostics{output: output}
	got := d.snapshot()
	if !strings.Contains(got, "sampled=4096") || !strings.Contains(got, "FATAL:=1") || strings.Contains(got, secret) {
		t.Fatal(got)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, strings.Repeat(secret, 4096)) }))
	defer srv.Close()
	d.endpoint = srv.URL
	if got := d.snapshot(); !strings.Contains(got, "owned endpoint=invalid or over limit") || strings.Contains(got, secret) {
		t.Fatal(got)
	}
}

// Read the unchanged caller's public source template, so an allowlist that no
// longer matches the actual outstanding table-scope expression fails closed.
func TestBrowserCDPScopeExpression1001(t *testing.T) {
	t.Parallel()
	file, err := parser.ParseFile(token.NewFileSet(), "dashboard_table_scope_test.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	template := ""
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		value, err := strconv.Unquote(lit.Value)
		if err == nil && strings.Contains(value, ".all-threads tbody[data-scope=") {
			template = value
		}
		return true
	})
	if template == "" {
		t.Fatal("table-scope template not found")
	}
	for _, tc := range []struct{ scope, want string }{{"c1", "#builds"}, {"c1", "c1"}, {"c2", "c2"}, {"c3", "Release"}} {
		expr := "!!(" + fmt.Sprintf(template, tc.scope, tc.want) + ")"
		if got := diagnosticExpression(expr); got != expr {
			t.Errorf("public synthetic expression not preserved: %q", got)
		}
		for _, unsafe := range []string{"!!(" + fmt.Sprintf(template, tc.scope, "PRIVATE_1001") + ")", expr + "; PRIVATE_1001"} {
			if safeScopeExpression1001(unsafe) || strings.Contains(diagnosticExpression(unsafe), "PRIVATE_1001") {
				t.Fatal("unsafe expression allowed")
			}
		}
	}
	for _, method := range []string{"Fetch.continueRequest", "Fetch.disable", "Fetch.enable", "Fetch.fulfillRequest", "Emulation.clearDeviceMetricsOverride", "Emulation.setUserAgentOverride", "Network.emulateNetworkConditions", "WebAuthn.getCredentials"} {
		if diagnosticMethod(method) != method {
			t.Errorf("method lost: %s", method)
		}
	}
}
