package slack

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"unicode/utf8"
)

// Every frame in this file is a labelled negative or positive mutation: a
// committed recording (the socketUTF8Positions captures) with JSON escape text
// spliced into one identity in memory. None of them is a Slack observation, and
// no fixture file is changed or added.

// socketSurrogateUnpaired are escape sequences that leave a UTF-16 surrogate
// unpaired. Go's JSON decoder turns each lone surrogate into U+FFFD instead of
// failing, so all of them would read as the same identity.
var socketSurrogateUnpaired = []struct{ name, escape string }{
	{"lone high", `\ud800`},
	{"lone high, upper case", `\uDBFF`},
	{"lone low", `\udc00`},
	{"lone low, upper case", `\uDFFF`},
	{"high before a plain character", `\ud83dx`},
	{"high before a non-surrogate escape", `\ud83d\u0041`},
	{"high before another high", `\ud83d\ud83d`},
	{"reversed pair", `\ude00\ud83d`},
	{"high before an escaped quote", `\ud83d\"`},
	{"pair then lone low", `\ud83d\ude00\ude00`},
}

// socketSurrogateValid are escape sequences whose decoded text is exact, so
// they must keep decoding: complete pairs, an escaped U+FFFD, a literal U+FFFD
// and an escaped backslash that only looks like the start of an escape.
var socketSurrogateValid = []struct{ name, escape, decoded string }{
	{"pair", `\ud83d\ude00`, "\U0001F600"},
	{"pair, upper case", `\uD83D\uDE00`, "\U0001F600"},
	{"highest pair", `\udbff\udfff`, "\U0010FFFF"},
	{"escaped U+FFFD", `\ufffd`, "\uFFFD"},
	{"literal U+FFFD", "\uFFFD", "\uFFFD"},
	{"escaped backslash before u", `\\ud800`, `\ud800`},
}

// socketSurrogateOldText is the check socketText made before unpaired escapes
// were refused. Every unpaired mutation must pass it, so a refusal can only
// come from the escape validation.
func socketSurrogateOldText(data []byte) bool {
	return utf8.Valid(data) && json.Valid(data)
}

// An unpaired surrogate escape in any ACK, event, action or application
// identity refuses the whole frame with the fixed malformed error and no facts.
func TestSocketSurrogateUnpairedIdentityIsRefused(t *testing.T) {
	for _, p := range socketUTF8Positions() {
		recorded := p.recorded(t)
		for _, bad := range socketSurrogateUnpaired {
			name := p.name + ", " + bad.name
			data := p.mutate(t, bad.escape)
			if !socketSurrogateOldText(data) {
				t.Fatalf("%s: the UTF-8 and JSON checks refuse the mutation, so it tests nothing", name)
			}
			if lenient := socketUTF8Lenient(t, p, data); !strings.ContainsRune(lenient, utf8.RuneError) {
				t.Fatalf("%s: lenient decoding kept %q; the mutation is not a lone surrogate", name, lenient)
			}
			got, err := p.read(t, data)
			if got != "" || !errors.Is(err, p.refused) || err.Error() != p.refused.Error() {
				t.Errorf("%s: decoded %q, %v; want no identity and %v", name, got, err, p.refused)
				continue
			}
			socketSurrogateQuotesNothing(t, name, err, recorded, bad.escape)
		}
	}
	// The envelope decoder refuses a hello carrying one too, before it can call
	// the frame a hello.
	positions := socketUTF8Positions()
	hello := positions[len(positions)-1]
	for _, bad := range socketSurrogateUnpaired {
		env, err := decodeSocketEnvelope(hello.mutate(t, bad.escape))
		if !zeroSocketEnvelope(env) || !errors.Is(err, errSocketEnvelopeMalformed) {
			t.Errorf("hello via envelope, %s: %+v, %v", bad.name, env, err)
		}
	}
}

// Valid pairs and real U+FFFD characters still decode to exactly the text the
// escapes spell, in every identity.
func TestSocketSurrogateValidEscapesStillDecode(t *testing.T) {
	for _, p := range socketUTF8Positions() {
		for _, ok := range socketSurrogateValid {
			want := p.recorded(t) + ok.decoded
			got, err := p.read(t, p.mutate(t, ok.escape))
			if err != nil || got != want {
				t.Errorf("%s, %s: decoded %q, %v; want %q", p.name, ok.name, got, err, want)
			}
		}
	}
}

// Without the escape check, a lone surrogate and a real U+FFFD, or two
// different lone surrogates, read as the same identity. The strict decoder
// keeps them apart by refusing the unpaired ones.
func TestSocketSurrogateIdentitiesDoNotCollapse(t *testing.T) {
	for _, p := range socketUTF8Positions() {
		escaped := p.mutate(t, `\ufffd`)
		high := p.mutate(t, `\ud800`)
		low := p.mutate(t, `\udc00`)
		lenient := socketUTF8Lenient(t, p, escaped)
		if socketUTF8Lenient(t, p, high) != lenient || socketUTF8Lenient(t, p, low) != lenient {
			t.Fatalf("%s: lenient decoding no longer collapses the mutations; they show no collision", p.name)
		}
		if _, err := p.read(t, escaped); err != nil {
			t.Errorf("%s: real U+FFFD refused: %v", p.name, err)
		}
		for _, data := range [][]byte{high, low} {
			if got, err := p.read(t, data); err == nil {
				t.Errorf("%s: lone surrogate decoded as %q, indistinguishable from U+FFFD", p.name, got)
			}
		}
	}
}

// Through the merged exchange boundary, an unpaired escape gets neither an ACK
// nor event admission, whichever identity carries it. A valid pair in the same
// place is still acknowledged and admitted with its exact event identity.
func TestSocketSurrogateExchangeAdmitsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(2)
		defer q.close()
		var admitted []eventDeliveryItem
		d := newEventDelivery(q, func(item eventDeliveryItem) error {
			admitted = append(admitted, item)
			return nil
		})
		acks := 0
		write := socketFrameWriter(func(context.Context, []byte) error { acks++; return nil })
		for _, p := range socketUTF8Positions() {
			if p.capture == socketUTF8Hello {
				continue
			}
			for _, bad := range socketSurrogateUnpaired {
				name := p.name + ", " + bad.name
				out, err := exchangeSocketEvent(context.Background(), d, deliveryWorkspace, deliveryConv, p.mutate(t, bad.escape), write)
				if err != errSocketEnvelopeMalformed || out != (eventDeliveryOutcome{Status: eventDeliveryUnacknowledged}) {
					t.Errorf("%s: %+v, %v; want unacknowledged, %v", name, out, err, errSocketEnvelopeMalformed)
				}
			}
		}
		synctest.Wait()
		if acks != 0 || len(admitted) != 0 {
			t.Fatalf("refused frames wrote %d ACKs and admitted %d events", acks, len(admitted))
		}

		event := socketUTF8Positions()[1]
		if event.name != "event event_id" {
			t.Fatalf("position %q is not the event identity", event.name)
		}
		out, err := exchangeSocketEvent(context.Background(), d, deliveryWorkspace, deliveryConv, event.mutate(t, `\ud83d\ude00`), write)
		if err != nil || out.Status != eventDeliveryDispatched {
			t.Fatalf("valid pair: %+v, %v; want dispatched", out, err)
		}
		synctest.Wait()
		want := event.recorded(t) + "\U0001F600"
		if acks != 1 || len(admitted) != 1 || admitted[0].EventID != want {
			t.Fatalf("valid pair: %d ACKs, admitted %+v; want one ACK and event %q", acks, admitted, want)
		}
	})
}

func socketSurrogateQuotesNothing(t *testing.T, name string, err error, recorded, escape string) {
	t.Helper()
	socketUTF8QuotesNothing(t, name, err, recorded, escape)
	msg := err.Error()
	for _, leak := range []string{`\u`, "surrogate", "invalid", "http", "xoxb", "xapp"} {
		if strings.Contains(msg, leak) {
			t.Errorf("%s: error %q carries decoder or payload text", name, msg)
		}
	}
}
