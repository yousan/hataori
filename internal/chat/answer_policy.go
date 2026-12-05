package chat

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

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

// questionReply identifies one posted occurrence. Only a still-open occurrence
// grants admission as an answer; historical replies may instead be ordinary
// input when the message independently satisfies the scope policy.
type questionReply struct {
	request  control.RequestID
	position int64
	open     bool
	bound    bool
}

func (f *FrontEnd) repliedQuestion(ctx context.Context, in surface.Inbound, id control.ThreadID) (questionReply, error) {
	var found questionReply
	if in.ReplyTo == nil || in.ReplyTo.Conv != in.Ref.Conv {
		return found, nil
	}
	err := f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT json_extract(e.data,'$.request'),e.pos,
 EXISTS(SELECT 1 FROM requests r WHERE r.handle=json_extract(e.data,'$.request')
 AND r.state='open' AND r.approval=0 AND e.pos=(SELECT max(latest.pos) FROM events latest
 WHERE latest.thread_id=e.thread_id AND latest.kind='request'
 AND json_extract(latest.data,'$.request')=r.handle)) FROM chat_outbox o
 JOIN events e ON e.pos=o.event
 WHERE o.client=? AND o.channel=? AND o.thread=? AND o.ref=? AND o.state='sent'
 AND e.kind='request' AND e.thread_id=? AND coalesce(json_extract(e.data,'$.approval'),0)=0 LIMIT 1`, f.Name, in.Ref.Conv.Channel, in.Ref.Conv.Thread, in.ReplyTo.ID, int64(id)).Scan(&found.request, &found.position, &found.open)
	if errors.Is(err, sql.ErrNoRows) {
		return questionReply{}, nil
	}
	if err != nil || found.open {
		return found, err
	}
	// A previously bound answer stays an answer on redelivery, even after it
	// ended or its rejected sender reservation was replaced by another reply.
	err = f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT
 EXISTS(SELECT 1 FROM chat_notices WHERE client=? AND channel=? AND message=?)
 OR EXISTS(SELECT 1 FROM chat_senders WHERE client=? AND key=? AND channel=? AND thread=? AND message=?)`,
		f.Name, in.Ref.Conv.Channel, questionInputKey(in), f.Name,
		fmt.Sprintf("answer:%s:question:%d", found.request, found.position),
		in.Ref.Conv.Channel, in.Ref.Conv.Thread, in.Ref.ID).Scan(&found.bound)
	return found, err
}

func questionInputKey(in surface.Inbound) string {
	return "question-input:" + in.Ref.Conv.Thread + "\x00" + in.Ref.ID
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
