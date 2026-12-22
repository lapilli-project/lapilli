package verdict

import (
	"cmp"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"lapilli.dev/internal/rules"
)

// SweepsMost is the most rules a comparison sweeps (--compare
// --sweep-changed): the first by name; the others are counted.
const SweepsMost = 3

// SweepsTitle is the lead of each rule's heading in the text and the
// Markdown: "Around HighErrorRate's change".
const SweepsTitle = "Around"

// sweepsMdTitle is the heading of the sweeps in the Markdown.
const sweepsMdTitle = "Around the changed rules"

// A Tuning is a rule a change tunes: the rule after the change, and the
// number and the "for" it had before.
type Tuning struct {
	// Rule is the rule after the change, the one a sweep replays.
	Rule rules.Rule
	// Before is its number and "for" before the change; the number is 0
	// where the rule's number isn't swept (only its "for" differs).
	Before SweepPair
	// BeforeNumbers is each of a condition's several numbers before the
	// change; nil for a condition with one.
	BeforeNumbers []float64
	// Keep says only the rule's keep_firing_for differs: its number and
	// "for" are the same on both sides, and BeforeKeep is the keep it had.
	// It is swept by its keeps alone (SweepInput.KeepOnly), no grid around
	// its number and "for", which didn't move. A rule whose keep changed
	// together with its number or "for" isn't a tuning: the rule before,
	// replayed with the keep after, would not be the rule that was.
	Keep       bool
	BeforeKeep time.Duration
}

// Tunings are the rules a change tunes, of the rules that differ: the same
// condition but for its one number (SweepBound reads a bound on both sides,
// the same but its value), the same condition with another "for", or both;
// by name, as many as SweepsMost, and how many more there were. Not a rule
// whose expression changes otherwise, one added or taken away, one whose
// number changed but can't be swept (more than one number, or values that
// can't be read), one whose keep_firing_for changed together with its number
// or "for", or one whose labels or annotations alone differ: there is
// nothing around it to sweep. A rule whose keep_firing_for alone differs is
// a tuning of its own kind (Tuning.Keep).
func Tunings(gone, came []rules.Rule) (tuned []Tuning, more int) {
	before := map[string]rules.Rule{}
	for _, r := range gone {
		if _, dup := before[r.Name]; dup {
			before[r.Name] = rules.Rule{} // told apart by name or not at all
			continue
		}
		before[r.Name] = r
	}
	var all []Tuning
	for _, a := range came {
		b, ok := before[a.Name]
		if !ok || b.Name == "" || a.Unsupported != "" || b.Unsupported != "" {
			continue
		}
		if t, ok := tuning(b, a); ok {
			all = append(all, t)
		}
	}
	slices.SortStableFunc(all, func(x, y Tuning) int { return strings.Compare(x.Rule.Name, y.Rule.Name) })
	if len(all) > SweepsMost {
		return all[:SweepsMost], len(all) - SweepsMost
	}
	return all, 0
}

// tuning says whether a is b with another number, another "for", or both,
// and nothing about its condition changed.
func tuning(b, a rules.Rule) (Tuning, bool) {
	if b.KeepFiringFor != a.KeepFiringFor {
		return keepTuning(b, a)
	}
	if !sameButTuned(b, a) {
		return Tuning{}, false
	}
	if a.Graph != nil || b.Graph != nil {
		if a.Graph == nil || b.Graph == nil {
			return Tuning{}, false
		}
		// A Grafana rule's number is in its steps: the same steps but for its
		// one number (SweepBound reads the same one on both sides), another
		// "for", or both.
		same := rules.SameGraph(a.Graph, b.Graph)
		if len(a.Bounds()) > 1 {
			return tuningSeveral(b, a, same)
		}
		ba, _, oka := SweepBound(a)
		bb, _, okb := SweepBound(b)
		switch {
		case same && a.For == b.For:
			return Tuning{}, false
		case same:
			t := Tuning{Rule: a, Before: SweepPair{For: b.For}}
			if oka {
				t.Before.Number = ba.Value
			}
			return t, true
		case !oka || !okb || ba.Op != bb.Op || ba.At != bb.At || ba.Of != bb.Of || ba.Value == bb.Value && a.For == b.For:
			return Tuning{}, false
		case !rules.SameGraph(a.WithBound(ba, 1).Graph, b.WithBound(bb, 1).Graph):
			return Tuning{}, false
		}
		return Tuning{Rule: a, Before: SweepPair{Number: bb.Value, For: b.For}}, true
	}
	if a.Monitor != nil || b.Monitor != nil {
		// A monitor has no "for": it is tuned when its one number is, the
		// rest of it the same.
		if a.Monitor == nil || b.Monitor == nil {
			return Tuning{}, false
		}
		ba, _, oka := SweepBound(a)
		bb, _, okb := SweepBound(b)
		if !oka || !okb || ba.Op != bb.Op || ba.Value == bb.Value || a.WithBound(ba, 1).Digest != b.WithBound(bb, 1).Digest {
			return Tuning{}, false
		}
		return Tuning{Rule: a, Before: SweepPair{Number: bb.Value}}, true
	}
	if a.Expr == b.Expr {
		if a.For == b.For {
			return Tuning{}, false
		}
		t := Tuning{Rule: a, Before: SweepPair{For: b.For}}
		if bound, _, ok := SweepBound(a); ok {
			t.Before.Number = bound.Value
		}
		return t, true
	}
	ba, _, oka := SweepBound(a)
	bb, _, okb := SweepBound(b)
	if !oka || !okb || ba.Op != bb.Op || ba.At != bb.At || ba.Of != bb.Of || ba.Value == bb.Value && a.For == b.For {
		return Tuning{}, false
	}
	// The condition apart from its number: written with the same one.
	if a.WithBound(ba, 1).Expr != b.WithBound(bb, 1).Expr {
		return Tuning{}, false
	}
	return Tuning{Rule: a, Before: SweepPair{Number: bb.Value, For: b.For}}, true
}

// keepTuning says whether a is b with another keep_firing_for and nothing
// else that decides when it fires or what its alerts carry: its number, its
// "for" and the rest of its condition are the same. Both must be a rule whose
// source sets one.
func keepTuning(b, a rules.Rule) (Tuning, bool) {
	if !a.KeepSettable() || !b.KeepSettable() || a.For != b.For {
		return Tuning{}, false
	}
	x, y := b, a
	x.KeepFiringFor, y.KeepFiringFor = 0, 0
	if !sameButTuned(x, y) {
		return Tuning{}, false
	}
	if a.Graph != nil || b.Graph != nil {
		if a.Graph == nil || b.Graph == nil || !rules.SameGraph(a.Graph, b.Graph) {
			return Tuning{}, false
		}
	} else if a.Expr != b.Expr {
		return Tuning{}, false
	}
	return Tuning{Rule: a, Before: SweepPair{For: b.For}, Keep: true, BeforeKeep: b.KeepFiringFor}, true
}

// tuningSeveral is tuning of a Grafana rule whose condition has several
// numbers: the same condition but for numbers a sweep moves, another "for",
// or both.
func tuningSeveral(b, a rules.Rule, same bool) (Tuning, bool) {
	now, was := a.Bounds(), b.Bounds()
	if len(now) != len(was) {
		return Tuning{}, false
	}
	nums, _, _ := SweepNumbers(a)
	t := Tuning{Rule: a, Before: SweepPair{For: b.For}}
	old, changed := map[int]float64{}, false
	for i, x := range now {
		y := was[i]
		if x.At != y.At || x.Op != y.Op || x.Of != y.Of {
			return Tuning{}, false
		}
		t.BeforeNumbers = append(t.BeforeNumbers, y.Value)
		old[x.At] = y.Value
		if x.Value != y.Value {
			// A number no sweep moves: the rule before would be beside rows
			// that never differ in it.
			if i >= len(nums) || nums[i].WhyNot != "" {
				return Tuning{}, false
			}
			changed = true
		}
	}
	switch {
	case !changed && (!same || a.For == b.For):
		return Tuning{}, false
	case changed && !rules.SameGraph(a.WithNumbers(old).Graph, b.Graph):
		return Tuning{}, false
	}
	return t, true
}

// sameButTuned says a is b but for its condition's number and its "for":
// nothing else that changes how or when it fires, or what its alerts carry,
// differs (its keep_firing_for, group, interval, query offset, limit,
// placement, labels, group labels, source of data and what a Grafana rule
// starts its alerts afresh on), so that the rule before, replayed with the
// settings of the rule after, is the rule that was.
func sameButTuned(b, a rules.Rule) bool {
	x, y := b, a
	x.Expr, y.Expr = "", ""
	x.For, y.For = 0, 0
	// A Grafana rule's digest and fingerprint change with its "for".
	x.Digest, y.Digest = "", ""
	x.Exact, y.Exact = "", ""
	x.Fingerprint, y.Fingerprint = "", ""
	return x.Exactly() == y.Exactly() && x.Placed == y.Placed && x.Phase == y.Phase && x.Alert == y.Alert
}

// SweepTally counts what --compare --sweep-changed did (Summary.Sweeps):
// the rules swept, those with a row that does better than the change and
// holds (on the last 7 days, or, with a period under 14 days, on the days
// there are), the rules that tune and weren't swept, and whether the
// bounds or the time ran out first.
type SweepTally struct {
	Swept  int  `json:"swept"`
	Better int  `json:"better"`
	More   int  `json:"more"`
	Cut    bool `json:"cut,omitempty"`
}

// Better are the rows of a sweep of a change that do better than the
// change (the row marked as it is) on the days chosen on, and hold on the
// last 7 days; with a period under 14 days, those better on the days there
// are. The rule before may be one. Best first, as Front orders them.
func (r *SweepReport) Better() []SweepRow { return r.better(r.Rows) }

// KeepBetter is Better of the keep_firing_for rows: those that do better
// than the rule's own keep, as the grid's rows are compared with the rule as
// it is, and hold.
func (r *SweepReport) KeepBetter() []SweepRow { return r.better(r.Keeps) }

func (r *SweepReport) better(rows []SweepRow) []SweepRow {
	var now *SweepRow
	for i := range rows {
		if rows[i].Now {
			now = &rows[i]
		}
	}
	if now == nil {
		return nil
	}
	var out []SweepRow
	for _, row := range rows {
		if row.Now || !row.Chosen.beats(now.Chosen) {
			continue
		}
		if r.CheckFrom.IsZero() || row.CheckedVsNow == "holds" {
			out = append(out, row)
		}
	}
	slices.SortStableFunc(out, func(a, b SweepRow) int {
		return cmp.Or(cmp.Compare(b.Chosen.Caught, a.Chosen.Caught), cmp.Compare(a.Chosen.Black, b.Chosen.Black))
	})
	return out
}

// Row says a row as the line of a table names it: "> 0.95 for 5m", or
// "for 5m" where the number isn't swept.
func (r *SweepReport) Row(row SweepRow) string {
	forOf := "for " + Duration(row.For)
	if row.For == 0 {
		forOf = "for none"
	}
	if len(r.Numbers) > 0 {
		if m := r.Moved(row); m != "" {
			return m + " " + forOf
		}
		return forOf
	}
	if !r.NumberSwept {
		return forOf
	}
	return r.Op + " " + Number(row.Number) + " " + forOf
}

// SetSweeps sets Sweeps, SweepsMore, SweepsCut and the tally (--compare
// --sweep-changed) from the sweeps made: more is how many rules that tune
// weren't swept, cut that the bounds or the time ran out before the rest
// were. The tally is set even when no rule was swept: it was asked. Call it
// after Summarize.
func (c *Comparison) SetSweeps(reps []*SweepReport, more int, cut bool) {
	c.Sweeps = []SweepReport{}
	t := &SweepTally{Swept: len(reps), More: more, Cut: cut}
	for _, r := range reps {
		c.Sweeps = append(c.Sweeps, *r)
		if len(r.Better()) > 0 || len(r.KeepBetter()) > 0 {
			t.Better++
		}
	}
	c.SweepsMore, c.SweepsCut, c.SweepCounts = more, cut, t
	if c.Summary != nil {
		c.Summary.Sweeps = t
	}
}

// sweepLine is the line under a rule's table: the rows that do better and
// hold, or that none does; and what is too few to go by, and what was left
// out.
func (r *SweepReport) sweepLine(say func(string) string, showAbout bool) string {
	if len(r.Rows) == 0 && len(r.Keeps) > 0 {
		return r.keepLine(say, showAbout)
	}
	return r.lineOf(r.Better(), r.Rows, say, showAbout, r.Row)
}

// KeepRow says a row of the keep_firing_fors as the line of a table names it:
// "keep_firing_for 30m".
func (r *SweepReport) KeepRow(row SweepRow) string {
	return "keep_firing_for " + Duration(row.Keep)
}

// keepLine is sweepLine of a rule swept by its keep_firing_for alone.
func (r *SweepReport) keepLine(say func(string) string, showAbout bool) string {
	return r.lineOf(r.KeepBetter(), r.Keeps, say, showAbout, r.KeepRow)
}

// lineOf is sweepLine of the rows, those of them better named by name.
func (r *SweepReport) lineOf(better, rows []SweepRow, say func(string) string, showAbout bool, name func(SweepRow) string) string {
	about := 0
	if len(rows) > 0 {
		about = rows[0].Chosen.About
	}
	var s string
	switch {
	case len(better) == 0 && r.CheckFrom.IsZero():
		s = "No row near the change is better on the days there are (under 14 days: nothing is held back)."
	case len(better) == 0:
		s = "No row near the change is better on the days chosen on and holds on the last 7."
	default:
		var names []string
		for _, row := range better[:min(len(better), 3)] {
			n := say(name(row))
			if row.Before {
				n += " (the rule before)"
			}
			names = append(names, n)
		}
		if r.CheckFrom.IsZero() {
			s = "A row better than the change on the days there are (under 14 days: nothing is held back): "
		} else {
			s = "A row better than the change on the days chosen on that holds on the last 7: "
		}
		s += strings.Join(names, ", ")
		if len(better) > 3 {
			s += fmt.Sprintf(" and %d more", len(better)-3)
		}
		s += "."
	}
	if showAbout && about < sweepFew {
		s += fmt.Sprintf(" Only %s about this rule on the days chosen on: what the rows catch is too few to go by.", plural(about, "incident is", "incidents are"))
	}
	if r.LeftOut > 0 {
		s += fmt.Sprintf(" %s further from the change weren't tried.", plural(r.LeftOut, "pair", "pairs"))
	}
	return s
}

// sweepsClosing says how many rules were swept, and how many that tune
// weren't or were cut.
func (c *Comparison) sweepsClosing() string {
	t := c.SweepCounts
	var s string
	switch {
	case t.Swept == 0 && t.More == 0:
		s = "No rule the change touches only moves its number or its \"for\": nothing to sweep."
	default:
		s = fmt.Sprintf("%s swept around its change; it picks nothing: a row better than the change that holds is one to try in a pull request.", plural(t.Swept, "rule", "rules"))
	}
	if t.More > 0 {
		s += fmt.Sprintf(" %d more %s tune %s and weren't swept.", t.More, noun(t.More, "rule", "rules"), noun(t.More, "its number or \"for\"", "their numbers or \"for\"s"))
	}
	if t.Cut {
		s += " The sweeps weren't finished in time: some are left out."
	}
	return s
}

// sweepsText writes the sweeps of a comparison for a person (--compare
// --sweep-changed).
func sweepsText(w io.Writer, c *Comparison, loc *time.Location) error {
	if c.SweepCounts == nil {
		return nil
	}
	const stamp = "2006-01-02 15:04"
	fmt.Fprintln(w)
	for i := range c.Sweeps {
		r := &c.Sweeps[i]
		fmt.Fprintln(w, SweepsTitle+" "+Clean(r.Rule)+"'s change")
		if r.CheckFrom.IsZero() {
			fmt.Fprintln(w, "Nothing is held back: the period is under 14 days. Give --since 14d or more to keep the last 7 apart.")
		} else {
			fmt.Fprintf(w, "Rows are chosen on the days before %s; the last 7 days are kept apart, to see whether they hold.\n", r.CheckFrom.In(loc).Format(stamp))
		}
		if len(r.Rows) == 0 && len(r.Keeps) > 0 {
			// Only its keep_firing_for moved: no grid around its number
			// and "for".
			if err := r.writeKeeps(w, english, "the change", "before the change", r.betterMark(), "vs the change"); err != nil {
				return err
			}
			fmt.Fprintln(w, r.keepLine(Clean, true))
			fmt.Fprintln(w)
			continue
		}
		if len(r.Numbers) > 0 {
			r.writeNumbers(w)
		} else {
			if !r.NumberSwept {
				fmt.Fprintf(w, "Only the \"for\" is swept: %s.\n", Clean(r.WhyNot))
			}
			if note := r.gridNote(); note != "" {
				fmt.Fprintln(w, note)
			}
		}
		for _, line := range r.heldLines(Clean) {
			fmt.Fprintln(w, line)
		}
		if cost := r.costLine(); cost != "" {
			fmt.Fprintln(w, cost)
		}
		if err := r.writeTable(w, "the change", "before the change", r.betterMark(), "vs the change"); err != nil {
			return err
		}
		fmt.Fprintln(w, r.sweepLine(Clean, true))
		fmt.Fprintln(w)
	}
	_, err := fmt.Fprintln(w, c.sweepsClosing())
	return err
}

// keepMarkdown is the part of the comment for a rule only its
// keep_firing_for moved: the table of keeps, as a grid's rows are written,
// the keep as it is after the change and the keep before it marked.
func (r *SweepReport) keepMarkdown(c *Comparison) mdPart {
	head := "<details><summary>" + fmt.Sprintf("Around a changed rule (%s)", plural(len(r.Keeps), "row", "rows")) + "</summary>\n\n" +
		"Around " + md(r.Rule, 200, true) + "'s change\n\n" +
		"With each keep_firing_for, its number and \"for\" as they are:\n\n"
	header := []string{"KEEP_FIRING_FOR", "Firings", "Black", "No record", "Caught", "Delay"}
	if !r.CheckFrom.IsZero() {
		header = append(header, "Last 7: black", "Caught", "Vs the change")
	}
	header = append(header, "")
	sep := make([]string, len(header))
	for j := range sep {
		sep[j] = "---"
	}
	head += mdRow(header) + mdRow(sep)
	part := mdPart{head: head, noun: "rows of sweeps"}
	for _, row := range r.Keeps {
		mark := ""
		if r.isKeepBetter(row) {
			mark = r.betterMark()
		}
		cells := r.keepCells(row, "the change", "before the change", mark)
		if c.SweepNoAbout {
			for k, cell := range cells {
				cells[k] = ofAbout.ReplaceAllString(cell, "$1")
			}
		}
		part.rows = append(part.rows, mdRow(cells))
	}
	part.foot = "\n" + r.keepLine(func(s string) string { return md(s, 100, false) }, !c.SweepNoAbout) + "\n\n</details>\n\n"
	return part
}

// ofAbout is a count of incidents caught, of those about the rule: "N of M".
var ofAbout = regexp.MustCompile(`^([0-9]+) of [0-9]+$`)

// sweepsMarkdown is the sweeps as parts of the comment, each rule's table
// folded in <details>, after the rooms. A rule's name is in no <summary>: an
// HTML block doesn't read a code span, so the summary is Lapilli's own text
// and the name is Markdown after it. The heading goes with the first table
// that fits.
func sweepsMarkdown(c *Comparison) []mdPart {
	var parts []mdPart
	for i := range c.Sweeps {
		r := &c.Sweeps[i]
		if len(r.Rows) == 0 && len(r.Keeps) > 0 {
			parts = append(parts, r.keepMarkdown(c))
			continue
		}
		head := "<details><summary>" + fmt.Sprintf("Around a changed rule (%s)", plural(len(r.Rows), "row", "rows")) + "</summary>\n\n" +
			"Around " + md(r.Rule, 200, true) + "'s change\n\n"
		if note := r.gridNote(); note != "" {
			head += note + "\n\n"
		}
		asSpan := func(s string) string { return md(s, 100, false) }
		if len(r.Numbers) > 0 {
			for k, line := range r.numberLines(asSpan) {
				head += fmt.Sprintf("%d. %s\n", k+1, line)
			}
			head += "\n"
		}
		for _, line := range r.heldLines(asSpan) {
			head += line + "\n\n"
		}
		if cost := r.costLine(); cost != "" {
			head += cost + "\n\n"
		}
		header := []string{"Number", "For", "Firings", "Black", "No record", "Caught", "Delay"}
		if !r.CheckFrom.IsZero() {
			header = append(header, "Last 7: black", "Caught", "Vs the change")
		}
		header = append(header, "")
		sep := make([]string, len(header))
		for j := range sep {
			sep[j] = "---"
		}
		head += mdRow(header) + mdRow(sep)
		part := mdPart{head: head, noun: "rows of sweeps"}
		rows, _ := r.shown(true)
		for _, row := range rows {
			mark := ""
			if r.isBetter(row) {
				mark = r.betterMark()
			}
			cells := r.rowCells(row, "the change", "before the change", mark)
			// What a condition compares is from the rule: a code span.
			if len(r.Numbers) > 0 {
				if m := r.Moved(row); m != "" {
					cells[0] = md(m, 200, true)
				}
			}
			if c.SweepNoAbout {
				for k, cell := range cells {
					cells[k] = ofAbout.ReplaceAllString(cell, "$1")
				}
			}
			part.rows = append(part.rows, mdRow(cells))
		}
		foot := "\n"
		if n := r.moreOnFront(rows); n > 0 {
			foot += fmt.Sprintf("%d more on the front, in `--json`.\n\n", n)
		}
		foot += r.sweepLine(func(s string) string { return md(s, 100, false) }, !c.SweepNoAbout) + "\n\n</details>\n\n"
		part.foot = foot
		parts = append(parts, part)
	}
	closing := c.sweepsClosing() + "\n\n"
	if len(parts) == 0 {
		return []mdPart{{head: "#### " + sweepsMdTitle + "\n\n" + closing}}
	}
	return append([]mdPart{{head: "#### " + sweepsMdTitle + "\n\n", heading: true}}, append(parts, mdPart{head: closing})...)
}
