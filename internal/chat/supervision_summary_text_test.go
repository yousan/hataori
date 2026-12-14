package chat

import (
	"context"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/store"
)

// opaque looks like markup, a template and a mention; composition must
// pass it through unchanged.
const opaque = "値 {{.count}} {{if .x}} `approve` <@123>\n/end %d %s"

func TestDigestText(t *testing.T) {
	for _, c := range []struct {
		name     string
		language string
		reports  []heldReport
		want     string
	}{
		{"one en", "en", []heldReport{{"09:05", "Done."}},
			"1 report held since the last digest:\n\n09:05\nDone."},
		{"many en", "en", []heldReport{{"09:05", "First."}, {"09:05", "First."}, {"23:59", "Third\n\nwith a blank line."}},
			"3 reports held since the last digest:\n\n09:05\nFirst.\n\n09:05\nFirst.\n\n23:59\nThird\n\nwith a blank line."},
		{"one ja", "ja", []heldReport{{"09:05", "Done."}},
			"前回のダイジェスト以降に保留された報告 1 件:\n\n09:05\nDone."},
		{"many ja", "ja", []heldReport{{"09:05", "完了。"}, {"10:00", "Done."}},
			"前回のダイジェスト以降に保留された報告 2 件:\n\n09:05\n完了。\n\n10:00\nDone."},
		{"opaque en", "en", []heldReport{{opaque, opaque}, {"", ""}},
			"2 reports held since the last digest:\n\n" + opaque + "\n" + opaque + "\n\n\n"},
		{"opaque ja", "ja", []heldReport{{opaque, opaque}},
			"前回のダイジェスト以降に保留された報告 1 件:\n\n" + opaque + "\n" + opaque},
	} {
		got, err := digestText(c.language, c.reports)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

func TestQuietEndedText(t *testing.T) {
	for _, c := range []struct {
		name     string
		language string
		named    []namedCount
		want     string
	}{
		{"one en", "en", []namedCount{{"Alice", 1}},
			"Quiet hours are over. Named during them: @Alice once."},
		{"order and repeats en", "en", []namedCount{{"Bob", 2}, {"Alice", 1}, {"Bob", 1}, {"Carol", 12}},
			"Quiet hours are over. Named during them: @Bob 2 times, @Alice once, @Bob once, @Carol 12 times."},
		{"one ja", "ja", []namedCount{{"Alice", 1}},
			"通知休止時間が終了しました。その間に名前が挙がった人: @Alice 1 回。"},
		{"order and repeats ja", "ja", []namedCount{{"ボブ", 3}, {"Alice", 1}, {"ボブ", 3}},
			"通知休止時間が終了しました。その間に名前が挙がった人: @ボブ 3 回, @Alice 1 回, @ボブ 3 回。"},
		{"opaque en", "en", []namedCount{{opaque, 2}},
			"Quiet hours are over. Named during them: @" + opaque + " 2 times."},
		{"opaque ja", "ja", []namedCount{{opaque, 1}},
			"通知休止時間が終了しました。その間に名前が挙がった人: @" + opaque + " 1 回。"},
	} {
		got, err := quietEndedText(c.language, c.named)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

// Neither composes anything from nothing or in a language the catalog
// does not have: an empty or unknown language is not taken as English.
func TestSupervisionSummaryTextRefuses(t *testing.T) {
	for _, language := range []string{"", "fr", "EN"} {
		if got, err := digestText(language, []heldReport{{"09:05", "Done."}}); err == nil {
			t.Errorf("digest in %q: %q", language, got)
		}
		if got, err := quietEndedText(language, []namedCount{{"Alice", 1}}); err == nil {
			t.Errorf("quiet end in %q: %q", language, got)
		}
	}
	if got, err := digestText("en", nil); err == nil {
		t.Errorf("empty digest: %q", got)
	}
	if got, err := quietEndedText("en", nil); err == nil {
		t.Errorf("empty quiet end: %q", got)
	}
}

// In English both are byte for byte what the current producers post, given
// the rows those producers select.
func TestSupervisionSummaryTextMatchesTheProducers(t *testing.T) {
	ctx := context.Background()
	f := newFront(t, workspaces{})
	id, _ := f.started(t)
	at := func(hour, minute int) int64 {
		return time.Date(2026, 1, 2, hour, minute, 0, 0, f.fe.zone()).UnixMilli()
	}
	held := []struct {
		due, pos, at int64
		text         string
	}{
		{10, 1, at(9, 5), "Only one."},
		{20, 2, at(9, 5), "First."},
		{20, 3, at(13, 30), opaque},
		{20, 4, at(23, 59), "Third\n\nwith a blank line."},
	}
	named := []struct {
		end   int64
		name  string
		times int64
	}{
		{10, "Alice", 1},
		{20, "Alice", 1},
		{20, "Bob", 2},
		{20, opaque, 12},
	}
	if err := f.core.Store.Update(ctx, func(tx *store.Tx) error {
		for _, h := range held {
			if _, err := tx.ExecContext(ctx, `INSERT INTO chat_held (client, thread, due_at, pos, at, text) VALUES ('chat', ?, ?, ?, ?, ?)`,
				int64(id), h.due, h.pos, h.at, h.text); err != nil {
				return err
			}
		}
		for i, n := range named {
			if _, err := tx.ExecContext(ctx, `INSERT INTO chat_named (client, thread, end_at, name, times, pos) VALUES ('chat', ?, ?, ?, ?, ?)`,
				int64(id), n.end, n.name, n.times, 100+i); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var digests []dueDigest
	var ends []dueQuietEnd
	if err := f.core.Store.Update(ctx, func(tx *store.Tx) error {
		var err error
		if digests, err = f.fe.dueDigests(ctx, tx, 30, 0); err != nil {
			return err
		}
		ends, err = f.fe.dueQuietEnds(ctx, tx, 30, 0)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(digests) != 2 || len(ends) != 2 {
		t.Fatalf("%d digests, %d quiet ends", len(digests), len(ends))
	}
	for i, reports := range [][]heldReport{
		{{"09:05", "Only one."}},
		{{"09:05", "First."}, {"13:30", opaque}, {"23:59", "Third\n\nwith a blank line."}},
	} {
		got, err := digestText("en", reports)
		if err != nil {
			t.Fatal(err)
		}
		if got != digests[i].text {
			t.Errorf("digest %d:\n got %q\nwant %q", i, got, digests[i].text)
		}
	}
	for i, rows := range [][]namedCount{
		{{"Alice", 1}},
		{{"Alice", 1}, {"Bob", 2}, {opaque, 12}},
	} {
		got, err := quietEndedText("en", rows)
		if err != nil {
			t.Fatal(err)
		}
		if got != ends[i].text {
			t.Errorf("quiet end %d:\n got %q\nwant %q", i, got, ends[i].text)
		}
	}
}
