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

// SweepBound is the number of a rule's condition lapilli verdict --sweep
// tries others for, and, when there is none, why: ok is false then, and
// why says it, as the report does.
func SweepBound(r rules.Rule) (b rules.Bound, why string, ok bool) {
	bs := r.Bounds()
	switch {
	case r.Graph != nil:
		return b, "it is a Grafana rule, whose numbers aren't swept", false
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
	WhyNot      string    `json:"why_not,omitempty"`
	// Op is the comparison of the number swept: ">", "<=".
	Op   string     `json:"op,omitempty"`
	Rows []SweepRow `json:"rows"`
}

// A SweepRow is a pair of a number and a "for".
type SweepRow struct {
	Number  float64       `json:"number,omitempty"`
	For     time.Duration `json:"for_ns"`
	Now     bool          `json:"now"`
	OnFront bool          `json:"on_front"`
	Chosen  SweepPart     `json:"chosen"`
	Checked *SweepPart    `json:"checked,omitempty"`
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
	o := in.Options
	rep := &SweepReport{Rule: in.Rule.Name, From: o.From, To: o.To, NumberSwept: in.Bound != nil, WhyNot: in.Why, Rows: []SweepRow{}}
	if in.Bound != nil {
		rep.Op = in.Bound.Op
	}
	held := o.To.Sub(o.From) >= SweepPeriod
	if held {
		rep.CheckFrom = o.To.Add(-SweepKept)
	}
	for _, run := range in.Runs {
		rd := in.Rule
		if in.Bound != nil {
			rd = rd.WithBound(*in.Bound, run.Number)
		}
		rd.For = run.For
		judged := Judge([]rules.Rule{rd}, run.Firings, in.Incidents, o)
		row := SweepRow{For: run.For}
		if in.Bound != nil {
			row.Number = run.Number
			row.Now = run.Number == in.Bound.Value && run.For == in.Rule.For
		} else {
			row.Now = run.For == in.Rule.For
		}
		if held {
			row.Chosen = sweepPart(judged, rd, o, func(t time.Time) bool { return t.Before(rep.CheckFrom) })
			checked := sweepPart(judged, rd, o, func(t time.Time) bool { return !t.Before(rep.CheckFrom) })
			row.Checked = &checked
		} else {
			row.Chosen = sweepPart(judged, rd, o, func(time.Time) bool { return true })
		}
		rep.Rows = append(rep.Rows, row)
	}
	// The rows no other beats on the days chosen on, and the rule as it is.
	for i := range rep.Rows {
		rep.Rows[i].OnFront = rep.Rows[i].Now || !slices.ContainsFunc(rep.Rows, func(o SweepRow) bool { return o.Chosen.beats(rep.Rows[i].Chosen) })
	}
	if held {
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

// sweepPart counts what a rule did in the part of the period that in says,
// by a firing's start, an incident's start.
func sweepPart(rep *Report, rd rules.Rule, o Options, in func(time.Time) bool) SweepPart {
	var p SweepPart
	for _, j := range rep.Firings {
		if !in(j.Start) {
			continue
		}
		p.Firings++
		switch {
		case j.NoRecord:
			p.NoRecord++
		case !j.White:
			p.Black++
		}
	}
	var delays []time.Duration
	for _, ir := range rep.Incidents {
		if !in(ir.Start) {
			continue
		}
		i := slices.IndexFunc(ir.CaughtBy, func(c Catch) bool { return c.Rule == rd.Name })
		if i < 0 && !o.About(rd.Name, rd.AlertLabels(), ir.Incident) {
			continue
		}
		p.About++
		if i >= 0 {
			p.Caught++
			delays = append(delays, ir.CaughtBy[i].Delay)
		}
	}
	if len(delays) > 0 {
		slices.Sort(delays)
		m := delays[len(delays)/2]
		if len(delays)%2 == 0 {
			m = delays[len(delays)/2-1] + (delays[len(delays)/2]-delays[len(delays)/2-1])/2
		}
		p.Delay = &m
	}
	return p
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
		now := slices.IndexFunc(front, func(row SweepRow) bool { return row.Now })
		if now >= sweepRows {
			front[sweepRows-1] = front[now]
		}
		front = front[:sweepRows]
	}
	return front
}

// SweepText writes a sweep for a person, times in loc.
func SweepText(w io.Writer, r *SweepReport, loc *time.Location) error {
	const stamp = "2006-01-02 15:04"
	fmt.Fprintf(w, "Lapilli sweep  %s  %s → %s %s\n", Clean(r.Rule), r.From.In(loc).Format(stamp), r.To.In(loc).Format(stamp), Zone(loc, r.From, r.To))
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
	front := r.Front()
	header := []string{"number", "for", "firings", "black", "no record", "caught", "delay"}
	if !r.CheckFrom.IsZero() {
		header = append(header, "last 7: black", "caught", "vs now")
	}
	header = append(header, "")
	rows := [][]string{header}
	for _, row := range front {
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
		note := ""
		if row.Now {
			note = "← the rule as it is"
		}
		rows = append(rows, append(line, note))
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
	if n := countFront(r) - len(front); n > 0 {
		fmt.Fprintf(w, "%d more on the front, in --json.\n", n)
	}
	fmt.Fprintln(w)
	if r.CheckFrom.IsZero() {
		_, err := fmt.Fprintln(w, "It picks nothing. A row better than the rule as it is is one to try in a pull request, backtested with --compare.")
		return err
	}
	_, err := fmt.Fprintln(w, "It picks nothing. A row better on the days before that holds on the last 7 is one to try in a pull request, backtested with --compare.")
	return err
}

func countFront(r *SweepReport) int {
	n := 0
	for _, row := range r.Rows {
		if row.OnFront {
			n++
		}
	}
	return n
}

func sweepDelay(p SweepPart) string {
	if p.Delay == nil {
		return "–"
	}
	return Delay(*p.Delay)
}
