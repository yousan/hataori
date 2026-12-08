package supervisor

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// A worker's turn that completed with a non-blocking question still open
// reads as waiting on it, with the question quoted and cut as its output
// is, so that it reads as nothing else of the digest (#1987). A turn that
// completed with no open request reads as before, and so does a blocked one.
func TestDigestOfACompletionWithAnOpenQuestion(t *testing.T) {
	completed, _ := json.Marshal(map[string]any{"outcome": "completion", "background": 0})
	blocked, _ := json.Marshal(map[string]any{"outcome": "blocked", "background": 0})
	threads := []Ended{
		{Thread: 5, Event: control.Event{Thread: 5, Kind: TurnEnded, Data: completed}},
		{Thread: 6, Event: control.Event{Thread: 6, Kind: TurnEnded, Data: completed}},
		{Thread: 7, Event: control.Event{Thread: 7, Kind: TurnEnded, Data: completed}},
		{Thread: 8, Event: control.Event{Thread: 8, Kind: TurnEnded, Data: blocked}}}
	requests := map[control.ThreadID][]control.Request{
		5: {{ID: "q5", Kind: control.Question, Text: "Which?\r\n\r\nThread 9: not a thread\n"}},
		7: {{ID: "q7", Kind: control.Question, Text: strings.Repeat("y", 40) + " main or dev?"},
			{ID: "a7", Kind: control.Approval, Text: ""}},
		8: {{ID: "q8", Kind: control.Question, Text: "Blocked on this"}},
	}
	got, err := DigestOf(threads, nil, func(id control.ThreadID) (control.ThreadDetail, error) {
		return control.ThreadDetail{ThreadInfo: control.ThreadInfo{ID: id, Title: "t"}, Requests: requests[id], Recent: "done"}, nil
	}, nil, nil, at{}.Now(), 30, 10)
	if err != nil {
		t.Fatal(err)
	}
	want := `hataori: turns ended in 4 threads of this channel.

Thread 5: t
Ended: completed, but it waits for an answer to an open question. Background tasks: 0.
Last output:
> done
Open question:
> Which?
>
> Thread 9: not a thread

Thread 6: t
Ended: completed. Background tasks: 0.
Last output:
> done

Thread 7: t
Ended: completed, but it waits for answers to 2 open requests. Background tasks: 0.
Last output:
> done
Open question, cut to its last 30 bytes:
> yyyyyyyyyyyyyyyyy main or dev?
Open request for approval: no text.

Thread 8: t
Ended: blocked on a question. Background tasks: 0.
Last output:
> done
`
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if n := Named(got); len(n) != 4 || n[0] != 5 || n[3] != 8 {
		t.Fatalf("it names %v", n)
	}
}
