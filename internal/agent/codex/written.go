package codex

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/yousan/hataori/internal/agent"
)

type writtenSteer struct {
	input             agent.Input
	request           int
	thread, turn      string
	accepted, refused bool
	conflict          bool
}

func (c *codec) writtenSteerCommand(in agent.Input) (*writtenSteer, error) {
	var m struct {
		ID     int    `json:"id"`
		Method string `json:"method"`
		Params struct {
			Thread string `json:"threadId"`
			Turn   string `json:"expectedTurnId"`
			Input  []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"input"`
		} `json:"params"`
	}
	if !in.Written || in.IdleOnly || in.Earlier || in.ID == "" || len(in.Command) != 1 ||
		json.Unmarshal(in.Command[0], &m) != nil || m.ID <= 0 || m.Method != "turn/steer" || m.Params.Thread == "" || m.Params.Turn == "" ||
		len(m.Params.Input) != 1 || m.Params.Input[0].Type != "text" || m.Params.Input[0].Text != c.inputText(in.Text) {
		return nil, errors.New("codex: invalid written steer correlation")
	}
	in.Command = [][]byte{append([]byte(nil), in.Command[0]...)}
	return &writtenSteer{input: in, request: m.ID, thread: m.Params.Thread, turn: m.Params.Turn}, nil
}

// PrepareWrittenInputs pins only still-pending request identities. Unlike the
// general bounded response cache, their outcomes cannot be evicted by unrelated
// output. No request is submitted or input acknowledged during retained replay.
func (c *codec) PrepareWrittenInputs(ins []agent.Input) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	prepared := map[int]*writtenSteer{}
	ids := map[string]bool{}
	for _, in := range ins {
		if len(in.Command) == 0 || in.IdleOnly {
			continue
		}
		s, err := c.writtenSteerCommand(in)
		if err != nil {
			return err
		}
		if prepared[s.request] != nil || ids[in.ID] {
			return errors.New("codex: duplicate written steer identity")
		}
		prepared[s.request], ids[in.ID] = s, true
	}
	// Retained notifications can allocate requests before restoration (for
	// example, a limits read or interrupted-turn cleanup). Reserve the entire
	// validated set now, without marking those identities as new requests.
	for request := range prepared {
		c.next = max(c.next, request+1)
	}
	c.writtenRecovery = prepared
	return nil
}

// rememberWrittenResponse consumes only the requests pinned before replay.
// An unrecognized success is uncertainty, never rejection or retry authority.
func (c *codec) rememberWrittenResponse(id int, m message) bool {
	s := c.writtenRecovery[id]
	if s == nil {
		return false
	}
	if m.Error != nil {
		var ignored agent.Actions
		c.inputSteerFailed(&ignored, id)
	} else {
		var r struct {
			Turn string `json:"turnId"`
		}
		if json.Unmarshal(m.Result, &r) == nil && r.Turn == s.turn {
			var ignored agent.Actions
			c.inputSteerAccepted(&ignored, id)
		}
	}
	return true
}

// RestoreWrittenInputs restores the entire arrival-ordered set before resolving
// any reply. Releasing a rejected prefix earlier would let it overtake unresolved
// siblings or reverse the original ordering. Normal Tick owns the eventual write.
func (c *codec) RestoreWrittenInputs(ins []agent.Input) (agent.Actions, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var a agent.Actions
	if len(ins) != len(c.writtenRecovery) {
		return a, errors.New("codex: written steer set changed during replay")
	}
	var ordered []*writtenSteer
	seen := map[int]bool{}
	for _, in := range ins {
		s, err := c.writtenSteerCommand(in)
		if err != nil {
			return a, err
		}
		old := c.writtenRecovery[s.request]
		if old == nil || seen[s.request] || old.conflict || old.input.ID != in.ID || old.input.Text != in.Text ||
			!bytes.Equal(old.input.Command[0], in.Command[0]) || c.session != s.thread || c.closed {
			return a, errors.New("codex: missing or changed written steer evidence")
		}
		if c.requests[s.request] != "" {
			return a, errors.New("codex: written steer request identity is already used")
		}
		for _, pending := range c.sent {
			if pending.input.ID == in.ID || pending.request == s.request {
				return a, errors.New("codex: written steer was already restored")
			}
		}
		seen[s.request] = true
		s.accepted, s.refused = old.accepted, old.refused
		ordered = append(ordered, s)
	}
	for _, s := range ordered {
		c.next = max(c.next, s.request+1)
		c.requests[s.request] = "turn/steer"
		c.sent = append(c.sent, &pendingInput{input: s.input, at: s.input.WrittenAt, request: s.request, steer: true})
	}
	c.writtenRecovery = nil
	for _, s := range ordered {
		if s.accepted || s.refused {
			delete(c.requests, s.request)
		}
		if s.accepted {
			c.inputSteerAccepted(&a, s.request)
		} else if s.refused {
			c.inputSteerFailed(&a, s.request)
		}
	}
	return a, nil
}
