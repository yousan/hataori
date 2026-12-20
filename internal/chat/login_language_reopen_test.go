package chat

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/relay"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// Synthetic link/device-code markers are delivered directly by the fake
// relay, not parsed agent output. Only the effective owner language changes
// across an orderly restart; the outage and surface stay the same.
func TestLoginLanguageChangesOnReopen(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		instance, person              string
		nextInstance, nextPerson      string
		beforeJapanese, afterJapanese bool
	}{
		{"owner-en-to-ja", "en", "en", "en", "ja", false, true},
		{"owner-ja-to-en", "ja", "ja", "ja", "en", true, false},
		{"fallback-en-to-ja", "en", "", "ja", "", false, true},
		{"fallback-ja-to-en", "ja", "", "en", "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			d := fake.New()
			lb := &logBuf{}
			r := &fakeRelay{}
			f, closeFront := openDirectFront(t, root, d, lb, tc.instance, tc.person, r)
			a, b := f.twoThreads(t)
			f.lost(t, a, 1)
			f.stopped(t, b, 1)
			guidance := func(ja bool) string {
				if ja {
					return fmt.Sprintf("test-instance の agent がログアウトしています。\n停止したスレッド (2 件):\n- #%d first\n- #%d second\nボタンを押すとサインインリンクを作ります。", a, b)
				}
				return fmt.Sprintf("agent on test-instance is logged out.\nStopped threads (2):\n- #%d first\n- #%d second\nPress the button for a sign-in link.", a, b)
			}
			f.waitFirst(t, "the initial notice in the old effective language", func(m surface.Message) bool {
				return m.Text == guidance(tc.beforeJapanese)
			})
			posts, _ := f.dmPosts()
			if len(posts) != 1 {
				t.Fatal("initial outage must have exactly one notice")
			}
			ref := posts[0].Ref
			markers := map[string]string{"link": syntheticMarker(t, "LINK"), "code": syntheticMarker(t, "CODE")}
			secretLink := "https://login.example.com/device?state=" + markers["link"]
			f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Link: secretLink, ShowCode: markers["code"], Expires: loginDeadline, NoCode: true})
			f.waitFirst(t, "the pre-restart link and device code", func(m surface.Message) bool {
				return strings.Contains(m.Text, secretLink) && strings.Contains(m.Text, markers["code"])
			})
			observeNoDurableMarkers(t, "active pre-restart link", root, f.fe.Outbox.Store, lb, markers)
			convs := []surface.Conversation{chanConv, {Channel: "c9"}, f.conv(a), f.conv(b)}
			noPostedMarkers(t, "before restart outside the owner conversation", d, convs, markers)
			binding := reopenLoginBinding(t, f, root)
			if len(binding) != 1 || binding[0].id != 1 || binding[0].agent != "agent" ||
				binding[0].dm != ref || binding[0].closed || binding[0].ended != "" ||
				!reflect.DeepEqual(binding[0].threads, []control.ThreadID{a, b}) {
				t.Fatal("initial notice must be bound to the one open outage and its stopped threads")
			}

			// Do not expire or finish the relay flow: its only copy of the
			// link and device code must disappear with the old front end.
			closeFront()
			observeNoDurableMarkers(t, "after old frontend close", root, nil, lb, markers)
			before := len(d.Calls(ref.Conv))
			nextRelay := &fakeRelay{}
			f, closeReopened := openDirectFront(t, root, d, lb, tc.nextInstance, tc.nextPerson, nextRelay)
			waitFor(t, "the existing notice edited after restart", func() bool {
				for _, c := range d.Calls(ref.Conv)[before:] {
					if c.Op == fake.OpEdit && c.Ref == ref {
						return true
					}
				}
				return false
			})
			observeNoDurableMarkers(t, "after language change and reopen", root, f.fe.Outbox.Store, lb, markers)
			afterBinding := reopenLoginBinding(t, f, root)
			closeReopened()
			observeNoDurableMarkers(t, "after reopened frontend close", root, nil, lb, markers)

			posts, m := f.dmPosts()
			if len(posts) != 1 || posts[0].Ref != ref {
				t.Error("restart must reuse the existing notice without a duplicate alert")
			}
			if m.Text != guidance(tc.afterJapanese) {
				t.Error("reopened notice must use the new effective language and generic sign-in guidance")
			}
			label := "New link"
			if tc.afterJapanese {
				label = "新しいリンク"
			}
			if len(m.Choices) != 1 || m.Choices[0].Label != label || m.Choices[0].Token != (loginKey{"agent", 1}).token() {
				t.Error("reopened button must use the new effective language and the same outage binding")
			}
			if !reflect.DeepEqual(afterBinding, binding) {
				t.Error("restart must retain the same open outage binding without recording successful login")
			}
			for _, c := range d.Calls(ref.Conv)[before:] {
				if hasMarker(c.Message.Text, markers) {
					t.Error("reopened guidance must contain no pre-restart secret")
				}
				if c.Op == fake.OpPost || (c.Op == fake.OpEdit && c.Ref != ref) {
					t.Error("restart must only edit the existing outage notice")
				}
			}
			noPostedMarkers(t, "after restart outside the owner conversation", d, convs, markers)
			for _, relay := range []*fakeRelay{r, nextRelay} {
				if starts, codes := relay.got(); len(starts) != 0 || len(codes) != 0 {
					t.Error("no explicit owner action: frontend must neither start login nor submit a code")
				}
			}
		})
	}
}

func reopenLoginBinding(t *testing.T, f *front, root string) []outage {
	t.Helper()
	os, err := outages(context.Background(), f.fe.Outbox.Store.DB, f.fe.Name, "")
	if err != nil {
		t.Fatal(redact(err, root))
	}
	return os
}
