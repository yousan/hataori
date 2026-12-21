package control

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// A skip code is optional metadata: it survives the encoding pending, first
// and held inputs store their files in, and EventFiles, which still drops directories, while older
// stored files without it decode as before (#2292).
func TestInputFileReasonCodeRoundTrip(t *testing.T) {
	files := []InputFile{
		{Name: "picture.png", Path: "/instance/state/sessions/1/attachments/m-0-picture.png", Size: 3, SHA256: "abc"},
		{Name: "archive.zip", Reason: "unsupported file type", ReasonCode: SkipUnsupportedType},
		{Name: "old.txt", Reason: "not fetched"},
	}
	b, err := json.Marshal(files)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(b), `"reason_code"`) != 1 {
		t.Fatalf("code written for a file without one: %s", b)
	}
	var back []InputFile
	if err := json.Unmarshal(b, &back); err != nil || !reflect.DeepEqual(back, files) {
		t.Fatalf("stored files changed: %+v %v", back, err)
	}
	var legacy []InputFile
	if err := json.Unmarshal([]byte(`[{"name":"old.txt","reason":"copy expired at session storage limit"}]`), &legacy); err != nil || legacy[0].ReasonCode != "" || legacy[0].Reason != "copy expired at session storage limit" {
		t.Fatalf("legacy file: %+v %v", legacy, err)
	}
	public := EventFiles(files)
	if public[0].Path != "m-0-picture.png" || public[1].ReasonCode != SkipUnsupportedType || public[1].Reason != "unsupported file type" || public[2].ReasonCode != "" {
		t.Fatalf("event files: %+v", public)
	}
	if files[0].Path != "/instance/state/sessions/1/attachments/m-0-picture.png" {
		t.Fatal("EventFiles changed the stored files")
	}
	b, _ = json.Marshal(public)
	if strings.Contains(string(b), "/instance") {
		t.Fatalf("event exposes a directory: %s", b)
	}
	// Agent input is unchanged: it names the English reason only.
	if got := FileLines(files[1:2]); got != "\nAttachment \"archive.zip\" skipped: unsupported file type" {
		t.Fatalf("agent input changed: %q", got)
	}
}
