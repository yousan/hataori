package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/yousan/hataori/internal/session"
)

// Every branch of heldRefusalReason gives the code that the chat catalog's
// inventory lists for it, and the English words its example records.
func TestHeldRefusalReasonCodes(t *testing.T) {
	var inv struct {
		Sources []struct {
			ID     string `json:"id"`
			Code   string `json:"code"`
			Symbol string `json:"symbol"`
		} `json:"sources"`
	}
	var examples []struct {
		ID string `json:"id"`
		EN string `json:"en"`
	}
	for path, out := range map[string]any{
		"../chat/textcatalog/testdata/actionreason/source-inventory.json": &inv,
		"../chat/textcatalog/testdata/actionreason/examples.json":         &examples,
	} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatal(err)
		}
	}
	english := map[string]string{}
	for _, ex := range examples {
		english[ex.ID] = ex.EN
	}
	causes := map[string][]error{
		"unauthorized": {fmt.Errorf("send: %w", ErrForbidden), ErrDisabled},
		"not_open":     {fmt.Errorf("answer: %w", ErrNotOpen)},
		"changed":      {errGuardEnded, fmt.Errorf("send: %w", session.ErrRefused)},
		"unsafe":       {errors.New("unknown held action"), errors.New("the original turn has ended; the pending stop is stale")},
	}
	listed := 0
	for _, s := range inv.Sources {
		if s.Symbol != "heldRefusalReason" {
			continue
		}
		listed++
		errs, ok := causes[s.Code]
		if !ok {
			t.Fatalf("the inventory lists code %q for %s, which no case here makes", s.Code, s.ID)
		}
		for _, err := range errs {
			if r := heldRefusalReason(err); r.code != s.Code || r.text != english[s.ID] || r.text == "" {
				t.Fatalf("%v: %+v, want code %q and %q", err, r, s.Code, english[s.ID])
			}
		}
	}
	if listed != len(causes) {
		t.Fatalf("the inventory lists %d codes of heldRefusalReason, the cases here %d", listed, len(causes))
	}
}
