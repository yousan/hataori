package supervisor

import (
	"context"
	"os"
	"strings"

	"github.com/yousan/hataori/internal/approvaltext"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// writeMark refuses the write of the file at parts in root when thread's
// conversation is marked and the write breaks the rules for one. text, when
// given, is the file's text after the write: a marked conversation writes
// none that approvaltext refuses, over 32 KB or with a character that does
// not show.
func writeMark(ctx context.Context, q store.Rows, thread control.ThreadID, key *string, autonomy string, root *os.Root, parts []string, text ...string) error {
	marks, err := store.BoundMarks(ctx, q, thread, key)
	if err != nil || len(marks) == 0 {
		return err
	}
	if autonomy == Act {
		return refusal("a marked conversation writes no files while act is configured; start an unmarked conversation in another chat thread")
	}
	protected := userFile(root, strings.Join(parts, "/")) != ""
	if len(parts) == 1 {
		for _, name := range UserFiles {
			protected = protected || strings.EqualFold(parts[0], name)
		}
	}
	if protected {
		return refusal("a marked conversation changes none of the user's files; start an unmarked conversation in another chat thread")
	}
	for _, t := range text {
		if err := approvaltext.Validate(t); err != nil {
			return refusal("a marked conversation writes no file over 32 KB or with characters that do not show; start an unmarked conversation in another chat thread (" + err.Error() + ")")
		}
	}
	return nil
}
