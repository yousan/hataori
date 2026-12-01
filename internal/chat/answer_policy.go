package chat

import (
	"context"
	"database/sql"
	"errors"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
)

// AnswerPolicy is the scope's startup policy, including when its links are
// shown by another client. A missing entry preserves the original defaults.
type AnswerPolicy struct {
	RequireMention             bool
	RequireMentionInThreads    bool
	RequireMentionInOwnThreads bool
	IgnoreOtherMentions        bool
	PrivateThreads             bool
}

func (f *FrontEnd) answerPolicy(scope string) AnswerPolicy {
	if p, ok := f.AnswerPolicies[scope]; ok {
		return p
	}
	return AnswerPolicy{RequireMention: true, RequireMentionInThreads: true, IgnoreOtherMentions: true}
}

// accepts answers only routing, never the person's authority. The core still
// authorizes every input, including a plain message that opens a conversation.
func (p AnswerPolicy) accepts(in surface.Inbound, own, opened, questionReply bool) bool {
	if in.OthersOnly && !own && p.IgnoreOtherMentions && !questionReply {
		return false
	}
	need := p.RequireMention
	if own || opened {
		need = p.RequireMentionInOwnThreads
	} else if in.Ref.Conv.Thread != "" {
		need = p.RequireMentionInThreads
	}
	return in.Call || questionReply || !need
}

// repliedQuestion trusts only our durable sent-message identity, the same
// conversation and the currently open ordinary question. A reply to another
// bot post, an old question or an approval does not bypass mention policy.
func (f *FrontEnd) repliedQuestion(ctx context.Context, in surface.Inbound, id control.ThreadID) (control.RequestID, error) {
	if in.ReplyTo == nil || in.ReplyTo.Conv != in.Ref.Conv {
		return "", nil
	}
	var found control.RequestID
	err := f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT r.handle FROM chat_outbox o
 JOIN events e ON e.pos=o.event JOIN requests r ON r.handle=json_extract(e.data,'$.request')
 JOIN sessions s ON s.id=r.session_id JOIN threads t ON t.id=s.thread_id
 WHERE o.client=? AND o.channel=? AND o.thread=? AND o.ref=? AND o.state='sent'
 AND e.kind='request' AND e.thread_id=? AND t.state='waiting' AND s.id=(SELECT max(id) FROM sessions WHERE thread_id=t.id)
 AND r.state='open' AND r.approval=0 LIMIT 1`, f.Name, in.Ref.Conv.Channel, in.Ref.Conv.Thread, in.ReplyTo.ID, int64(id)).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return found, err
}

// PrivateLink reports privacy, independently of whether the scope permits it.
func (f *FrontEnd) PrivateLink(ctx context.Context, l control.LinkRef) (bool, error) {
	if l.Client != f.Name || l.Thread == "" {
		return true, nil
	}
	p, ok := f.Driver.(surface.ThreadPrivacy)
	if !ok {
		return true, nil
	}
	return p.PrivateThread(ctx, surface.Conversation{Channel: l.Channel, Thread: l.Thread})
}
