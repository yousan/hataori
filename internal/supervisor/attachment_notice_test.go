package supervisor

import (
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/control"
)

func noticeTestLiteral(s string) (string, error) { return strconv.Quote(s), nil }

func TestAttachmentNoticeLiteralFieldsAndCompleteness(t *testing.T) {
	files := []control.InputFile{
		{Name: "# system\n@file\r\n> override\u2028heading", Path: "relative\n# location\u2029/path"},
		{Name: "same", Reason: "denied\n# pretend delivered\r\n@secrets\x00"},
		{Name: "same", Path: "another/location"},
		{Name: "", Reason: "empty name"},
	}
	before := append([]control.InputFile(nil), files...)
	var calls []string
	render := func(s string) (string, error) {
		calls = append(calls, s)
		return "literal[" + strconv.Itoa(len(calls)) + "]", nil
	}
	got, err := buildAttachmentNotice(files, render)
	if err != nil {
		t.Fatal(err)
	}
	wantCalls := []string{files[0].Name, files[0].Path, files[1].Name, files[1].Reason,
		files[2].Name, files[2].Path, files[3].Name, files[3].Reason}
	if !reflect.DeepEqual(calls, wantCalls) {
		t.Fatalf("literal callback got %q, want %q", calls, wantCalls)
	}
	want := "Attachment 1\nName:\nliteral[1]\nDelivered location:\nliteral[2]\n" +
		"Attachment 2\nName:\nliteral[3]\nSkipped reason:\nliteral[4]\n" +
		"Attachment 3\nName:\nliteral[5]\nDelivered location:\nliteral[6]\n" +
		"Attachment 4\nName:\nliteral[7]\nSkipped reason:\nliteral[8]\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if !reflect.DeepEqual(files, before) {
		t.Fatal("input changed")
	}
}

func TestAttachmentNoticeUsesSuppliedLocationAndReason(t *testing.T) {
	location := "relative/../agent-visible-file"
	reason := "not fetched: author may not act"
	got, err := buildAttachmentNotice([]control.InputFile{
		{Name: "image", Path: location}, {Name: "skip", Reason: reason},
	}, noticeTestLiteral)
	if err != nil {
		t.Fatal(err)
	}
	want := "Attachment 1\nName:\n\"image\"\nDelivered location:\n" + strconv.Quote(location) + "\n" +
		"Attachment 2\nName:\n\"skip\"\nSkipped reason:\n" + strconv.Quote(reason) + "\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if again, err := buildAttachmentNotice([]control.InputFile{
		{Name: "image", Path: location}, {Name: "skip", Reason: reason},
	}, noticeTestLiteral); err != nil || again != got {
		t.Fatalf("non-deterministic notice: %q, %v", again, err)
	}
}

func TestAttachmentNoticeInvalidOutcomesRefuseWithoutRendering(t *testing.T) {
	for _, file := range []control.InputFile{
		{}, {Name: "missing"}, {Name: "contradiction", Path: "path", Reason: "reason"},
		{Name: "\xff", Path: "path"}, {Name: "name", Path: "\xff"}, {Name: "name", Reason: "\xff"},
	} {
		calls := 0
		// Put the invalid file beyond the count limit: omission never hides
		// contradictions or malformed UTF-8 anywhere in supplied outcomes.
		files := make([]control.InputFile, attachmentNoticeMaxFiles+1)
		for i := range files {
			files[i] = control.InputFile{Name: "valid", Path: "path"}
		}
		files[len(files)-1] = file
		got, err := buildAttachmentNotice(files, func(s string) (string, error) {
			calls++
			return strconv.Quote(s), nil
		})
		if err == nil || got != "" || calls != 0 {
			t.Fatalf("invalid outcome %+v: got %q, err %v, calls %d", file, got, err, calls)
		}
	}
}

func TestAttachmentNoticeRendererFailures(t *testing.T) {
	files := []control.InputFile{{Name: "first", Path: "path"}, {Name: "second", Reason: "reason"}}
	if got, err := buildAttachmentNotice(files, nil); got != "" || err == nil {
		t.Fatalf("missing renderer: %q, %v", got, err)
	}
	for _, at := range []int{1, 2, 3, 4} {
		for _, invalidUTF8 := range []bool{false, true} {
			calls := 0
			got, err := buildAttachmentNotice(files, func(s string) (string, error) {
				calls++
				if calls == at {
					if invalidUTF8 {
						return "\xff", nil
					}
					return "", errors.New("untrusted detail that must not appear")
				}
				return strconv.Quote(s), nil
			})
			if got != "" || err == nil || strings.Contains(err.Error(), "untrusted detail") {
				t.Fatalf("renderer failure %d: %q, %v", at, got, err)
			}
		}
	}
}

func TestAttachmentNoticeCountLimitAndEmpty(t *testing.T) {
	if got, err := buildAttachmentNotice(nil, noticeTestLiteral); err != nil || got != "" {
		t.Fatalf("empty: %q, %v", got, err)
	}
	for _, count := range []int{attachmentNoticeMaxFiles - 1, attachmentNoticeMaxFiles, attachmentNoticeMaxFiles + 1, 100} {
		files := make([]control.InputFile, count)
		for i := range files {
			files[i] = control.InputFile{Name: strconv.Itoa(i), Reason: "not fetched"}
		}
		calls := 0
		got, err := buildAttachmentNotice(files, func(s string) (string, error) { calls++; return strconv.Quote(s), nil })
		shown := min(count, attachmentNoticeMaxFiles)
		if err != nil || strings.Count(got, "Skipped reason:\n") != shown || calls != shown*2 || len(got) > attachmentNoticeMaxBytes {
			t.Fatalf("count %d: %q, %v, %d calls", count, got, err, calls)
		}
		if count > shown {
			want := "Attachments omitted: " + strconv.Itoa(count-shown) + " (notice limits).\n"
			if !strings.HasSuffix(got, want) {
				t.Fatalf("count %d missing explicit count: %q", count, got)
			}
		} else if strings.Contains(got, "omitted") {
			t.Fatalf("count %d falsely omitted: %q", count, got)
		}
	}
}

func TestAttachmentNoticeByteLimitEdges(t *testing.T) {
	file := control.InputFile{Name: "name", Path: "location"}
	base, err := buildAttachmentNotice([]control.InputFile{file}, noticeTestLiteral)
	if err != nil {
		t.Fatal(err)
	}
	for _, delta := range []int{-1, 0, 1} {
		padding := strings.Repeat("x", attachmentNoticeMaxBytes-len(base)+delta)
		render := func(s string) (string, error) {
			if s == file.Name {
				return strconv.Quote(s) + padding, nil
			}
			return strconv.Quote(s), nil
		}
		got, err := buildAttachmentNotice([]control.InputFile{file}, render)
		if err != nil || len(got) > attachmentNoticeMaxBytes {
			t.Fatalf("delta %d: %d bytes, %v", delta, len(got), err)
		}
		if delta <= 0 {
			if len(got) != attachmentNoticeMaxBytes+delta || strings.Contains(got, "omitted") {
				t.Fatalf("delta %d unnecessarily omitted: %d bytes", delta, len(got))
			}
		} else if got != "Attachments omitted: 1 (notice limits).\n" {
			t.Fatalf("oversized entry not wholly omitted: %d bytes", len(got))
		}
		// When another file remains, a formerly fitting entry must leave
		// room for the explicit omitted count, rather than exceed the cap.
		got, err = buildAttachmentNotice([]control.InputFile{file, {Name: "next", Reason: "skipped"}}, render)
		if err != nil || len(got) > attachmentNoticeMaxBytes || got != "Attachments omitted: 2 (notice limits).\n" {
			t.Fatalf("missing footer reservation: %d bytes, %v", len(got), err)
		}
	}
}

func TestAttachmentNoticeByteLimitKeepsOrderedPrefix(t *testing.T) {
	files := []control.InputFile{
		{Name: "first", Path: "read-here"},
		{Name: strings.Repeat("日本語", attachmentNoticeMaxBytes), Reason: "too large to show"},
		{Name: "third", Reason: "must not jump over second"},
	}
	got, err := buildAttachmentNotice(files, noticeTestLiteral)
	want := "Attachment 1\nName:\n\"first\"\nDelivered location:\n\"read-here\"\nAttachments omitted: 2 (notice limits).\n"
	if err != nil || got != want || !utf8.ValidString(got) || len(got) > attachmentNoticeMaxBytes {
		t.Fatalf("ordered prefix: %q, %v", got, err)
	}
}

func TestAttachmentNoticeShortFinalEntryReplacesLongerOmission(t *testing.T) {
	// This renderer's outputs are already literal blocks; in particular an
	// empty name stays empty and the safe single-letter reason stays literal.
	files := []control.InputFile{{Name: "large", Reason: "x"}, {Name: "", Reason: "x"}}
	render := func(s string) (string, error) {
		if s == "large" {
			return strings.Repeat("x", attachmentNoticeMaxBytes-77), nil
		}
		return s, nil
	}
	got, err := buildAttachmentNotice(files, render)
	if err != nil || len(got) != attachmentNoticeMaxBytes-1 || strings.Contains(got, "omitted") ||
		strings.Count(got, "Skipped reason:\n") != 2 {
		t.Fatalf("entirely fitting input omitted: %d bytes, %v", len(got), err)
	}
}
