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
	store       *store.Store
	client, key string
}
type questionSenderLock struct {
	sync.Mutex
	users int
}

var questionSenders = struct {
	sync.Mutex
	locks map[questionSenderKey]*questionSenderLock
}{locks: make(map[questionSenderKey]*questionSenderLock)}

// Display conversations share one reservation. Keep it locked until admission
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
	defer lockQuestionSender(questionSenderKey{f.Outbox.Store, f.Name, key})()
	// Record before the turn event can be read. A durable turn or held receipt
	// owns its attribution permanently, including duplicates after recovery.
	// An abandoned pre-admission reservation may be replaced on the next attempt.
	result, err := f.Outbox.Store.DB.ExecContext(ctx, `INSERT INTO chat_senders(client,key,lamp,channel,thread,message,ping)
 SELECT ?,?,'message',?,?,?,? WHERE NOT EXISTS(SELECT 1 FROM turns WHERE trigger=?)
 AND NOT EXISTS(SELECT 1 FROM machine_held_actions WHERE thread_id=? AND kind='answer' AND key=?)
 ON CONFLICT(client,key) DO UPDATE SET lamp=excluded.lamp,channel=excluded.channel,thread=excluded.thread,message=excluded.message,ping=excluded.ping`,
		f.Name, key, in.Ref.Conv.Channel, in.Ref.Conv.Thread, in.Ref.ID, pingOf(in.Author), key, int64(thread), receipt)
	if err != nil {
		return err
	}
	reserved, err := result.RowsAffected()
	if err != nil {
		return err
	}
	l := control.LinkRef{Client: f.Name, Channel: in.Ref.Conv.Channel, Thread: in.Ref.Conv.Thread}
	err = answerer.AnswerInput(ctx, q.request, q.position, control.Input{Text: in.Text, Link: &l})
	if reserved != 0 && errors.Is(err, control.ErrStopped) {
		// ErrStopped is the pre-admission input-hook refusal. Never remove an
		// existing accepted/held sender when a duplicate attempt is refused.
		_, cleanup := f.Outbox.Store.DB.ExecContext(ctx, `DELETE FROM chat_senders WHERE client=? AND key=? AND channel=? AND thread=? AND message=?`, f.Name, key, in.Ref.Conv.Channel, in.Ref.Conv.Thread, in.Ref.ID)
		return errors.Join(err, cleanup)
	}
	return err
}
