package chat

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

type questionSenderKey struct {
	store *store.Store
	key   string
}
type questionSenderLock struct {
	sync.Mutex
	users int
}

var questionSenders = struct {
	sync.Mutex
	locks map[questionSenderKey]*questionSenderLock
}{locks: make(map[questionSenderKey]*questionSenderLock)}

// All clients and display conversations share one reservation. Keep it locked until admission
// or hook refusal, so a concurrent reply cannot claim a still-running attempt.
func lockQuestionSender(k questionSenderKey) func() {
	questionSenders.Lock()
	l := questionSenders.locks[k]
	if l == nil {
		l = &questionSenderLock{}
		questionSenders.locks[k] = l
	}
	l.users++
	questionSenders.Unlock()
	l.Lock()
	return func() {
		l.Unlock()
		questionSenders.Lock()
		l.users--
		if l.users == 0 {
			delete(questionSenders.locks, k)
		}
		questionSenders.Unlock()
	}
}

func (f *FrontEnd) answerQuestionInput(ctx context.Context, answerer control.QuestionInputAnswerer, thread control.ThreadID, q questionReply, in surface.Inbound) error {
	receipt := fmt.Sprintf("%s:question:%d", q.request, q.position)
	key := "answer:" + receipt
	defer lockQuestionSender(questionSenderKey{f.Outbox.Store, key})()
	// Record before the turn event can be read. A durable turn or held receipt
	// owns its attribution permanently, including duplicates after recovery.
	// An abandoned pre-admission reservation may be replaced on the next attempt.
	reserved := false
	err := f.Outbox.Store.Update(ctx, func(tx *store.Tx) error {
		// Preserve the source-message identity used by textCommandOnce: a reply
		// already given as input cannot become a command when redelivered edited.
		// This matches Send's pre-admission rememberSender record, including refusals.
		if _, err := tx.ExecContext(ctx, `INSERT INTO chat_senders(client,key,lamp,channel,thread,message,ping) VALUES(?,?,'message',?,?,?,?) ON CONFLICT DO NOTHING`, f.Name, in.Ref.ID, in.Ref.Conv.Channel, in.Ref.Conv.Thread, in.Ref.ID, pingOf(in.Author)); err != nil {
			return err
		}
		var accepted bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM turns WHERE trigger=?)
 OR EXISTS(SELECT 1 FROM machine_held_actions WHERE thread_id=? AND kind='answer' AND key=?)`, key, int64(thread), receipt).Scan(&accepted); err != nil {
			return err
		}
		if accepted {
			return nil
		}
		// A refused or abandoned attempt in any client owns no accepted turn.
		// Clear the entire question's stale reservations atomically before this
		// attempt claims it; another client's event reader must find no sender.
		if _, err := tx.ExecContext(ctx, `DELETE FROM chat_senders WHERE key=?`, key); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO chat_senders(client,key,lamp,channel,thread,message,ping) VALUES(?,?,'message',?,?,?,?)`, f.Name, key, in.Ref.Conv.Channel, in.Ref.Conv.Thread, in.Ref.ID, pingOf(in.Author))
		reserved = err == nil
		return err
	})
	if err != nil {
		return err
	}
	l := control.LinkRef{Client: f.Name, Channel: in.Ref.Conv.Channel, Thread: in.Ref.Conv.Thread}
	err = answerer.AnswerInput(ctx, q.request, q.position, control.Input{Text: in.Text, Link: &l})
	if reserved && errors.Is(err, control.ErrStopped) {
		// ErrStopped is the pre-admission input-hook refusal. Never remove an
		// existing accepted/held sender when a duplicate attempt is refused.
		_, cleanup := f.Outbox.Store.DB.ExecContext(ctx, `DELETE FROM chat_senders WHERE client=? AND key=? AND channel=? AND thread=? AND message=?`, f.Name, key, in.Ref.Conv.Channel, in.Ref.Conv.Thread, in.Ref.ID)
		return errors.Join(err, cleanup)
	}
	return err
}
