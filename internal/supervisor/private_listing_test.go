package supervisor

import (
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

func TestPrivateSessionListingShowsOnlyNumberKindState(t *testing.T) {
	for _, state := range []control.State{control.Idle, control.Asleep, control.Closed} {
		ts := []control.ThreadInfo{{ID: 17, Kind: control.KindConversation, State: state, Restricted: true}}
		want := "#17 conversation " + string(state) + "\n"
		for _, out := range []string{listing(ts), openListing(ts, time.Now())} {
			if state == control.Closed && !strings.Contains(out, want) {
				continue
			}
			if !strings.Contains(out, want) || strings.Contains(out, "started by") || strings.Contains(out, "repository") {
				t.Fatalf("listing: %s", out)
			}
		}
	}
}
