package chat

import (
	"context"

	"github.com/yousan/hataori/internal/surface"
)

// A ref is provenance, not authorization. Check the live caller before saving
// it, then let handle recheck all authority and privacy at delivery time.
func (f *FrontEnd) recordLiveCall(ctx context.Context, in surface.Inbound) error {
	conv := in.Ref.Conv
	sc, ok := f.Scopes[conv.Channel]
	if !in.Call || in.RejectedCall || in.Service || in.Author.Kind != surface.Person || conv.Thread == "" ||
		!ok || !sc.Enabled || !sc.Conversations || f.Converse == nil || f.CheckCall == nil {
		return nil
	}
	if _, order := parseTrigger(f.Trigger, stripOwnMentions(in)); order {
		return nil
	}
	if err := f.CheckCall(conv.Channel, f.from(in.Author)); err != nil {
		return nil
	}
	s := f.inboundState()
	s.mu.Lock()
	s.unwritten[in.Ref] = in.Time.UnixMilli()
	s.mu.Unlock()
	return f.flushLiveCalls(ctx, conv)
}

// A handled or refused call no longer needs retry. All errors retain its ref;
// the durable row was written before entering any external privacy lookup.
func (f *FrontEnd) handlePrivacyRetry(ctx context.Context, in surface.Inbound) error {
	if err := f.handle(in); err != nil {
		return err
	}
	return f.clearPrivacyRetry(ctx, in.Ref)
}

func (f *FrontEnd) clearPrivacyRetry(ctx context.Context, ref surface.MessageRef) error {
	_, err := f.Outbox.Store.DB.ExecContext(ctx, `DELETE FROM chat_call_retries WHERE client=? AND channel=? AND thread=? AND message=?`,
		f.Name, ref.Conv.Channel, ref.Conv.Thread, ref.ID)
	return err
}

// A failed first write must not turn a known live call into old history when
// storage recovers in this process. No catch-up can move past an unsaved ref.
func (f *FrontEnd) flushLiveCalls(ctx context.Context, conv surface.Conversation) error {
	s := f.inboundState()
	s.mu.Lock()
	refs := map[surface.MessageRef]int64{}
	for ref, at := range s.unwritten {
		if ref.Conv == conv {
			refs[ref] = at
		}
	}
	s.mu.Unlock()
	for ref, at := range refs {
		if _, err := f.Outbox.Store.DB.ExecContext(ctx, `INSERT INTO chat_call_retries(client,channel,thread,message,at) VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING`,
			f.Name, conv.Channel, conv.Thread, ref.ID, at); err != nil {
			return err
		}
		s.mu.Lock()
		delete(s.unwritten, ref)
		s.mu.Unlock()
	}
	return nil
}
