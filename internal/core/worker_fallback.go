package core

import "github.com/yousan/hataori/internal/control"

// This file is the decision of #2144: whether a worker thread whose turn
// just ended moves to its scope's fallback agent. It is a pure function over
// values the caller supplies; nothing here reads the config or the store,
// records an event, starts a session or posts. WorkerFallbacks
// (worker_fallback_move.go) acts on it.

// workerFallbackInput is what the caller established about one ended turn of
// a thread and the thread's scope.
//
// Outcome and Reason are the turn_ended event's. Kind and Confined are the
// thread's, as its record has them. Agent is the adapter the thread's current
// session runs on; FallbackAgent the adapter of the scope's fallback, empty
// when none is configured. Moved says the thread has already moved to a
// fallback once.
type workerFallbackInput struct {
	Outcome       string
	Reason        string
	Kind          control.ThreadKind
	Confined      bool
	Agent         string
	FallbackAgent string
	Moved         bool
}

// workerFallbackHold says why a thread does not move; workerFallbackMove
// means it does.
type workerFallbackHold string

const (
	workerFallbackMove workerFallbackHold = ""
	// The turn did not end in failure.
	workerFallbackNotFailure workerFallbackHold = "not_failure"
	// The turn failed for a reason other than the usage limit.
	workerFallbackNotLimit workerFallbackHold = "not_limit"
	// The thread is not a worker: a supervisor's, a conversation, a lookup,
	// or any thread started confined.
	workerFallbackNotWorker workerFallbackHold = "not_worker"
	// The scope has no fallback.
	workerFallbackNoFallback workerFallbackHold = "no_fallback"
	// The thread already runs on the fallback's agent.
	workerFallbackSameAgent workerFallbackHold = "same_agent"
	// The thread has already moved once; it never moves twice.
	workerFallbackAlreadyMoved workerFallbackHold = "already_moved"
)

// decideWorkerFallback reports whether in's thread moves to its scope's
// fallback agent, and why not when it does not. It moves only a worker
// thread, only on a turn that failed with the reason limit, only when the
// scope has a fallback whose agent differs from the thread's, and at most
// once. A thread of unknown kind is not taken as a worker.
func decideWorkerFallback(in workerFallbackInput) (move bool, hold workerFallbackHold) {
	switch {
	case in.Outcome != "failure":
		return false, workerFallbackNotFailure
	case in.Reason != "limit":
		return false, workerFallbackNotLimit
	case in.Kind != control.KindOrdinary || in.Confined:
		return false, workerFallbackNotWorker
	case in.FallbackAgent == "":
		return false, workerFallbackNoFallback
	case in.FallbackAgent == in.Agent:
		return false, workerFallbackSameAgent
	case in.Moved:
		return false, workerFallbackAlreadyMoved
	}
	return true, workerFallbackMove
}
