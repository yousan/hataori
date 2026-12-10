package agentupdate

import (
	"testing"
	"time"
)

func TestAutomaticRequiresEveryOperatorGate(t *testing.T) {
	for _, global := range []bool{false, true} {
		for _, local := range []bool{false, true} {
			for _, mode := range []Installation{"", External, Managed, "unknown"} {
				p := DefaultPolicy()
				p.Enabled = global
				a := AdapterPolicy{Installation: mode, AutoUpdate: local}
				want := global && local && mode == Managed
				if got := p.Automatic(a); got != want {
					t.Errorf("global=%v adapter=%v installation=%q: automatic=%v, want %v", global, local, mode, got, want)
				}
			}
		}
	}
	if DefaultPolicy().Automatic(DefaultAdapterPolicy()) || (Policy{}).Automatic(AdapterPolicy{Installation: Managed, AutoUpdate: true}) {
		t.Fatal("default external or zero policy permits automatic work")
	}
}

func TestAutomaticRejectsInvalidCadence(t *testing.T) {
	a := AdapterPolicy{Installation: Managed, AutoUpdate: true}
	for _, d := range []time.Duration{0, -time.Second, MinCheckInterval - 1, MaxCheckInterval + 1} {
		if (Policy{Enabled: true, CheckInterval: d}).Automatic(a) {
			t.Errorf("invalid interval %v permits automatic work", d)
		}
	}
	for _, d := range []time.Duration{MinCheckInterval, DefaultCheckInterval, MaxCheckInterval} {
		if !(Policy{Enabled: true, CheckInterval: d}).Automatic(a) {
			t.Errorf("valid interval %v refuses automatic work", d)
		}
	}
}
