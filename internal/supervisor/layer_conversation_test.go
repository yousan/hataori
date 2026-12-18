package supervisor

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/runner"
)

// Hataori's layer says what a conversation is, where its reminders and
// requests come back, and what is the own thread's only, as the merged
// runtime has it (#880, #2908). Each point's sentence is asserted on its
// own, so removing one fails the test.
func TestLayerSaysWhatAConversationIs(t *testing.T) {
	for _, c := range []struct{ point, want string }{
		{"a conversation beside others",
			"This session may be a conversation beside others."},
		{"which thread is the own thread",
			"The own thread is the channel's one supervisor thread: a wake that no conversation takes comes there."},
		{"what a conversation is",
			"A conversation is another chat thread of the channel where a person called you, with a session of its own."},
		{"one text for both kinds",
			"All are given this same text."},
		// TestConversationReminderWakesItsConversation
		{"reminder destination and fallback",
			"A reminder wakes the thread that set it; when that thread is closed, failed or gone, it wakes the own thread instead."},
		// TestCancelOnlyOwnReminders
		{"own-only cancel",
			"A session cancels only the reminders that wake its thread, so the own thread also those of a closed, failed or gone conversation."},
		// OpenReminders, projectOpenReminders
		{"others by number and time alone",
			"A wake lists the open reminders that wake its thread, with their notes, and the other threads' by number and time alone."},
		// TestReminderCapOfTheScope
		{"the half cap for conversations",
			"The conversations together hold at most half of `reminders_max` open reminders; one more is refused."},
		// TestDecisionsComeBackToTheirConversation
		{"request outcomes return to their thread",
			"The outcome of a proposal or an interrupt request comes back to the thread that made it; when that thread is a conversation that is closed, failed or gone, to the own thread."},
		// TestNoticesGoToTheOwnThread, TestLoopGuardCountsInTheOwnThread,
		// TestAnsweredIsTheOwnThreads, TestStartedByIsTheOwnThread
		{"the own thread's only",
			"Only the own thread has these: a fresh conversation for each wake, the budget's and the loop guard's notices, the lines for wakes answered at the start of a person's message, and being named as the thread that started a worker, also one that a conversation started. A conversation is woken into its own exchange, and none of these is its."},
		// TestFilesOfATurn, TestFilesTurnEndWaitsForTheWrite
		{"decisions written before the turn ends",
			"Before a turn ends, write what you decided in it into `notes/`: the other conversations and the own thread's wakes know only what is there."},
		// TestFilesWritesThatDoNotFit, TestFilesPathsRefused, TestFileToolsRefuse
		{"a refused write changes nothing",
			"After any refused write, nothing changed, and the refusal says why."},
	} {
		if !strings.Contains(Layer, c.want) {
			t.Errorf("hataori's layer does not say %s: %s", c.point, c.want)
		}
	}
}

// The own thread and a conversation of one scope, launched from one
// directory, are given byte-identical instructions: one layer for both
// kinds (#880's check C1).
func TestOwnThreadAndConversationGetOneText(t *testing.T) {
	ctx := context.Background()
	var log bytes.Buffer
	s, _ := layerSessions(t, &log)
	beside(t, s.Core, control.Idle, control.Idle, control.Idle)
	sessionOf(t, s.Core, own, 50)
	sessionOf(t, s.Core, newer, 80)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("Answer in English.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	launch := func(session int64, thread control.ThreadID) string {
		t.Helper()
		c, err := s.Confine(ctx, runner.ConfinedLaunch{Scope: "c1", Thread: thread, Session: session, Dir: dir, StateDir: t.TempDir()})
		if err != nil {
			t.Fatalf("thread %d's launch: %v", thread, err)
		}
		return c.Instructions
	}
	ownText, conversation := launch(50, own), launch(80, newer)
	if !strings.HasPrefix(ownText, Layer) || !strings.Contains(ownText, "Answer in English.") {
		t.Fatalf("the own thread's instructions:\n%s", ownText)
	}
	if ownText != conversation {
		t.Fatalf("the own thread and a conversation are given different instructions:\nown:\n%s\nconversation:\n%s", ownText, conversation)
	}
}
