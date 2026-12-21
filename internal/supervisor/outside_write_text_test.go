package supervisor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/approvaltext"
	"github.com/yousan/hataori/internal/control"
)

// markedText is the end of the refusal of a marked write for err, the
// reason approvaltext gives.
func markedText(err string) string {
	return "start an unmarked conversation in another chat thread (" + err + ")"
}

func TestOutsideMarkedWriteRefusesLargeOrInvisibleText(t *testing.T) {
	big := strings.Repeat("a", approvaltext.MaxBytes+1)
	tooBig := markedText("text exceeds 32768 bytes")
	for _, mode := range []string{Watch, Propose} {
		t.Run(mode, func(t *testing.T) {
			f := newFilesFixture(t)
			put(t, f.dir, "notes/grow", "small")
			conv := f.files.API(nil, "c1", filesConv, mode)
			own := f.files.API(nil, "c1", filesOwn, mode)
			// Unmarked, the conversation keeps today's limits.
			unmarked(t, f, conv, "notes/before")
			fileMark(t, f, filesConv, "")

			f.refused(t, conv, writeOf("new-directory/deeper/big", big, ""), tooBig)
			f.refused(t, conv, writeOf("notes/grow", big, versionOf("small")), tooBig)
			f.refused(t, conv, editOf("notes/grow", "small", big), tooBig)
			if _, err := os.Lstat(filepath.Join(f.dir, "new-directory")); !os.IsNotExist(err) {
				t.Fatalf("a refused write made a directory: %v", err)
			}
			// Exactly at the limit is written.
			made(t, conv, writeOf("notes/limit", big[1:], ""))

			for text, why := range map[string]string{
				"zero\u200bwidth":      "character U+200B does not show at byte 5",
				"bidi \u202eturn":      "character U+202E does not show at byte 6",
				"control \x01 byte":    "character U+0001 does not show at byte 9",
				"nonchar \ufdd0 point": "character U+FDD0 does not show at byte 9",
				"private \ue000 use":   "character U+E000 does not show at byte 9",
			} {
				f.refused(t, conv, writeOf("new-directory/hidden", text, ""), markedText(why))
				f.refused(t, conv, editOf("notes/grow", "small", text), markedText(why))
			}
			if got, err := os.ReadFile(filepath.Join(f.dir, "notes", "grow")); err != nil || string(got) != "small" {
				t.Fatalf("a refused write changed the file: %q, %v", got, err)
			}

			// A listed emoji sequence, with its joiners and selectors, is
			// still written.
			family := "family \U0001F468‍\U0001F469‍\U0001F467 and ❤️\n"
			made(t, conv, writeOf("notes/emoji", family, ""))
			if got, err := os.ReadFile(filepath.Join(f.dir, "notes", "emoji")); err != nil || string(got) != family {
				t.Fatalf("emoji text: %q, %v", got, err)
			}
			// The own thread is not marked with its conversation.
			unmarked(t, f, own, "notes/own")
		})
	}
}

// unmarked checks that api, a conversation that is not marked, still writes
// a 40 KB file outside the user's files, and a character that does not show.
func unmarked(t *testing.T, f *filesFixture, api control.API, dir string) {
	t.Helper()
	big := strings.Repeat("b", 40<<10)
	made(t, api, writeOf(dir+"/big", big, ""))
	if got, err := os.ReadFile(filepath.Join(f.dir, filepath.FromSlash(dir), "big")); err != nil || string(got) != big {
		t.Fatalf("%s/big: %d bytes, %v", dir, len(got), err)
	}
	made(t, api, writeOf(dir+"/hidden", "zero\u200bwidth", ""))
}

func TestOutsideMarkedTextRecheckedWithWriteRecord(t *testing.T) {
	ctx := context.Background()
	f := newFilesFixture(t)
	put(t, f.dir, "notes/grow", "small")
	old, err := f.conv.Files(ctx, readOf("notes/grow"))
	if err != nil {
		t.Fatal(err)
	}
	marked := false
	f.files.Hook = func(step string) {
		if step == "opening" && !marked {
			marked = true
			fileMark(t, f, filesConv, "")
		}
	}
	big := strings.Repeat("c", 40<<10)
	_, err = f.conv.Files(ctx, writeOf("notes/grow", big, old.File.Version))
	if err == nil || !strings.HasSuffix(err.Error(), markedText("text exceeds 32768 bytes")) {
		t.Fatalf("write after its conversation became marked: %v", err)
	}
	if !marked {
		t.Fatal("the conversation was not marked during the write")
	}
	if got, err := os.ReadFile(filepath.Join(f.dir, "notes", "grow")); err != nil || string(got) != "small" {
		t.Fatalf("the file changed: %.20q, %v", got, err)
	}
}
