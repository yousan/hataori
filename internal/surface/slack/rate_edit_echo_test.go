package slack

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

// The bot run's chat.update rate loop edited one message 30 times, and the run
// recorded the 30 message_changed echoes of those edits among its socket
// envelopes. Two facts about the echoes are checked here against the
// recordings, through observeCallbackMessageWire: every echo carries both the
// new text and the previous text, and the observation must surface only the
// current text; and the echoes do not arrive in request order -- envelope
// 00153 ("rate test 29") arrives before envelope 00155 ("rate test 28") --
// so no code may infer edit order from arrival position. Envelope 00026, the
// run's one other message_changed capture, is covered by #2936 and is
// excluded from the scan.
//
// Every expected value below is read back from the run's captures independently
// of the decoders, so a decoder that drifts from the recordings fails instead
// of agreeing with itself.

const (
	// rateEditEchoCount is how many rate-loop echoes the bot run holds. The
	// scan fails on any other number.
	rateEditEchoCount = 30
	// rateEditExcludedSeq is envelope 00026's recording sequence.
	rateEditExcludedSeq = 26

	// The out-of-order pair, by recording sequence: envelope 00153 carries
	// "rate test 29" and arrives before envelope 00155, which carries
	// "rate test 28".
	rateEditFirstSeq       = 153
	rateEditSecondSeq      = 155
	rateEditFirstText      = "[hataori test] rate test 29"
	rateEditSecondText     = "[hataori test] rate test 28"
	rateEditFirstPrevious  = "[hataori test] rate test 28"
	rateEditSecondPrevious = "[hataori test] rate test 27"
	rateEditFirstName      = "00153-envelope.json"
	rateEditSecondName     = "00155-envelope.json"
)

// rateEditFrame is one recorded message_changed socket frame of the bot run,
// with the fields these tests check read independently of the decoders.
type rateEditFrame struct {
	name     string // the capture file, for failure messages
	seq      int    // the run's recorded arrival counter
	frame    []byte // the received frame body, as recorded
	text     string // event.message.text as recorded
	previous string // event.previous_message.text as recorded
}

// rateEditChangedFrames returns every message_changed frame the run recorded,
// in recorded arrival order.
func rateEditChangedFrames(t *testing.T) []rateEditFrame {
	t.Helper()
	files, err := filepath.Glob(messageAddressBotRun + "*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("%s: no captures: %v", messageAddressBotRun, err)
	}
	var frames []rateEditFrame
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var record struct {
			Sequence int             `json:"sequence"`
			Source   string          `json:"source"`
			Body     json.RawMessage `json:"body"`
		}
		if err := json.Unmarshal(data, &record); err != nil || record.Source != "socket-receive" {
			continue // The run also records requests, ACKs and the run itself.
		}
		var frame struct {
			Payload struct {
				Event struct {
					Subtype string `json:"subtype"`
					Message struct {
						Text string `json:"text"`
					} `json:"message"`
					Previous struct {
						Text string `json:"text"`
					} `json:"previous_message"`
				} `json:"event"`
			} `json:"payload"`
		}
		if err := json.Unmarshal(record.Body, &frame); err != nil || frame.Payload.Event.Subtype != "message_changed" {
			continue
		}
		frames = append(frames, rateEditFrame{
			name: filepath.Base(path), seq: record.Sequence, frame: record.Body,
			text: frame.Payload.Event.Message.Text, previous: frame.Payload.Event.Previous.Text,
		})
	}
	sort.Slice(frames, func(i, j int) bool { return frames[i].seq < frames[j].seq })
	return frames
}

// rateEditEchoes returns the run's rate-loop echoes: the message_changed
// frames beyond envelope 00026, in recorded arrival order.
func rateEditEchoes(t *testing.T) []rateEditFrame {
	t.Helper()
	var echoes []rateEditFrame
	for _, f := range rateEditChangedFrames(t) {
		if f.seq != rateEditExcludedSeq {
			echoes = append(echoes, f)
		}
	}
	if len(echoes) != rateEditEchoCount {
		t.Fatalf("found %d message_changed echoes beyond envelope 00026; want %d",
			len(echoes), rateEditEchoCount)
	}
	return echoes
}

// rateEditRequest is one recorded chat.update request of the rate loop, with
// the fields these tests check read independently of the decoders.
type rateEditRequest struct {
	name    string
	seq     int
	channel string
	ts      string
	text    string
}

// rateEditRequests returns the run's rate-loop request captures, in recorded
// order. The echoes are matched to these by text only, never by file position:
// the loop's request order and the echoes' arrival order disagree.
func rateEditRequests(t *testing.T) []rateEditRequest {
	t.Helper()
	files, err := filepath.Glob(messageAddressBotRun + "*-rate-update-*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("%s: no rate-update captures: %v", messageAddressBotRun, err)
	}
	var requests []rateEditRequest
	seen := map[string]bool{}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var record struct {
			Sequence int    `json:"sequence"`
			Source   string `json:"source"`
			Request  struct {
				Method string `json:"method"`
				Body   struct {
					Channel string `json:"channel"`
					TS      string `json:"ts"`
					Text    string `json:"text"`
				} `json:"body"`
			} `json:"request"`
		}
		if err := json.Unmarshal(data, &record); err != nil || record.Source != "http" ||
			record.Request.Method != "chat.update" {
			t.Fatalf("%s: not a recorded chat.update request", path)
		}
		text := record.Request.Body.Text
		if seen[text] {
			t.Fatalf("%s: request text repeats one of the loop's texts", path)
		}
		seen[text] = true
		requests = append(requests, rateEditRequest{
			name: filepath.Base(path), seq: record.Sequence,
			channel: record.Request.Body.Channel, ts: record.Request.Body.TS, text: text,
		})
	}
	if len(requests) != rateEditEchoCount {
		t.Fatalf("found %d rate-update request captures; want %d", len(requests), rateEditEchoCount)
	}
	return requests
}

// rateEditOwnBot returns the run's own-bot identities: the workspace, user and
// bot IDs from the run's single auth.test capture, and the app ID from its
// chat.postMessage captures, every one of which must agree with auth.test.
func rateEditOwnBot(t *testing.T) (workspace, user, botID, appID string) {
	t.Helper()
	files, err := filepath.Glob(messageAddressBotRun + "*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("%s: no captures: %v", messageAddressBotRun, err)
	}
	var authCount int
	var posted [][3]string // user, bot_id, app_id of each recorded post message
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var record struct {
			Source  string `json:"source"`
			Request struct {
				Method string `json:"method"`
			} `json:"request"`
			Body struct {
				TeamID  string `json:"team_id"`
				UserID  string `json:"user_id"`
				BotID   string `json:"bot_id"`
				Message struct {
					User  string `json:"user"`
					BotID string `json:"bot_id"`
					AppID string `json:"app_id"`
				} `json:"message"`
			} `json:"body"`
		}
		if err := json.Unmarshal(data, &record); err != nil || record.Source != "http" {
			continue
		}
		switch record.Request.Method {
		case "auth.test":
			authCount++
			workspace, user, botID = record.Body.TeamID, record.Body.UserID, record.Body.BotID
		case "chat.postMessage":
			m := record.Body.Message
			if m.User != "" || m.BotID != "" || m.AppID != "" {
				posted = append(posted, [3]string{m.User, m.BotID, m.AppID})
			}
			// A failed post records no message and carries no identity.
		}
	}
	if authCount != 1 {
		t.Fatalf("found %d auth.test captures; want 1", authCount)
	}
	if workspace == "" || user == "" || botID == "" {
		t.Fatal("auth.test capture names no workspace, user or bot ID")
	}
	if len(posted) == 0 {
		t.Fatal("the run recorded no post message carrying its own-bot identities")
	}
	appID = posted[0][2]
	if appID == "" {
		t.Fatal("post captures name no app ID")
	}
	for _, p := range posted {
		if p[0] != user || p[1] != botID || p[2] != appID {
			t.Fatal("a post capture disagrees with auth.test about the own-bot identities")
		}
	}
	return workspace, user, botID, appID
}

// rateEditObserve decodes one recorded echo through the callback observation
// path with the run's workspace. Every echo must yield an edit observation and
// no error.
func rateEditObserve(t *testing.T, workspace string, echo rateEditFrame) callbackMessageEditObservation {
	t.Helper()
	got, err := observeCallbackMessageWire(workspace, echo.frame)
	if err != nil {
		t.Fatalf("%s: %v", echo.name, err)
	}
	obs, ok := got.(callbackMessageEditObservation)
	if !ok {
		t.Fatalf("%s: observation is %T, want callbackMessageEditObservation", echo.name, got)
	}
	return obs
}

// The scan finds exactly the run's 30 rate-loop echoes: envelope 00026 is
// there to be excluded, not merely absent, and no other count passes.
func TestRateEditEchoCorpus(t *testing.T) {
	frames := rateEditChangedFrames(t)
	excluded := 0
	for _, f := range frames {
		if f.seq == rateEditExcludedSeq {
			excluded++
		}
	}
	if excluded != 1 {
		t.Fatalf("found %d envelope 00026 frames in the run; want 1 to exclude", excluded)
	}
	if echoes := rateEditEchoes(t); len(echoes) != rateEditEchoCount {
		t.Fatalf("found %d echoes; want %d", len(echoes), rateEditEchoCount)
	}
}

// Each echo decodes to an edit observation whose current text is one captured
// request text and never that echo's previous text, and each of the 30 request
// texts is matched by exactly one echo, by text only.
func TestRateEditEchoCurrentTexts(t *testing.T) {
	workspace, _, _, _ := rateEditOwnBot(t)
	isRequest := map[string]bool{}
	for _, r := range rateEditRequests(t) {
		isRequest[r.text] = true
	}
	matched := map[string]int{}
	for _, echo := range rateEditEchoes(t) {
		text := rateEditObserve(t, workspace, echo).Edit.Current.Text
		if !isRequest[text] {
			t.Fatalf("%s: current text is not one of the run's captured request texts", echo.name)
		}
		if text != echo.text {
			t.Fatalf("%s: current text is not the echo's recorded message text", echo.name)
		}
		if text == echo.previous {
			t.Fatalf("%s: current text equals the echo's previous_message text", echo.name)
		}
		matched[text]++
	}
	if len(matched) != rateEditEchoCount {
		t.Fatalf("%d distinct echo texts; want %d", len(matched), rateEditEchoCount)
	}
	for text, n := range matched {
		if n != 1 {
			t.Fatalf("request text %q matched by %d echoes; want exactly 1", text, n)
		}
	}
}

// Each observation addresses the edited message's own ts -- the loop's single
// target message, named by every request capture -- never a different ts.
func TestRateEditEchoAddress(t *testing.T) {
	workspace, _, _, _ := rateEditOwnBot(t)
	requests := rateEditRequests(t)
	// The loop edited one message: every request names one channel and ts.
	channel, ts := requests[0].channel, requests[0].ts
	if channel == "" || ts == "" {
		t.Fatal("the rate-loop requests name no channel or ts")
	}
	for _, r := range requests {
		if r.channel != channel || r.ts != ts {
			t.Fatalf("%s: request names channel %q ts %q; want the loop's single target %q %q",
				r.name, r.channel, r.ts, channel, ts)
		}
	}
	// The captured channel_type of the echoed events; the thread_ts of the
	// edited message names itself, so no thread root is involved.
	want := messageAddressFacts{Workspace: workspace, Channel: channel, ID: ts,
		Kind: inboundEdit, ChannelType: "group"}
	for _, echo := range rateEditEchoes(t) {
		if got := rateEditObserve(t, workspace, echo).Edit.Current.Address; !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: address = %+v; want %+v", echo.name, got, want)
		}
	}
}

// Each observation's author fields equal the own-bot user, bot and app
// identities from the run's auth.test and post captures.
func TestRateEditEchoAuthor(t *testing.T) {
	workspace, user, botID, appID := rateEditOwnBot(t)
	want := messageAuthorFields{
		Subtype:         authorWireField{},
		User:            authorPresent(user),
		BotID:           authorPresent(botID),
		AppID:           authorPresent(appID),
		BotProfile:      true,
		BotProfileID:    authorPresent(botID),
		BotProfileAppID: authorPresent(appID),
	}
	for _, echo := range rateEditEchoes(t) {
		if got := rateEditObserve(t, workspace, echo).Edit.Author; !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: author = %+v; want %+v", echo.name, got, want)
		}
	}
}

// The named out-of-order case: envelope 00153 ("rate test 29") arrives before
// envelope 00155 ("rate test 28"), and both still decode correctly, so the
// echoes' arrival order is pinned by a real capture and cannot be mistaken for
// the request order.
func TestRateEditEchoArrivalOrder(t *testing.T) {
	workspace, _, _, _ := rateEditOwnBot(t)
	bySeq := map[int]rateEditFrame{}
	for _, echo := range rateEditEchoes(t) {
		bySeq[echo.seq] = echo
	}
	first, ok := bySeq[rateEditFirstSeq]
	if !ok {
		t.Fatalf("envelope %d is not among the rate-loop echoes", rateEditFirstSeq)
	}
	second, ok := bySeq[rateEditSecondSeq]
	if !ok {
		t.Fatalf("envelope %d is not among the rate-loop echoes", rateEditSecondSeq)
	}
	if first.name != rateEditFirstName || second.name != rateEditSecondName {
		t.Fatalf("envelopes %d and %d are not the recorded %s and %s",
			first.seq, second.seq, rateEditFirstName, rateEditSecondName)
	}
	if first.seq >= second.seq {
		t.Fatalf("envelope %d arrived at recording position %s, envelope %d at %s",
			first.seq, first.name, second.seq, second.name)
	}
	// The later request's echo arrived first: 00153 carries "rate test 29"
	// while 00155 carries "rate test 28" as its current text.
	if first.text != rateEditFirstText || second.text != rateEditSecondText {
		t.Fatalf("arrival texts changed: %d carries %q, %d carries %q",
			first.seq, first.text, second.seq, second.text)
	}
	if first.previous != rateEditFirstPrevious || second.previous != rateEditSecondPrevious {
		t.Fatalf("previous texts changed: %d previous %q, %d previous %q",
			first.seq, first.previous, second.seq, second.previous)
	}
	// Both still decode correctly: each observation's current text is its own
	// echo's recorded text, never that echo's previous text.
	for _, echo := range []rateEditFrame{first, second} {
		text := rateEditObserve(t, workspace, echo).Edit.Current.Text
		if text != echo.text {
			t.Fatalf("envelope %d: decoded current text %q; want %q", echo.seq, text, echo.text)
		}
		if text == echo.previous {
			t.Fatalf("envelope %d: decoded current text is its previous text", echo.seq)
		}
	}
}
