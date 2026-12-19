package supervisor

import "github.com/yousan/hataori/internal/surface"

// attachmentKnowledge is an authenticated caller-supplied fact. Unknown and
// unrecognized values never grant admission, even alongside a positive fact.
type attachmentKnowledge uint8

const (
	attachmentUnknown attachmentKnowledge = iota
	attachmentNo
	attachmentYes
)

type attachmentSourceKind uint8

const (
	attachmentCurrent attachmentSourceKind = iota + 1
	attachmentReply
	attachmentHistory
	attachmentForward
)

// attachmentSourceID is canonical within a driver/account. Current, replied-to
// and history views of the same message have the same identity. A forward is a
// separate snapshot of its containing message, never its forwarder's own file.
// Direct messages use ForwardNumber=0; forwards use a one-based snapshot number.
// A missing snapshot number therefore never identifies the first forward.
// All identifiers are opaque and compared exactly, without concatenation.
type attachmentSourceID struct {
	Client        string
	Account       string
	Message       surface.MessageRef
	ForwardNumber int
}

// Do not reuse surface.AuthorKind here: its zero value means Person, which
// would turn an omitted author-kind fact into an authenticated person.
type attachmentAuthorKind uint8

const (
	attachmentAuthorUnknown attachmentAuthorKind = iota
	attachmentPerson
	attachmentBot
	attachmentWebhook
)

type attachmentAuthor struct {
	Kind attachmentAuthorKind
	ID   string
}

type attachmentAuthority struct {
	Author      attachmentAuthor
	MayAct      attachmentKnowledge
	TrustedChat attachmentKnowledge
}

// attachmentSource contains normalized facts, not service payloads. Authority
// describes the actual author of THIS source. In particular a forward's author
// must be independently established; a permitted forwarder supplies no fact
// about it. Shipped authorless forward snapshots therefore remain ineligible.
// MayAct/TrustedChat are resolved for this scope and exact client/account/author,
// including author kind (a webhook ID is not a person's ID). This planner cannot
// authenticate facts or resolve policy. FileIDs are stable service file IDs,
// never names, URLs or slice positions invented as a substitute for identity.
type attachmentSource struct {
	ID        attachmentSourceID
	Kind      attachmentSourceKind
	Authority attachmentAuthority
	FileIDs   []string
}

type attachmentExclusion string

const (
	attachmentInvalidSource attachmentExclusion = "missing or invalid source identity"
	attachmentUnknownAuthor attachmentExclusion = "missing or invalid actual author"
	attachmentUnknownTrust  attachmentExclusion = "missing or invalid authority facts"
	attachmentConflict      attachmentExclusion = "conflicting source authority facts"
	attachmentNotAllowed    attachmentExclusion = "actual author is not allowed or trusted"
	attachmentMissingFile   attachmentExclusion = "missing file identity"
	attachmentDuplicate     attachmentExclusion = "duplicate source/message/file identity"
)

// attachmentAdmission represents exactly one supplied file, including excluded
// ones. Indices locate the original input without retaining any service URL.
// Empty Reason means fetch-eligible ONLY: RequiresOutsideMark obliges the future
// caller to durably mark before delivery, even for a permitted person's file.
type attachmentAdmission struct {
	SourceIndex         int
	FileIndex           int
	Reason              attachmentExclusion
	RequiresOutsideMark bool
}

// planAttachmentAdmission is a pure, unwired planner, not a fetch or delivery
// authorization endpoint. It checks all repeated source facts before admitting
// anything, so a later contradiction also excludes earlier files. Exact repeats
// are excluded in caller order. Deduplication lasts only for this supplied
// batch. A future caller combining retained and new sources must consume only
// results for new input indices; earlier admissions are not durable receipts.
// Cross-call/restart fetch and delivery idempotency belong to parent integration.
// No service lookup, mark persistence, storage, network or input wiring occurs.
func planAttachmentAdmission(sources []attachmentSource) []attachmentAdmission {
	facts := make(map[attachmentSourceID]attachmentAuthority)
	conflicts := make(map[attachmentSourceID]bool)
	for _, source := range sources {
		if prior, ok := facts[source.ID]; ok && prior != source.Authority {
			conflicts[source.ID] = true
		}
		facts[source.ID] = source.Authority
	}
	type fileIdentity struct {
		Source attachmentSourceID
		File   string
	}
	seen := make(map[fileIdentity]bool)
	var out []attachmentAdmission
	for si, source := range sources {
		reason := source.exclusion()
		if conflicts[source.ID] {
			reason = attachmentConflict
		}
		for fi, file := range source.FileIDs {
			entry := attachmentAdmission{SourceIndex: si, FileIndex: fi, Reason: reason}
			if entry.Reason == "" {
				id := fileIdentity{Source: source.ID, File: file}
				switch {
				case file == "":
					entry.Reason = attachmentMissingFile
				case seen[id]:
					entry.Reason = attachmentDuplicate
				default:
					seen[id] = true
					entry.RequiresOutsideMark = true
				}
			}
			out = append(out, entry)
		}
	}
	return out
}

func (s attachmentSource) exclusion() attachmentExclusion {
	if s.ID.Client == "" || s.ID.Account == "" || s.ID.Message.Conv.Channel == "" || s.ID.Message.ID == "" {
		return attachmentInvalidSource
	}
	switch s.Kind {
	case attachmentCurrent, attachmentReply, attachmentHistory:
		if s.ID.ForwardNumber != 0 {
			return attachmentInvalidSource
		}
	case attachmentForward:
		if s.ID.ForwardNumber <= 0 {
			return attachmentInvalidSource
		}
	default:
		return attachmentInvalidSource
	}
	a := s.Authority
	if a.Author.ID == "" || (a.Author.Kind != attachmentPerson && a.Author.Kind != attachmentBot && a.Author.Kind != attachmentWebhook) {
		return attachmentUnknownAuthor
	}
	known := func(f attachmentKnowledge) bool { return f == attachmentNo || f == attachmentYes }
	if !known(a.MayAct) || !known(a.TrustedChat) || (a.Author.Kind != attachmentPerson && a.MayAct == attachmentYes) {
		return attachmentUnknownTrust
	}
	if a.MayAct != attachmentYes && a.TrustedChat != attachmentYes {
		return attachmentNotAllowed
	}
	return ""
}
