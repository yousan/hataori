package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

const endpointPrivate1180 = "SYNTHETIC_PRIVATE_ENDPOINT_1180"

// These fixtures contain no real endpoint, process, error, or browser output.
func TestBrowserEndpointErrorCategory1180(t *testing.T) {
	t.Parallel()
	wrapped := func(err error) error {
		return &url.Error{Op: endpointPrivate1180, URL: endpointPrivate1180,
			Err: &net.OpError{Op: endpointPrivate1180, Net: endpointPrivate1180, Err: err}}
	}
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"deadline", os.ErrDeadlineExceeded, "timeout"},
		{"wrapped deadline", wrapped(os.ErrDeadlineExceeded), "timeout"},
		{"timeout without printable error", endpointTimeout1180{}, "timeout"},
		{"refused", syscall.ECONNREFUSED, "refused"},
		{"wrapped refused", wrapped(os.NewSyscallError("connect", syscall.ECONNREFUSED)), "refused"},
		{"reset", syscall.ECONNRESET, "reset"},
		{"wrapped reset", wrapped(syscall.ECONNRESET), "reset"},
		{"eof", io.EOF, "eof"},
		{"wrapped eof", wrapped(io.EOF), "eof"},
		{"unknown", errors.New(endpointPrivate1180), "other"},
		{"wrapped unknown", wrapped(errors.New(endpointPrivate1180)), "other"},
		{"unprintable unknown", endpointUnprintable1180{}, "other"},
		{"text is not a timeout", errors.New("timeout: " + endpointPrivate1180), "other"},
		{"text is not refused", errors.New("connection refused: " + endpointPrivate1180), "other"},
		{"unexpected eof", io.ErrUnexpectedEOF, "other"},
		{"closed", net.ErrClosed, "other"},
		{"nil", nil, "other"},
		{"first matching network error", errors.Join(syscall.ECONNREFUSED, os.ErrDeadlineExceeded), "refused"},
		{"refused wins", errors.Join(io.EOF, syscall.ECONNREFUSED), "refused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := browserEndpointErrorCategory(tc.err); got != tc.want {
				t.Fatalf("category = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBrowserEndpointFailurePrivacy1180(t *testing.T) {
	t.Parallel()
	// The unmatched bracket fails URL parsing before any network request.
	d := &browserDiagnostics{endpoint: "http://[" + endpointPrivate1180}
	got := d.snapshot()
	want := "owned browser process=unavailable\nowned endpoint=unreachable\nowned endpoint error=other\n"
	if got != want {
		t.Fatalf("snapshot = %q, want %q", got, want)
	}
	if strings.Contains(got, endpointPrivate1180) || strings.Contains(got, "http") || len(got) > 1024 {
		t.Fatal("endpoint diagnostic exposed data or exceeded its bound")
	}
}

func TestBrowserEndpointFailureStillFatal1180(t *testing.T) {
	t.Parallel()
	recorder := &endpointFatalRecorder1180{}
	b := &browser{t: recorder,
		diagnostics: &browserDiagnostics{endpoint: "http://[" + endpointPrivate1180}}
	func() {
		defer func() {
			if got := recover(); got != (endpointFatal1180{}) {
				t.Fatalf("unexpected fatal sentinel: %T", got)
			}
		}()
		b.transportFailure("read", "Emulation.setDeviceMetricsOverride", nil,
			time.Now(), endpointTimeout1180{})
		t.Fatal("transport failure returned without failing the test")
	}()
	if !recorder.called {
		t.Fatal("transport failure did not fail the test")
	}
	for _, want := range []string{"DevTools Emulation.setDeviceMetricsOverride read: timeout",
		"owned endpoint=unreachable\n", "owned endpoint error=other\n"} {
		if !strings.Contains(recorder.report, want) {
			t.Fatalf("failure report missing %q", want)
		}
	}
	if strings.Contains(recorder.report, endpointPrivate1180) || strings.Contains(recorder.report, "http://") {
		t.Fatal("failure report exposed the endpoint")
	}
}

type endpointTimeout1180 struct{}

func (endpointTimeout1180) Error() string {
	panic("synthetic error must not be formatted")
}
func (endpointTimeout1180) Timeout() bool   { return true }
func (endpointTimeout1180) Temporary() bool { return false }

type endpointUnprintable1180 struct{}

func (endpointUnprintable1180) Error() string {
	panic("synthetic unknown error must not be formatted")
}

type endpointFatal1180 struct{}

type endpointFatalRecorder1180 struct {
	called bool
	report string
}

func (*endpointFatalRecorder1180) Helper() {}
func (r *endpointFatalRecorder1180) Fatal(args ...any) {
	r.called = true
	r.report = fmt.Sprint(args...)
	panic(endpointFatal1180{})
}
func (r *endpointFatalRecorder1180) Fatalf(format string, args ...any) {
	r.Fatal(fmt.Sprintf(format, args...))
}
