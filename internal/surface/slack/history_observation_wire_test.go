package slack

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// The workspace is a normalized fixture input, never the team field of a
// recorded record, which names the author's team.
const historyObservationWorkspace = "normalized-fixture-workspace"

// historyPageObserver is observeHistoryPageWire's shape, so the checks below
// can also run against deliberately broken observers (the negative controls).
type historyPageObserver func(messageAddressWireInput, []byte, int) (historyObservationPage, error)

func historyObservationInput(t *testing.T, capture historyWireCapture) messageAddressWireInput {
	t.Helper()
	return messageAddressWireInput{Workspace: historyObservationWorkspace, Channel: historyCaptureConversation(t, capture).Channel}
}

// historyObservationExpected builds the wanted observations from the recorded
// records without calling the production decoders: every field is read from
// the record itself, and an absent field stays absent. It accepts only plain
// new messages and replies whose text needs no decoding.
func historyObservationExpected(t *testing.T, in messageAddressWireInput, records []json.RawMessage) []messageObservation {
	t.Helper()
	field := func(v *string) authorWireField {
		if v == nil {
			return authorWireField{}
		}
		return authorPresent(*v)
	}
	want := make([]messageObservation, 0, len(records))
	for _, record := range records {
		var r struct {
			Type, TS, Text string
			Subtype        *string
			ThreadTS       string  `json:"thread_ts"`
			User           *string `json:"user"`
			BotID          *string `json:"bot_id"`
			AppID          *string `json:"app_id"`
			BotProfile     *struct {
				ID    *string `json:"id"`
				AppID *string `json:"app_id"`
			} `json:"bot_profile"`
		}
		if err := json.Unmarshal(record, &r); err != nil {
			t.Fatal(err)
		}
		if r.Type != "message" || r.Subtype != nil || r.TS == "" || strings.ContainsAny(r.Text, "&<>") {
			t.Fatalf("record is not a plain new message: %s", record)
		}
		address := messageAddressFacts{Workspace: in.Workspace, Channel: in.Channel, ID: r.TS, Kind: inboundChannelPost}
		if r.ThreadTS != "" && r.ThreadTS != r.TS {
			address.Root = &inboundThreadRoot{Workspace: in.Workspace, Channel: in.Channel, ID: r.ThreadTS}
			address.Kind = inboundReply
		}
		author := messageAuthorFields{User: field(r.User), BotID: field(r.BotID), AppID: field(r.AppID)}
		if r.BotProfile != nil {
			author.BotProfile = true
			author.BotProfileID, author.BotProfileAppID = field(r.BotProfile.ID), field(r.BotProfile.AppID)
		}
		want = append(want, messageObservation{Content: messageContentFacts{Address: address, Text: r.Text}, Author: author})
	}
	return want
}

func historyObservationExpect(obs historyPageObserver, in messageAddressWireInput, body []byte, maxRaw int, want historyObservationPage) error {
	got, err := obs(in, body, maxRaw)
	if err != nil {
		return fmt.Errorf("refused: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		return fmt.Errorf("page = %+v; want %+v", got, want)
	}
	return nil
}

// historyObservationRefusal reports whether obs returns an empty page and the
// wanted fixed, payload-free diagnostic; a nil wantErr accepts any error.
func historyObservationRefusal(obs historyPageObserver, in messageAddressWireInput, body []byte, maxRaw int, wantErr error) error {
	got, err := obs(in, body, maxRaw)
	if err == nil || (wantErr != nil && !errors.Is(err, wantErr)) {
		return fmt.Errorf("error = %v; want %v", err, wantErr)
	}
	if !reflect.DeepEqual(got, historyObservationPage{}) {
		return fmt.Errorf("page = %+v after refusal; want none", got)
	}
	for _, private := range []string{"hataori test", "synthetic-secret", "1000000", "C0000000", "U0000000", "B0000000", "A0000000", historyObservationWorkspace} {
		if strings.Contains(err.Error(), private) {
			return fmt.Errorf("diagnostic leaks %q", private)
		}
	}
	return nil
}

// historyObservationPageBody replaces a captured page's records in memory and
// keeps its framing, including the exact cursor.
func historyObservationPageBody(t *testing.T, body []byte, records []json.RawMessage) []byte {
	t.Helper()
	var page map[string]json.RawMessage
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(records)
	if err != nil {
		t.Fatal(err)
	}
	page["messages"] = raw
	out, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// historyObservationChainOrder lists the captured chains with the bot run
// before the formats run, so state carried between calls reaches the other
// run's pages.
func historyObservationChainOrder() []string {
	names := make([]string, 0, len(historyWireChains))
	for name := range historyWireChains {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// historyObservationCapturedCheck observes every unchanged captured page, in
// one sequence across both recorded runs, and compares it with the records.
func historyObservationCapturedCheck(t *testing.T, obs historyPageObserver) error {
	for _, name := range historyObservationChainOrder() {
		for _, file := range historyWireChains[name] {
			capture := loadHistoryWireCapture(t, file)
			in := historyObservationInput(t, capture)
			var recorded struct {
				Metadata struct {
					Next string `json:"next_cursor"`
				} `json:"response_metadata"`
			}
			if err := json.Unmarshal(capture.Body, &recorded); err != nil {
				t.Fatal(err)
			}
			want := historyObservationPage{
				Observations: historyObservationExpected(t, in, historyRecordedMessages(t, capture)),
				Next:         recorded.Metadata.Next,
			}
			if err := historyObservationExpect(obs, in, capture.Body, historyProjectionRawBound, want); err != nil {
				return fmt.Errorf("%s: %w", file, err)
			}
		}
	}
	return nil
}

func TestHistoryObservationCapturedPages(t *testing.T) {
	if err := historyObservationCapturedCheck(t, observeHistoryPageWire); err != nil {
		t.Fatal(err)
	}
}

// The two scrubbed runs share their bot and app IDs but not the bot's user,
// which is what makes a cross-run borrowing observable.
func TestHistoryObservationCapturedRunsDifferInUser(t *testing.T) {
	users := map[string]string{}
	for _, file := range []string{"bot-2026-11-28/00030-replies-1.json", "formats-2026-11-28/00033-format-replies-1.json"} {
		capture := loadHistoryWireCapture(t, file)
		page, err := observeHistoryPageWire(historyObservationInput(t, capture), capture.Body, historyProjectionRawBound)
		if err != nil || len(page.Observations) == 0 {
			t.Fatalf("%s: %+v, %v", file, page, err)
		}
		author := page.Observations[len(page.Observations)-1].Author
		if !author.User.Present || author.BotID.Value != authorFieldsBotID || author.AppID.Value != authorFieldsAppID {
			t.Fatalf("%s: captured author %+v", file, author)
		}
		users[file] = author.User.Value
	}
	if users["bot-2026-11-28/00030-replies-1.json"] == users["formats-2026-11-28/00033-format-replies-1.json"] {
		t.Fatal("captured runs no longer differ in their bot user")
	}
}

// historyObservationAbsentAuthorPage is the captured formats replies page
// with, in memory, every author field removed from the first reply and only
// the user removed from the second. parent_user_id stays: it names the
// parent's author, not the reply's.
func historyObservationAbsentAuthorPage(t *testing.T) (messageAddressWireInput, []byte, historyObservationPage) {
	t.Helper()
	capture := loadHistoryWireCapture(t, "formats-2026-11-28/00033-format-replies-1.json")
	in := historyObservationInput(t, capture)
	records := historyRecordedMessages(t, capture)
	records[1] = messageAddressMutate(t, records[1], func(m map[string]any) {
		if m["parent_user_id"] == nil {
			t.Fatal("capture no longer carries parent_user_id")
		}
		for _, key := range []string{"user", "bot_id", "app_id", "bot_profile"} {
			delete(m, key)
		}
	})
	records[2] = messageAddressMutate(t, records[2], func(m map[string]any) { delete(m, "user") })
	want := historyObservationPage{Observations: historyObservationExpected(t, in, records), Next: "opaque-17"}
	if want.Observations[1].Author != (messageAuthorFields{}) || want.Observations[2].Author.User.Present || !want.Observations[0].Author.User.Present {
		t.Fatalf("control: expected authors %+v", want.Observations)
	}
	return in, historyObservationPageBody(t, capture.Body, records), want
}

func TestHistoryObservationAuthorNotBorrowed(t *testing.T) {
	in, body, want := historyObservationAbsentAuthorPage(t)
	if err := historyObservationExpect(observeHistoryPageWire, in, body, historyProjectionRawBound, want); err != nil {
		t.Fatal(err)
	}
}

// historyObservationConflictCases corrupt the last record of a captured
// replies page whose earlier records are accepted, so a partial page would be
// observable. They are in-memory mutations, not service evidence.
type historyObservationConflictCase struct {
	name    string
	change  func(m map[string]any)
	raw     string // a field inserted as raw JSON, for duplicates and aliases
	record  func(t *testing.T) json.RawMessage
	wantErr error
}

func historyObservationConflictCases() []historyObservationConflictCase {
	set := func(key string, v any) func(m map[string]any) { return func(m map[string]any) { m[key] = v } }
	setProfile := func(key string, v any) func(m map[string]any) {
		return func(m map[string]any) { messageAddressObject(m, "bot_profile")[key] = v }
	}
	captured := func(file string) func(t *testing.T) json.RawMessage {
		return func(t *testing.T) json.RawMessage { _, event := messageAddressEnvelope(t, file); return event }
	}
	return []historyObservationConflictCase{
		// Conflicting or malformed author data with otherwise valid content.
		{name: "profile id conflict", change: setProfile("id", authorFieldsOtherHook), wantErr: errAuthorFieldsConflict},
		{name: "profile app_id conflict", change: setProfile("app_id", "A0000000002"), wantErr: errAuthorFieldsConflict},
		{name: "profile without bot_id", change: func(m map[string]any) { delete(m, "bot_id") }, wantErr: errAuthorFieldsConflict},
		{name: "user null", change: set("user", nil), wantErr: errAuthorFieldsMalformed},
		{name: "case alias user", raw: `"User":"U0000000099"`, wantErr: errAuthorFieldsMalformed},
		{name: "duplicate user", raw: `"user":"U0000000099"`, wantErr: errMessageContentMalformed},
		// Conflicting or malformed content and address.
		{name: "channel conflict", change: set("channel", "C0000000099"), wantErr: errMessageAddressInput},
		{name: "text null", change: set("text", nil), wantErr: errMessageContentMalformed},
		{name: "timestamp malformed", change: set("ts", "synthetic-secret"), wantErr: errMessageAddressMalformed},
		{name: "not an object", record: func(*testing.T) json.RawMessage { return json.RawMessage(`"synthetic-secret"`) }, wantErr: errHistoryObservationPage},
		// Unsupported mutation and service shapes.
		{name: "bot message subtype", change: set("subtype", "bot_message"), wantErr: errMessageContentUnsupported},
		{name: "service subtype", change: set("subtype", "channel_join"), wantErr: errMessageContentUnsupported},
		{name: "non-message type", change: set("type", "reaction_added"), wantErr: errMessageContentUnsupported},
		{name: "captured edit", record: captured("00015-envelope.json"), wantErr: errMessageContentUnsupported},
		{name: "captured delete", record: captured("00018-envelope.json"), wantErr: errMessageContentUnsupported},
		{name: "captured webhook post", record: captured("00040-envelope.json"), wantErr: errMessageContentUnsupported},
	}
}

func historyObservationConflictPage(t *testing.T, tc historyObservationConflictCase) (messageAddressWireInput, []byte) {
	t.Helper()
	capture := loadHistoryWireCapture(t, "formats-2026-11-28/00033-format-replies-1.json")
	in := historyObservationInput(t, capture)
	records := historyRecordedMessages(t, capture)
	last := len(records) - 1
	if got, err := observeHistoryPageWire(in, historyObservationPageBody(t, capture.Body, records[:last]), historyProjectionRawBound); err != nil || len(got.Observations) != last {
		t.Fatalf("control: earlier records = %+v, %v", got, err)
	}
	switch {
	case tc.change != nil:
		records[last] = messageAddressMutate(t, records[last], tc.change)
	case tc.raw != "":
		records[last] = json.RawMessage(strings.Replace(string(records[last]), "{", "{"+tc.raw+",", 1))
	case tc.record != nil:
		records[last] = tc.record(t)
	}
	return in, historyObservationPageBody(t, capture.Body, records)
}

func historyObservationConflictCheck(t *testing.T, obs historyPageObserver) error {
	for _, tc := range historyObservationConflictCases() {
		in, body := historyObservationConflictPage(t, tc)
		if err := historyObservationRefusal(obs, in, body, historyProjectionRawBound, tc.wantErr); err != nil {
			return fmt.Errorf("%s: %w", tc.name, err)
		}
	}
	return nil
}

func TestHistoryObservationLaterRecordRefusesPage(t *testing.T) {
	if err := historyObservationConflictCheck(t, observeHistoryPageWire); err != nil {
		t.Fatal(err)
	}
}

// In-memory framing corruptions of a captured page. The framing decoder's own
// diagnostics may quote the response; the observer's never do.
func TestHistoryObservationFramingRefusals(t *testing.T) {
	capture := loadHistoryWireCapture(t, "formats-2026-11-28/00033-format-replies-1.json")
	in := historyObservationInput(t, capture)
	body := string(capture.Body)
	for _, tc := range []struct{ name, body string }{
		{"service error", `{"ok":false,"error":"synthetic-secret"}`},
		{"repeated field", strings.Replace(body, `{`, `{"synthetic-secret":1,"synthetic-secret":2,`, 1)},
		{"more without a cursor", strings.Replace(body, `"opaque-17"`, `""`, 1)},
		{"limited", strings.Replace(body, `{`, `{"is_limited":true,`, 1)},
		{"truncated", body[:len(body)/2]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.body == body {
				t.Fatal("control: corruption changed nothing")
			}
			if _, err := decodeHistoryPageWire([]byte(tc.body)); err == nil {
				t.Fatal("control: framing decoder accepts the corruption")
			}
			if err := historyObservationRefusal(observeHistoryPageWire, in, []byte(tc.body), historyProjectionRawBound, errHistoryObservationPage); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// The bound is checked before any record is observed: a page over the bound
// is refused as oversized even when its last record is malformed.
func historyObservationBoundCheck(t *testing.T, obs historyPageObserver) error {
	capture := loadHistoryWireCapture(t, "formats-2026-11-28/00033-format-replies-1.json")
	in := historyObservationInput(t, capture)
	if n := len(historyRecordedMessages(t, capture)); n != 3 {
		t.Fatalf("control: captured page has %d records", n)
	}
	if got, err := obs(in, capture.Body, 3); err != nil || len(got.Observations) != 3 {
		return fmt.Errorf("page at its bound = %+v, %v", got, err)
	}
	if err := historyObservationRefusal(obs, in, capture.Body, 2, errHistoryObservationBound); err != nil {
		return fmt.Errorf("over the bound: %w", err)
	}
	_, malformed := historyObservationConflictPage(t, historyObservationConflictCase{change: func(m map[string]any) { m["user"] = nil }})
	if err := historyObservationRefusal(obs, in, malformed, 2, errHistoryObservationBound); err != nil {
		return fmt.Errorf("over the bound with a malformed record: %w", err)
	}
	for _, bad := range []struct {
		in     messageAddressWireInput
		maxRaw int
	}{
		{in, 0},
		{in, -1},
		{messageAddressWireInput{Channel: in.Channel}, 3},
		{messageAddressWireInput{Workspace: in.Workspace}, 3},
	} {
		if err := historyObservationRefusal(obs, bad.in, capture.Body, bad.maxRaw, errHistoryObservationInput); err != nil {
			return fmt.Errorf("input %+v bound %d: %w", bad.in, bad.maxRaw, err)
		}
	}
	return nil
}

func TestHistoryObservationRawBound(t *testing.T) {
	if err := historyObservationBoundCheck(t, observeHistoryPageWire); err != nil {
		t.Fatal(err)
	}
}

// historyObservationTextPage is a captured replies page whose first reply's
// text is changed in memory to stress decoding; timestamps stay as recorded.
func historyObservationTextCheck(t *testing.T, obs historyPageObserver) error {
	capture := loadHistoryWireCapture(t, "formats-2026-11-28/00033-format-replies-1.json")
	in := historyObservationInput(t, capture)
	records := historyRecordedMessages(t, capture)
	records[1] = messageAddressMutate(t, records[1], func(m map[string]any) {
		m["text"] = "&amp;lt; &lt;@U0000000023&gt; <https://example.invalid/a>"
	})
	got, err := obs(in, historyObservationPageBody(t, capture.Body, records), historyProjectionRawBound)
	if err != nil || len(got.Observations) != 3 {
		return fmt.Errorf("page = %+v, %v", got, err)
	}
	if text := got.Observations[1].Content.Text; text != "&lt; <@U0000000023> https://example.invalid/a" {
		return fmt.Errorf("text decoded to %q", text)
	}
	return nil
}

func TestHistoryObservationTextDecodedOnce(t *testing.T) {
	if err := historyObservationTextCheck(t, observeHistoryPageWire); err != nil {
		t.Fatal(err)
	}
}

func historyObservationClone(p historyObservationPage) historyObservationPage {
	out := historyObservationPage{Next: p.Next, Observations: slices.Clone(p.Observations)}
	for i, o := range out.Observations {
		if o.Content.Address.Root != nil {
			root := *o.Content.Address.Root
			out.Observations[i].Content.Address.Root = &root
		}
	}
	return out
}

// historyObservationOwnedCheck reuses the input buffer and changes one
// observation's thread root: neither may reach any other observation.
func historyObservationOwnedCheck(t *testing.T, obs historyPageObserver) error {
	for _, name := range historyObservationChainOrder() {
		for _, file := range historyWireChains[name] {
			capture := loadHistoryWireCapture(t, file)
			in := historyObservationInput(t, capture)
			buf := slices.Clone([]byte(capture.Body))
			page, err := obs(in, buf, historyProjectionRawBound)
			if err != nil {
				return fmt.Errorf("%s: %v", file, err)
			}
			want := historyObservationClone(page)
			for i := range buf {
				buf[i] = ' '
			}
			for i, o := range page.Observations {
				if o.Content.Address.Root == nil {
					continue
				}
				o.Content.Address.Root.ID = "synthetic-changed-root"
				want.Observations[i].Content.Address.Root.ID = "synthetic-changed-root"
				break
			}
			if !reflect.DeepEqual(page, want) {
				return fmt.Errorf("%s: observations share memory:\n%+v\nwant %+v", file, page, want)
			}
		}
	}
	return nil
}

func TestHistoryObservationOwnsItsResult(t *testing.T) {
	if err := historyObservationOwnedCheck(t, observeHistoryPageWire); err != nil {
		t.Fatal(err)
	}
}

// The page is evidence only: it reaches no normalized message, author
// verdict or verified provenance, and it cannot stand in for a read page.
func TestHistoryObservationGrantsNothing(t *testing.T) {
	typ := reflect.TypeOf(historyObservationPage{})
	want := map[string]reflect.Type{
		"Observations": reflect.TypeOf([]messageObservation(nil)),
		"Next":         reflect.TypeOf(""),
	}
	if typ.NumField() != len(want) {
		t.Fatalf("page has %d fields; want only %v", typ.NumField(), want)
	}
	for i := range typ.NumField() {
		if f := typ.Field(i); want[f.Name] != f.Type {
			t.Fatalf("field %s %v is not an observation or the cursor", f.Name, f.Type)
		}
	}
	forbidden := []reflect.Type{
		reflect.TypeOf(surface.Inbound{}), reflect.TypeOf(surface.Author{}), reflect.TypeOf(surface.AuthorKind(0)),
		reflect.TypeOf(inboundAuthorProvenance{}), reflect.TypeOf(historyReadPage{}),
	}
	seen := map[reflect.Type]bool{}
	var walk func(reflect.Type)
	walk = func(t2 reflect.Type) {
		if seen[t2] {
			return
		}
		seen[t2] = true
		if slices.Contains(forbidden, t2) {
			t.Fatalf("page reaches %v", t2)
		}
		switch t2.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
			walk(t2.Elem())
		case reflect.Struct:
			for i := range t2.NumField() {
				walk(t2.Field(i).Type)
			}
		}
	}
	walk(typ)
	if typ.ConvertibleTo(reflect.TypeOf(historyReadPage{})) {
		t.Fatal("observation page converts to a read page")
	}
	fn := reflect.TypeOf(observeHistoryPageWire)
	if fn.NumOut() != 2 || fn.Out(0) != typ || fn.Out(1) != reflect.TypeOf((*error)(nil)).Elem() {
		t.Fatalf("observer signature %v", fn)
	}
}

// Each check above must reject an observer that removes the guard it names.
// Every broken observer starts from the real one and changes one thing.
func TestHistoryObservationNegativeControls(t *testing.T) {
	// Fill an observation without its own user from another record.
	borrowing := func(from func(obs []messageObservation, i int) int) historyPageObserver {
		return func(in messageAddressWireInput, body []byte, maxRaw int) (historyObservationPage, error) {
			page, err := observeHistoryPageWire(in, body, maxRaw)
			if err != nil {
				return page, err
			}
			original := slices.Clone(page.Observations)
			for i := range page.Observations {
				if !page.Observations[i].Author.User.Present {
					page.Observations[i].Author = original[from(original, i)].Author
				}
			}
			return page, nil
		}
	}
	borrowRoot := borrowing(func([]messageObservation, int) int { return 0 })
	borrowNeighbor := borrowing(func(_ []messageObservation, i int) int { return max(i-1, 0) })

	// Remember the author of each bot ID across calls, as a lookup cache
	// would, so a later run sees an earlier run's bot user.
	crossRun := func() historyPageObserver {
		cache := map[string]messageAuthorFields{}
		return func(in messageAddressWireInput, body []byte, maxRaw int) (historyObservationPage, error) {
			page, err := observeHistoryPageWire(in, body, maxRaw)
			for i, o := range page.Observations {
				if cached, ok := cache[o.Author.BotID.Value]; ok && o.Author.BotID.Present {
					page.Observations[i].Author = cached
				} else {
					cache[o.Author.BotID.Value] = o.Author
				}
			}
			return page, err
		}
	}

	// Observe every record without the page's raw bound.
	unbounded := func(in messageAddressWireInput, body []byte, maxRaw int) (historyObservationPage, error) {
		if maxRaw > 0 {
			maxRaw = 1 << 20
		}
		return observeHistoryPageWire(in, body, maxRaw)
	}

	// Keep the records observed before a refused one.
	partial := func(in messageAddressWireInput, body []byte, maxRaw int) (historyObservationPage, error) {
		page, err := observeHistoryPageWire(in, body, maxRaw)
		if err == nil || !errors.Is(err, errAuthorFieldsConflict) {
			return page, err
		}
		wire, _ := decodeHistoryPageWire(body)
		for _, record := range wire.Messages {
			got, rerr := observeMessageWire(in, record)
			if rerr != nil {
				break
			}
			page.Observations = append(page.Observations, got...)
		}
		return page, err
	}

	// Decode text a second time.
	twice := func(in messageAddressWireInput, body []byte, maxRaw int) (historyObservationPage, error) {
		page, err := observeHistoryPageWire(in, body, maxRaw)
		for i := range page.Observations {
			page.Observations[i].Content.Text = decodeInboundText(page.Observations[i].Content.Text)
		}
		return page, err
	}

	// Share one thread root among the replies of a page.
	sharedRoot := func(in messageAddressWireInput, body []byte, maxRaw int) (historyObservationPage, error) {
		page, err := observeHistoryPageWire(in, body, maxRaw)
		var shared *inboundThreadRoot
		for i, o := range page.Observations {
			if o.Content.Address.Root == nil {
				continue
			}
			if shared == nil {
				shared = o.Content.Address.Root
			}
			page.Observations[i].Content.Address.Root = shared
		}
		return page, err
	}

	for _, tc := range []struct {
		name  string
		obs   historyPageObserver
		check func(*testing.T, historyPageObserver) error
	}{
		{"author borrowed from the thread parent", borrowRoot, func(t *testing.T, obs historyPageObserver) error {
			in, body, want := historyObservationAbsentAuthorPage(t)
			return historyObservationExpect(obs, in, body, historyProjectionRawBound, want)
		}},
		{"author borrowed from the neighboring record", borrowNeighbor, func(t *testing.T, obs historyPageObserver) error {
			in, body, want := historyObservationAbsentAuthorPage(t)
			return historyObservationExpect(obs, in, body, historyProjectionRawBound, want)
		}},
		{"author borrowed from another scrubbed run", crossRun(), historyObservationCapturedCheck},
		{"raw bound removed", unbounded, historyObservationBoundCheck},
		{"partial page after a conflicting record", partial, historyObservationConflictCheck},
		{"text decoded twice", twice, historyObservationTextCheck},
		{"thread root shared between records", sharedRoot, historyObservationOwnedCheck},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.check(t, tc.obs) == nil {
				t.Fatal("check accepts an observer without the guard")
			}
		})
	}
}
