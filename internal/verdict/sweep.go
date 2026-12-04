package verdict

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/rules"
)

// SweepKept is how long the last of a period is kept apart, to see whether
// what looks best on the days before it holds; SweepPeriod the shortest
// period it is kept apart from.
const (
	SweepKept   = 7 * 24 * time.Hour
	SweepPeriod = 14 * 24 * time.Hour
)

// sweepFew is how few incidents about a rule are too few to go by.
const sweepFew = 5

// sweepRows is how many rows of the front the text shows.
const sweepRows = 12

// SweepCrossNote says a sweep's grid is a cross.
const SweepCrossNote = "The grid is a cross, not every pair: the rule's own \"for\" with each number, and its own number with each \"for\"."

// SweepBound is the number of a rule's condition lapilli verdict --sweep
// tries others for, and, when there is none, why: ok is false then, and
// why says it, as the report does.
func SweepBound(r rules.Rule) (b rules.Bound, why string, ok bool) {
	bs := r.Bounds()
	switch {
	case len(bs) == 0:
		return b, "its condition compares no number with a value", false
	case len(bs) > 1:
		return b, "its condition compares more than one number", false
	case bs[0].Unless:
		return b, "its number is on the right of unless", false
	case !bs[0].Values:
		return b, "the values it compares can't be read", false
	case bs[0].Value == 0:
		return b, "its number is 0", false
	}
	return bs[0], "", true
}

// A SweepRun is a pair of a sweep, a number and a "for", and the firings the
// rule gave with them over the period.
type SweepRun struct {
	Number  float64
	For     time.Duration
	Firings []firing.Firing
}

// A SweepInput is what Sweep needs: the rule as it is, its bound when its
// number is swept (nil when it isn't, and Why says why), each pair's
// firings, and the incidents to judge them by, with options whose From and
// To are the period.
type SweepInput struct {
	Rule      rules.Rule
	Bound     *rules.Bound
	Why       string
	Runs      []SweepRun
	Incidents []incident.Incident
	Options   Options
	// Before, when it isn't nil, is the number and the "for" the rule had
	// before a change (a comparison's --sweep-changed): added to the pairs
	// tried, and its row marked. Its number is read only where Rule's is
	// swept.
	Before *SweepPair
	// Cross says the pairs are a cross, not the grid of every number with
	// every "for": the rule's own "for" with each number, and its own number
	// with each "for" (a Grafana rule's, each pair a replay of its own). Set
	// by the sweep that chose them.
	Cross bool
	// MaxPairs, when above 0, is the most pairs tried: those nearest the
	// rule as it is, by steps of the number and then of the "for", the rule
	// as it is and Before always among them; the rest are left out
	// (SweepReport.LeftOut).
	MaxPairs int
	// LeftOut is how many pairs MaxPairs left out, set by the sweep that
	// chose them.
	LeftOut int
}

// A SweepPair is a number and a "for".
type SweepPair struct {
	Number float64
	For    time.Duration
}

// A SweepReport is what lapilli verdict --sweep says: each pair of a number
// and a "for", how the rule does with it on the days chosen on and, when
// the last of the period is kept apart, on those.
type SweepReport struct {
	Rule string    `json:"rule"`
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
	// CheckFrom is when the last days begin, kept apart; absent when the
	// period is too short for that.
	CheckFrom   time.Time `json:"check_from,omitzero"`
	NumberSwept bool      `json:"number_swept"`
	// Grid is "cross" when the pairs are the rule's own "for" with each
	// number and its own number with each "for", not every pair; absent
	// for the grid of all of them.
	Grid   string `json:"grid,omitempty"`
	WhyNot string `json:"why_not,omitempty"`
	// Op is the comparison of the number swept: ">", "<=".
	Op   string     `json:"op,omitempty"`
	Rows []SweepRow `json:"rows"`
	// LeftOut is how many pairs of the grid weren't tried, for want of room
	// (SweepInput.MaxPairs); absent when none were left out.
	LeftOut int `json:"left_out,omitempty"`
}

// A SweepRow is a pair of a number and a "for".
type SweepRow struct {
	Number float64       `json:"number,omitempty"`
	For    time.Duration `json:"for_ns"`
	Now    bool          `json:"now"`
	// Before marks the pair the rule had before the change a comparison
	// sweeps around (SweepInput.Before).
	Before  bool       `json:"before,omitempty"`
	OnFront bool       `json:"on_front"`
	Chosen  SweepPart  `json:"chosen"`
	Checked *SweepPart `json:"checked,omitempty"`
	// CheckedVsNow is holds, same or worse: how the row does on the last
	// days against the rule as it is.
	CheckedVsNow string `json:"checked_vs_now,omitempty"`
}

// A SweepPart is how a pair does over a part of the period: its firings,
// black stones, firings with no record, the incidents about the rule, those
// it caught and the median of how long from their start its catches came.
type SweepPart struct {
	Firings  int            `json:"firings"`
	Black    int            `json:"black"`
	NoRecord int            `json:"no_record"`
	About    int            `json:"about"`
	Caught   int            `json:"caught"`
	Delay    *time.Duration `json:"delay_ns,omitempty"`
}

// Sweep judges each pair on its own, its firings against every incident,
// and counts what it did in each part of the period, a firing or an
// incident belonging to the part it starts in. Rows are in the order of
// in.Runs.
func Sweep(in SweepInput) *SweepReport {
	j := NewSweepJudge(in)
	for _, run := range in.Runs {
		j.Add(run.Number, run.For, run.Firings)
	}
	return j.Report()
}

// A SweepJudge judges the pairs of a sweep one at a time, as they are
// fired, and keeps of each only what it counted and which incidents it
// caught and how soon: its firings are let go of once it is judged, so a
// sweep holds one pair's at once (replay.Sweep).
type SweepJudge struct {
	in    SweepInput
	held  bool
	pairs []sweepPair
	// incs are the incidents of the period, in the order the report lists
	// them, and labels the label sets the rule's firings had, each once.
	incs   []incident.Incident
	labels []map[string]string
	seen   map[string]bool
}

// A sweepPair is what is kept of a pair once it is judged.
type sweepPair struct {
	number float64
	forOf  time.Duration
	done   bool
	// chosen and checked count the firings by where they start, About and
	// Caught left for the report, as what the incidents are about doesn't
	// depend on the pair.
	chosen, checked SweepPart
	// caught is how soon the pair caught each incident, by its place among
	// incs.
	caught map[int]time.Duration
}

// NewSweepJudge is a judge for in, whose Runs say the pairs and the order
// of the rows: those not judged by the time of the report are judged with no
// firings. Runs' firings are Sweep's to give; Add gives a pair's.
func NewSweepJudge(in SweepInput) *SweepJudge {
	j := &SweepJudge{in: in, seen: map[string]bool{}}
	j.held = in.Options.To.Sub(in.Options.From) >= SweepPeriod
	for _, run := range in.Runs {
		j.pairs = append(j.pairs, sweepPair{number: run.Number, forOf: run.For})
	}
	return j
}

// checkFrom is when the last days begin, kept apart.
func (j *SweepJudge) checkFrom() time.Time { return j.in.Options.To.Add(-SweepKept) }

// Add judges the pair of the number and the "for" with the firings it gave.
// A pair that isn't among the runs is added to them.
func (j *SweepJudge) Add(number float64, forOf time.Duration, fs []firing.Firing) {
	k := slices.IndexFunc(j.pairs, func(p sweepPair) bool { return !p.done && p.number == number && p.forOf == forOf })
	if k < 0 {
		j.pairs = append(j.pairs, sweepPair{number: number, forOf: forOf})
		k = len(j.pairs) - 1
	}
	in, o := j.in, j.in.Options
	rd := in.Rule
	if in.Bound != nil {
		rd = rd.WithBound(*in.Bound, number)
	}
	rd.For = forOf
	judged := Judge([]rules.Rule{rd}, fs, in.Incidents, o)
	p := &j.pairs[k]
	p.done, p.caught = true, map[int]time.Duration{}
	for _, f := range judged.Firings {
		part := &p.chosen
		if j.held && !f.Start.Before(j.checkFrom()) {
			part = &p.checked
		}
		part.Firings++
		switch {
		case f.NoRecord:
			part.NoRecord++
		case !f.White:
			part.Black++
		}
	}
	for i, ir := range judged.Incidents {
		if i >= len(j.incs) {
			j.incs = append(j.incs, ir.Incident)
		}
		if c := slices.IndexFunc(ir.CaughtBy, func(c Catch) bool { return c.Rule == rd.Name }); c >= 0 {
			p.caught[i] = ir.CaughtBy[c].Delay
		}
	}
	// The label sets the rule's alerts could have had: those its firings did.
	for _, f := range fs {
		if key := labelKey(f.Labels); !j.seen[key] {
			j.seen[key] = true
			j.labels = append(j.labels, f.Labels)
		}
	}
}

// Report is what the sweep says of the pairs judged.
func (j *SweepJudge) Report() *SweepReport {
	in, o := j.in, j.in.Options
	rep := &SweepReport{Rule: in.Rule.Name, From: o.From, To: o.To, NumberSwept: in.Bound != nil, WhyNot: in.Why, Rows: []SweepRow{}, LeftOut: in.LeftOut}
	if in.Bound != nil {
		rep.Op = in.Bound.Op
	}
	if in.Cross && in.Bound != nil {
		rep.Grid = "cross"
	}
	if j.held {
		rep.CheckFrom = j.checkFrom()
	}
	for k := range j.pairs {
		if !j.pairs[k].done {
			j.Add(j.pairs[k].number, j.pairs[k].forOf, nil)
		}
	}
	about := j.about()
	for _, p := range j.pairs {
		row := SweepRow{For: p.forOf}
		if in.Bound != nil {
			row.Number = p.number
			row.Now = p.number == in.Bound.Value && p.forOf == in.Rule.For
		} else {
			row.Now = p.forOf == in.Rule.For
		}
		if in.Before != nil {
			row.Before = p.forOf == in.Before.For && (in.Bound == nil || p.number == in.Before.Number)
		}
		if j.held {
			row.Chosen = j.part(p, p.chosen, about, func(t time.Time) bool { return t.Before(rep.CheckFrom) })
			checked := j.part(p, p.checked, about, func(t time.Time) bool { return !t.Before(rep.CheckFrom) })
			row.Checked = &checked
		} else {
			row.Chosen = j.part(p, p.chosen, about, func(time.Time) bool { return true })
		}
		rep.Rows = append(rep.Rows, row)
	}
	// The rows no other beats on the days chosen on, and the rule as it is.
	for i := range rep.Rows {
		rep.Rows[i].OnFront = rep.Rows[i].Now || rep.Rows[i].Before || !slices.ContainsFunc(rep.Rows, func(o SweepRow) bool { return o.Chosen.beats(rep.Rows[i].Chosen) })
	}
	if j.held {
		var now *SweepPart
		for _, r := range rep.Rows {
			if r.Now {
				now = r.Checked
				break
			}
		}
		for i := range rep.Rows {
			if now != nil {
				rep.Rows[i].CheckedVsNow = rep.Rows[i].Checked.against(*now)
			}
		}
	}
	return rep
}

// about is which of the period's incidents are about the rule, the same
// whatever the pair, so that the rows are counted against the same: those an
// alert of the rule could be about, by the label sets its firings had (each
// carries the rule's own with its series'), or by the alerts the incident
// lists; or, when nothing fired in any pair, by the rule's own labels; and
// those a pair caught, as it was about them. An incident that lists an alert
// of the rule by name is about it whatever labels the pairs fired on: its
// tool may have linked it to a series the swept numbers never fired on.
func (j *SweepJudge) about() []bool {
	o, name := j.in.Options, j.in.Rule.Name
	judged := !(o.Signals.NotJudgedRules() && o.NotJudged(name))
	labels := j.labels
	if len(labels) == 0 {
		labels = []map[string]string{j.in.Rule.AlertLabels()}
	}
	about := make([]bool, len(j.incs))
	for i, inc := range j.incs {
		about[i] = slices.ContainsFunc(labels, func(l map[string]string) bool { return o.About(name, l, inc) }) ||
			judged && slices.ContainsFunc(inc.Alerts, func(a incident.Alert) bool { return a.Names(name) }) ||
			slices.ContainsFunc(j.pairs, func(p sweepPair) bool { _, ok := p.caught[i]; return ok })
	}
	return about
}

// part is a pair's counts over the part of the period that in says, with
// the incidents about the rule that start in it, those it caught and the
// median of how long from their start its catches came.
func (j *SweepJudge) part(p sweepPair, counted SweepPart, about []bool, in func(time.Time) bool) SweepPart {
	var delays []time.Duration
	for i, inc := range j.incs {
		if !about[i] || !in(inc.Start) {
			continue
		}
		counted.About++
		if d, ok := p.caught[i]; ok {
			counted.Caught++
			delays = append(delays, d)
		}
	}
	if len(delays) > 0 {
		slices.Sort(delays)
		m := delays[len(delays)/2]
		if len(delays)%2 == 0 {
			m = delays[len(delays)/2-1] + (delays[len(delays)/2]-delays[len(delays)/2-1])/2
		}
		counted.Delay = &m
	}
	return counted
}

// beats reports whether p does better than q: as few black stones or fewer,
// as many incidents caught or more, and catches as soon or sooner, and
// better in one of them.
func (p SweepPart) beats(q SweepPart) bool {
	if p.Black > q.Black || p.Caught < q.Caught {
		return false
	}
	// Where q caught nothing there is no delay to be sooner than.
	if q.Caught > 0 && (p.Delay == nil || *p.Delay > *q.Delay) {
		return false
	}
	return p.Black < q.Black || p.Caught > q.Caught || q.Caught > 0 && *p.Delay < *q.Delay
}

// against is how p does against the rule as it is, q: holds with no more
// black stones, no fewer incidents caught and one of them better; same
// with as many and as many; worse otherwise.
func (p SweepPart) against(q SweepPart) string {
	switch {
	case p.Black > q.Black || p.Caught < q.Caught:
		return "worse"
	case p.Black < q.Black || p.Caught > q.Caught:
		return "holds"
	}
	return "same"
}

// Front are the rows on the front, those that catch most first, then those
// with fewest black stones, as text shows them: up to 12, the rule as it is
// among them.
func (r *SweepReport) Front() []SweepRow {
	var front []SweepRow
	for _, row := range r.Rows {
		if row.OnFront {
			front = append(front, row)
		}
	}
	slices.SortStableFunc(front, func(a, b SweepRow) int {
		return cmp.Or(cmp.Compare(b.Chosen.Caught, a.Chosen.Caught), cmp.Compare(a.Chosen.Black, b.Chosen.Black))
	})
	if len(front) > sweepRows {
		// The rule as it is, and the rule before a change, stay among them.
		kept := sweepRows
		for _, row := range front {
			if row.Now || row.Before {
				kept--
			}
		}
		var shown []SweepRow
		for _, row := range front {
			switch {
			case row.Now || row.Before:
				shown = append(shown, row)
			case kept > 0:
				kept--
				shown = append(shown, row)
			}
		}
		front = shown
	}
	return front
}

// SweepText writes a sweep for a person, times in loc.
func SweepText(w io.Writer, r *SweepReport, loc *time.Location) error {
	const stamp = "2006-01-02 15:04"
	fmt.Fprintf(w, "Lapilli sweep  %s  %s → %s %s\n", Clean(r.Rule), r.From.In(loc).Format(stamp), r.To.In(loc).Format(stamp), Zone(loc, r.From, r.To))
	if len(r.Rows) == 0 {
		_, err := fmt.Fprintln(w, "Nothing was tried: no number or \"for\" was swept for this rule.")
		return err
	}
	if r.NumberSwept {
		var own float64
		var ns []float64
		for _, row := range r.Rows {
			if row.Now {
				own = row.Number
			}
			if !slices.Contains(ns, row.Number) {
				ns = append(ns, row.Number)
			}
		}
		fmt.Fprintf(w, "Numbers tried: %s %s as it is, and %d others, from %s to %s.\n", r.Op, Number(own), len(ns)-1, Number(slices.Min(ns)), Number(slices.Max(ns)))
		if r.Grid == "cross" {
			fmt.Fprintln(w, SweepCrossNote)
		}
	} else {
		fmt.Fprintf(w, "Only the \"for\" is swept: %s.\n", Clean(r.WhyNot))
	}
	if r.CheckFrom.IsZero() {
		fmt.Fprintf(w, "Nothing is held back: the period is under 14 days. Give --since 14d or more to keep the last 7 apart, to see whether what looks best holds.\n")
	} else {
		fmt.Fprintf(w, "Rows are chosen on the days before %s; the last 7 days are kept apart, to see whether they hold.\n", r.CheckFrom.In(loc).Format(stamp))
	}
	// The incidents about the rule are the same whatever number and "for".
	about := 0
	if len(r.Rows) > 0 {
		about = r.Rows[0].Chosen.About
	}
	if about < sweepFew {
		fmt.Fprintf(w, "Only %s about this rule on the days chosen on: what the rows catch is too few to go by, and they differ by black stones alone.\n", plural(about, "incident is", "incidents are"))
	}
	fmt.Fprintln(w)
	if err := r.writeTable(w, "the rule as it is", "", "", "vs now"); err != nil {
		return err
	}
	fmt.Fprintln(w)
	if r.CheckFrom.IsZero() {
		_, err := fmt.Fprintln(w, "It picks nothing. A row better than the rule as it is is one to try in a pull request, backtested with --compare.")
		return err
	}
	_, err := fmt.Fprintln(w, "It picks nothing. A row better on the days before that holds on the last 7 is one to try in a pull request, backtested with --compare.")
	return err
}

// rowCells are the cells of a row of the table, the last one empty but for
// the note of the rule as it is (now), the rule before the change (before)
// and a row better than the change that holds (better, "" when the table
// marks none).
func (r *SweepReport) rowCells(row SweepRow, now, before, better string) []string {
	number := "–"
	if r.NumberSwept {
		number = Number(row.Number)
	}
	forOf := Duration(row.For)
	if row.For == 0 {
		forOf = "none"
	}
	line := []string{number, forOf, fmt.Sprint(row.Chosen.Firings), fmt.Sprint(row.Chosen.Black), fmt.Sprint(row.Chosen.NoRecord),
		fmt.Sprintf("%d of %d", row.Chosen.Caught, row.Chosen.About), sweepDelay(row.Chosen)}
	if row.Checked != nil {
		line = append(line, fmt.Sprint(row.Checked.Black), fmt.Sprintf("%d of %d", row.Checked.Caught, row.Checked.About), row.CheckedVsNow)
	}
	var marks []string
	if row.Now {
		marks = append(marks, now)
	}
	if row.Before {
		marks = append(marks, before)
	}
	if better != "" && !row.Now {
		marks = append(marks, better)
	}
	note := ""
	if len(marks) > 0 {
		note = "← " + strings.Join(marks, ", ")
	}
	return append(line, note)
}

// shown are the rows of the table: the front, and the rows the line under
// it names (Better, three at most) that aren't on it, so that a reader
// looking for one finds it. extra is how many of those were added.
func (r *SweepReport) shown(withBetter bool) (rows []SweepRow, extra int) {
	rows = r.Front()
	if !withBetter {
		return rows, 0
	}
	for _, b := range r.Better()[:min(len(r.Better()), 3)] {
		if !slices.ContainsFunc(rows, func(x SweepRow) bool { return x.Number == b.Number && x.For == b.For }) {
			rows = append(rows, b)
			extra++
		}
	}
	return rows, extra
}

// isBetter says row is one the line names.
func (r *SweepReport) isBetter(row SweepRow) bool {
	b := r.Better()
	return slices.ContainsFunc(b[:min(len(b), 3)], func(x SweepRow) bool { return x.Number == row.Number && x.For == row.For })
}

// moreOnFront is how many rows of the front the table doesn't show.
func (r *SweepReport) moreOnFront(shown []SweepRow) int {
	n := 0
	for _, row := range r.Rows {
		if row.OnFront && !slices.ContainsFunc(shown, func(x SweepRow) bool { return x.Number == row.Number && x.For == row.For }) {
			n++
		}
	}
	return n
}

// betterMark is the note of a row the line names.
func (r *SweepReport) betterMark() string {
	if r.CheckFrom.IsZero() {
		return "better"
	}
	return "better, holds"
}

// writeTable writes the table of the rows, with now and before as the notes
// of the rows that are the rule as it is and the rule before the change,
// better as the note of the rows a comparison's line names (those off the
// front are added to the table; "" for none), vs the head of the column
// that says how a row does against the rule as it is, and the count of
// those on the front that aren't shown.
func (r *SweepReport) writeTable(w io.Writer, now, before, better, vs string) error {
	rows0, _ := r.shown(better != "")
	header := []string{"number", "for", "firings", "black", "no record", "caught", "delay"}
	if !r.CheckFrom.IsZero() {
		header = append(header, "last 7: black", "caught", vs)
	}
	header = append(header, "")
	rows := [][]string{header}
	for _, row := range rows0 {
		mark := ""
		if better != "" && r.isBetter(row) {
			mark = better
		}
		rows = append(rows, r.rowCells(row, now, before, mark))
	}
	// The note column is empty but for the rule as it is: no line ends in
	// spaces.
	var b strings.Builder
	if err := table(&b, rows); err != nil {
		return err
	}
	for _, line := range strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n") {
		fmt.Fprintln(w, strings.TrimRight(line, " "))
	}
	if n := r.moreOnFront(rows0); n > 0 {
		fmt.Fprintf(w, "%d more on the front, in --json.\n", n)
	}
	return nil
}

func sweepDelay(p SweepPart) string {
	if p.Delay == nil {
		return "–"
	}
	return Delay(*p.Delay)
}
