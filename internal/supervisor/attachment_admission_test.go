package supervisor

import (
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// These are normalized caller facts, not fabricated service payloads.
func admittedAttachmentSource() attachmentSource {
	return attachmentSource{
		ID: attachmentSourceID{Client: "client", Account: "account", Message: surface.MessageRef{
			Conv: surface.Conversation{Channel: "channel", Thread: "thread"}, ID: "message",
		}, ForwardNumber: 0},
		Kind: attachmentCurrent,
		Authority: attachmentAuthority{Author: attachmentAuthor{Kind: attachmentPerson, ID: "allowed"},
			MayAct: attachmentYes, TrustedChat: attachmentNo},
		FileIDs: []string{"file"},
	}
}

func TestAttachmentAdmissionAuthorFacts(t *testing.T) {
	tests := []struct {
		name   string
		change func(*attachmentSource)
		reason attachmentExclusion
	}{
		{"current permitted", func(s *attachmentSource) {}, ""},
		{"reply uses its author", func(s *attachmentSource) {
			s.Kind = attachmentReply
			s.Authority.Author.ID = "reply-guest"
			s.Authority.MayAct = attachmentNo
		}, attachmentNotAllowed},
		{"history uses its author", func(s *attachmentSource) {
			s.Kind = attachmentHistory
			s.Authority.Author.ID = "history-guest"
			s.Authority.MayAct = attachmentNo
		}, attachmentNotAllowed},
		{"trusted person", func(s *attachmentSource) {
			s.Authority.MayAct, s.Authority.TrustedChat = attachmentNo, attachmentYes
		}, ""},
		{"bot with same permitted person ID", func(s *attachmentSource) {
			s.Authority.Author.Kind = attachmentBot
			s.Authority.MayAct = attachmentNo
		}, attachmentNotAllowed},
		{"webhook with same permitted person ID", func(s *attachmentSource) {
			s.Authority.Author.Kind = attachmentWebhook
			s.Authority.MayAct = attachmentNo
		}, attachmentNotAllowed},
		{"explicitly trusted bot", func(s *attachmentSource) {
			s.Authority.Author.Kind = attachmentBot
			s.Authority.MayAct, s.Authority.TrustedChat = attachmentNo, attachmentYes
		}, ""},
		{"explicitly trusted webhook", func(s *attachmentSource) {
			s.Authority.Author.Kind = attachmentWebhook
			s.Authority.MayAct, s.Authority.TrustedChat = attachmentNo, attachmentYes
		}, ""},
		{"bot cannot have human may-act", func(s *attachmentSource) {
			s.Authority.Author.Kind = attachmentBot
		}, attachmentUnknownTrust},
		{"unknown forward author", func(s *attachmentSource) {
			s.Kind, s.ID.ForwardNumber = attachmentForward, 1
			s.Authority.Author.ID = ""
		}, attachmentUnknownAuthor},
		{"independently authenticated forward author", func(s *attachmentSource) {
			s.Kind, s.ID.ForwardNumber = attachmentForward, 1
		}, ""},
		{"missing actual author", func(s *attachmentSource) { s.Authority.Author.ID = "" }, attachmentUnknownAuthor},
		{"omitted author kind", func(s *attachmentSource) { s.Authority.Author.Kind = attachmentAuthorUnknown }, attachmentUnknownAuthor},
		{"unknown author kind", func(s *attachmentSource) { s.Authority.Author.Kind = 99 }, attachmentUnknownAuthor},
		{"missing may-act despite trust", func(s *attachmentSource) {
			s.Authority.MayAct, s.Authority.TrustedChat = attachmentUnknown, attachmentYes
		}, attachmentUnknownTrust},
		{"missing trust despite may-act", func(s *attachmentSource) { s.Authority.TrustedChat = attachmentUnknown }, attachmentUnknownTrust},
		{"invalid trust", func(s *attachmentSource) { s.Authority.TrustedChat = 99 }, attachmentUnknownTrust},
		{"missing client", func(s *attachmentSource) { s.ID.Client = "" }, attachmentInvalidSource},
		{"missing account", func(s *attachmentSource) { s.ID.Account = "" }, attachmentInvalidSource},
		{"missing channel", func(s *attachmentSource) { s.ID.Message.Conv.Channel = "" }, attachmentInvalidSource},
		{"missing message", func(s *attachmentSource) { s.ID.Message.ID = "" }, attachmentInvalidSource},
		{"unknown source kind", func(s *attachmentSource) { s.Kind = 99 }, attachmentInvalidSource},
		{"direct with snapshot index", func(s *attachmentSource) { s.ID.ForwardNumber = 1 }, attachmentInvalidSource},
		{"negative snapshot number", func(s *attachmentSource) { s.Kind, s.ID.ForwardNumber = attachmentForward, -1 }, attachmentInvalidSource},
		{"forward without snapshot index", func(s *attachmentSource) { s.Kind = attachmentForward }, attachmentInvalidSource},
		{"missing file", func(s *attachmentSource) { s.FileIDs = []string{""} }, attachmentMissingFile},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := admittedAttachmentSource()
			tt.change(&s)
			got := planAttachmentAdmission([]attachmentSource{s})
			want := []attachmentAdmission{{SourceIndex: 0, FileIndex: 0, Reason: tt.reason, RequiresOutsideMark: tt.reason == ""}}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestAttachmentAdmissionForwarderDoesNotAuthorizeOriginal(t *testing.T) {
	current := admittedAttachmentSource()
	forward := current
	forward.Kind, forward.ID.ForwardNumber = attachmentForward, 1
	forward.Authority = attachmentAuthority{}
	reply := current
	reply.ID.Message.ID, reply.Kind = "reply", attachmentReply
	reply.Authority.Author.ID, reply.Authority.MayAct = "guest", attachmentNo
	got := planAttachmentAdmission([]attachmentSource{current, reply, forward})
	want := []attachmentAdmission{
		{SourceIndex: 0, RequiresOutsideMark: true},
		{SourceIndex: 1, Reason: attachmentNotAllowed},
		{SourceIndex: 2, Reason: attachmentUnknownAuthor},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestAttachmentAdmissionConflictsInvalidateEarlierFiles(t *testing.T) {
	for _, change := range []struct {
		name string
		edit func(*attachmentSource)
	}{
		{"author", func(s *attachmentSource) { s.Authority.Author.ID = "other" }},
		{"author kind", func(s *attachmentSource) { s.Authority.Author.Kind = attachmentWebhook }},
		{"may-act", func(s *attachmentSource) { s.Authority.MayAct = attachmentNo }},
		{"trusted", func(s *attachmentSource) { s.Authority.TrustedChat = attachmentYes }},
		{"unknown", func(s *attachmentSource) { s.Authority.TrustedChat = attachmentUnknown }},
	} {
		t.Run(change.name, func(t *testing.T) {
			first := admittedAttachmentSource()
			last := first
			last.Kind, last.FileIDs = attachmentHistory, []string{"other-file"}
			change.edit(&last)
			for _, input := range [][]attachmentSource{{first, last}, {last, first}} {
				got := planAttachmentAdmission(input)
				if len(got) != 2 || got[0].Reason != attachmentConflict || got[1].Reason != attachmentConflict ||
					got[0].RequiresOutsideMark || got[1].RequiresOutsideMark {
					t.Fatalf("conflicting source eligible: %+v", got)
				}
			}
		})
	}
}

func TestAttachmentAdmissionExactDedupOrderAndReplay(t *testing.T) {
	first := admittedAttachmentSource()
	first.FileIDs = []string{"file", "second", "file"}
	reply := first
	reply.Kind, reply.FileIDs = attachmentReply, []string{"second", "third"}
	history := reply
	history.Kind = attachmentHistory
	got := planAttachmentAdmission([]attachmentSource{first, reply, history})
	want := []attachmentAdmission{
		{SourceIndex: 0, FileIndex: 0, RequiresOutsideMark: true},
		{SourceIndex: 0, FileIndex: 1, RequiresOutsideMark: true},
		{SourceIndex: 0, FileIndex: 2, Reason: attachmentDuplicate},
		{SourceIndex: 1, FileIndex: 0, Reason: attachmentDuplicate},
		{SourceIndex: 1, FileIndex: 1, RequiresOutsideMark: true},
		{SourceIndex: 2, FileIndex: 0, Reason: attachmentDuplicate},
		{SourceIndex: 2, FileIndex: 1, Reason: attachmentDuplicate},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	// The caller retains identities across retries; no hidden global replay state.
	if again := planAttachmentAdmission([]attachmentSource{first, reply, history}); !reflect.DeepEqual(again, got) {
		t.Fatalf("nondeterministic replay: %+v", again)
	}
	if len(first.FileIDs) != 3 || first.FileIDs[2] != "file" || reply.FileIDs[1] != "third" {
		t.Fatal("input mutated")
	}
}

func TestAttachmentAdmissionCrossSourceCollisions(t *testing.T) {
	for _, tt := range []struct {
		name string
		edit func(*attachmentSource)
	}{
		{"client", func(s *attachmentSource) { s.ID.Client = "other" }},
		{"account", func(s *attachmentSource) { s.ID.Account = "other" }},
		{"channel", func(s *attachmentSource) { s.ID.Message.Conv.Channel = "other" }},
		{"thread", func(s *attachmentSource) { s.ID.Message.Conv.Thread = "other" }},
		{"message", func(s *attachmentSource) { s.ID.Message.ID = "other" }},
		{"forward snapshot", func(s *attachmentSource) { s.Kind, s.ID.ForwardNumber = attachmentForward, 1 }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			first := admittedAttachmentSource()
			other := first
			tt.edit(&other)
			got := planAttachmentAdmission([]attachmentSource{first, other})
			if len(got) != 2 || got[0].Reason != "" || got[1].Reason != "" || !got[0].RequiresOutsideMark || !got[1].RequiresOutsideMark {
				t.Fatalf("distinct identity collided: %+v", got)
			}
		})
	}
	a := admittedAttachmentSource()
	a.Kind, a.ID.ForwardNumber = attachmentForward, 1
	b := a
	b.ID.ForwardNumber = 2
	if got := planAttachmentAdmission([]attachmentSource{a, b}); got[0].Reason != "" || got[1].Reason != "" {
		t.Fatalf("distinct snapshots collided: %+v", got)
	}
}

func TestAttachmentAdmissionEmpty(t *testing.T) {
	if got := planAttachmentAdmission(nil); len(got) != 0 {
		t.Fatal(got)
	}
	s := admittedAttachmentSource()
	s.FileIDs = nil
	if got := planAttachmentAdmission([]attachmentSource{s}); len(got) != 0 {
		t.Fatal(got)
	}
}
