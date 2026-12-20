package supervisor

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/control"
)

// forgeBudgetText is forgeText's answer to r in at most limit bytes.
//
// An answer that fits is forgeText's, byte for byte. An issue or a pull
// request that does not fit keeps, in this order of need: its identifying
// lines and one line that says how many older comments are left out; its
// newest comment, in full when it fits, otherwise its beginning; then the
// headings of its other parts; a bounded share of its body, reviews,
// changed files and checks; as many of the next newest comments as fit;
// the newest review whole; and whatever room is left goes back to the parts
// it cut. Comments on the conversation and on changed lines are one queue,
// newest first. Reviews that do not all fit keep the newest and leave out
// the oldest, with a line that says how many; any other part is cut to its
// beginning. Any other answer is cut to its beginning, as before.
//
// It renders only what forgeText renders, so withheld text stays withheld,
// and it changes nothing in a.
func forgeBudgetText(a control.ForgeAnswer, r control.ForgeRequest, limit int) string {
	text := forgeText(a, r)
	if len(text) <= limit {
		return text
	}
	var d budgetDoc
	switch {
	case a.Issue != nil:
		d = issueBudget(a)
	case a.Pull != nil:
		d = pullBudget(a)
	default:
		return cut(text, limit)
	}
	// d.fit keeps to limit; cut only guards a limit too small for the
	// identifying lines.
	return cut(d.fit(limit), limit)
}

// budgetDoc is an issue's or a pull request's answer in the parts that
// forgeBudgetText weighs.
type budgetDoc struct {
	head     string          // the identifying lines
	sections []budgetSection // below head, in the order they are shown
	comments []budgetComment // of every list, each list in the forge's order
}

// budgetSection is one part of the answer below its identifying lines.
type budgetSection struct {
	name string // how the omission line names it when it is left out
	head string // its heading lines, shown whenever it is
	body string // what may be cut to its beginning; "" for a comment list
	note string // the line that ends a cut body; of items, the longest that leads them
	tail string // its last lines, shown whenever it is: that the forge had more
	list int    // the comment list it shows, or -1
	div  int    // its first share of the room left: 1/div of it

	// items, when there are any, are body in its parts: cut, it keeps the
	// newest of them rather than its beginning.
	items []budgetItem
	lead  int // the room its newest item needs to be whole
}

// budgetItem is one part of a section's body that newestItems keeps or
// leaves out.
type budgetItem struct {
	at   time.Time
	text string
}

// budgetComment is one comment as its list shows it.
type budgetComment struct {
	list, index int
	created     time.Time
	text        string
}

const (
	bodyNote    = "    (Cut: only the beginning of the body is shown.)\n"
	commentNote = "    (Cut: only the beginning of this comment is shown.)\n"
	listNote    = "(Cut: only the first of these are shown.)\n"
	reviewNote  = "    (Cut: only the beginning of this review is shown.)\n"
	reviewsNote = "(Cut: the %d oldest reviews are left out.)\n"
)

func issueBudget(a control.ForgeAnswer) budgetDoc {
	i := a.Issue
	var b strings.Builder
	fmt.Fprintf(&b, "Issue #%d of %s\n", i.Number, a.Repo)
	issueLine(&b, i.ForgeIssue)
	d := budgetDoc{head: b.String()}
	d.sections = append(d.sections, bodySection(i.Withheld, i.Author, i.Body, 2))
	d.addList("Comments", i.Comments, false)
	return d
}

func pullBudget(a control.ForgeAnswer) budgetDoc {
	p := a.Pull
	var b strings.Builder
	fmt.Fprintf(&b, "Pull request #%d of %s\n", p.Number, a.Repo)
	pullLine(&b, p.ForgePull)
	fmt.Fprintf(&b, "Head: %s; merged: %t", p.Head, p.Merged)
	if p.MergeCommit != "" {
		fmt.Fprintf(&b, ", merge commit %s", p.MergeCommit)
	}
	if p.MergeState != "" {
		fmt.Fprintf(&b, "; merge state: %s", p.MergeState)
	}
	b.WriteByte('\n')
	d := budgetDoc{head: b.String()}
	d.sections = append(d.sections, bodySection(p.Withheld, p.Author, p.Body, 4))

	reviews := budgetSection{
		name: "reviews", head: fmt.Sprintf("Reviews: %d\n", len(p.Reviews.Items)),
		note: fmt.Sprintf(reviewsNote, len(p.Reviews.Items)), tail: moreLine(p.Reviews.More, "reviews"), list: -1, div: 8,
	}
	for _, v := range p.Reviews.Items {
		b.Reset()
		fmt.Fprintf(&b, "- %s by %s, %s\n", v.State, who(v.Author), when(v.Submitted))
		if v.Withheld {
			b.WriteString("    " + withheld(v.Author, "Its text is") + "\n")
		} else if v.Body != "" {
			indent(&b, v.Body)
		}
		reviews.items = append(reviews.items, budgetItem{at: v.Submitted, text: b.String()})
		reviews.body += b.String()
	}
	if o := newestFirst(reviews.items); len(o) > 0 {
		reviews.lead = len(reviews.note) + len(reviews.items[o[0]].text)
	}
	d.sections = append(d.sections, reviews)

	d.addList("Comments", p.Comments, p.Withheld)
	d.addList("Comments on changed lines", p.ReviewComments, p.Withheld)

	head := fmt.Sprintf("Changed files: %d\n", len(p.Files.Items))
	if p.Withheld && len(p.Files.Items) > 0 {
		head += withheld(p.Author, "Their paths, and the names of the head's checks, are") + "\n"
	}
	b.Reset()
	for _, f := range p.Files.Items {
		path := f.Path
		if f.Withheld {
			path = "(path withheld)"
		}
		fmt.Fprintf(&b, "- %s %s +%d -%d", f.Status, path, f.Additions, f.Deletions)
		if f.Previous != "" && !f.Withheld {
			fmt.Fprintf(&b, " (was %s)", f.Previous)
		}
		b.WriteByte('\n')
	}
	d.sections = append(d.sections, budgetSection{
		name: "changed files", head: head, body: b.String(), note: listNote,
		tail: moreLine(p.Files.More, "changed files"), list: -1, div: 16,
	})

	b.Reset()
	checkList(&b, p.Checks)
	checks := b.String()
	first := strings.IndexByte(checks, '\n') + 1
	tail := moreLine(p.Checks.More, "checks")
	d.sections = append(d.sections, budgetSection{
		name: "checks of the head", head: "Checks of the head:\n" + checks[:first],
		body: strings.TrimSuffix(checks[first:], tail), note: listNote, tail: tail, list: -1, div: 16,
	})
	return d
}

func bodySection(isWithheld bool, author control.ForgeAuthor, body string, div int) budgetSection {
	s := budgetSection{name: "body", note: bodyNote, list: -1, div: div}
	if isWithheld {
		s.head = withheld(author, "Its body is") + "\n"
		return s
	}
	var b strings.Builder
	indent(&b, body)
	s.head, s.body = "Body:\n", b.String()
	return s
}

// addList adds a comment list's section and its comments, rendered as
// commentList renders them. A withheld pull request's comments show no
// path: the path is its author's text.
func (d *budgetDoc) addList(heading string, l control.ForgeCommentList, hidePaths bool) {
	n := len(d.sections)
	d.sections = append(d.sections, budgetSection{
		name: strings.ToLower(heading), head: fmt.Sprintf("%s: %d\n", heading, len(l.Items)),
		tail: moreLine(l.More, strings.ToLower(heading)), list: n,
	})
	for i, c := range l.Items {
		var b strings.Builder
		on := ""
		if c.Path != "" && !hidePaths {
			on = " on " + c.Path
		}
		fmt.Fprintf(&b, "- by %s%s, %s\n", who(c.Author), on, when(c.Created))
		if c.Withheld {
			b.WriteString("    " + withheld(c.Author, "Its text is") + "\n")
		} else {
			indent(&b, c.Body)
		}
		d.comments = append(d.comments, budgetComment{list: n, index: i, created: c.Created, text: b.String()})
	}
}

func moreLine(isMore bool, what string) string {
	var b strings.Builder
	more(&b, isMore, what)
	return b.String()
}

// newest is the indexes of d.comments, newest first. Comments created at
// the same time are ordered by their list, then by their place in it: the
// later first.
func (d budgetDoc) newest() []int {
	order := make([]int, len(d.comments))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(x, y int) int {
		cx, cy := d.comments[x], d.comments[y]
		if c := cy.created.Compare(cx.created); c != 0 {
			return c
		}
		return cmp.Or(cmp.Compare(cy.list, cx.list), cmp.Compare(cy.index, cx.index))
	})
	return order
}

// newestFirst is the indexes of items, newest first; of items made at the
// same time, the later in the list first.
func newestFirst(items []budgetItem) []int {
	order := make([]int, len(items))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(x, y int) int {
		return cmp.Or(items[y].at.Compare(items[x].at), cmp.Compare(y, x))
	})
	return order
}

// bodyIn is s's body in at most n bytes: its beginning, or, of items, the
// newest that fit.
func (s budgetSection) bodyIn(n int) string {
	if s.items == nil {
		return cutTo(s.body, n, s.note)
	}
	return newestItems(s.items, s.body, n)
}

// newestItems is the items, whose whole text is all, in at most n bytes:
// all when it fits; otherwise a line that says how many of the oldest are
// left out, then the newest whole or its beginning, and as many of the next
// newest as fit whole, in their own order. It is "" when not even the line
// fits.
func newestItems(items []budgetItem, all string, n int) string {
	if len(all) <= n {
		return all
	}
	left := n - len(fmt.Sprintf(reviewsNote, len(items)))
	if left < 0 {
		return ""
	}
	kept := make([]string, len(items))
	for k, i := range newestFirst(items) {
		text := items[i].text
		if k == 0 {
			text = cutTo(text, left, reviewNote)
		}
		if len(text) > left || text == "" {
			break
		}
		kept[i] = text
		left -= len(text)
		if text != items[i].text {
			break // the newest is cut: no room for any other
		}
	}
	omitted := 0
	for _, k := range kept {
		if k == "" {
			omitted++
		}
	}
	var b strings.Builder
	if omitted > 0 {
		fmt.Fprintf(&b, reviewsNote, omitted)
	}
	for _, k := range kept {
		b.WriteString(k)
	}
	return b.String()
}

// omission is the one line that says how many of the comments read are
// left out, and which parts are.
func omission(limit, omitted, read int, parts []string) string {
	line := fmt.Sprintf("(Shortened to fit %d bytes: %d older comments of the %d read are left out", limit, omitted, read)
	if len(parts) > 0 {
		line += "; also left out: " + strings.Join(parts, ", ")
	}
	return line + ".)\n"
}

// fit is d in at most limit bytes, unless its identifying lines alone are
// longer.
func (d budgetDoc) fit(limit int) string {
	order := d.newest()
	shown := make([]bool, len(d.sections))
	alloc := make([]int, len(d.sections))
	kept := make([]string, len(d.comments))

	// The omission line is reserved at its longest: every part but the
	// newest comment's list left out, and every comment but the newest.
	newestList := -1
	if len(order) > 0 {
		newestList = d.comments[order[0]].list
	}
	var all []string
	for i, s := range d.sections {
		if i != newestList {
			all = append(all, s.name)
		}
	}
	left := limit - len(d.head) - len(omission(limit, max(0, len(d.comments)-1), len(d.comments), all))
	// That the forge had more comments than were read is said even of a
	// list left out.
	for _, s := range d.sections {
		if s.list >= 0 {
			left -= len(s.tail)
		}
	}

	if newestList >= 0 {
		s := d.sections[newestList]
		shown[newestList] = true
		left -= len(s.head)
		c := order[0]
		kept[c] = cutTo(d.comments[c].text, left, commentNote)
		left -= len(kept[c])
	}
	if left < 0 {
		left = 0
	}

	// grant lets section i's body take up to n bytes, as far as there is
	// room, and charges what it then takes.
	grant := func(i, n int) {
		s := d.sections[i]
		used := len(s.bodyIn(alloc[i]))
		n = min(n, used+left)
		if n <= alloc[i] {
			return
		}
		alloc[i] = n
		left -= len(s.bodyIn(n)) - used
	}

	// The headings of the other parts, each with the least of its body.
	for i, s := range d.sections {
		if shown[i] {
			continue
		}
		need := len(s.head)
		if s.list < 0 {
			alloc[i] = min(len(s.body), len(s.note))
			need += len(s.tail) + len(s.bodyIn(alloc[i]))
		}
		if need <= left {
			shown[i] = true
			left -= need
		} else {
			alloc[i] = 0
		}
	}

	// A first share for each body, so none crowds out the comments.
	room := left
	for i, s := range d.sections {
		if !shown[i] || s.list >= 0 || alloc[i] >= len(s.body) {
			continue
		}
		grant(i, min(len(s.body), max(alloc[i], room/s.div)))
	}

	// The older comments, newest first, while they fit whole.
	if len(order) > 0 && kept[order[0]] != "" {
		for _, c := range order[1:] {
			bc := d.comments[c]
			if !shown[bc.list] || len(bc.text) > left {
				break
			}
			kept[c] = bc.text
			left -= len(bc.text)
		}
	}

	// What is left goes first to the newest items whole, then back to the
	// bodies, in order.
	for i, s := range d.sections {
		if shown[i] && s.list < 0 && s.lead > 0 {
			grant(i, min(len(s.body), s.lead))
		}
	}
	for i, s := range d.sections {
		if shown[i] && s.list < 0 {
			grant(i, len(s.body))
		}
	}

	omitted := 0
	for _, k := range kept {
		if k == "" {
			omitted++
		}
	}
	var gone []string
	for i, s := range d.sections {
		if !shown[i] {
			gone = append(gone, s.name)
		}
	}
	var b strings.Builder
	b.WriteString(d.head)
	b.WriteString(omission(limit, omitted, len(d.comments), gone))
	d.render(&b, shown, alloc, kept)
	return b.String()
}

// render writes the sections shown, each body cut to its allotment, and
// the comments kept; of a comment list left out, it still writes that the
// forge had more.
func (d budgetDoc) render(b *strings.Builder, shown []bool, alloc []int, kept []string) {
	for i, s := range d.sections {
		if !shown[i] {
			if s.list >= 0 {
				b.WriteString(s.tail)
			}
			continue
		}
		b.WriteString(s.head)
		if s.list < 0 {
			b.WriteString(s.bodyIn(alloc[i]))
		}
		for c, bc := range d.comments {
			if bc.list == i {
				b.WriteString(kept[c])
			}
		}
		b.WriteString(s.tail)
	}
}

// whole is d with nothing cut and no omission line: forgeText's answer.
func (d budgetDoc) whole() string {
	shown := make([]bool, len(d.sections))
	alloc := make([]int, len(d.sections))
	for i, s := range d.sections {
		shown[i], alloc[i] = true, len(s.body)
	}
	kept := make([]string, len(d.comments))
	for i, c := range d.comments {
		kept[i] = c.text
	}
	var b strings.Builder
	b.WriteString(d.head)
	d.render(&b, shown, alloc, kept)
	return b.String()
}

// cutTo is text in at most n bytes: text when it fits, otherwise its
// beginning, cut at a character and ended with note on a line of its own;
// note alone when no text fits beside it, and "" when not even note does.
func cutTo(text string, n int, note string) string {
	if len(text) <= n {
		return text
	}
	if n < len(note) {
		return ""
	}
	end := n - len(note) - 1 // the beginning may need a newline of its own
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	if end <= 0 {
		return note
	}
	s := text[:end]
	if !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	return s + note
}
