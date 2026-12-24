package verdict

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"lapilli.dev/internal/rules"
)

// summaryID is the characters of an incident's id the summary line keeps.
var summaryID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)

// MarkdownLimit is the most bytes CompareMarkdown writes: under the 65,536
// characters GitHub takes in a comment, the least of the hosts a pull
// request is kept on, with room for a line or two of a tool's own.
const MarkdownLimit = 64000

// SummaryLine starts CompareMarkdown's first line, which is the summary as
// JSON: [//]: # (lapilli-compare {"nothing_changed":false,...}). A link
// reference definition, which every host's Markdown reads and shows
// nothing of; HTML comments some show as text.
const SummaryLine = "[//]: # (lapilli-compare "

// NothingChangedHeading is the heading CompareMarkdown writes when nothing
// that decides when a rule fires changed: the whole comment is it, the
// summary line above it, and one line below, with a line more when there is a
// track record (trackLine), and the scenarios' results when a test file the
// change edited was run.
const NothingChangedHeading = "### Lapilli backtest: nothing changed"

// CompareMarkdown writes a comparison as Markdown, ready to post as a
// comment on a pull request or a merge request, times in loc: the summary
// line, a heading with the period and its zone, how many of the rules that
// differ couldn't be replayed (as the summary's unreplayed), the totals,
// the rules that differ as a table, those that couldn't be replayed, with
// why, those that fire as they did folded in <details>, and the incidents
// caught differently. At
// most MarkdownLimit bytes: what doesn't fit is left out, and a note says
// how much.
//
// Rule names, labels, reasons and incidents come from whoever wrote the
// rules, in a pull request someone outside may have opened. Each is
// written as a code span (md), in which no host reads Markdown or HTML,
// mentions (@user, @org/team), references (#123) or links: none can ping
// anyone, link anywhere, break a table, or hide what follows.
func CompareMarkdown(w io.Writer, c *Comparison, loc *time.Location) error {
	const stamp = "2006-01-02 15:04"
	s := c.Summary
	if s == nil {
		cc := *c
		cc.Summarize(true)
		s = cc.Summary
	}
	// The summary line holds nothing but a few characters a reader takes it
	// by: an incident id past them is left out of it, the report has it.
	sl := *s
	if s.Incident != nil && !summaryID.MatchString(s.Incident.ID) {
		inc := *s.Incident
		inc.ID = ""
		sl.Incident = &inc
	}
	line, err := json.Marshal(&sl)
	if err != nil {
		return err
	}
	var parts []mdPart
	text := func(s string) { parts = append(parts, mdPart{head: s}) }
	text(SummaryLine + string(line) + ")\n")
	if s.NothingChanged || c.Before == nil || c.After == nil {
		text(NothingChangedHeading + "\n\n")
		text(fmt.Sprintf("Nothing that decides when the %d rules fire has changed: nothing to replay.\n", c.Same))
		if s.Incident != nil {
			text(fmt.Sprintf("\nIncident %s: nothing that decides when a rule fires differs, so the change can't move it.\n", md(s.Incident.ID, 100, false)))
		}
		// But a scenario's test file the change edited, run before and
		// after.
		if c.Expectations != nil && len(c.Expectations.Results) > 0 {
			text("\n")
			parts = append(parts, expectationsPart(c.Expectations))
		}
		text(c.trackLine())
		return writeParts(w, parts, MarkdownLimit)
	}
	p := c.parts()
	judged := c.judged()
	by := ""
	if c.JudgedBy == JudgedByServe {
		by = ", judged by lapilli serve's record"
	}
	if c.NoEnd {
		text(fmt.Sprintf("### Lapilli backtest, from %s %s%s\n\n", c.From.In(loc).Format(stamp), Zone(loc, c.From, c.From), by))
	} else {
		text(fmt.Sprintf("### Lapilli backtest, %s → %s %s%s\n\n", c.From.In(loc).Format(stamp), c.To.In(loc).Format(stamp), Zone(loc, c.From, c.To), by))
	}
	if s := c.pagesLine(); s != "" {
		text(fmt.Sprintf("**%s**\n\n", s))
	}
	text(fmt.Sprintf("Rules compared: **%d changed, %d added, %d taken away**, %s%d the same.", p.changed, p.added, p.gone, readRecordingClause(p.byRecording), c.Same))
	switch {
	case c.noRecord():
		text(" " + c.noRecordText())
	case !judged:
		text(" No incidents were given: the firings are counted, not judged.")
	}
	text("\n\n")
	if len(p.broken) > 0 {
		// Said here, as its count, and below once, with why: a long table
		// shouldn't hide that the numbers leave rules out.
		left := "are"
		if len(p.broken) == 1 {
			left = "is"
		}
		text(fmt.Sprintf("**%d of the rules that differ couldn't be replayed**, and %s left out of what follows: the list below says why.\n\n", len(p.broken), left))
	}

	// The totals, before and after.
	totals := mdPart{head: "| | Before | After |\n|---|--:|--:|\n", foot: "\n", noun: "totals"}
	firings := "Firings"
	if c.ChangedOnly {
		firings = "Firings of the changed rules"
	}
	totals.rows = append(totals.rows, fmt.Sprintf("| %s | %d | %d |\n", firings, len(c.Before.Firings), len(c.After.Firings)))
	if c.pagesLine() != "" {
		if c.pagesNotKnown() != "" {
			totals.rows = append(totals.rows, "| Pages, worked out | not known | not known |\n")
		} else {
			totals.rows = append(totals.rows, fmt.Sprintf("| Pages, worked out | %d | %d |\n", c.Before.Notifications.Paged, c.After.Notifications.Paged))
		}
	}
	for _, sev := range severityCounts(c.Before, c.After) {
		name := "no severity"
		if sev.name != "" {
			name = "Severity " + md(sev.name, 60, true)
		}
		totals.rows = append(totals.rows, fmt.Sprintf("| %s | %d | %d |\n", name, sev.before, sev.after))
	}
	n := len(c.Before.Incidents)
	if judged && n > 0 && !c.ChangedOnly {
		count := func(r *Report, f func(IncidentResult) bool) int {
			m := 0
			for _, in := range r.Incidents {
				if f(in) {
					m++
				}
			}
			return m
		}
		totals.rows = append(totals.rows, fmt.Sprintf("| Incidents with no alert, of %d | %d | %d |\n", n,
			count(c.Before, IncidentResult.knownMissed), count(c.After, IncidentResult.knownMissed)))
		// Not known, as Text says "?": no rule replayed caught them, and a
		// rule that couldn't be replayed may have.
		if b, a := count(c.Before, IncidentResult.unknown), count(c.After, IncidentResult.unknown); b+a > 0 {
			totals.rows = append(totals.rows, fmt.Sprintf("| Incidents not known: no alert from the rules replayed, a rule couldn't be replayed | %d | %d |\n", b, a))
		}
		if b, a := count(c.Before, IncidentResult.OnlyNoisy), count(c.After, IncidentResult.OnlyNoisy); b+a > 0 {
			totals.rows = append(totals.rows, fmt.Sprintf("| Incidents caught only by noisy rules | %d | %d |\n", b, a))
		}
	}
	parts = append(parts, totals)
	// The one incident asked about (--incident), before anything that can
	// run long.
	if c.IncidentChange != nil {
		parts = append(parts, incidentChangePart(c.IncidentChange, loc))
	}
	// The weeks, a handful of rows, before the tables that can run long:
	// a comment too large is cut from its end.
	if c.ByWeek != nil {
		parts = append(parts, byWeekMarkdown(c, loc))
	}
	// What the change does to what the rules are expected to do: right
	// after the totals, as a reviewer's first question.
	if c.Expectations != nil {
		parts = append(parts, expectationsPart(c.Expectations))
	}
	// And whether it leaves an incident caught by no rule, which fails the
	// run (--fail-missed).
	if s.MissedChecked {
		parts = append(parts, missedPart(c, loc))
	}

	if len(p.shown) > 0 {
		sev := slices.ContainsFunc(p.shown, func(rc RuleChange) bool {
			return rc.Before != nil && rc.Before.Severity != "" || rc.After != nil && rc.After.Severity != ""
		})
		// With responses, Actionable beside precision, before Refired, as
		// Text has it.
		resp := c.Before.hasResponses() || c.After.hasResponses()
		withActionable := func(row []string, cell string) []string {
			if !resp {
				return row
			}
			return slices.Insert(row, len(row)-1, cell)
		}
		pages := c.pagesLine() != ""
		withPaged := func(row []string, cell string) []string {
			if !pages {
				return row
			}
			return slices.Insert(row, len(row)-1, cell)
		}
		unj := judged && anyUnjudged(p.shown)
		head := withPaged(withActionable(judgedColumns(judged, unj, withSeverity(sev, "Rule", "Severity", stoneHead(unj, "Fired", "○ Caught", "● Nothing", "? Not judged", "Precision", "Refired")...)), "Actionable"), "Paged")
		align := []string{"---"}
		if sev {
			align = append(align, "---")
		}
		for range head[len(align):] {
			align = append(align, "--:")
		}
		rules := mdPart{head: "#### Rules that differ\n\n" + mdRow(head) + mdRow(align), foot: "\n", noun: "rules that differ"}
		for _, rc := range p.shown {
			rules.rows = append(rules.rows, mdRow(withPaged(withActionable(judgedColumns(judged, unj, withSeverity(sev, md(rc.Rule, 200, true)+mdThrough(rc), mdSeverities(rc), stones(rc, unj)...)), actionables(rc)), pagedCells(c, rc))))
		}
		parts = append(parts, rules)
	}
	if len(c.Recording) > 0 {
		recs := mdPart{head: fmt.Sprintf("#### Recording rules that differ\n\n%s\n\n", RecordingNote), foot: "\n", noun: "recording rules that differ"}
		for _, r := range c.Recording {
			// A row a recording rule, its list in it: a cut never splits
			// them, and its note counts recording rules.
			row := fmt.Sprintf("- %s in %s: %s\n", md(r.Record, 200, false), md(r.Group, 100, false), r.Change)
			for _, n := range r.NotReplayed[:min(len(r.NotReplayed), 10)] {
				row += fmt.Sprintf("  - %s: replayed against what was recorded, %s\n", md(n.Rule, 200, false), md(n.Why, 300, false))
			}
			if more := max(len(r.NotReplayed)-10, 0) + r.NotReplayedMore; more > 0 {
				row += fmt.Sprintf("  - and %d more replayed against what was recorded\n", more)
			}
			recs.rows = append(recs.rows, row)
		}
		parts = append(parts, recs)
	}
	if n := p.limited(); n > 0 {
		text(fmt.Sprintf("%d of the rules that differ are in a group with a limit, which the replay doesn't hold them to: past it, Prometheus drops all of a rule's alerts.\n\n", n))
	}
	if searched := c.searchedRules(); len(searched) > 0 {
		for i := range searched {
			searched[i].Rule = md(searched[i].Rule, 200, false)
			searched[i].SearchedBy = md(searched[i].SearchedBy, 200, false)
		}
		var said strings.Builder
		unseen(&said, english, searched)
		text(said.String() + "\n")
	}
	if len(p.broken) > 0 {
		// A row a rule, its reasons on each side in it: a note that leaves
		// rows out counts rules.
		broken := mdPart{head: fmt.Sprintf("#### Could not replay %s\n\n", plural(len(p.broken), "rule", "rules")), foot: "\n", noun: "rules that couldn't be replayed"}
		for _, rc := range p.broken {
			var why []string
			for _, side := range []struct {
				name string
				r    *RuleResult
			}{{"before", rc.Before}, {"after", rc.After}} {
				if side.r != nil && side.r.Unsupported != "" {
					why = append(why, side.name+": "+md(side.r.Unsupported, 300, false))
				}
			}
			broken.rows = append(broken.rows, fmt.Sprintf("- %s, %s\n", md(rc.Rule, 200, false), strings.Join(why, "; ")))
		}
		parts = append(parts, broken)
	}
	if len(p.alike) > 0 {
		keep := "keep the same stones"
		if !judged {
			keep = "fire as they did"
		}
		alike := mdPart{head: fmt.Sprintf("<details><summary>%d changed rules %s</summary>\n\n", len(p.alike), keep),
			foot: "\n</details>\n\n", noun: "changed rules that " + keep}
		for _, rc := range p.alike {
			alike.rows = append(alike.rows, "- "+md(rc.Rule, 200, false)+mdThrough(rc)+"\n")
		}
		parts = append(parts, alike)
	}
	if len(p.alikeRead) > 0 {
		keep := "keep the same stones"
		if !judged {
			keep = "fire as they did"
		}
		read := mdPart{head: fmt.Sprintf("<details><summary>%d rules that read a recording rule that differs %s</summary>\n\n", len(p.alikeRead), keep),
			foot: "\n</details>\n\n", noun: "rules that read a recording rule that differs and " + keep}
		for _, rc := range p.alikeRead {
			read.rows = append(read.rows, "- "+md(rc.Rule, 200, false)+mdThrough(rc)+"\n")
		}
		parts = append(parts, read)
	}

	if judged && n > 0 {
		switch {
		case len(c.Incidents) == 0:
			text("Every incident is caught as it was.\n\n")
		default:
			catches := func(cs []Catch) string {
				if len(cs) == 0 && c.ChangedOnly {
					return "no changed rule fired"
				}
				if len(cs) == 0 {
					return "✗ nothing fired"
				}
				return mdCatches(cs, c.matchOf())
			}
			incs := mdPart{head: "#### Incidents caught differently\n\n" + mdRow([]string{"Incident", "Start", "Before", "After"}) +
				mdRow([]string{"---", "---", "---", "---"}), foot: "\n", noun: "incidents"}
			for _, ic := range c.Incidents {
				name := md(ic.ID, 100, true)
				if ic.Title != "" {
					name += " " + md(ic.Title, 200, true)
				}
				incs.rows = append(incs.rows, mdRow([]string{name, ic.Start.In(loc).Format(stamp), catches(ic.Before), catches(ic.After)}))
			}
			parts = append(parts, incs)
		}
		// The one incident's view holds every rule, those left alone too.
		if c.ChangedOnly && c.IncidentChange == nil {
			text("Rules left alone weren't replayed (`--changed-only`): incidents show the changed rules' catches alone.\n")
		}
	}
	if s := c.dependsTooMany(); s != "" {
		text("\n" + strings.Replace(s, "--depends:", "`--depends`:", 1) + "\n")
	}
	if said := passedOver(c.PassedOver); said != "" {
		text("\nPassed over, reading the rules: " + said + ".\n")
	}
	text(c.trackLine())
	// Last: a comment too large is cut from its end, and the rooms are the
	// part to lose first.
	if c.RoomCounts != nil {
		parts = append(parts, roomsMarkdown(c))
	}
	if c.SweepCounts != nil {
		parts = append(parts, sweepsMarkdown(c)...)
	}
	return writeParts(w, parts, MarkdownLimit)
}

// trackLine is the track record as the comment's last line, with a blank
// one before it; "" when there is none. It is a part of its own, written
// whole or not at all, so a comment cut short for room stays valid.
func (c *Comparison) trackLine() string {
	if s := c.TrackRecord.Text(); s != "" {
		return "\n" + s + "\n"
	}
	return ""
}

// mdCatches is the rules that caught an incident, each with how long it
// took, for a cell of a table.
func mdCatches(cs []Catch, match []string) string {
	var out []string
	for _, k := range cs {
		out = append(out, md(k.Rule, 200, true)+" "+Delay(k.Delay)+k.marksWith(match, dependencyMarkMD, english))
	}
	return strings.Join(out, ", ")
}

// dependencyMarkMD is DependencyMark for a Markdown cell: each service on
// the path as a code span, escaped as a rule's name is, as a service's name
// is whatever a label's value was.
func dependencyMarkMD(path []string) string {
	if len(path) == 1 && path[0] == ThroughGraph {
		return "via the service graph"
	}
	parts := make([]string, len(path))
	for i, v := range path {
		parts[i] = md(v, 200, true)
	}
	return "via " + strings.Join(parts, " → ")
}

// missedPart says what HoldMissed found (--fail-missed): the incidents a
// rule caught before the change that no rule catches after it, which fail
// the run, or that there is none.
func missedPart(c *Comparison, loc *time.Location) mdPart {
	notKnown := ""
	if s := c.MissedNotKnownText(); s != "" {
		notKnown = strings.Replace(s, "(--fail-unreplayed ", "(`--fail-unreplayed` ", 1) + "\n\n"
	}
	if s := c.MissedByDependencyText(); s != "" {
		notKnown += strings.Replace(s, "--depends-count-catches counts", "`--depends-count-catches` counts", 1) + "\n\n"
	}
	if len(c.Missed) == 0 {
		if notKnown != "" {
			return mdPart{head: notKnown}
		}
		return mdPart{head: "Every incident a rule caught before the change is caught after it too (`--fail-missed`).\n\n"}
	}
	head := fmt.Sprintf("#### Caught before, by no rule after\n\n**This run fails** (`--fail-missed`): %d incidents a rule caught before the change are caught by no rule after it%s.\n\n",
		len(c.Missed), c.leftAloneToo()) + notKnown + mdRow([]string{"Incident", "Start", "Caught before by"}) + mdRow([]string{"---", "---", "---"})
	part := mdPart{head: head, foot: "\n", noun: "incidents caught by no rule after"}
	for _, ic := range c.Missed {
		name := md(ic.ID, 100, true)
		if ic.Title != "" {
			name += " " + md(ic.Title, 200, true)
		}
		part.rows = append(part.rows, mdRow([]string{name, ic.Start.In(loc).Format("2006-01-02 15:04"), mdCatches(ic.Before, c.matchOf())}))
	}
	return part
}

// passedOver says what reading each set's files passed over, as
// Comparison.PassedOver holds it: Lapilli's own words and counts.
func passedOver(by map[string]string) string {
	var said []string
	for _, side := range []struct{ key, name string }{{"rules", "the rules proposed (--rules)"}, {"compare", "the rules in place (--compare)"}} {
		if s := by[side.key]; s != "" {
			said = append(said, side.name+" held "+s)
		}
	}
	return strings.Join(said, "; ")
}

// mdPart is a part of a comment: a head, rows, and a foot written after
// the rows; without rows, its head alone. A part whose head, first row and
// foot don't fit is left out whole; a row that doesn't fit is left out,
// and those after it, counted as noun.
type mdPart struct {
	head, foot string
	rows       []string
	noun       string
	// heading says head is a heading held back for the next part written:
	// it goes with the first of the parts after it that fits.
	heading bool
}

// writeParts writes parts, at most limit bytes of them: what is left out
// for want of room is said last.
func writeParts(w io.Writer, parts []mdPart, limit int) error {
	// Room for the note that says what was left out.
	const note = 400
	room := limit - note
	var b strings.Builder
	type cut struct {
		noun string
		n    int
	}
	var cuts []cut
	leave := func(noun string, n int) {
		if n == 0 {
			return
		}
		if i := slices.IndexFunc(cuts, func(c cut) bool { return c.noun == noun }); i >= 0 {
			cuts[i].n += n
			return
		}
		cuts = append(cuts, cut{noun, n})
	}
	held := ""
	for _, p := range parts {
		if p.heading {
			held = p.head
			continue
		}
		if len(p.rows) == 0 {
			if b.Len()+len(held)+len(p.head)+len(p.foot) <= room {
				b.WriteString(held + p.head + p.foot)
				held = ""
			}
			continue
		}
		if b.Len()+len(held)+len(p.head)+len(p.rows[0])+len(p.foot) > room {
			leave(p.noun, len(p.rows))
			continue
		}
		b.WriteString(held + p.head)
		held = ""
		i := 0
		for ; i < len(p.rows) && b.Len()+len(p.rows[i])+len(p.foot) <= room; i++ {
			b.WriteString(p.rows[i])
		}
		leave(p.noun, len(p.rows)-i)
		b.WriteString(p.foot)
	}
	if len(cuts) > 0 {
		var said []string
		for _, c := range cuts {
			said = append(said, fmt.Sprintf("%d %s", c.n, c.noun))
		}
		fmt.Fprintf(&b, "\n**Cut short** to keep this under %d characters: %s not shown. `lapilli verdict --compare --json` gives them all.\n",
			limit, strings.Join(said, ", "))
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// mdRow is a row of a Markdown table, its cells as they are: each made
// with md, a number, or text of Lapilli's own.
func mdRow(cells []string) string { return "| " + strings.Join(cells, " | ") + " |\n" }

// md is text from a rule file, an incident file or a server, as a Markdown
// code span: inside one, no host reads Markdown, HTML, mentions,
// references, emoji or links, so the text is shown as it is and does
// nothing. Characters that don't show, or move the text around them
// (control and format characters, line and paragraph separators, spaces
// other than the space, Hangul fillers), are shown as \u{...}, as Clean
// does for a terminal; it is cut to most characters; the fence is one backtick
// longer than the longest run of them in it. In a table, a | is escaped as
// GitHub's tables take it (\|), which every host's tables read as a | in
// the cell, not the cell's end; a backslash right before one is shown as
// \u{5c}, so that each | has one backslash before it, never more: hosts
// differ on a run of them (comrak 1.0 reads \\| as a backslash and the
// cell's end, cmark-gfm as a \| in the cell).
func md(s string, most int, table bool) string {
	// Cut before anything is made of it: a name of megabytes is read no
	// further than it is shown.
	cut := false
	if i, n := 0, 0; utf8.RuneCountInString(s) > most {
		for i = range s {
			if n == most {
				break
			}
			n++
		}
		s, cut = s[:i], true
	}
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) || unicode.Is(unicode.Zs, r) && r != ' ' ||
			r == 0x115f || r == 0x1160 || r == 0x3164 || r == 0xffa0 || r == 0x2800 {
			fmt.Fprintf(&b, "\\u{%x}", r)
			continue
		}
		b.WriteRune(r)
	}
	s = b.String()
	if r := []rune(s); len(r) > most {
		// What doesn't show, shown as \u{...}, is longer.
		s, cut = string(r[:most]), true
	}
	if cut {
		s += "…"
	}
	if s == "" {
		return "–"
	}
	if table {
		s = tablePipes(s)
	}
	run, longest := 0, 0
	for _, r := range s {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", longest+1)
	// A space each side, which the span takes off again, when it starts or
	// ends with a backtick or a space.
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") || strings.HasPrefix(s, " ") || strings.HasSuffix(s, " ") {
		s = " " + s + " "
	}
	return fence + s + fence
}

// CodeSpan is text from outside as a Markdown code span, as md makes one:
// in a table (table), each | escaped so that it can't end the cell, a
// backslash right before one shown as \u{5c}. For the descriptions serve
// writes for the change recipes' pull requests.
func CodeSpan(s string, most int, table bool) string { return md(s, most, table) }

// tablePipes escapes each | of s as \|, a backslash right before one
// written \u{5c}: in a table, every | of it has exactly one backslash
// before it.
func tablePipes(s string) string {
	if !strings.Contains(s, "|") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && i+1 < len(s) && s[i+1] == '|':
			b.WriteString(`\u{5c}`)
		case s[i] == '|':
			b.WriteString(`\|`)
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// mdSeverities is a rule's severity before → after, or the one it keeps,
// each a code span.
func mdSeverities(rc RuleChange) string {
	side := func(r *RuleResult) string {
		if r == nil || r.Severity == "" {
			return "–"
		}
		return md(r.Severity, 60, true)
	}
	b, a := side(rc.Before), side(rc.After)
	if rc.Before != nil && rc.After != nil && b == a {
		return b
	}
	return b + " → " + a
}

// severityCount is how many firings had a severity before and after.
type severityCount struct {
	name          string
	before, after int
}

// severityCounts counts the firings of each severity before and after, in
// the order of their names; none when no firing has a severity. Each
// report's severities are read from the labels it was judged with.
func severityCounts(before, after *Report) []severityCount {
	count := func(r *Report) map[string]int {
		var names []string
		if r.Settings != nil {
			names = r.Settings.SeverityLabels
		}
		m := map[string]int{}
		for _, f := range r.Firings {
			m[rules.SeverityOf(f.Labels, names)]++
		}
		return m
	}
	b, a := count(before), count(after)
	var names []string
	for _, m := range []map[string]int{b, a} {
		for k := range m {
			if !slices.Contains(names, k) {
				names = append(names, k)
			}
		}
	}
	if len(names) == 0 || len(names) == 1 && names[0] == "" {
		return nil
	}
	slices.Sort(names)
	var out []severityCount
	for _, k := range names {
		out = append(out, severityCount{k, b[k], a[k]})
	}
	return out
}

// readRecordingClause is what the rules compared line says of the rules
// alike in both sets that were replayed for a recording rule that differs,
// ending in ", " to run into what follows: nothing when there are none.
func readRecordingClause(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("%d read a recording rule that differs, ", n)
}

// mdThrough is what a table cell adds after a rule's name when it was
// replayed through recording rules: the first three, then how many more.
func mdThrough(rc RuleChange) string {
	if len(rc.Recording) == 0 {
		return ""
	}
	var names []string
	for _, r := range rc.Recording[:min(len(rc.Recording), 3)] {
		names = append(names, md(r, 200, true))
	}
	if len(rc.Recording) > 3 {
		names = append(names, fmt.Sprintf("and %d more", len(rc.Recording)-3))
	}
	return " (through " + strings.Join(names, ", ") + ")"
}
