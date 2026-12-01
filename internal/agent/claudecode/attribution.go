package claudecode

import (
	"maps"
	"time"

	"github.com/yousan/hataori/internal/agent"
)

// The journal restores this independently of paste/hold state. A zero
// binding is provisional: its native start was decoded in this batch but
// the machine has not allocated (or confirmed) its turn yet.
func (c *codec) TurnAttribution() agent.TurnAttribution {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := c.attribution
	a.Turns = maps.Clone(a.Turns)
	return a
}

func (c *codec) RestoreTurnAttribution(a agent.TurnAttribution) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a.Turns = maps.Clone(a.Turns)
	if a.Turns == nil {
		a.Turns = map[string]int64{}
	}
	c.attribution, c.attributed = a, true
}

func (c *codec) stalePrompt(prompt string) bool {
	if !c.attributed {
		// Standalone parsing and pre-contract warm replay may lack start
		// hooks. The last observed start alone cannot establish staleness.
		return false
	}
	// Taking in a running window can miss its start hook. Preserve its
	// output only while there is no caller turn or previously observed
	// native lifecycle; its unresolved completion still fails at Machine.
	if c.spec.TakenIn && c.attribution.Current == 0 && !c.attribution.Waiting && c.attribution.Native == "" && len(c.attribution.Turns) == 0 {
		return false
	}
	// A restored question is an explicit continuation boundary even if
	// its older machine binding is unavailable. Withdrawal establishes a
	// fresh segment before its end; an Answer is bound by the runner.
	if prompt != "" && prompt == c.attribution.Native && c.attribution.Waiting && c.attribution.Current == 0 {
		return false
	}
	if turn, known := c.attribution.Turns[prompt]; known && prompt == c.attribution.Native {
		if turn == 0 || (c.attribution.Waiting && c.attribution.Current == 0) {
			return false // newly observed start, or the exact waiting segment
		}
	}
	if prompt != "" && c.runningPrompt != "" && prompt != c.runningPrompt {
		return true
	}
	if prompt == "" {
		prompt = c.attribution.Native
	}
	turn, known := c.attribution.Turns[prompt]
	return !known || (turn != 0 && turn != c.attribution.Current)
}

func (c *codec) nativeStarted(prompt string) {
	if prompt == "" {
		return
	}
	if c.attribution.Turns == nil {
		c.attribution.Turns = map[string]int64{}
	}
	c.attribution.Native = prompt
	c.attribution.Turns[prompt] = 0
	c.attribution.Waiting = false
}

func (c *codec) staleText(t *turnText) bool {
	for prompt, candidate := range c.turns {
		if candidate == t {
			return c.stalePrompt(prompt)
		}
	}
	return c.attributed
}

// A native end can be certain even when its machine ownership is unknown.
// Settle only the exact running native lifecycle, without publishing turn
// effects or changing attribution. Existing delivery gates still decide
// whether a queued input can be written.
func (c *codec) rejectCompletion(prompt string) Actions {
	if t := c.turns[prompt]; t != nil {
		t.held, t.pending, t.ended = "", nil, true
	}
	if !c.running || prompt == "" || prompt != c.runningPrompt {
		return Actions{}
	}
	c.running = false
	if c.sent != nil {
		c.sent.at, c.sent.since, c.sent.pressed, c.sent.owed = time.Time{}, time.Time{}, false, false
	}
	return c.flush()
}
