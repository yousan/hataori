package chat

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// fileNoticeCase is one of the five notices that say a file was not posted:
// ready sets the front end so that fileRows draws it and gives the paths it
// draws it from; en is the notice as it was before the catalog, byte for
// byte, and ja the catalog's Japanese, with the same file name, size and
// limit inserted as they are in English.
type fileNoticeCase struct {
	id    string
	ready func(t *testing.T, f *front) []string
	en    string
	ja    string
}

// fileNoticeCases gives the five notices, each from the paths and the front
// end that draws it.
func fileNoticeCases(t *testing.T) []fileNoticeCase {
	t.Helper()
	return []fileNoticeCase{
		{
			id: "file.place_unchecked",
			ready: func(t *testing.T, f *front) []string {
				ws, _, _, opt := withDirs(t)
				opt(f.fe)
				f.fe.FileRoots = func(context.Context, control.ThreadID, int64) ([]string, error) {
					return nil, errors.New("the place cannot be checked")
				}
				return []string{write(t, filepath.Join(ws, "report.txt"), 10)}
			},
			en: "File report.txt was not posted: its place cannot be checked.",
			ja: "ファイル report.txt は投稿されませんでした。保存場所を確認できません。",
		},
		{
			id: "file.outside_confined_dir",
			ready: func(t *testing.T, f *front) []string {
				ws, _, outside, opt := withDirs(t)
				opt(f.fe)
				f.fe.FileRoots = func(context.Context, control.ThreadID, int64) ([]string, error) {
					return []string{ws}, nil
				}
				f.fe.ConfinedFiles = func(context.Context, control.ThreadID) (bool, error) { return true, nil }
				return []string{write(t, filepath.Join(outside, "report.txt"), 10)}
			},
			en: "File report.txt was not posted: only files in this thread's directory are posted.",
			ja: "ファイル report.txt は投稿されませんでした。このスレッドのディレクトリにあるファイルだけが投稿されます。",
		},
		{
			id: "file.outside_roots",
			ready: func(t *testing.T, f *front) []string {
				_, _, outside, opt := withDirs(t)
				opt(f.fe)
				return []string{write(t, filepath.Join(outside, "report.txt"), 10)}
			},
			en: "File report.txt was not posted: it is outside the workspace and the session's directory.",
			ja: "ファイル report.txt は投稿されませんでした。ワークスペースとセッションのディレクトリの外にあります。",
		},
		{
			id: "file.over_size_limit",
			ready: func(t *testing.T, f *front) []string {
				ws, _, _, opt := withDirs(t)
				opt(f.fe)
				l := fake.DefaultLimits
				l.MaxFileBytes = 1000
				f.driver.SetLimits(l)
				return []string{write(t, filepath.Join(ws, "big.bin"), 5000)}
			},
			en: "File big.bin was not posted: 5 KiB is over the limit of 1 KiB.",
			ja: "ファイル big.bin は投稿されませんでした。サイズ 5 KiB が上限 1 KiB を超えています。",
		},
		{
			id: "file.unreadable",
			ready: func(t *testing.T, f *front) []string {
				ws, _, _, opt := withDirs(t)
				opt(f.fe)
				// A directory stands where the agent handed over a file: it
				// is inside the roots and cannot be read as one.
				dir := filepath.Join(ws, "report.txt")
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				return []string{dir}
			},
			en: "File report.txt was not posted: it cannot be read.",
			ja: "ファイル report.txt は投稿されませんでした。読み取れません。",
		},
	}
}

// With no language set, each notice is the words it was before the catalog
// (#3007), byte for byte; in a scope set to ja it is the catalog's Japanese,
// while a thread of another scope with no language set stays English. The
// file name, and the size and its limit, are the same in both.
func TestFileNoticesFollowTheScopeLanguage(t *testing.T) {
	for _, c := range fileNoticeCases(t) {
		t.Run(c.id, func(t *testing.T) {
			f := activityFront(t)
			paths := c.ready(t, f)
			for _, scope := range []struct{ name, id, want string }{
				{"a scope with no language", "c2", c.en},
				{"a Japanese scope", channel, c.ja},
			} {
				rows := f.fe.fileRows(context.Background(), control.Event{Thread: 7, Pos: 123, Scope: scope.id},
					surface.Conversation{Channel: scope.id}, 1, paths, "")
				var got []string
				for _, r := range rows {
					got = append(got, r.Message.Text)
				}
				if len(got) != 1 || got[0] != scope.want {
					t.Errorf("%s in %q: %q, want %q", c.id, scope.name, got, scope.want)
				}
			}
		})
	}
}

// The notice of a file_out event is in the language of the event's scope,
// which the store gives the thread: Japanese in a scope set to ja, English
// in another scope with no language set. Which files are posted is the
// same: the file outside the roots is refused in both.
func TestFileNoticeIsInTheThreadScopesLanguage(t *testing.T) {
	_, _, outside, opt := withDirs(t)
	f := activityFront(t, opt)
	secret := write(t, filepath.Join(outside, "secret.txt"), 10)
	for _, scope := range []struct{ id, want string }{
		{channel, "ファイル secret.txt は投稿されませんでした。ワークスペースとセッションのディレクトリの外にあります。"},
		{"c2", "File secret.txt was not posted: it is outside the workspace and the session's directory."},
	} {
		id := f.startedIn(t, surface.Conversation{Channel: scope.id})
		f.event(t, id, "file_out", map[string]any{"file": secret})
		f.postedUntil(t, id, scope.want)
		var got []string
		for _, c := range fileCalls(f, id) {
			got = append(got, c.Message.Text)
		}
		if len(got) != 1 || got[0] != scope.want {
			t.Errorf("scope %q: %q, want %q", scope.id, got, scope.want)
		}
	}
}
