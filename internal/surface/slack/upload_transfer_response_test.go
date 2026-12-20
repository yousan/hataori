package slack

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

func capturedUploadTransferResponse(t *testing.T) uploadTransferResponseInput {
	t.Helper()
	c := loadUploadWireCapture(t, uploadWireBytesCapture)
	return uploadTransferResponseInput{
		Status: c.Status, Body: c.Body,
		TransportSucceeded: true, ReadComplete: true,
	}
}

func TestDecodeUploadTransferResponseCapture(t *testing.T) {
	got, err := decodeUploadTransferResponse(capturedUploadTransferResponse(t))
	if err != nil || got != (uploadTransferResponseFacts{ResponseConfirmed: true}) {
		t.Fatalf("captured transfer response: facts=%+v err=%v", got, err)
	}
}

// Negative variants below are labelled mutations or normalized local facts,
// not additional observations of Slack's behavior.
func TestDecodeUploadTransferResponseRequiresExplicitTransportSuccess(t *testing.T) {
	in := capturedUploadTransferResponse(t)
	in.TransportSucceeded = false // normalized: received bytes without transport success
	assertUploadTransferResponseUnconfirmed(t, in)
}

func TestDecodeUploadTransferResponseRefusals(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*uploadTransferResponseInput)
	}{
		{"normalized: response read incomplete", func(in *uploadTransferResponseInput) { in.ReadComplete = false }},
		{"normalized: transport failure after response", func(in *uploadTransferResponseInput) { in.Err = errors.New("provider private failure") }},
		{"normalized: canceled after response", func(in *uploadTransferResponseInput) { in.Err = context.Canceled }},
		{"normalized: deadline exceeded", func(in *uploadTransferResponseInput) { in.Err = context.DeadlineExceeded }},
		{"normalized: truncated read", func(in *uploadTransferResponseInput) { in.Err = io.ErrUnexpectedEOF }},
		{"mutated: missing HTTP status", func(in *uploadTransferResponseInput) { in.Status = 0 }},
		{"mutated: HTTP 201", func(in *uploadTransferResponseInput) { in.Status = 201 }},
		{"mutated: HTTP redirect", func(in *uploadTransferResponseInput) { in.Status = 302 }},
		{"mutated: HTTP 429", func(in *uploadTransferResponseInput) { in.Status = 429 }},
		{"mutated: HTTP 500", func(in *uploadTransferResponseInput) { in.Status = 500 }},
		{"mutated: truncated body", func(in *uploadTransferResponseInput) { in.Body = in.Body[:len(in.Body)-1] }},
		{"mutated: empty body", func(in *uploadTransferResponseInput) { in.Body = nil }},
		{"mutated: different numeric suffix", func(in *uploadTransferResponseInput) {
			in.Body = []byte(strings.Replace(string(in.Body), "26", "27", 1))
		}},
		{"mutated: numeric suffix missing", func(in *uploadTransferResponseInput) { in.Body = []byte(strings.TrimSuffix(string(in.Body), "26")) }},
		{"mutated: trailing newline", func(in *uploadTransferResponseInput) { in.Body = append(in.Body, '\n') }},
		{"mutated: leading whitespace", func(in *uploadTransferResponseInput) { in.Body = append([]byte(" "), in.Body...) }},
		{"mutated: JSON string body", func(in *uploadTransferResponseInput) { in.Body = []byte(fmt.Sprintf("%q", in.Body)) }},
		{"captured allocation is not a transfer response", func(in *uploadTransferResponseInput) { in.Body = loadUploadWireCapture(t, uploadWireURLCapture).Body }},
		{"captured completion is not a transfer response", func(in *uploadTransferResponseInput) { in.Body = loadUploadWireCapture(t, uploadWireDoneCapture).Body }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := capturedUploadTransferResponse(t)
			tc.mutate(&in)
			assertUploadTransferResponseUnconfirmed(t, in)
		})
	}
	t.Run("normalized: zero input", func(t *testing.T) {
		assertUploadTransferResponseUnconfirmed(t, uploadTransferResponseInput{})
	})
}

func assertUploadTransferResponseUnconfirmed(t *testing.T, in uploadTransferResponseInput) {
	t.Helper()
	got, err := decodeUploadTransferResponse(in)
	if got != (uploadTransferResponseFacts{}) || !errors.Is(err, errUploadTransferResponseUnconfirmed) {
		t.Fatalf("uncertain transfer response: facts=%+v err=%v", got, err)
	}
	checkUploadWireErrorText(t, err, in.Body)
	if in.Err != nil && strings.Contains(err.Error(), in.Err.Error()) {
		t.Fatal("error includes provider/transport failure text")
	}
}

func TestUploadTransferResponseFormattingHidesInputs(t *testing.T) {
	in := capturedUploadTransferResponse(t)
	// Labelled negative body: attach the opaque allocation handle and a fake
	// URL/provider error to prove diagnostics do not inspect or retain them.
	secrets := []string{string(in.Body), uploadWireHandle, "https://example.invalid/private-upload", "provider private failure"}
	in.Body = []byte(strings.Join(secrets, " "))
	in.Err = errors.New(secrets[len(secrets)-1])
	got, err := decodeUploadTransferResponse(in)
	assertUploadTransferResponseUnconfirmed(t, in)
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		for _, value := range []any{in, &in, got, &got, err} {
			text := fmt.Sprintf(verb, value)
			for _, secret := range secrets {
				if strings.Contains(text, secret) {
					t.Fatalf("%s formatting reveals response input", verb)
				}
			}
		}
	}
}
