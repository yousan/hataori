package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

type versionTextExample struct {
	Name, Agent, Installed, Verified, EN, JA string
}

// The expected bytes are the inventory's examples, whose English is checked
// there against the pre-catalog producer's fmt.Sprintf format.
func versionTextExamples(t *testing.T) []versionTextExample {
	t.Helper()
	b, err := os.ReadFile("textcatalog/testdata/version/examples.json")
	if err != nil {
		t.Fatal(err)
	}
	var examples []versionTextExample
	if err := json.Unmarshal(b, &examples); err != nil || len(examples) != 5 {
		t.Fatalf("examples: %d, %v", len(examples), err)
	}
	return examples
}

// Exercise selection at the real delivery boundary: the owner's direct
// conversation through the outbox.
func TestUnverifiedCLINoticeLanguage(t *testing.T) {
	const preCatalog = "%s confined launch refused: installed CLI %q; verified CLI %q. Pin the verified executable and apply any adapter command change using your normal operations procedure before closing and reopening the failed thread."
	for _, tc := range []struct {
		instance, person string
		ja               bool
	}{{"", "", false}, {"en", "", false}, {"ja", "", true}, {"", "ja", true}, {"en", "ja", true}, {"ja", "en", false}} {
		t.Run(fmt.Sprintf("%q/%q", tc.instance, tc.person), func(t *testing.T) {
			f := newFront(t, workspaces{})
			reportLanguage(f, tc.instance, tc.person)
			examples := versionTextExamples(t)
			for i, ex := range examples {
				if err := f.fe.TellOwnerUnverifiedCLI(context.Background(), fmt.Sprintf("unverified-cli:%d", i), ex.Agent, ex.Installed, ex.Verified); err != nil {
					t.Fatal(err)
				}
			}
			var posts []surface.Message
			waitFor(t, "notices", func() bool {
				calls, _ := f.dmPosts()
				posts = posts[:0]
				for _, c := range calls {
					posts = append(posts, c.Message)
				}
				return len(posts) >= len(examples)
			})
			if len(posts) != len(examples) {
				t.Fatalf("owner got %d posts, want %d", len(posts), len(examples))
			}
			// The outbox does not keep the order notices were queued in.
			want := make(map[string]int)
			for _, ex := range examples {
				text := ex.EN
				if tc.ja {
					text = ex.JA
				} else if text != fmt.Sprintf(preCatalog, ex.Agent, ex.Installed, ex.Verified) {
					t.Fatalf("%s: example English is not the pre-catalog text", ex.Name)
				}
				want[text]++
			}
			for _, got := range posts {
				if want[got.Text] == 0 || len(got.Choices) != 0 || len(got.Links) != 0 {
					t.Errorf("unexpected notice %+v", got)
				}
				want[got.Text]--
			}
		})
	}
}

// The unchecked-CLI notice names the agent and the version in the owner's
// language, through the owner's direct conversation.
func TestUncheckedCLINoticeLanguage(t *testing.T) {
	for _, tc := range []struct {
		instance, person, want string
	}{
		{"", "", "hataori is running with agent-x CLI 2.1.999, a version that this build of hataori was not checked with. There is nothing you need to do now. If a thread does not start or shows wrong output, update hataori, or install CLI version 2.1.5, the newest one this build was checked with."},
		{"en", "ja", "hataori は agent-x の CLI 2.1.999 で動いています。この hataori のビルドでは確認していないバージョンですが、今すぐ何かをする必要はありません。スレッドが始まらない、または表示がおかしいときは、hataori を更新するか、このビルドで確認した最新のバージョン 2.1.5 の CLI を入れてください。"},
	} {
		t.Run(fmt.Sprintf("%q/%q", tc.instance, tc.person), func(t *testing.T) {
			f := newFront(t, workspaces{})
			reportLanguage(f, tc.instance, tc.person)
			if err := f.fe.TellOwnerUncheckedCLI(context.Background(), "unchecked-cli:agent-x:2.1.999", "agent-x", "2.1.999", "2.1.5"); err != nil {
				t.Fatal(err)
			}
			var posts []surface.Message
			waitFor(t, "notice", func() bool {
				calls, _ := f.dmPosts()
				posts = posts[:0]
				for _, c := range calls {
					posts = append(posts, c.Message)
				}
				return len(posts) >= 1
			})
			if len(posts) != 1 || posts[0].Text != tc.want {
				t.Fatalf("owner got %+v, want one %q", posts, tc.want)
			}
		})
	}
}
