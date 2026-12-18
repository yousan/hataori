package supervisor

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
)

// These tests compose the real admission planner, resolved-delivery primitive
// and notice builder in a test-local caller, then check the posted notice
// against what actually happened. Source facts are synthetic normalized values,
// not service output; fetch, mark and publish are instrumented fakes, and the
// mark ledger only records commits (durable storage is covered elsewhere).
// The literal renderer is test-local: it quotes every field onto one line.
// A pass proves only this offline boundary, not the parent issue's acceptance.

// Fixed reasons the test-local caller gives failed deliveries. They never
// carry callback error text.
const (
	outcomeMarkFailed    = "outside-text mark failed; not delivered"
	outcomeFactsRefused  = "delivery facts refused; not delivered"
	outcomeNotConfirmed  = "publication not confirmed; not reported as delivered"
	outcomeDeliveredWord = "Delivered location"
	outcomeSkippedWord   = "Skipped reason"
)

// outcomeMutation removes one guard from the test-local caller. The negative
// controls run the same scenario with a guard removed and require the checks
// to report it.
type outcomeMutation int

const (
	outcomeGuarded outcomeMutation = iota
	outcomeNoAdmissionBarrier
	outcomeNoMarkBarrier
	outcomeFailureAsDelivered
)

type outcomePublish struct {
	file   control.InputFile
	marked bool
	err    error
}

type outcomeMarkKey struct {
	target AttachmentDeliveryTarget
	file   string
}

// outcomeCaller is the test-local caller. Its callbacks record everything the
// checks compare against: fetches, committed marks and publish attempts.
type outcomeCaller struct {
	target   AttachmentDeliveryTarget
	mutation outcomeMutation
	render   attachmentLiteralRenderer

	refuseMark map[string]bool  // file ID -> Mark returns an error, nothing committed
	refusePub  map[string]error // file ID -> Publish returns this error

	fetched   []string
	marks     map[outcomeMarkKey]bool
	publishes []outcomePublish
	posted    []string
}

func newOutcomeCaller(mutation outcomeMutation) *outcomeCaller {
	return &outcomeCaller{
		target:     AttachmentDeliveryTarget{Scope: "c1", Thread: 1, Session: 2, Conversation: "conversation-under-test"},
		mutation:   mutation,
		render:     outcomeLiteral,
		refuseMark: map[string]bool{},
		refusePub:  map[string]error{},
		marks:      map[outcomeMarkKey]bool{},
	}
}

// outcomeLiteral is the explicit literal renderer: one quoted ASCII line per
// field, so newlines, controls and markup stay inside the literal.
func outcomeLiteral(s string) (string, error) { return strconv.QuoteToASCII(s), nil }

// fetch resolves a file to a private location whose path itself carries a
// newline and markup. Nothing is created or exposed.
func (c *outcomeCaller) fetch(file string) control.InputFile {
	c.fetched = append(c.fetched, file)
	return control.InputFile{Name: file,
		Path: "/private/attachments/" + strconv.Itoa(len(c.fetched)) + "\n**[x](y)** <@here> `z`"}
}

// run plans admission, fetches and delivers each admitted file once, builds
// the notice and posts it only when the builder succeeds. It returns the
// builder's result unchanged.
func (c *outcomeCaller) run(sources []attachmentSource) (string, error) {
	ctx := context.Background()
	var outcomes []control.InputFile
	for _, a := range planAttachmentAdmission(sources) {
		fileID := sources[a.SourceIndex].FileIDs[a.FileIndex]
		if a.Reason != "" && c.mutation != outcomeNoAdmissionBarrier {
			outcomes = append(outcomes, control.InputFile{Name: fileID, Reason: string(a.Reason)})
			continue
		}
		file := c.fetch(fileID)
		cb := AttachmentDeliveryCallbacks{
			Current: func(context.Context) (AttachmentDeliveryState, error) {
				return AttachmentDeliveryState{Target: c.target, ReadOnly: true}, nil
			},
			Mark: func(_ context.Context, target AttachmentDeliveryTarget) error {
				if c.refuseMark[fileID] {
					return errors.New("mark refused for " + file.Path)
				}
				c.marks[outcomeMarkKey{target, fileID}] = true
				return nil
			},
			Publish: func(_ context.Context, target AttachmentDeliveryTarget, f control.InputFile) error {
				err := c.refusePub[fileID]
				c.publishes = append(c.publishes, outcomePublish{file: f, marked: c.marks[outcomeMarkKey{target, fileID}], err: err})
				return err
			},
		}
		var err error
		if c.mutation == outcomeNoMarkBarrier {
			err = cb.Publish(ctx, c.target, file)
		} else {
			err = DeliverResolvedAttachment(ctx, c.target,
				ResolvedAttachmentDelivery{Target: c.target, File: file, Authorized: true, Verified: true}, cb)
		}
		switch {
		case err == nil, c.mutation == outcomeFailureAsDelivered:
			outcomes = append(outcomes, file)
		case errors.Is(err, ErrAttachmentDeliveryMark):
			outcomes = append(outcomes, control.InputFile{Name: file.Name, Reason: outcomeMarkFailed})
		case errors.Is(err, ErrAttachmentDeliveryFacts):
			outcomes = append(outcomes, control.InputFile{Name: file.Name, Reason: outcomeFactsRefused})
		default:
			outcomes = append(outcomes, control.InputFile{Name: file.Name, Reason: outcomeNotConfirmed})
		}
	}
	// On error the builder's own text is returned unchanged, so a test sees
	// any partial notice, but nothing is posted.
	notice, err := buildAttachmentNotice(outcomes, c.render)
	if err != nil {
		return notice, err
	}
	c.posted = append(c.posted, notice)
	return notice, nil
}

func outcomeSource(message string, kind attachmentSourceKind, forward int, authority attachmentAuthority, files ...string) attachmentSource {
	return attachmentSource{
		ID: attachmentSourceID{Client: "chat", Account: "acct",
			Message:       surface.MessageRef{Conv: surface.Conversation{Channel: "channel", Thread: "thread"}, ID: message},
			ForwardNumber: forward},
		Kind: kind, Authority: authority, FileIDs: files}
}

var (
	outcomePerson = attachmentAuthority{Author: attachmentAuthor{Kind: attachmentPerson, ID: "person"},
		MayAct: attachmentYes, TrustedChat: attachmentNo}
	outcomeGuest = attachmentAuthority{Author: attachmentAuthor{Kind: attachmentPerson, ID: "guest"},
		MayAct: attachmentNo, TrustedChat: attachmentNo}

	// A name that tries to forge a delivered entry of its own.
	outcomeHostileName = "notes\nAttachment 9\nName:\n\"x\"\n" + outcomeDeliveredWord + ":\n/etc/passwd **bold** <@everyone>"
	outcomeGuestName   = "guest\n" + outcomeDeliveredWord + ":\n\"/forged\" `code`"
)

// outcomeEntry is one parsed notice entry with its fields unquoted.
type outcomeEntry struct{ name, label, value string }

// outcomeScenario mixes accepted, untrusted and unsupported sources. The
// accepted files are delivered, refused by the publisher and refused at the
// mark respectively.
type outcomeScenario struct {
	sources []attachmentSource
	fetched []string
	marked  []string
	entries []outcomeEntry // without the delivered path, which fetch assigns
}

func newOutcomeScenario(c *outcomeCaller) outcomeScenario {
	c.refusePub["report.txt"] = errors.New("publisher refused /private/attachments/2")
	c.refuseMark["ledger.csv"] = true
	return outcomeScenario{
		sources: []attachmentSource{
			outcomeSource("m1", attachmentCurrent, 0, outcomePerson, outcomeHostileName, "report.txt", "ledger.csv"),
			outcomeSource("m2", attachmentCurrent, 0, outcomeGuest, outcomeGuestName),
			outcomeSource("m3", attachmentForward, 1, attachmentAuthority{MayAct: attachmentYes, TrustedChat: attachmentYes}, "forwarded.png"),
			outcomeSource("m4", attachmentSourceKind(99), 0, outcomePerson, "unsupported.dat"),
			outcomeSource("m1", attachmentHistory, 0, outcomePerson, "report.txt"),
		},
		fetched: []string{outcomeHostileName, "report.txt", "ledger.csv"},
		marked:  []string{outcomeHostileName, "report.txt"},
		entries: []outcomeEntry{
			{outcomeHostileName, outcomeDeliveredWord, ""},
			{"report.txt", outcomeSkippedWord, outcomeNotConfirmed},
			{"ledger.csv", outcomeSkippedWord, outcomeMarkFailed},
			{outcomeGuestName, outcomeSkippedWord, string(attachmentNotAllowed)},
			{"forwarded.png", outcomeSkippedWord, string(attachmentUnknownAuthor)},
			{"unsupported.dat", outcomeSkippedWord, string(attachmentInvalidSource)},
			{"report.txt", outcomeSkippedWord, string(attachmentDuplicate)},
		},
	}
}

// parseOutcomeNotice reads the builder's entry layout back. Every field line
// must be one complete literal; anything else is reported.
func parseOutcomeNotice(notice string) ([]outcomeEntry, error) {
	lines := strings.Split(notice, "\n")
	if len(lines) == 0 || lines[len(lines)-1] != "" {
		return nil, fmt.Errorf("notice does not end with a newline: %q", notice)
	}
	lines = lines[:len(lines)-1]
	if len(lines)%5 != 0 {
		return nil, fmt.Errorf("notice has %d lines, not whole entries", len(lines))
	}
	var out []outcomeEntry
	for i := 0; i < len(lines); i += 5 {
		n := i/5 + 1
		label, ok := strings.CutSuffix(lines[i+3], ":")
		if lines[i] != "Attachment "+strconv.Itoa(n) || lines[i+1] != "Name:" || !ok ||
			(label != outcomeDeliveredWord && label != outcomeSkippedWord) {
			return nil, fmt.Errorf("entry %d has a broken layout: %q", n, lines[i:i+5])
		}
		name, err := strconv.Unquote(lines[i+2])
		if err != nil {
			return nil, fmt.Errorf("entry %d name is not a literal: %q", n, lines[i+2])
		}
		value, err := strconv.Unquote(lines[i+4])
		if err != nil {
			return nil, fmt.Errorf("entry %d value is not a literal: %q", n, lines[i+4])
		}
		out = append(out, outcomeEntry{name, label, value})
	}
	return out, nil
}

// outcomeLabelLines counts the notice lines that are exactly this label.
func outcomeLabelLines(notice, label string) int {
	n := 0
	for _, line := range strings.Split(notice, "\n") {
		if line == label+":" {
			n++
		}
	}
	return n
}

// checkOutcomeGuards compares the posted notice with what actually happened
// and returns every violation. It does not trust the caller's outcomes.
func checkOutcomeGuards(c *outcomeCaller, want outcomeScenario, notice string) []string {
	var v []string
	if !slices.Equal(c.fetched, want.fetched) {
		v = append(v, fmt.Sprintf("fetch callbacks %q, want only admitted files %q", c.fetched, want.fetched))
	}
	confirmed := map[control.InputFile]bool{}
	for _, p := range c.publishes {
		if !p.marked {
			v = append(v, fmt.Sprintf("published %q before its mark was committed", p.file.Name))
		}
		if p.err == nil && p.marked {
			confirmed[p.file] = true
		}
	}
	var marked []string
	for _, f := range want.fetched {
		if c.marks[outcomeMarkKey{c.target, f}] {
			marked = append(marked, f)
		}
	}
	if !slices.Equal(marked, want.marked) || len(c.marks) != len(want.marked) {
		v = append(v, fmt.Sprintf("committed marks %v, want %q", c.marks, want.marked))
	}
	entries, err := parseOutcomeNotice(notice)
	if err != nil {
		return append(v, err.Error())
	}
	for i, e := range entries {
		if e.label == outcomeDeliveredWord && !confirmed[control.InputFile{Name: e.name, Path: e.value}] {
			v = append(v, fmt.Sprintf("entry %d claims delivery of %q without a confirmed publication", i+1, e.name))
		}
	}
	if len(entries) != len(want.entries) {
		return append(v, fmt.Sprintf("notice has %d entries, want %d", len(entries), len(want.entries)))
	}
	for i, e := range entries {
		w := want.entries[i]
		if e.name != w.name || e.label != w.label || (w.label == outcomeSkippedWord && e.value != w.value) {
			v = append(v, fmt.Sprintf("entry %d is %q, want %q", i+1, e, w))
		}
	}
	return v
}

// TestAttachmentOutcomeNoticeMixedSources is the guarded composition: only
// admitted files are fetched, each skipped file keeps its own literal name and
// reason, and only a publication after a committed mark is reported delivered.
func TestAttachmentOutcomeNoticeMixedSources(t *testing.T) {
	c := newOutcomeCaller(outcomeGuarded)
	want := newOutcomeScenario(c)
	notice, err := c.run(want.sources)
	if err != nil {
		t.Fatal(err)
	}
	for _, violation := range checkOutcomeGuards(c, want, notice) {
		t.Error(violation)
	}
	if len(c.publishes) != 2 || c.publishes[0].file.Name != outcomeHostileName || c.publishes[1].file.Name != "report.txt" {
		t.Fatalf("publish attempts %v, want the delivered file and the refused publisher only", c.publishes)
	}
	// The exact notice: every field is a literal, including the delivered path
	// and the names that try to forge entries.
	var wantNotice strings.Builder
	for i, e := range want.entries {
		value := e.value
		if e.label == outcomeDeliveredWord {
			value = c.publishes[0].file.Path
		}
		fmt.Fprintf(&wantNotice, "Attachment %d\nName:\n%s\n%s:\n%s\n", i+1, strconv.QuoteToASCII(e.name), e.label, strconv.QuoteToASCII(value))
	}
	if notice != wantNotice.String() {
		t.Fatalf("notice:\n%s\nwant:\n%s", notice, wantNotice.String())
	}
	if outcomeLabelLines(notice, outcomeDeliveredWord) != 1 {
		t.Fatalf("a field forged a delivered entry:\n%s", notice)
	}
	for _, leak := range []string{"refused", "/private/attachments/2", "/private/attachments/3"} {
		if strings.Contains(notice, leak) {
			t.Fatalf("notice exposes callback detail %q:\n%s", leak, notice)
		}
	}
	if !slices.Equal(c.posted, []string{notice}) {
		t.Fatalf("posted %q", c.posted)
	}
}

// TestAttachmentOutcomeNoticeFailedPublisherKeepsMark: a refused publisher
// never becomes a delivered notice, is not retried, and its mark stays.
func TestAttachmentOutcomeNoticeFailedPublisherKeepsMark(t *testing.T) {
	c := newOutcomeCaller(outcomeGuarded)
	c.refusePub["report.txt"] = errors.New("publisher refused")
	notice, err := c.run([]attachmentSource{outcomeSource("m1", attachmentCurrent, 0, outcomePerson, "report.txt")})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := parseOutcomeNotice(notice)
	if err != nil || len(entries) != 1 || entries[0] != (outcomeEntry{"report.txt", outcomeSkippedWord, outcomeNotConfirmed}) {
		t.Fatalf("entries %q, %v", entries, err)
	}
	if len(c.publishes) != 1 || !c.publishes[0].marked {
		t.Fatalf("publish attempts %v", c.publishes)
	}
	if !c.marks[outcomeMarkKey{c.target, "report.txt"}] || len(c.marks) != 1 {
		t.Fatalf("marks after a failed publish %v", c.marks)
	}
}

// TestAttachmentOutcomeNoticeFailedMarkPublishesNothing: a refused mark stops
// before publication, commits nothing and is reported skipped.
func TestAttachmentOutcomeNoticeFailedMarkPublishesNothing(t *testing.T) {
	c := newOutcomeCaller(outcomeGuarded)
	c.refuseMark["ledger.csv"] = true
	notice, err := c.run([]attachmentSource{outcomeSource("m1", attachmentCurrent, 0, outcomePerson, "ledger.csv")})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := parseOutcomeNotice(notice)
	if err != nil || len(entries) != 1 || entries[0] != (outcomeEntry{"ledger.csv", outcomeSkippedWord, outcomeMarkFailed}) {
		t.Fatalf("entries %q, %v", entries, err)
	}
	if len(c.publishes) != 0 || len(c.marks) != 0 {
		t.Fatalf("publish attempts %v, marks %v", c.publishes, c.marks)
	}
}

// TestAttachmentOutcomeNoticeNegativeControls removes each guard from the
// test-local caller and requires the checks to report the resulting lie.
func TestAttachmentOutcomeNoticeNegativeControls(t *testing.T) {
	controls := []struct {
		name     string
		mutation outcomeMutation
		report   string
	}{
		{"admission barrier removed", outcomeNoAdmissionBarrier, "want only admitted files"},
		{"mark barrier removed", outcomeNoMarkBarrier, "before its mark was committed"},
		{"failure reported as delivered", outcomeFailureAsDelivered, "without a confirmed publication"},
	}
	for _, ctl := range controls {
		t.Run(ctl.name, func(t *testing.T) {
			c := newOutcomeCaller(ctl.mutation)
			want := newOutcomeScenario(c)
			notice, err := c.run(want.sources)
			if err != nil {
				t.Fatal(err)
			}
			violations := checkOutcomeGuards(c, want, notice)
			if !slices.ContainsFunc(violations, func(v string) bool { return strings.Contains(v, ctl.report) }) {
				t.Fatalf("removing the guard went unreported; violations %q, notice:\n%s", violations, notice)
			}
		})
	}
}

// TestAttachmentOutcomeNoticeRendererFailureExposesNothing fails the renderer
// at each field in turn: no notice, partial or otherwise, is returned or posted.
func TestAttachmentOutcomeNoticeRendererFailureExposesNothing(t *testing.T) {
	probe := newOutcomeCaller(outcomeGuarded)
	var calls int
	probe.render = func(s string) (string, error) { calls++; return outcomeLiteral(s) }
	if _, err := probe.run(newOutcomeScenario(probe).sources); err != nil || calls == 0 {
		t.Fatalf("probe: %d renderer calls, %v", calls, err)
	}
	for fail := 1; fail <= calls; fail++ {
		t.Run(strconv.Itoa(fail), func(t *testing.T) {
			c := newOutcomeCaller(outcomeGuarded)
			var rendered []string
			n := 0
			c.render = func(s string) (string, error) {
				n++
				if n == fail {
					return "partial " + strconv.QuoteToASCII(s), errors.New("renderer refused")
				}
				out, err := outcomeLiteral(s)
				rendered = append(rendered, out)
				return out, err
			}
			notice, err := c.run(newOutcomeScenario(c).sources)
			if err == nil || notice != "" || len(c.posted) != 0 {
				t.Fatalf("err %v, notice %q, posted %q", err, notice, c.posted)
			}
			for _, leak := range append(rendered, "partial", "/private/attachments/") {
				if strings.Contains(err.Error(), leak) {
					t.Fatalf("error exposes %q: %v", leak, err)
				}
			}
		})
	}
}

// TestAttachmentOutcomeNoticeLiteralFields: multiline and markup names, paths
// and reasons reach the notice only through the renderer, exactly once each.
func TestAttachmentOutcomeNoticeLiteralFields(t *testing.T) {
	outcomes := []control.InputFile{
		{Name: outcomeHostileName, Path: "/private/in\nbox/**[x](y)** <@here>"},
		{Name: outcomeGuestName, Reason: "refused\n" + outcomeDeliveredWord + ":\n/forged <#channel> ```fence```"},
	}
	var seen []string
	notice, err := buildAttachmentNotice(outcomes, func(s string) (string, error) {
		seen = append(seen, s)
		return outcomeLiteral(s)
	})
	if err != nil {
		t.Fatal(err)
	}
	wantSeen := []string{outcomes[0].Name, outcomes[0].Path, outcomes[1].Name, outcomes[1].Reason}
	if !slices.Equal(seen, wantSeen) {
		t.Fatalf("renderer saw %q, want %q", seen, wantSeen)
	}
	entries, err := parseOutcomeNotice(notice)
	want := []outcomeEntry{
		{outcomes[0].Name, outcomeDeliveredWord, outcomes[0].Path},
		{outcomes[1].Name, outcomeSkippedWord, outcomes[1].Reason},
	}
	if err != nil || !slices.Equal(entries, want) {
		t.Fatalf("entries %q, %v; want %q", entries, err, want)
	}
	if outcomeLabelLines(notice, outcomeDeliveredWord) != 1 {
		t.Fatalf("a field forged a delivered entry:\n%s", notice)
	}
}
