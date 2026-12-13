package codex

import (
	"encoding/json"
	"strings"
)

type message struct {
	EmittedAtMS *int64          `json:"emittedAtMs"`
	ID          json.RawMessage `json:"id,omitempty"`
	Method      string          `json:"method,omitempty"`
	Params      json.RawMessage `json:"params,omitempty"`
	Result      json.RawMessage `json:"result,omitempty"`
	Error       *wireError      `json:"error,omitempty"`
}
type wireError struct {
	Message string `json:"message"`
}
type wireTurn struct {
	ID     string        `json:"id"`
	Status string        `json:"status"`
	Error  wireTurnError `json:"error"`
}

// wireTurnError is a turn's error: in a failed turn and in the error
// notification that comes before it.
type wireTurnError struct {
	Message        string          `json:"message"`
	CodexErrorInfo json.RawMessage `json:"codexErrorInfo"`
}
type wireItem struct {
	ID                string              `json:"id"`
	Tool              string              `json:"tool"`
	Server            string              `json:"server"`
	Kind              string              `json:"kind"`
	AgentThreadID     string              `json:"agentThreadId"`
	AgentPath         string              `json:"agentPath"`
	ReceiverThreadIDs []string            `json:"receiverThreadIds"`
	Type              string              `json:"type"`
	Text              string              `json:"text"`
	Phase             string              `json:"phase"`
	Delivery          string              `json:"delivery"`
	Questions         []asyncWireQuestion `json:"questions"`
	Changes           []struct {
		Path string `json:"path"`
	} `json:"changes"`
	Content []struct {
		Text string `json:"text"`
	} `json:"content"`
}
type params struct {
	ThreadID string        `json:"threadId"`
	Turn     wireTurn      `json:"turn"`
	Item     wireItem      `json:"item"`
	Error    wireTurnError `json:"error"`
}
type result struct {
	Thread *struct {
		ID string `json:"id"`
	} `json:"thread"`
	Turn   *wireTurn `json:"turn"`
	Model  string    `json:"model"`
	Effort string    `json:"reasoningEffort"`
}

// kind is the error's codexErrorInfo name: the string, or the one key of
// an object such as {"httpConnectionFailed": {...}}; "" when it has none.
func (e wireTurnError) kind() string {
	var s string
	if json.Unmarshal(e.CodexErrorInfo, &s) == nil {
		return s
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(e.CodexErrorInfo, &m) == nil && len(m) == 1 {
		for k := range m {
			return k
		}
	}
	return ""
}

// text is what a person reads about the error: the provider's message,
// with its codexErrorInfo name when it has one.
func (e wireTurnError) text() string {
	msg := strings.TrimSpace(e.Message)
	k := e.kind()
	switch {
	case msg == "":
		return k
	case k == "":
		return msg
	}
	return msg + " (" + k + ")"
}
