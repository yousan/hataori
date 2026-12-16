package supervisor

import (
	"context"
	"errors"

	"github.com/yousan/hataori/internal/surface"
)

// ResolveMessageReferenceRecords resolves a missing explicit reply and
// materializes the resulting plan from one snapshot that this operation owns.
// It copies the supplied input before any callback runs and copies the fact
// Read returns before planning, so neither the caller nor a callback can later
// substitute another body, forward or attribution: the records come from the
// exact facts that produced the plan, and MaterializeMessageReferences still
// replans to bind them.
//
// Reads follow ResolveMessageReferences: at most one exact authorized read of
// the trigger's reply, none when Recent or Reply already supplies it. Files,
// previews, URLs, forwards and the fetched message's own reply are never read.
// Any authorization or read failure, cancellation or mismatched source returns
// no records. Records are not quoted, trusted or delivered; the parent's trust,
// quoting and mark gates still apply.
func ResolveMessageReferenceRecords(ctx context.Context, in ReferenceInput, resolver ReferenceResolver) ([]ReferenceRecord, error) {
	snapshot := cloneReferenceInput(in)
	var fetched *ReferenceFact
	read := resolver.Read
	if read != nil {
		resolver.Read = func(ctx context.Context, ref surface.MessageRef) (ReferenceFact, error) {
			if fetched != nil {
				return ReferenceFact{}, errors.New("reference records: repeated read")
			}
			fact, err := read(ctx, ref)
			if err != nil {
				return ReferenceFact{}, err
			}
			// Bind the fetched source to the exact reference that was
			// authorized and requested before it can enter the snapshot.
			if fact.Ref != ref || snapshot.Trigger.ReplyTo == nil || ref != *snapshot.Trigger.ReplyTo {
				return ReferenceFact{}, errReferenceRecordSource
			}
			owned := cloneReferenceFact(fact)
			fetched = &owned
			return owned, nil
		}
	}
	plan, err := ResolveMessageReferences(ctx, snapshot, resolver)
	if err != nil {
		return nil, err
	}
	if fetched != nil {
		snapshot.Reply = fetched
	}
	return MaterializeMessageReferences(plan, snapshot)
}

var errReferenceRecordSource = errors.New("reference records: read source does not match the authorized reply")

func cloneReferenceInput(in ReferenceInput) ReferenceInput {
	out := ReferenceInput{Trigger: cloneHistoryMessage(in.Trigger)}
	if in.Recent != nil {
		out.Recent = make([]ReferenceFact, len(in.Recent))
		for i, f := range in.Recent {
			out.Recent[i] = cloneReferenceFact(f)
		}
	}
	if in.Reply != nil {
		f := cloneReferenceFact(*in.Reply)
		out.Reply = &f
	}
	return out
}

func cloneReferenceFact(f ReferenceFact) ReferenceFact {
	if f.Message != nil {
		m := cloneHistoryMessage(*f.Message)
		f.Message = &m
	}
	return f
}

func cloneHistoryMessage(m surface.HistoryMessage) surface.HistoryMessage {
	if m.ReplyTo != nil {
		ref := *m.ReplyTo
		m.ReplyTo = &ref
	}
	if m.Forwarded != nil {
		forwarded := make([]surface.ForwardedMessage, len(m.Forwarded))
		for i, f := range m.Forwarded {
			f.Files = cloneRemoteFiles(f.Files)
			forwarded[i] = f
		}
		m.Forwarded = forwarded
	}
	m.Files = cloneRemoteFiles(m.Files)
	return m
}

// cloneRemoteFiles keeps nil and empty distinct, so the planner's equality
// checks see the same facts as in the caller's input.
func cloneRemoteFiles(files []surface.RemoteFile) []surface.RemoteFile {
	if files == nil {
		return nil
	}
	return append(make([]surface.RemoteFile, 0, len(files)), files...)
}
