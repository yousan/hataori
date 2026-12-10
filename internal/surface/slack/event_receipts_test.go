package slack

import (
	"fmt"
	"sync"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// These are caller-normalized domain identities, not fabricated Slack payloads.
func receiptAdmit(t *testing.T, l *eventReceiptLedger, id eventReceiptIdentity, conv surface.Conversation, want eventReceiptStatus) *eventReceiptTicket {
	t.Helper()
	a, err := l.admit(id, conv)
	if err != nil || a.Status != want || (a.Ticket != nil) != (want == eventReceiptNew) {
		t.Fatalf("admit=%+v err=%v want=%v", a, err, want)
	}
	return a.Ticket
}

func TestEventReceiptsRetryDuringCallbackAndReconnect(t *testing.T) {
	l := &eventReceiptLedger{}
	id := eventReceiptIdentity{Workspace: "workspace", Event: "event"}
	conv := surface.Conversation{Channel: "channel", Thread: "thread"}
	ticket := receiptAdmit(t, l, id, conv, eventReceiptNew)
	if l.complete(ticket) {
		t.Fatal("admission alone claimed delivery")
	}
	receiptAdmit(t, l, id, conv, eventReceiptInFlight)
	invoked, release := make(chan struct{}), make(chan struct{})
	done := make(chan bool, 1)
	var releaseOnce sync.Once
	defer func() { releaseOnce.Do(func() { close(release) }); <-done }()
	go func() {
		defer close(done)
		if !l.begin(ticket) {
			done <- false
			close(invoked)
			return
		}
		// A fake sink callback blocks after invocation, then returns.
		func() { close(invoked); <-release }()
		done <- l.complete(ticket)
	}()
	<-invoked
	receiptAdmit(t, l, id, conv, eventReceiptInFlight)
	// A replacement connection handler uses the driver's same ledger.
	replacementConnection := l
	receiptAdmit(t, replacementConnection, id, conv, eventReceiptInFlight)
	if l.abandon(ticket) != eventReceiptAbandonRefused || l.begin(ticket) {
		t.Fatal("started delivery was released or started twice")
	}
	releaseOnce.Do(func() { close(release) })
	if !<-done {
		t.Fatal("callback completion refused")
	}
	receiptAdmit(t, replacementConnection, id, conv, eventReceiptDelivered)
	if l.abandon(ticket) != eventReceiptAbandonRefused || l.begin(ticket) || l.complete(ticket) {
		t.Fatal("completed receipt changed")
	}
	receiptAdmit(t, l, id, conv, eventReceiptDelivered)
}

func TestEventReceiptsAbandonKeepsBindingAndInvalidatesTicket(t *testing.T) {
	var l, foreign eventReceiptLedger
	id := eventReceiptIdentity{Workspace: "workspace", Event: "event"}
	conv := surface.Conversation{Channel: "channel"}
	ticket := receiptAdmit(t, &l, id, conv, eventReceiptNew)
	conflict := conv
	conflict.Thread = "different"
	if a, err := l.admit(id, conflict); err == nil || a.Ticket != nil {
		t.Fatal("in-flight identity rebound")
	}
	copy := *ticket
	other := receiptAdmit(t, &foreign, id, conv, eventReceiptNew)
	for _, bad := range []*eventReceiptTicket{nil, &copy, other} {
		if l.begin(bad) || l.complete(bad) || l.abandon(bad) != eventReceiptAbandonRefused {
			t.Fatal("foreign or copied ticket accepted")
		}
	}
	if l.abandon(ticket) != eventReceiptAbandoned || l.abandon(ticket) != eventReceiptAbandonRefused {
		t.Fatal("reservation release not explicit and single-use")
	}
	if a, err := l.admit(id, conflict); err == nil || a.Ticket != nil {
		t.Fatal("abandon silently rebound identity")
	}
	next := receiptAdmit(t, &l, id, conv, eventReceiptNew)
	if next == ticket || l.begin(ticket) || l.complete(ticket) || l.abandon(ticket) != eventReceiptAbandonRefused {
		t.Fatal("old admission controlled replacement")
	}
	if !l.begin(next) || l.abandon(next) != eventReceiptAbandonRefused {
		t.Fatal("uncertain started delivery released")
	}
	receiptAdmit(t, &l, id, conv, eventReceiptInFlight)
	if !l.complete(next) {
		t.Fatal("legitimate completion refused")
	}
	receiptAdmit(t, &l, id, conv, eventReceiptDelivered)
	if a, err := l.admit(id, conflict); err == nil || a.Ticket != nil {
		t.Fatal("completed identity rebound")
	}
}

// A duplicate turned away while the first copy is only reserved was
// acknowledged and dropped, so no resend will come. Abandoning the reservation
// afterwards must leave the first caller owning delivery, exactly once.
func TestEventReceiptsDuplicateThenAbandonKeepsOwnership(t *testing.T) {
	var l eventReceiptLedger
	id := eventReceiptIdentity{Workspace: "workspace", Event: "event"}
	conv := surface.Conversation{Channel: "channel", Thread: "thread"}
	ticket := receiptAdmit(t, &l, id, conv, eventReceiptNew)
	// The resend on a replacement connection is refused before begin.
	receiptAdmit(t, &l, id, conv, eventReceiptInFlight)
	// The first connection's ACK fails; its caller tries to give the event back.
	if got := l.abandon(ticket); got != eventReceiptAbandonKept {
		t.Fatalf("abandon=%v: reservation released after a duplicate was turned away", got)
	}
	// Ownership stayed with the first ticket: later copies are still refused,
	// and only that ticket can deliver.
	receiptAdmit(t, &l, id, conv, eventReceiptInFlight)
	if got := l.abandon(ticket); got != eventReceiptAbandonKept {
		t.Fatalf("second abandon=%v: kept reservation released", got)
	}
	if !l.begin(ticket) || !l.complete(ticket) {
		t.Fatal("kept owner could not deliver")
	}
	receiptAdmit(t, &l, id, conv, eventReceiptDelivered)

	// A released reservation does not carry an earlier refusal to the next ticket.
	other := eventReceiptIdentity{Workspace: "workspace", Event: "other"}
	first := receiptAdmit(t, &l, other, conv, eventReceiptNew)
	if got := l.abandon(first); got != eventReceiptAbandoned {
		t.Fatalf("abandon=%v without a duplicate", got)
	}
	next := receiptAdmit(t, &l, other, conv, eventReceiptNew)
	if got := l.abandon(next); got != eventReceiptAbandoned {
		t.Fatalf("fresh ticket inherited a refusal: abandon=%v", got)
	}
}

func TestEventReceiptsWorkspaceSeparationAndDistinctPresses(t *testing.T) {
	var l eventReceiptLedger
	conv := surface.Conversation{Channel: "channel", Thread: "thread"}
	// Identical text/token is deliberately absent from the key. Two deliveries
	// of the same button value remain separate presses when their event IDs differ.
	for _, id := range []eventReceiptIdentity{{"workspace-a", "event-1"}, {"workspace-b", "event-1"}, {"workspace-a", "event-2"}} {
		ticket := receiptAdmit(t, &l, id, conv, eventReceiptNew)
		if !l.begin(ticket) || !l.complete(ticket) {
			t.Fatal("distinct delivery was suppressed")
		}
		receiptAdmit(t, &l, id, conv, eventReceiptDelivered)
	}
	for _, id := range []eventReceiptIdentity{{"", "event"}, {"workspace", ""}} {
		if a, err := l.admit(id, conv); err == nil || a.Ticket != nil {
			t.Fatal("missing identity accepted")
		}
	}
	if a, err := l.admit(eventReceiptIdentity{"workspace", "event"}, surface.Conversation{}); err == nil || a.Ticket != nil {
		t.Fatal("missing conversation accepted")
	}
}

func TestEventReceiptsAtomicAdmission(t *testing.T) {
	var l eventReceiptLedger
	id := eventReceiptIdentity{"workspace", "event"}
	conv := surface.Conversation{Channel: "channel", Thread: "thread"}
	const attempts = 64
	gate := make(chan struct{})
	results := make(chan eventReceiptAdmission, attempts)
	failures := make(chan error, attempts)
	var wg sync.WaitGroup
	for range attempts {
		wg.Add(1)
		go func() { defer wg.Done(); <-gate; a, err := l.admit(id, conv); results <- a; failures <- err }()
	}
	close(gate)
	wg.Wait()
	close(results)
	close(failures)
	for err := range failures {
		if err != nil {
			t.Fatal(err)
		}
	}
	winners := 0
	var ticket *eventReceiptTicket
	for a := range results {
		switch a.Status {
		case eventReceiptNew:
			winners++
			ticket = a.Ticket
			if ticket == nil {
				t.Fatal("winner has no ticket")
			}
		case eventReceiptInFlight:
			if a.Ticket != nil {
				t.Fatal("retry acquired delivery")
			}
		default:
			t.Fatal("uncompleted event reported delivered")
		}
	}
	if winners != 1 {
		t.Fatalf("delivery acquired %d times", winners)
	}
	if !l.begin(ticket) || !l.complete(ticket) {
		t.Fatal("winner could not complete")
	}
	// Completion and the binding survive any subsequent connection handler.
	for range attempts {
		receiptAdmit(t, &l, id, conv, eventReceiptDelivered)
	}
}

func TestEventReceiptsBeginAbandonRace(t *testing.T) {
	for i := range 100 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			var l eventReceiptLedger
			id := eventReceiptIdentity{"workspace", "event"}
			conv := surface.Conversation{Channel: "channel"}
			ticket := receiptAdmit(t, &l, id, conv, eventReceiptNew)
			gate := make(chan struct{})
			began, abandoned := make(chan bool, 1), make(chan bool, 1)
			go func() { <-gate; began <- l.begin(ticket) }()
			go func() { <-gate; abandoned <- l.abandon(ticket) == eventReceiptAbandoned }()
			close(gate)
			start, release := <-began, <-abandoned
			if start == release {
				t.Fatalf("begin=%v abandon=%v: exactly one must win", start, release)
			}
			if start {
				receiptAdmit(t, &l, id, conv, eventReceiptInFlight)
				if !l.complete(ticket) {
					t.Fatal("started owner lost completion")
				}
			} else {
				next := receiptAdmit(t, &l, id, conv, eventReceiptNew)
				if l.complete(ticket) || !l.begin(next) || !l.complete(next) {
					t.Fatal("released ticket changed replacement")
				}
			}
			receiptAdmit(t, &l, id, conv, eventReceiptDelivered)
		})
	}
}

func TestEventReceiptsCompletionRetryRace(t *testing.T) {
	var l eventReceiptLedger
	conv := surface.Conversation{Channel: "channel"}
	for i := range 100 {
		id := eventReceiptIdentity{"workspace", fmt.Sprint(i)}
		ticket := receiptAdmit(t, &l, id, conv, eventReceiptNew)
		if !l.begin(ticket) {
			t.Fatal("begin refused")
		}
		gate := make(chan struct{})
		completed := make(chan bool, 1)
		retry := make(chan eventReceiptAdmission, 1)
		failed := make(chan error, 1)
		go func() { <-gate; completed <- l.complete(ticket) }()
		go func() { <-gate; a, err := l.admit(id, conv); retry <- a; failed <- err }()
		close(gate)
		a := <-retry
		if err := <-failed; err != nil {
			t.Fatal(err)
		}
		if !<-completed || a.Ticket != nil || (a.Status != eventReceiptInFlight && a.Status != eventReceiptDelivered) {
			t.Fatal("completion race reacquired delivery", a)
		}
		receiptAdmit(t, &l, id, conv, eventReceiptDelivered)
	}
}
