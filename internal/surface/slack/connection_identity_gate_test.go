package slack

import (
	"bytes"
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"
)

// Gate expectations are explicit normalized fixture facts, not identities
// derived by the gate. Each auth/hello pair below belongs to the same run.
func gateCapture(t *testing.T, index int) (authCapture, []byte) {
	t.Helper()
	c := loadAuthCapture(t, authCaptures[index])
	if filepath.Dir(c.name) != filepath.Dir(socketHelloRecordings[index]) {
		t.Fatal("auth and hello must come from the same recorded run")
	}
	return c, socketBody(t, socketHelloRecordings[index])
}

func TestConnectionIdentityGateSameRunCaptures(t *testing.T) {
	for i, name := range authCaptures {
		t.Run(name, func(t *testing.T) {
			c, hello := gateCapture(t, i)
			authBefore, helloBefore := bytes.Clone(c.resp.body), bytes.Clone(hello)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var trace []string
			err := connectionIdentityGate(ctx, c.settings, socketHelloExpectedApp,
				func(got context.Context) authTestResponse {
					if got != ctx {
						t.Error("authenticate received another context")
					}
					trace = append(trace, "authenticate")
					return c.resp
				}, func(got context.Context) ([]byte, error) {
					if got != ctx {
						t.Error("readHello received another context")
					}
					trace = append(trace, "hello")
					return hello, nil
				}, func(got context.Context, identity authIdentity, facts socketHelloFacts) {
					trace = append(trace, "ready")
					if got != ctx || identity != c.want || facts != (socketHelloFacts{AppID: socketHelloExpectedApp}) {
						t.Errorf("readiness received unverified observations: %+v, %+v", identity, facts)
					}
				})
			if err != nil || !slices.Equal(trace, []string{"authenticate", "hello", "ready"}) {
				t.Fatalf("trace %v, error %v", trace, err)
			}
			if !bytes.Equal(authBefore, c.resp.body) || !bytes.Equal(helloBefore, hello) {
				t.Fatal("gate changed captured bytes")
			}
		})
	}
}

func TestConnectionIdentityGateMissingSetup(t *testing.T) {
	c, hello := gateCapture(t, 0)
	for _, name := range []string{"team", "bot", "app", "blank team", "blank bot", "blank app", "authenticate", "hello", "ready"} {
		t.Run(name, func(t *testing.T) {
			settings, app := c.settings, socketHelloExpectedApp
			auth := func(context.Context) authTestResponse { t.Fatal("unexpected authenticate"); return c.resp }
			read := func(context.Context) ([]byte, error) { t.Fatal("unexpected hello read"); return hello, nil }
			ready := func(context.Context, authIdentity, socketHelloFacts) { t.Fatal("unexpected readiness") }
			want := errAuthIdentityConfig
			switch name {
			case "team":
				settings.TeamID = ""
			case "bot":
				settings.BotID = ""
			case "app":
				app, want = "", errSocketHelloExpectationMissing
			case "blank team":
				settings.TeamID = " \t\n"
			case "blank bot":
				settings.BotID = " \t\n"
			case "blank app":
				app, want = " \t\n", errSocketHelloExpectationMissing
			case "authenticate":
				auth, want = nil, errConnectionIdentityCallbacks
			case "hello":
				read, want = nil, errConnectionIdentityCallbacks
			case "ready":
				ready, want = nil, errConnectionIdentityCallbacks
			}
			if err := connectionIdentityGate(context.Background(), settings, app, auth, read, ready); err != want {
				t.Fatalf("error %v, want fixed %v", err, want)
			}
		})
	}
}

// Removing auth verification must fail this named regression, even though the
// supplied hello still names the expected app. Mutations are not recordings.
func TestConnectionIdentityGateAuthBeforeHello(t *testing.T) {
	for i, name := range authCaptures {
		t.Run(name, func(t *testing.T) {
			c, hello := gateCapture(t, i)
			responses := map[string]authTestResponse{
				"truncated": {status: 200, body: c.resp.body[:len(c.resp.body)/2]},
				"http":      {status: 599, body: c.resp.body},
			}
			for _, field := range []string{"team_id", "bot_id", "user_id", "ok"} {
				responses[field] = authTestResponse{status: 200, body: corruptAuthBody(t, c.resp.body, func(f map[string]any) {
					if field == "ok" {
						f[field] = false
					} else {
						f[field] = "foreign-private-identity"
					}
					if field == "user_id" {
						delete(f, field)
					}
				})}
			}
			for label, resp := range responses {
				t.Run(label, func(t *testing.T) {
					var trace []string
					err := connectionIdentityGate(context.Background(), c.settings, socketHelloExpectedApp,
						func(context.Context) authTestResponse { trace = append(trace, "authenticate"); return resp },
						func(context.Context) ([]byte, error) { trace = append(trace, "hello"); return hello, nil },
						func(context.Context, authIdentity, socketHelloFacts) { trace = append(trace, "ready") })
					if err != errAuthIdentityRejected || !slices.Equal(trace, []string{"authenticate"}) {
						t.Fatalf("trace %v, error %v; want auth refusal before hello", trace, err)
					}
				})
			}
		})
	}
}

// Removing the app comparison or announcing readiness before binding hello
// must fail this regression. Each invocation starts with no retained identity.
func TestConnectionIdentityGateHelloBeforeReady(t *testing.T) {
	c, hello := gateCapture(t, 0)
	type refusal struct {
		name, app string
		data      []byte
		want      error
	}
	var cases []refusal
	for _, app := range append(slices.Clone(socketHelloForeignApps), socketHelloAuthTestIdentities(t)...) {
		cases = append(cases, refusal{"foreign expectation " + app, app, hello, errSocketHelloAppMismatch})
	}
	for _, bad := range socketHelloCorruptions(t) {
		cases = append(cases, refusal{bad.name, socketHelloExpectedApp, bad.data, bad.want})
	}
	for _, name := range []string{"ack-2026-11-28/00008-envelope.json", "person-2026-11-28/00031-envelope.json", "webhooks-2026-11-28/00008-envelope.json"} {
		cases = append(cases, refusal{name, socketHelloExpectedApp, socketBody(t, name), errSocketHelloNotHello})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var trace []string
			err := connectionIdentityGate(context.Background(), c.settings, tc.app,
				func(context.Context) authTestResponse { trace = append(trace, "authenticate"); return c.resp },
				func(context.Context) ([]byte, error) { trace = append(trace, "hello"); return tc.data, nil },
				func(context.Context, authIdentity, socketHelloFacts) { trace = append(trace, "ready") })
			if err != tc.want || !slices.Equal(trace, []string{"authenticate", "hello"}) {
				t.Fatalf("trace %v, error %v; want fixed %v and no readiness", trace, err, tc.want)
			}
		})
	}
}

func TestConnectionIdentityGateCallbackErrors(t *testing.T) {
	c, hello := gateCapture(t, 0)
	secret := errors.New("synthetic private callback token " + string(c.resp.body) + string(hello))
	for _, phase := range []string{"auth", "hello"} {
		for _, cause := range []error{nil, context.Canceled, context.DeadlineExceeded} {
			callbackErr := secret
			if cause != nil {
				callbackErr = errors.Join(secret, cause)
			}
			reads := 0
			err := connectionIdentityGate(context.Background(), c.settings, socketHelloExpectedApp,
				func(context.Context) authTestResponse {
					resp := c.resp
					if phase == "auth" {
						resp.err = callbackErr
					}
					return resp
				}, func(context.Context) ([]byte, error) { reads++; return hello, callbackErr },
				func(context.Context, authIdentity, socketHelloFacts) { t.Fatal("readiness after callback failure") })
			want, wantReads := errAuthIdentityRejected, 0
			if phase == "hello" {
				want, wantReads = errConnectionIdentityHelloRead, 1
			}
			wantErr := want
			if cause != nil {
				wantErr = errors.Join(want, cause)
			}
			if err == nil || err.Error() != wantErr.Error() || !errors.Is(err, want) || reads != wantReads {
				t.Fatalf("%s: reads %d, error %v; want %d, %v", phase, reads, err, wantReads, wantErr)
			}
			if errors.Is(err, secret) || (cause != nil && !errors.Is(err, cause)) {
				t.Fatal("callback error retained or context cause lost")
			}
		}
	}
}

// The Err probe cancels the real context at a deterministic gate checkpoint;
// it is synthetic callback instrumentation, not a service recording or timer.
type gateCancelProbe struct {
	context.Context
	cancel    context.CancelFunc
	at, calls int
}

func (c *gateCancelProbe) Err() error {
	c.calls++
	if c.calls == c.at {
		c.cancel()
	}
	return c.Context.Err()
}

func TestConnectionIdentityGateCancellationBoundaries(t *testing.T) {
	c, hello := gateCapture(t, 0)
	for at := 1; at <= 5; at++ {
		t.Run(strconv.Itoa(at), func(t *testing.T) {
			base, cancel := context.WithCancel(context.Background())
			defer cancel()
			ctx := &gateCancelProbe{Context: base, cancel: cancel, at: at}
			auths, reads := 0, 0
			err := connectionIdentityGate(ctx, c.settings, socketHelloExpectedApp,
				func(context.Context) authTestResponse { auths++; return c.resp },
				func(context.Context) ([]byte, error) { reads++; return hello, nil },
				func(context.Context, authIdentity, socketHelloFacts) { t.Fatal("readiness after cancellation") })
			wantAuths, wantReads := 1, 0
			if at == 1 {
				wantAuths = 0
			}
			if at >= 4 {
				wantReads = 1
			}
			if err != context.Canceled || auths != wantAuths || reads != wantReads {
				t.Fatalf("auths %d, reads %d, error %v", auths, reads, err)
			}
		})
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if err := connectionIdentityGate(ctx, c.settings, socketHelloExpectedApp,
		func(context.Context) authTestResponse { t.Fatal("auth after deadline"); return c.resp },
		func(context.Context) ([]byte, error) { t.Fatal("read after deadline"); return hello, nil },
		func(context.Context, authIdentity, socketHelloFacts) { t.Fatal("ready after deadline") }); err != context.DeadlineExceeded {
		t.Fatalf("error %v, want deadline", err)
	}
}

// The gate's complete call surface is bounded: only the injected callbacks,
// existing pure verifiers and context/error/string operations. This disallows
// network/file access, close ownership, inbound/ACK dispatch and goroutines.
func TestConnectionIdentityGateOfflineCallSurface(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "connection_identity_gate.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range f.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || !slices.Contains([]string{"context", "errors", "strings"}, path) {
			t.Errorf("unexpected import %s", spec.Path.Value)
		}
	}
	allowed := []string{"authenticate", "readHello", "ready", "verifyAuthIdentity", "bindSocketHelloApp", "ctx.Err", "strings.TrimSpace", "errors.New", "errors.Is", "errors.Join"}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.GoStmt, *ast.SendStmt:
			t.Error("asynchronous dispatch in gate")
		case *ast.CallExpr:
			name := ""
			switch fn := n.Fun.(type) {
			case *ast.Ident:
				name = fn.Name
			case *ast.SelectorExpr:
				if id, ok := fn.X.(*ast.Ident); ok {
					name = id.Name + "." + fn.Sel.Name
				}
			}
			if !slices.Contains(allowed, name) {
				t.Errorf("unexpected call %q", name)
			}
		}
		return true
	})
}
