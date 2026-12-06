package wire

import (
	"strings"
	"testing"
)

type endlessRecord struct{ read int }

func (r *endlessRecord) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	r.read += len(p)
	return len(p), nil
}

func TestViewPeerRecordLimitBeforeAllocation(t *testing.T) {
	source := &endlessRecord{}
	r := newRecordDecoder(source, 1024)
	var oversized message
	if err := r.Decode(&oversized); err == nil || source.read > 1025 {
		t.Fatal("oversized record read without a bound")
	}
	large := newRecordDecoder(strings.NewReader(`{"id":1,"result":"`+strings.Repeat("x", 2048)+`"}`+"\n"), 1024)
	if err := large.Decode(&oversized); err == nil {
		t.Fatal("oversized JSON decoder input accepted")
	}
	// Multiple records and arbitrary reader boundaries retain their framing.
	dec := newRecordDecoder(strings.NewReader("\n{\"id\":1}\n{\"id\":2}\n"), 10)
	for _, id := range []uint64{1, 2} {
		var m message
		if err := dec.Decode(&m); err != nil || m.ID != id {
			t.Fatalf("valid frame %d: %+v %v", id, m, err)
		}
	}
}

func TestViewPeerRecordRejectsMultiline(t *testing.T) {
	// A streaming decoder would join these individually short lines and
	// allocate the whole untrusted value. New view peers require one record.
	multiline := newRecordDecoder(strings.NewReader("{\"id\":1,\n\"result\":[\n"+strings.Repeat("0,\n", 2048)+"0]}\n"), 1024)
	var oversized message
	if err := multiline.Decode(&oversized); err == nil {
		t.Fatal("multiline JSON bypassed the per-message bound")
	}
}
