package slack

import (
	"context"
	"errors"
	"go/parser"
	"go/token"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestAuthConnectionCapturesAuthenticateVerifyConnect(t *testing.T) {
	for _, name := range authCaptures {
		t.Run(name, func(t *testing.T) {
			c := loadAuthCapture(t, name)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			// These callback facts are synthetic, not Slack recordings. The
			// response and expected identity come from the unchanged capture.
			var trace []string
			err := authenticateAndConnect(ctx, c.settings, func(got context.Context) authTestResponse {
				if got != ctx {
					t.Error("authenticate received another context")
				}
				trace = append(trace, "authenticate")
				return c.resp
			}, func(got context.Context, identity authIdentity) error {
				if got != ctx || identity != c.want {
					t.Errorf("connect received context %v, identity %+v; want supplied context, %+v", got, identity, c.want)
				}
				trace = append(trace, "connect")
				return nil
			})
			if err != nil || !reflect.DeepEqual(trace, []string{"authenticate", "connect"}) {
				t.Fatalf("trace = %v, err = %v", trace, err)
			}
		})
	}
}

func TestAuthConnectionRefusesInvalidSetupBeforeCallbacks(t *testing.T) {
	c := loadAuthCapture(t, authCaptures[0])
	for _, name := range []string{"no team", "no bot", "no settings", "blank team", "blank bot", "no authenticate", "no connect", "no callbacks"} {
		t.Run(name, func(t *testing.T) {
			settings := c.settings
			authenticate := func(context.Context) authTestResponse {
				t.Fatal("authenticate called with invalid setup")
				return c.resp
			}
			connect := func(context.Context, authIdentity) error {
				t.Fatal("connect called with invalid setup")
				return nil
			}
			want := errAuthIdentityConfig
			switch name {
			case "no team":
				settings.TeamID = ""
			case "no bot":
				settings.BotID = ""
			case "no settings":
				settings = Settings{}
			case "blank team":
				settings.TeamID = " \t\n"
			case "blank bot":
				settings.BotID = " \t\n"
			case "no authenticate":
				authenticate, want = nil, errAuthConnectionConfig
			case "no connect":
				connect, want = nil, errAuthConnectionConfig
			case "no callbacks":
				authenticate, connect, want = nil, nil, errAuthConnectionConfig
			}
			err := authenticateAndConnect(context.Background(), settings, authenticate, connect)
			requireAuthConnectionError(t, err, want, authLeaks(t, c.settings, c.resp.body)...)
		})
	}
}

// This regression fails if identity verification is removed or connection is
// moved ahead of validation. Every changed body is a synthetic capture mutation.
func TestAuthConnectionRejectsBeforeConnect(t *testing.T) {
	secret := errors.New("synthetic callback secret xoxb-private-token")
	for _, name := range authCaptures {
		t.Run(name, func(t *testing.T) {
			c := loadAuthCapture(t, name)
			responses := map[string]authTestResponse{}
			for label, change := range map[string]func(map[string]any){
				"wrong team": func(f map[string]any) { f["team_id"] = c.want.teamID + "-other" },
				"wrong bot":  func(f map[string]any) { f["bot_id"] = c.want.botID + "-other" },
				"not ok":     func(f map[string]any) { f["ok"] = false },
				"no user":    func(f map[string]any) { delete(f, "user_id") },
			} {
				responses[label] = authTestResponse{status: c.resp.status, body: corruptAuthBody(t, c.resp.body, change)}
			}
			responses["malformed"] = authTestResponse{status: c.resp.status, body: c.resp.body[:len(c.resp.body)/2]}
			responses["http failure"] = authTestResponse{status: 500, body: c.resp.body}
			responses["transport failure"] = authTestResponse{status: c.resp.status, body: c.resp.body, err: secret}
			for label, resp := range responses {
				t.Run(label, func(t *testing.T) {
					var trace []string
					err := authenticateAndConnect(context.Background(), c.settings, func(context.Context) authTestResponse {
						trace = append(trace, "authenticate")
						return resp
					}, func(context.Context, authIdentity) error {
						trace = append(trace, "connect")
						return nil
					})
					if !reflect.DeepEqual(trace, []string{"authenticate"}) {
						t.Errorf("trace = %v; want authenticate only", trace)
					}
					leaks := append(authLeaks(t, c.settings, resp.body), secret.Error(), "xoxb-private-token")
					requireAuthConnectionError(t, err, errAuthIdentityRejected, leaks...)
					if errors.Is(err, secret) {
						t.Error("transport error retained")
					}
				})
			}
		})
	}
}

func TestAuthConnectionCancellationStopsNextCallback(t *testing.T) {
	c := loadAuthCapture(t, authCaptures[0])
	for _, tc := range []struct {
		name         string
		beforeAuth   bool
		deadline     bool
		badBody      bool
		duringVerify bool
	}{
		{name: "canceled before authentication", beforeAuth: true},
		{name: "expired before authentication", beforeAuth: true, deadline: true},
		{name: "canceled after authentication"},
		{name: "canceled with malformed response", badBody: true},
		{name: "canceled during response verification", duringVerify: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			if tc.deadline {
				cancel()
				ctx, cancel = context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			}
			defer cancel()
			if tc.beforeAuth {
				cancel()
			}
			authCalls := 0
			err := authenticateAndConnect(ctx, c.settings, func(context.Context) authTestResponse {
				authCalls++
				resp := c.resp
				if tc.duringVerify {
					// A synthetic transport error cancels when the verifier
					// checks its causes, after the post-auth context check.
					resp.err = authConnectionCancelOnIs{cancel}
				} else {
					cancel()
				}
				if tc.badBody {
					// Synthetic truncation of the real response, not a recording.
					resp.body = resp.body[:len(resp.body)/2]
				}
				return resp
			}, func(context.Context, authIdentity) error {
				t.Fatal("connect called after cancellation")
				return nil
			})
			wantAuth := 1
			if tc.beforeAuth {
				wantAuth = 0
			}
			if authCalls != wantAuth {
				t.Errorf("authenticate called %d times, want %d", authCalls, wantAuth)
			}
			cause := context.Canceled
			if tc.deadline {
				cause = context.DeadlineExceeded
			}
			requireAuthConnectionError(t, err, cause, authLeaks(t, c.settings, c.resp.body)...)
		})
	}
}

// authConnectionCancelOnIs is synthetic callback behavior, not a service capture.
type authConnectionCancelOnIs struct{ cancel context.CancelFunc }

func (authConnectionCancelOnIs) Error() string { return "synthetic transport failure" }
func (e authConnectionCancelOnIs) Is(error) bool {
	e.cancel()
	return false
}

func TestAuthConnectionCallbackErrorsAreSanitized(t *testing.T) {
	c := loadAuthCapture(t, authCaptures[0])
	secret := errors.New("synthetic callback secret xoxb-private-token " + string(c.resp.body))
	for _, phase := range []string{"authenticate", "connect"} {
		for _, cause := range []error{nil, context.Canceled, context.DeadlineExceeded} {
			label := "no context cause"
			if cause != nil {
				label = cause.Error()
			}
			t.Run(phase+"/"+label, func(t *testing.T) {
				callbackErr := secret
				if cause != nil {
					callbackErr = errors.Join(secret, cause)
				}
				authCalls, connectCalls := 0, 0
				err := authenticateAndConnect(context.Background(), c.settings, func(context.Context) authTestResponse {
					authCalls++
					resp := c.resp
					if phase == "authenticate" {
						resp.err = callbackErr
					}
					return resp
				}, func(context.Context, authIdentity) error {
					connectCalls++
					return callbackErr
				})
				want, wantConnect := errAuthConnectionFailed, 1
				if phase == "authenticate" {
					want, wantConnect = errAuthIdentityRejected, 0
				}
				if authCalls != 1 || connectCalls != wantConnect {
					t.Errorf("callback counts = %d, %d; want 1, %d", authCalls, connectCalls, wantConnect)
				}
				leaks := append(authLeaks(t, c.settings, c.resp.body), secret.Error(), "xoxb-private-token", "synthetic callback secret")
				requireAuthConnectionError(t, err, want, leaks...)
				if errors.Is(err, secret) || (cause != nil && !errors.Is(err, cause)) {
					t.Errorf("error retains callback secret or loses context cause: %v", err)
				}
			})
		}
	}
}

func requireAuthConnectionError(t *testing.T, err, want error, leaks ...string) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("err = %v; want %v", err, want)
	}
	if len(err.Error()) > 160 {
		t.Error("diagnostic is not bounded")
	}
	for _, leak := range leaks {
		if leak != "" && strings.Contains(err.Error(), leak) {
			t.Errorf("diagnostic %q contains supplied text", err)
		}
	}
}

func TestAuthConnectionIsOffline(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "auth_connection.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || (path != "context" && path != "errors" && path != "strings") {
			t.Errorf("auth_connection.go imports %s", spec.Path.Value)
		}
	}
}
