package slack

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/surface"
)

func TestDirectOpenExchangeRecorded(t *testing.T) {
	for _, name := range directOpenWireCaptures {
		t.Run(name, func(t *testing.T) {
			capture := loadDirectOpenWireCapture(t, name)
			ctx := context.WithValue(context.Background(), struct{}{}, name)
			calls := 0
			got, err := exchangeDirectOpen(ctx, capture.user(t), func(sent context.Context, method string, body []byte) directOpenHTTPResult {
				calls++
				want := url.Values{"users": {capture.user(t)}}.Encode()
				if sent != ctx || method != "conversations.open" || string(body) != want {
					t.Fatalf("exchange did not receive the pending context, method and exact single-user form")
				}
				return capture.result
			})
			want := directOpenWireResult{
				Channel:     capture.channel,
				NoOp:        directOpenWireFlag{Present: true, Value: capture.noOp},
				AlreadyOpen: directOpenWireFlag{Present: true, Value: capture.alreadyOpen},
			}
			if err != nil || calls != 1 || got != want {
				t.Fatalf("got %+v, %v after %d exchanges; want %+v once", got, err, calls, want)
			}
		})
	}
}

func TestDirectOpenExchangeOpaqueValues(t *testing.T) {
	capture := loadDirectOpenWireCapture(t, directOpenWireCaptures[3])
	// Synthetic mutations of the captured request and response. These values
	// test preservation, not a claim that Slack accepts these identities.
	user := " \tperson+&=/%雪\n "
	channel := " \tchannel+&=/%雪\n "
	responseBody := directOpenWireMutate(t, capture.result.Body, func(top map[string]any) {
		directOpenWireChannelObject(top)["id"] = channel
		delete(top, "no_op")
		top["already_open"] = false
	})
	calls := 0
	got, err := exchangeDirectOpen(context.Background(), user, func(_ context.Context, method string, body []byte) directOpenHTTPResult {
		calls++
		if method != "conversations.open" || string(body) != (url.Values{"users": {user}}).Encode() {
			t.Fatal("opaque pending user was changed or replaced")
		}
		return directOpenHTTPResult{Status: http.StatusOK, Body: responseBody}
	})
	want := directOpenWireResult{Channel: channel, AlreadyOpen: directOpenWireFlag{Present: true}}
	if err != nil || calls != 1 || got != want {
		t.Fatalf("got %+v, %v after %d exchanges; want %+v once", got, err, calls, want)
	}
}

func TestDirectOpenExchangeRejectsBeforeSending(t *testing.T) {
	capture := loadDirectOpenWireCapture(t, directOpenWireCaptures[3])
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelDeadline := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelDeadline()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		user string
		want error
	}{
		{"empty", context.Background(), "", errDirectOpenUser},
		{"multiple users", context.Background(), capture.user(t) + ",other", errDirectOpenUser},
		{"invalid UTF-8", context.Background(), string([]byte{0xff}), errDirectOpenUser},
		{"canceled", canceled, capture.user(t), context.Canceled},
		{"expired", expired, capture.user(t), context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			got, err := exchangeDirectOpen(tc.ctx, tc.user, func(context.Context, string, []byte) directOpenHTTPResult {
				calls++
				return capture.result
			})
			if calls != 0 || got != (directOpenWireResult{}) || !errors.Is(err, tc.want) {
				t.Fatalf("got %+v, %v after %d calls; want no result, %v and zero calls", got, err, calls, tc.want)
			}
		})
	}
	got, err := exchangeDirectOpen(context.Background(), capture.user(t), nil)
	if got != (directOpenWireResult{}) || !errors.Is(err, errDirectOpenExchangeInvalid) {
		t.Fatalf("nil exchange: got %+v, %v", got, err)
	}
}

func TestDirectOpenExchangeFailureNeverReturnsChannelOrRetries(t *testing.T) {
	capture := loadDirectOpenWireCapture(t, directOpenWireCaptures[3])
	const private = "private callback diagnostic"
	// All altered statuses, errors and bodies below are synthetic mutations
	// of the same recorded response, not additional service observations.
	for _, tc := range []struct {
		name   string
		result directOpenHTTPResult
		cancel bool
		want   error
	}{
		{"canceled after success", capture.result, true, context.Canceled},
		{"lost response", directOpenHTTPResult{Status: capture.result.Status, Body: capture.result.Body, Err: errors.New(private)}, false, errDirectOpenTransport},
		{"callback canceled", directOpenHTTPResult{Err: fmt.Errorf("%s: %w", private, context.Canceled)}, false, context.Canceled},
		{"callback deadline", directOpenHTTPResult{Err: fmt.Errorf("%s: %w", private, context.DeadlineExceeded)}, false, context.DeadlineExceeded},
		{"bad status with valid body", directOpenHTTPResult{Status: http.StatusBadGateway, Body: capture.result.Body}, false, errDirectOpenStatus},
		{"missing response", directOpenHTTPResult{}, false, errDirectOpenStatus},
		{"truncated body", directOpenHTTPResult{Status: capture.result.Status, Body: capture.result.Body[:len(capture.result.Body)/2]}, false, errDirectOpenMalformed},
		{"API rejected with channel", directOpenHTTPResult{Status: capture.result.Status, Body: directOpenWireMutate(t, capture.result.Body, func(top map[string]any) {
			top["ok"] = false
			top["error"] = private
		})}, false, errDirectOpenRejected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			got, err := exchangeDirectOpen(ctx, capture.user(t), func(context.Context, string, []byte) directOpenHTTPResult {
				calls++
				if tc.cancel {
					cancel()
				}
				return tc.result
			})
			if calls != 1 || got != (directOpenWireResult{}) || !errors.Is(err, tc.want) {
				t.Fatalf("got %+v, %v after %d calls; want no result, %v and one call", got, err, calls, tc.want)
			}
			for _, leak := range []string{private, capture.user(t), capture.channel, string(capture.result.Body)} {
				if strings.Contains(err.Error(), leak) {
					t.Fatal("diagnostic echoed callback text or a wire identity")
				}
			}
		})
	}
}

func TestDirectOpenExchangeWireAloneCannotBind(t *testing.T) {
	capture := loadDirectOpenWireCapture(t, directOpenWireCaptures[3])
	opener, err := newDirectOpener("synthetic-workspace", func(ctx context.Context, id directOpenIdentity) (directOpenResult, error) {
		wire, err := exchangeDirectOpen(ctx, id.Person, func(context.Context, string, []byte) directOpenHTTPResult {
			return capture.result
		})
		// Knowing the pending identity and returned channel alone supplies
		// neither independent direct evidence nor confirmation.
		return directOpenResult{Identity: id, Conv: surface.Conversation{Channel: wire.Channel}}, err
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := opener.open(context.Background(), capture.user(t))
	if err == nil || got != (surface.Conversation{}) || len(opener.byPerson) != 0 || len(opener.byConv) != 0 {
		t.Fatalf("wire-only result established a binding: %+v, %v", got, err)
	}
}
