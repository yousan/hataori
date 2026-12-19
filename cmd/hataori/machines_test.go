package main

import (
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/workerproto"
	"github.com/yousan/hataori/internal/workerssh"
)

// An incompatible worker is away with both versions; other causes keep their
// own reason, and a stale version is never shown once the cause changes.
func TestWorkerUnavailableReasonShowsBothProtocolVersions(t *testing.T) {
	got := workerUnavailableReason(workerssh.Status{Cause: workerssh.Protocol, Peer: "2.1"}, "fallback")
	if !strings.Contains(got, "worker protocol 2.1") || !strings.Contains(got, "main protocol "+workerproto.Version) {
		t.Fatalf("reason %q", got)
	}
	for _, s := range []workerssh.Status{{Cause: workerssh.Protocol}, {Cause: workerssh.Transport, Peer: "2.1"}, {Ready: true, Cause: workerssh.Protocol, Peer: "2.1"}} {
		if got := workerUnavailableReason(s, "fallback"); got != "fallback" {
			t.Fatalf("%+v: %q", s, got)
		}
	}
}
