package dashboardsetup

import (
	"os"
	"testing"

	"github.com/yousan/hataori/internal/chat/textcatalog"
	"github.com/yousan/hataori/internal/store"
)

// The chat front end composes this explanation from its catalog instead of
// inserting the message, so the default English must stay the same text.
func TestDecisionStatusMessageMatchesCatalog(t *testing.T) {
	catalog, err := textcatalog.Load(os.DirFS("../chat/textcatalog/data"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := catalog.Render("dashboard.decision.durable", "en", map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	for _, decision := range []string{"", "approved", "denied", "revoked"} {
		if got := decisionStatus(store.AccessRequest{Decision: decision}).Message; got != want {
			t.Fatalf("decision %q: message %q, catalog %q", decision, got, want)
		}
	}
}
