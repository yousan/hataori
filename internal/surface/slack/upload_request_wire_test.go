package slack

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

const (
	uploadRequestURLCapture  = "testdata/captures/bot-2026-11-28/00156-upload-url.json"
	uploadRequestDoneCapture = "testdata/captures/bot-2026-11-28/00158-upload-complete.json"
)

// loadUploadRequestCapture returns the recorded request object of a capture,
// decoded with numbers kept as json.Number so an integer length never passes
// through float64.
func loadUploadRequestCapture(t *testing.T, path, method string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Request struct {
			Method string          `json:"method"`
			Body   json.RawMessage `json:"body"`
		} `json:"request"`
	}
	if err := json.Unmarshal(b, &c); err != nil || c.Request.Method != method {
		t.Fatalf("%s: unreadable capture request", path)
	}
	return decodeUploadRequestObject(t, c.Request.Body)
}

// decodeUploadRequestObject decodes one JSON object exactly, numbers as
// json.Number.
func decodeUploadRequestObject(t *testing.T, b []byte) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil || obj == nil || dec.More() {
		t.Fatalf("not one JSON object: %s", b)
	}
	return obj
}

func uploadRequestString(t *testing.T, obj map[string]any, key string) string {
	t.Helper()
	s, ok := obj[key].(string)
	if !ok {
		t.Fatalf("captured request has no string %q", key)
	}
	return s
}

func uploadRequestCapturedFile(t *testing.T, obj map[string]any) (id, title string) {
	t.Helper()
	files, ok := obj["files"].([]any)
	if !ok || len(files) != 1 {
		t.Fatal("captured completion request has no single file")
	}
	f, ok := files[0].(map[string]any)
	if !ok {
		t.Fatal("captured completion file is not an object")
	}
	return uploadRequestString(t, f, "id"), uploadRequestString(t, f, "title")
}

func assertUploadRequestRefused(t *testing.T, b []byte, err error, inputs ...string) {
	t.Helper()
	if err != errUploadRequestInput || b != nil {
		t.Fatalf("got (%q, %v), want refusal with no request", b, err)
	}
	for _, in := range inputs {
		if in != "" && strings.Contains(err.Error(), in) {
			t.Fatalf("error %q carries input %q", err, in)
		}
	}
}

// The captured allocation request round-trips: its filename and integer
// length, read without floating point, encode to the same object.
func TestUploadRequestWireAllocationMatchesCapture(t *testing.T) {
	want := loadUploadRequestCapture(t, uploadRequestURLCapture, "files.getUploadURLExternal")
	n, ok := want["length"].(json.Number)
	if !ok {
		t.Fatal("captured length is not a number")
	}
	length, err := strconv.ParseInt(n.String(), 10, 64)
	if err != nil {
		t.Fatalf("captured length %q is not an exact integer", n)
	}
	got, err := encodeUploadAllocationRequest(uploadRequestString(t, want, "filename"), length)
	if err != nil {
		t.Fatal(err)
	}
	if obj := decodeUploadRequestObject(t, got); !reflect.DeepEqual(obj, want) {
		t.Fatalf("encoded %s, want captured %v", got, want)
	}
	if !bytes.Contains(got, []byte(`"length":`+n.String()+`}`)) {
		t.Fatalf("length is not an integer literal: %s", got)
	}
}

// The captured completion request round-trips: channel, exact thread_ts and
// the single allocated file ID and title encode to the same object.
func TestUploadRequestWireCompletionMatchesCapture(t *testing.T) {
	want := loadUploadRequestCapture(t, uploadRequestDoneCapture, "files.completeUploadExternal")
	target := surface.Conversation{
		Channel: uploadRequestString(t, want, "channel_id"),
		Thread:  uploadRequestString(t, want, "thread_ts"),
	}
	id, title := uploadRequestCapturedFile(t, want)
	got, err := encodeUploadCompletionRequest(target, id, title)
	if err != nil {
		t.Fatal(err)
	}
	if obj := decodeUploadRequestObject(t, got); !reflect.DeepEqual(obj, want) {
		t.Fatalf("encoded %s, want captured %v", got, want)
	}
}

// Derived from the capture: changed filenames and boundary lengths are
// encoded exactly, as integers.
func TestUploadRequestWireAllocationPreservesNameAndLength(t *testing.T) {
	want := loadUploadRequestCapture(t, uploadRequestURLCapture, "files.getUploadURLExternal")
	for _, tc := range []struct {
		name     string
		filename string
		length   int64
	}{
		{"derived empty file", uploadRequestString(t, want, "filename"), 0},
		{"derived changed name", "report <final> & notes.txt", 26},
		{"derived non-ASCII name", "ログ.txt", 1},
		{"derived largest exact length", "name-5", uploadRequestMaxLength},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := encodeUploadAllocationRequest(tc.filename, tc.length)
			if err != nil {
				t.Fatal(err)
			}
			obj := decodeUploadRequestObject(t, got)
			wantObj := map[string]any{"filename": tc.filename, "length": json.Number(strconv.FormatInt(tc.length, 10))}
			if !reflect.DeepEqual(obj, wantObj) {
				t.Fatalf("encoded %s, want %v", got, wantObj)
			}
		})
	}
}

// Derived: negative and unrepresentable lengths, and missing or invalid
// filenames, produce no request.
func TestUploadRequestWireAllocationRefusesLength(t *testing.T) {
	for _, tc := range []struct {
		name     string
		filename string
		length   int64
	}{
		{"derived negative length", "name-5", -1},
		{"derived most negative length", "name-5", math.MinInt64},
		{"derived length past exact range", "name-5", uploadRequestMaxLength + 1},
		{"derived largest int64 length", "name-5", math.MaxInt64},
		{"derived empty filename", "", 26},
		{"derived invalid UTF-8 filename", "name-\xff", 26},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := encodeUploadAllocationRequest(tc.filename, tc.length)
			assertUploadRequestRefused(t, got, err, tc.filename)
		})
	}
}

// Derived from the capture with changed IDs: the encoded request names
// exactly the supplied channel, thread and one file, and omits thread_ts only
// when no thread is supplied.
func TestUploadRequestWireCompletionPreservesFileAndTarget(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target surface.Conversation
		id     string
		title  string
		want   string
	}{
		{
			"derived changed IDs",
			surface.Conversation{Channel: "C0000000099", Thread: "1000000003.000100"},
			"F0000000099", "other title",
			`{"channel_id":"C0000000099","thread_ts":"1000000003.000100","files":[{"id":"F0000000099","title":"other title"}]}`,
		},
		{
			"derived empty thread",
			surface.Conversation{Channel: "C0000000004"},
			"F0000000057", "name-5",
			`{"channel_id":"C0000000004","files":[{"id":"F0000000057","title":"name-5"}]}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := encodeUploadCompletionRequest(tc.target, tc.id, tc.title)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(decodeUploadRequestObject(t, got), decodeUploadRequestObject(t, []byte(tc.want))) {
				t.Fatalf("encoded %s, want %s", got, tc.want)
			}
		})
	}
}

// Derived: a missing target or file identity, or invalid UTF-8 anywhere,
// produces no request, and the error quotes none of the values.
func TestUploadRequestWireCompletionRefusesMissingIdentity(t *testing.T) {
	want := loadUploadRequestCapture(t, uploadRequestDoneCapture, "files.completeUploadExternal")
	id, title := uploadRequestCapturedFile(t, want)
	ch, ts := uploadRequestString(t, want, "channel_id"), uploadRequestString(t, want, "thread_ts")
	for _, tc := range []struct {
		name   string
		target surface.Conversation
		id     string
		title  string
	}{
		{"derived empty channel", surface.Conversation{Thread: ts}, id, title},
		{"derived empty file ID", surface.Conversation{Channel: ch, Thread: ts}, "", title},
		{"derived empty title", surface.Conversation{Channel: ch, Thread: ts}, id, ""},
		{"derived invalid UTF-8 channel", surface.Conversation{Channel: ch + "\xff", Thread: ts}, id, title},
		{"derived invalid UTF-8 thread", surface.Conversation{Channel: ch, Thread: ts + "\xff"}, id, title},
		{"derived invalid UTF-8 file ID", surface.Conversation{Channel: ch, Thread: ts}, id + "\xff", title},
		{"derived invalid UTF-8 title", surface.Conversation{Channel: ch, Thread: ts}, id, title + "\xff"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := encodeUploadCompletionRequest(tc.target, tc.id, tc.title)
			assertUploadRequestRefused(t, got, err, tc.target.Channel, tc.target.Thread, tc.id, tc.title)
		})
	}
}
