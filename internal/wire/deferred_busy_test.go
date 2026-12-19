package wire

import (
	"fmt"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
)

// A deferred refusal for a pending instruction or for the worker's state
// keeps the busy code, and what it says survives the socket (#1794).
func TestDeferredBusyCrossesTheSocket(t *testing.T) {
	for _, b := range []*core.DeferredBusy{
		{Pending: true, Number: 46},
		{Pending: true},
		{State: control.Asleep},
	} {
		e := encodeError(fmt.Errorf("wrapped: %w", b))
		if e.Code != "busy" {
			t.Errorf("%v: code %q, want busy", b, e.Code)
		}
		got, ok := core.DeferredBusyOf(decodeError(e))
		if !ok || *got != *b {
			t.Errorf("%v: read back as %+v %v", b, got, ok)
		}
	}
	if _, ok := core.DeferredBusyOf(decodeError(encodeError(fmt.Errorf("core: send to 7: %w", core.ErrBusy)))); ok {
		t.Error("a plain busy read as a deferred refusal")
	}
}
