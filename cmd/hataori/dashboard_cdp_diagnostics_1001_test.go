package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gorilla/websocket"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/yousan/hataori/internal/proctest"
)

// These diagnostics belong only to the throwaway browser created by newBrowser.
// Never publish protocol payloads, target URLs/titles, DOM, cookies or raw stderr.
// A timed-out Gorilla connection is unusable: do not issue another CDP command.
type browserDiagnostics struct {
	process          *os.Process
	output           *os.File
	endpoint, target string
}

func (b *browser) transportFailure(phase, method string, params any, started time.Time, err error) {
	b.t.Helper()
	kind := "transport error"
	var closed *websocket.CloseError
	var syntax *json.SyntaxError
	switch {
	case errors.Is(err, io.EOF):
		kind = "EOF"
	case errors.As(err, &closed):
		kind = fmt.Sprintf("WebSocket close code=%d", closed.Code)
	case errors.As(err, &syntax):
		kind = "invalid JSON"
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		kind = "timeout"
	}
	// Preserve the outstanding command before Fatal runs testing cleanups. Raw
	// error strings can contain server-supplied close reasons or local addresses.
	var report strings.Builder
	fmt.Fprintf(&report, "DevTools %s %s: %s; id=%d elapsed=%s\n", diagnosticMethod(method), phase, kind, b.id, time.Since(started).Round(time.Millisecond))
	if p, ok := params.(map[string]any); ok {
		if expr, ok := p["expression"].(string); ok {
			fmt.Fprintf(&report, "outstanding expression: bytes=%d sha256=%x\n%s\n", len(expr), sha256.Sum256([]byte(expr)), diagnosticExpression(expr))
		}
	}
	// Source locations retain the caller even when literal values are omitted.
	pcs := make([]uintptr, 16)
	n := runtime.Callers(2, pcs)
	frames := runtime.CallersFrames(pcs[:n])
	for {
		f, more := frames.Next()
		if strings.HasSuffix(f.File, "_test.go") {
			fmt.Fprintf(&report, "source: %s:%d\n", filepath.Base(f.File), f.Line)
		}
		if !more {
			break
		}
	}
	// Counts only: events can include request headers, cookies and response bodies.
	fmt.Fprintf(&report, "events retained=%d\n", len(b.events))
	if b.diagnostics != nil {
		report.WriteString(b.diagnostics.snapshot())
	} else {
		report.WriteString("owned browser diagnostics unavailable\n")
	}
	b.t.Fatal(report.String())
}

func diagnosticMethod(method string) string {
	// Method names used by this helper are source constants, but fail closed for
	// arbitrary callers rather than allowing a protocol payload into the report.
	for _, known := range []string{"Runtime.evaluate", "Page.enable", "Page.navigate", "Page.reload", "Page.addScriptToEvaluateOnNewDocument", "Network.enable", "Emulation.setDeviceMetricsOverride", "Input.dispatchKeyEvent", "Input.dispatchMouseEvent", "Input.insertText", "WebAuthn.enable", "WebAuthn.addVirtualAuthenticator", "WebAuthn.setUserVerified", "WebAuthn.getCredentials", "Emulation.clearDeviceMetricsOverride", "Emulation.setUserAgentOverride", "Fetch.continueRequest", "Fetch.disable", "Fetch.enable", "Fetch.fulfillRequest", "Network.emulateNetworkConditions"} {
		if method == known {
			return method
		}
	}
	return "[unlisted method]"
}

// Keep the actual expression's structure and fingerprint, not its data. Even a
// test expression may interpolate a sign-in link or input. All literals,
// comments, templates and unknown identifiers are withheld, not pattern-scrubbed.
// This is a diagnostic projection, not a JavaScript parser or executable code.
func diagnosticExpression(expr string) string {
	if safeScopeExpression1001(expr) {
		return expr
	}
	const limit = 2048
	var out strings.Builder
	known := " document window body querySelector querySelectorAll textContent innerHTML length dataset scope thread readyState visibilityState true false null undefined return const let var if else typeof getComputedStyle display includes every map JSON stringify Object fromEntries Boolean "
	for i := 0; i < len(expr) && out.Len() < limit; {
		c := expr[i]
		if c == '\'' || c == '"' || c == '`' {
			quote := c
			i++
			for i < len(expr) {
				x := expr[i]
				i++
				if x == '\\' {
					if i < len(expr) {
						i++
					}
					continue
				}
				if x == quote {
					break
				}
			}
			out.WriteString("[literal]")
			continue
		}
		if c == '/' {
			// Withhold comments and regex bodies. A division can be over-redacted;
			// leaking an unrecognised regex or comment would be worse.
			end := len(expr)
			if strings.HasPrefix(expr[i:], "//") {
				if j := strings.IndexByte(expr[i:], '\n'); j >= 0 {
					end = i + j
				}
			} else if strings.HasPrefix(expr[i:], "/*") {
				if j := strings.Index(expr[i+2:], "*/"); j >= 0 {
					end = i + 2 + j + 2
				}
			}
			out.WriteString("[slash expression]")
			i = end
			continue
		}
		if c >= '0' && c <= '9' {
			for i < len(expr) && (expr[i] >= '0' && expr[i] <= '9' || expr[i] == '.') {
				i++
			}
			out.WriteString("[number]")
			continue
		}
		if c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 128 {
			start := i
			for i < len(expr) {
				x := expr[i]
				if !(x == '_' || x == '$' || x >= 'a' && x <= 'z' || x >= 'A' && x <= 'Z' || x >= '0' && x <= '9' || x >= 128) {
					break
				}
				i++
			}
			word := expr[start:i]
			if strings.Contains(known, " "+word+" ") {
				out.WriteString(word)
			} else {
				out.WriteString("[identifier]")
			}
			continue
		}
		if strings.ContainsRune("(){}[].,;:?!<>=&|+-*%~^", rune(c)) || unicode.IsSpace(rune(c)) {
			out.WriteByte(c)
		} else {
			out.WriteString("[character]")
		}
		i++
	}
	s := out.String()
	if len(s) > limit {
		s = s[:limit]
	}
	if len(s) == limit {
		s += " [truncated]"
	}
	return s
}

func (d *browserDiagnostics) snapshot() string {
	var out strings.Builder
	state := "unavailable"
	if d.process != nil {
		if proctest.Ended(d.process.Pid) {
			state = "exited"
		} else if err := d.process.Signal(syscall.Signal(0)); err == nil {
			state = "running"
		} else {
			state = "unknown"
		}
	}
	fmt.Fprintf(&out, "owned browser process=%s\n", state)
	// Read only the already-open owned output file, with a fixed allocation.
	if d.output != nil {
		if info, err := d.output.Stat(); err == nil {
			buf := make([]byte, 4096)
			n, _ := d.output.ReadAt(buf, max(0, info.Size()-int64(len(buf))))
			sample := string(buf[:n])
			fmt.Fprintf(&out, "owned output bytes=%d sampled=%d", info.Size(), n)
			for _, marker := range []string{"DevTools listening on", "GPU process exited", "Network service crashed", "Renderer process crashed", "ERROR:", "FATAL:"} {
				fmt.Fprintf(&out, "; %s=%d", marker, strings.Count(sample, marker))
			}
			out.WriteByte('\n')
		} else {
			out.WriteString("owned output unavailable\n")
		}
	}
	if d.endpoint == "" {
		out.WriteString("owned endpoint unavailable\n")
		return out.String()
	}
	// endpoint is constructed from the owned DevToolsActivePort, never a page URL.
	// No proxy, redirect, new browser or command on the failed WebSocket.
	tr := &http.Transport{Proxy: nil, DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 500 * time.Millisecond, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(d.endpoint)
	if err != nil {
		out.WriteString("owned endpoint=unreachable\n")
		fmt.Fprintf(&out, "owned endpoint error=%s\n", browserEndpointErrorCategory(err))
		return out.String()
	}
	defer resp.Body.Close()
	var targets []struct{ Type, WebSocketDebuggerURL string }
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024+1))
	if err != nil || len(data) > 32*1024 || resp.StatusCode != http.StatusOK || json.Unmarshal(data, &targets) != nil {
		out.WriteString("owned endpoint=invalid or over limit\n")
		return out.String()
	}
	pages := 0
	targetPresent := false
	for _, target := range targets {
		if target.Type == "page" {
			pages++
		}
		if target.WebSocketDebuggerURL == d.target {
			targetPresent = true
		}
	}
	fmt.Fprintf(&out, "owned endpoint=responsive targets=%d pages=%d original-target-present=%t\n", len(targets), pages, targetPresent)
	return out.String()
}

// These complete expressions are generated only from public synthetic values in
// TestDashboardTableScopeNames. An exact match can be published verbatim; no
// arbitrary selector, expected text or appended code is allowed. Other callers
// retain the conservative projection. Keep this explicit allowlist independent
// of the page's data and of arbitrary caller-supplied params.
func safeScopeExpression1001(expr string) bool {
	for _, tc := range []struct{ scope, want string }{
		{"c1", "#builds"}, {"c1", "c1"}, {"c2", "c2"}, {"c3", "Release"},
	} {
		safe := fmt.Sprintf(`!!((() => {
					const h = document.querySelector('.all-threads tbody[data-scope=%[1]q] .scope-row th');
					const n = document.querySelector('.tree [data-node="scope:%[1]s"] .node-head .scope-name');
					return h?.textContent === %[2]q && n?.textContent === %[2]q;
				})())`, tc.scope, tc.want)
		if expr == safe {
			return true
		}
	}
	return false
}
