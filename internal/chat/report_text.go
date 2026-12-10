package chat

import (
	"embed"
	"io/fs"
	"strings"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
	"github.com/yousan/hataori/internal/report"
)

// Only presentation families are embedded here; the catalog loader stays
// independent of configuration and of the text selected by each producer.
//
//go:embed textcatalog/data/report.json textcatalog/data/tracker.json textcatalog/data/reportdisplay.json
var reportTextFiles embed.FS

var loadReportText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(reportTextFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

type reportText struct {
	catalog  *textcatalog.Catalog
	language string
	err      error
}

func (f *FrontEnd) reportText() *reportText {
	language, err := f.MessageLanguage(f.People.Owner())
	t := &reportText{language: language, err: err}
	if err == nil {
		t.catalog, t.err = loadReportText()
	}
	return t
}

// Collect render errors before any message is delivered. Parameters are
// inserted once and never interpreted as templates or translated content.
func (t *reportText) render(id string, params ...string) string {
	if t.err != nil {
		return ""
	}
	values := make(map[string]string, len(params)/2)
	for i := 0; i < len(params); i += 2 {
		values[params[i]] = params[i+1]
	}
	var text string
	text, t.err = t.catalog.Render(id, t.language, values)
	return text
}

// Translate only the generated field labels at their known positions in a
// display copy. Keep values, scrubbed/truncated prose, the persisted draft,
// issue URL and tracker event unchanged, including legacy draft contents.
func (t *reportText) draft(d report.Draft) string {
	if t.language == "en" {
		return d.Markdown
	}
	fields := []struct{ label, id string }{
		{"Hataori", "hataori"}, {"OS", "os"}, {"Architecture", "architecture"},
		{"Agent adapter", "adapter"}, {"CLI version", "cli_version"},
		{"Operation", "operation"}, {"State", "state"}, {"Date (UTC)", "date"},
		{"Failure reason", "reason"},
	}
	lines := strings.SplitN(d.Markdown, "\n", len(fields)+1)
	if len(lines) == len(fields)+1 {
		valid := true
		for i, field := range fields {
			valid = valid && strings.HasPrefix(lines[i], "- "+field.label+":")
		}
		if valid {
			for i, field := range fields {
				lines[i] = "- " + t.render("reportdisplay."+field.id) + strings.TrimPrefix(lines[i], "- "+field.label)
			}
		}
	}
	text := strings.Join(lines, "\n")
	const summary = "\n- Optional agent summary (scrubbed):\n\n```text\n"
	tail := summary + d.Summary + "\n```\n"
	if d.Summary != "" && strings.HasSuffix(text, tail) {
		text = strings.TrimSuffix(text, tail) + "\n- " + t.render("reportdisplay.summary") + ":\n\n```text\n" + d.Summary + "\n```\n"
	}
	return text
}

func (t *reportText) attachmentReview(summary bool) string {
	text := t.render("reportdisplay.attachment_review")
	if summary {
		text += t.render("report.summary_offer")
	}
	return text + t.render("reportdisplay.download")
}
