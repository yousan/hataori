package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/report"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

func reportLanguage(f *front, instance, person string) {
	f.fe.Language = instance
	f.fe.People = people.New([]people.Person{{Name: "owner", Language: person, IDs: []string{"chat:" + owner}}}, "owner", nil)
}

func storedReportOffer(t *testing.T, f *front) reportOffer {
	t.Helper()
	var o reportOffer
	var raw string
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT id,count,message FROM report_offers ORDER BY id DESC LIMIT 1`).Scan(&o.id, &o.count, &raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(raw), &o.notice); err != nil {
		t.Fatal(err)
	}
	return o
}

// Expectations are the pre-localization producer's exact English bytes, not
// rendered catalog values. Exercise selection at the real delivery boundary.
func TestReportLanguageDelivery(t *testing.T) {
	for _, tc := range []struct {
		instance, person string
		ja               bool
	}{{"", "", false}, {"en", "", false}, {"ja", "", true}, {"en", "ja", true}, {"ja", "en", false}} {
		for _, summary := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%s/summary=%v", tc.instance, tc.person, summary), func(t *testing.T) {
				f := reportFront(t)
				reportLanguage(f, tc.instance, tc.person)
				if summary {
					f.fe.ReportSummary = func(context.Context, int64, uint64) (report.Draft, error) {
						t.Fatal("rendering requested a summary")
						return report.Draft{}, nil
					}
				}
				e := reportFailure(t, f, "language", "crashed")
				offer(t, f, e)
				o := storedReportOffer(t, f)
				_, m := f.dmPosts()
				if tc.ja {
					for _, want := range []string{"失敗レポートを作成できます（失敗 1 件）", "最新のスレッド: " + o.notice.Thread, "- アーキテクチャ:", "- エージェントアダプター:", "- CLI バージョン:", "- 操作:", "- 状態:", "- 日付（UTC）:", "- 失敗理由:", "自動では送信されません。"} {
						if !strings.Contains(m.Text, want) {
							t.Errorf("missing %q: %s", want, m.Text)
						}
					}
					if !strings.Contains(m.Text, "\nIssue の下書きを確認: "+o.notice.Draft.URL) || !strings.Contains(m.AttachmentText, "レポート全文") {
						t.Fatalf("untranslated navigation/fallback: %+v", m)
					}
					if summary && (m.Choices[0].Label != "エージェントに要約を依頼" || !strings.Contains(m.Text, "利用枠")) {
						t.Fatal("summary offer not localized")
					}
				} else {
					want := surface.Message{Text: fmt.Sprintf("Failure report available (%d failures). Latest thread: %s\n\n%s\nReview the draft before filing. Nothing is submitted automatically.", o.count, o.notice.Thread, o.notice.Draft.Markdown), Links: []surface.Link{{Label: "Review issue draft", URL: o.notice.Draft.URL}}}
					// Only an oversized message shows AttachmentText; it mentions a
					// summary exactly when the message carries the summary choice.
					want.AttachmentText = "This download is private; review it before sharing. Nothing is submitted automatically.\nDownload report-draft.txt for the complete report."
					if summary {
						want.Text += "\nOptional summary: sends recent thread events to your configured agent and uses your agent quota. Only if you request it."
						want.Choices = []surface.Choice{{Label: "Request agent summary", Token: fmt.Sprintf("report-summary:%d:%d", o.id, o.notice.Position)}}
						want.AttachmentText = "This download is private; review it before sharing. Nothing is submitted automatically.\nOptional summary: sends recent thread events to your configured agent and uses your agent quota. Only if you request it.\nDownload report-draft.txt for the complete report."
					}
					if !reflect.DeepEqual(m, fakeReportLinks(want)) {
						t.Fatalf("English changed:\ngot %+v\nwant %+v", m, want)
					}
				}
				d, _, err := f.fe.ReportDraft(context.Background(), int64(e.Thread), e.Pos)
				if err != nil || !reflect.DeepEqual(d, o.notice.Draft) || !strings.Contains(m.Text, d.URL) {
					t.Fatal("display changed the stored draft or issue URL")
				}
			})
		}
	}
}

func TestTrackerLanguageAllStates(t *testing.T) {
	states := []struct{ state, en, ja string }{
		{"summarizing", "Summary requested. If interrupted, it will not be repeated and nothing will be sent.", "要約を依頼しました。中断された場合は繰り返さず、何も送信しません。"},
		{"sending", "Delivery is unconfirmed. This attempt will not be repeated.", "配信は未確認です。この試行は繰り返しません。"},
		{"sent", "Sent to tracker.invalid.", "tracker.invalid に送信しました。"},
		{"automatic", "Sent automatically to tracker.invalid.", "tracker.invalid に自動で送信しました。"},
		{"no", "Nothing was sent.", "何も送信されていません。"},
		{"limited", "Hourly report limit reached (20 attempts). Nothing was sent.", "1 時間あたりのレポート上限（20 回の試行）に達しました。何も送信されていません。"},
		{"summary_failed", "The summary could not be completed. Nothing was sent.", "要約を完了できませんでした。何も送信されていません。"},
		{"unconfirmed", "Tracker delivery failed or is unconfirmed. Not retried.", "トラッカーへの配信は失敗したか、未確認です。再試行しません。"},
		{"stopped", "Automatic sending was stopped. Nothing was sent.", "自動送信は停止されました。何も送信されていません。"},
		{"unknown", "", ""},
	}
	for _, tc := range []struct {
		instance, person string
		ja               bool
	}{{"", "", false}, {"en", "", false}, {"ja", "", true}, {"en", "ja", true}, {"ja", "en", false}} {
		t.Run(tc.instance+"/"+tc.person, func(t *testing.T) {
			f, capture, calls := trackerFront(t)
			reportLanguage(f, tc.instance, tc.person)
			const privacy = "Configured note {{.host}} remains opaque."
			f.fe.ReportPrivacyNote = privacy
			offer(t, f, reportFailure(t, f, "language", "crashed"))
			o := storedReportOffer(t, f)
			_, initial := f.dmPosts()
			host := f.fe.ReportTracker.Host()
			notice := "Destination: " + host + ". Summarizing uses your configured agent and agent quota.\n" + privacy
			header := fmt.Sprintf("\n\nFailure report available (%d failures). Latest thread: %s\n\n", o.count, o.notice.Thread)
			labels := []string{"Summarize and send", "Summarize and send (always)", "Don't send"}
			if tc.ja {
				notice = "送信先: " + host + "。要約には設定済みのエージェントとその利用枠を使います。\nプライバシーに関する注記: " + privacy
				header = fmt.Sprintf("\n\n失敗レポートを作成できます（失敗 %d 件）。最新のスレッド: %s\n\n", o.count, o.notice.Thread)
				labels = []string{"要約して送信", "要約して送信（今後も常に）", "送信しない"}
			}
			if !strings.HasPrefix(initial.Text, notice+header) || len(initial.Choices) != 3 || len(initial.Links) != 0 {
				t.Fatalf("initial notice: %+v", initial)
			}
			for i, action := range []string{"once", "always", "no"} {
				want := surface.Choice{Label: labels[i], Token: fmt.Sprintf("report-send:%s:%d:%s:%d", action, o.id, f.fe.ReportTracker.Identity()[:32], o.notice.Position)}
				if initial.Choices[i] != want {
					t.Fatalf("choice: %+v", initial.Choices[i])
				}
			}
			brief := fmt.Sprintf("Failure report available (%d failures).", o.count)
			if tc.ja {
				brief = fmt.Sprintf("失敗レポートを作成できます（失敗 %d 件）。", o.count)
				if !strings.Contains(initial.Text, "このグループで最初の失敗のレポート:\n- Hataori:") || !strings.Contains(initial.Text, "- 失敗理由:") {
					t.Fatal("preview not localized")
				}
			} else if initial.Text != notice+header+"Report for the first failure in this group:\n"+o.notice.Draft.Markdown {
				t.Fatal("English preview changed")
			}
			if initial.AttachmentNotice != notice+"\n"+brief {
				t.Fatal("initial attachment notice changed")
			}
			const payload = `{"message":"English event {{.host}}","extra":{"summary":"unchanged"}}`
			for _, state := range states {
				t.Run(state.state, func(t *testing.T) {
					stored := state.state
					if stored == "automatic" {
						stored = "sent"
					}
					if _, err := f.fe.Outbox.Store.DB.Exec(`INSERT INTO report_sends(offer,destination,state,automatic,payload,host) VALUES(?,?,?,?,?,?) ON CONFLICT(offer) DO UPDATE SET state=excluded.state,automatic=excluded.automatic,payload=excluded.payload,host=excluded.host`, o.id, f.fe.ReportTracker.Identity(), stored, state.state == "automatic", payload, "tracker.invalid"); err != nil {
						t.Fatal(err)
					}
					m, err := f.fe.trackerMessage(context.Background(), o)
					if err != nil {
						t.Fatal(err)
					}
					status := state.en
					if tc.ja {
						status = state.ja
					}
					if stored != "sent" {
						if tc.ja {
							status += "試行した送信先: tracker.invalid。"
						} else {
							status += " Attempt destination: tracker.invalid."
						}
					}
					receipt := "\n\nExact event for this attempt (delivery may be unconfirmed):\n```json\n" + payload + "\n```"
					if tc.ja {
						receipt = "\n\nこの試行のイベント全文（配信は未確認の場合があります）:\n```json\n" + payload + "\n```"
					}
					want := surface.Message{Text: notice + header + status + receipt, AttachmentNotice: notice + "\n" + status}
					if tc.ja {
						want.AttachmentText = want.AttachmentNotice + "\nレポート全文は report-draft.txt をダウンロードして確認してください。"
					}
					if !reflect.DeepEqual(m, fakeReportLinks(want)) {
						t.Fatalf("state message changed:\ngot %+v\nwant %+v", m, want)
					}
				})
			}
			if calls.Load() != 0 || len(capture.events()) != 0 {
				t.Fatal("presentation performed delivery")
			}
		})
	}
}

func TestReportLanguageSummaryResults(t *testing.T) {
	for _, lang := range []string{"", "en", "ja"} {
		for _, failed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%v", lang, failed), func(t *testing.T) {
				f := reportFront(t)
				reportLanguage(f, lang, "")
				var draft report.Draft
				f.fe.ReportSummary = func(ctx context.Context, id int64, pos uint64) (report.Draft, error) {
					if failed {
						return report.Draft{}, errors.New("private-error-marker")
					}
					d, _, err := f.fe.ReportDraft(ctx, id, pos)
					draft = report.WithSummary(d, "crashed", func(string, string) string { return "https://example.invalid/draft" })
					return draft, err
				}
				e := reportFailure(t, f, "summary", "crashed")
				offer(t, f, e)
				posts, m := f.dmPosts()
				f.fe.Choice(surface.Selection{Author: fake.Person(owner), Ref: posts[0].Ref, Token: m.Choices[0].Token})
				f.fe.bg.Wait()
				posts, _ = f.dmPosts()
				if len(posts) != 2 {
					t.Fatalf("posts=%d", len(posts))
				}
				m = posts[1].Message
				if strings.Contains(m.Text, "private-error-marker") {
					t.Fatal("private error leaked")
				}
				if lang == "ja" {
					if failed {
						if !strings.HasPrefix(m.Text, "レポートの要約を完了できませんでした。何も送信されていません。") {
							t.Fatal(m.Text)
						}
					} else {
						if !strings.HasPrefix(m.Text, fmt.Sprintf("依頼した #%d のエージェント要約です。", e.Thread)) || !strings.Contains(m.Text, "- 任意のエージェント要約（機密情報を除去済み）:") || !strings.Contains(m.Text, draft.URL) {
							t.Fatal(m.Text)
						}
					}
				} else {
					want := surface.Message{Text: "The report summary could not be completed. Nothing was submitted. To explicitly try again, use hataori report THREAD --summary with the thread number from the offer."}
					if !failed {
						// The summary was already made: an oversized reply offers no summary.
						want = surface.Message{Text: fmt.Sprintf("Requested agent summary for #%d. Review before filing; nothing is submitted automatically.\n\n", e.Thread) + draft.Markdown, Links: []surface.Link{{Label: "Review issue draft", URL: draft.URL}}, AttachmentText: "This download is private; review it before sharing. Nothing is submitted automatically.\nDownload report-draft.txt for the complete report."}
					}
					if !reflect.DeepEqual(m, fakeReportLinks(want)) {
						t.Fatalf("English summary changed: %+v", m)
					}
				}
			})
		}
	}
}

func TestTrackerLanguageEventBodyUnchanged(t *testing.T) {
	var english string
	idPattern := regexp.MustCompile(`"event_id":"[0-9a-f]{32}"`)
	for _, lang := range []string{"en", "ja"} {
		f, capture, _ := trackerFront(t)
		reportLanguage(f, lang, "")
		f.fe.ReportPrivacyNote = "private-note-marker {{.host}}"
		offer(t, f, reportFailure(t, f, "private-thread-marker", "crashed"))
		_, m := trackerMessageAt(t, f, 0)
		label := "Summarize and send"
		if lang == "ja" {
			label = "要約して送信"
		}
		if m.Choices[0].Label != label {
			t.Fatal("language selection did not reach delivery")
		}
		pressTracker(t, f, trackerChoice(t, f, 0, label))
		bodies := capture.events()
		if len(bodies) != 1 {
			t.Fatal("missing sent event")
		}
		// Each attempt has its own random event ID. Compare every other byte of
		// the actual HTTP body, without decoding away extra fields or whitespace.
		if len(idPattern.FindAllString(bodies[0], -1)) != 1 {
			t.Fatal("invalid event identity")
		}
		body := idPattern.ReplaceAllString(bodies[0], `"event_id":"<attempt>"`)
		if lang == "en" {
			english = body
		} else if body != english {
			t.Fatalf("language changed sent event:\nen %s\nja %s", english, body)
		}
		_, receipt := trackerMessageAt(t, f, 0)
		if !strings.Contains(receipt.Text, bodies[0]) {
			t.Fatal("receipt changed actual event bytes")
		}
		for _, private := range []string{"private-note-marker", "private-thread-marker", "要約して送信", "language", "{{.host}}"} {
			if strings.Contains(body, private) {
				t.Fatalf("event leaked %q", private)
			}
		}
	}
}

// The fake surface renders navigation as text, just as it did on main.
func fakeReportLinks(m surface.Message) surface.Message {
	for _, link := range m.Links {
		m.Text += "\n" + link.Label + ": " + link.URL
	}
	m.Links = nil
	return m
}

func TestTrackerLanguageRefreshKeepsConsent(t *testing.T) {
	f, capture, calls := trackerFront(t)
	offer(t, f, reportFailure(t, f, "first", "crashed"))
	pressTracker(t, f, trackerChoice(t, f, 0, "Summarize and send (always)"))
	if calls.Load() != 1 || len(capture.events()) != 1 {
		t.Fatal("missing initial send")
	}
	// A recipient override changes already delivered notices without another
	// failure, agent turn, send, opt-in or claim. Returning to English is exact.
	_, english := trackerMessageAt(t, f, 0)
	reportLanguage(f, "en", "ja")
	flushTracker(t, f)
	_, m := trackerMessageAt(t, f, 0)
	if !strings.Contains(m.Text, "に送信しました。") || len(m.Choices) != 1 || m.Choices[0].Label != "自動送信を停止" {
		t.Fatalf("old receipt not refreshed: %+v", m)
	}
	reportLanguage(f, "", "")
	flushTracker(t, f)
	_, m = trackerMessageAt(t, f, 0)
	if !reflect.DeepEqual(m, english) {
		t.Fatal("English receipt changed after language round trip")
	}
	reportLanguage(f, "ja", "")
	// Inspect pending before automaticReports runs; no language belongs in the
	// stored claim or consent. A new group's send remains automatic.
	e := reportFailure(t, f, "second", "login")
	if err := f.fe.reportEvent(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	o := storedReportOffer(t, f)
	m, err := f.fe.trackerMessage(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.Text, "自動レポートはまだ送信されていません（送信待ち）。") || len(m.Choices) != 1 || m.Choices[0].Label != "自動送信を停止" {
		t.Fatalf("pending: %+v", m)
	}
	flushTracker(t, f)
	flushTracker(t, f)
	_, m = trackerMessageAt(t, f, 1)
	if !strings.Contains(m.Text, "に自動で送信しました。") || !strings.Contains(m.AttachmentText, "に自動で送信しました。") || calls.Load() != 2 || len(capture.events()) != 2 {
		t.Fatalf("automatic: %+v", m)
	}
	pressTracker(t, f, trackerChoice(t, f, 1, "自動送信を停止"))
	var n int
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM report_sharing`).Scan(&n); err != nil || n != 0 {
		t.Fatal("localized Stop did not revoke consent")
	}
	if calls.Load() != 2 || len(capture.events()) != 2 {
		t.Fatal("language change repeated delivery")
	}
}

func TestTrackerLanguageDisabledAndPreviousDestination(t *testing.T) {
	for _, lang := range []string{"", "ja"} {
		t.Run(lang, func(t *testing.T) {
			f, _, _ := trackerFront(t)
			reportLanguage(f, lang, "")
			offer(t, f, reportFailure(t, f, "previous", "crashed"))
			o := storedReportOffer(t, f)
			if _, err := f.fe.Outbox.Store.DB.Exec(`INSERT INTO report_sends(offer,destination,state) VALUES(?,'old-destination','no')`, o.id); err != nil {
				t.Fatal(err)
			}
			f.fe.ReportTracker = nil
			flushTracker(t, f)
			_, m := trackerMessageAt(t, f, 0)
			header := fmt.Sprintf("\n\nFailure report available (%d failures). Latest thread: %s\n\n", o.count, o.notice.Thread)
			notice := "Tracker sending is disabled."
			status := "Nothing was sent. Attempt destination: the previous destination (host unavailable)."
			if lang == "ja" {
				notice = "トラッカーへの送信は無効です。"
				header = fmt.Sprintf("\n\n失敗レポートを作成できます（失敗 %d 件）。最新のスレッド: %s\n\n", o.count, o.notice.Thread)
				status = "何も送信されていません。試行した送信先: 以前の送信先（ホスト名は不明）。"
			}
			if m.Text != notice+header+status || m.AttachmentNotice != notice+"\n"+status || len(m.Choices) != 0 || len(m.Links) != 0 {
				t.Fatalf("disabled: %+v", m)
			}
		})
	}
}

func TestReportLanguageDraftDisplayDoesNotTranslateProse(t *testing.T) {
	f := reportFront(t)
	reportLanguage(f, "ja", "")
	e := reportFailure(t, f, "draft", "crashed")
	d, _, err := f.fe.ReportDraft(context.Background(), int64(e.Thread), e.Pos)
	if err != nil {
		t.Fatal(err)
	}
	// Repeated label-like text inside the reason or summary is opaque. The
	// display must not replace it, re-scrub it, or alter legacy/truncated bytes.
	const opaque = "- Operation: value {{.host}}\n- Failure reason:\n"
	d.Markdown = strings.Replace(d.Markdown, "crashed", opaque+"[truncated]", 1)
	d = report.WithSummary(d, opaque, nil)
	original := d
	text := f.fe.reportText()
	shown := text.draft(d)
	if text.err != nil || !reflect.DeepEqual(d, original) || !strings.Contains(shown, opaque+"[truncated]") || !strings.Contains(shown, d.Summary) || !strings.Contains(shown, "- 操作: start") {
		t.Fatalf("draft boundary: %s", shown)
	}
	// Unknown old layouts remain opaque instead of guessing where prose starts.
	d.Markdown = "Legacy text\n" + d.Markdown
	if got := text.draft(d); !strings.HasPrefix(got, "Legacy text\n- Hataori:") || !strings.Contains(got, "- Operation: start") {
		t.Fatal("legacy prose guessed as fields")
	}
}
