package verdict

import (
	"cmp"
	"fmt"
	"io"
	"math"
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

// Why a sweep's keep_firing_fors weren't tried, or weren't all
// (SweepReport.KeepWhyNot).
const (
	SweepKeepNoSource = "its source has no keep_firing_for to set"
	SweepKeepByHand   = "it is resolved by hand, with no keep_firing_for to set"
	SweepKeepTime     = "the time ran out before they were tried"
	SweepKeepPart     = "the time ran out before the others were tried"
	SweepKeepFailed   = "the history couldn't be read for them"
)

// keepWhy says why the keeps weren't swept, through say.
func keepWhy(say Say, why string) string {
	switch why {
	case SweepKeepNoSource:
		return say(SweepKeepNoSource)
	case SweepKeepByHand:
		return say(SweepKeepByHand)
	case SweepKeepTime:
		return say(SweepKeepTime)
	case SweepKeepPart:
		return say(SweepKeepPart)
	case SweepKeepFailed:
		return say(SweepKeepFailed)
	}
	return why
}

// SweepCrossNote says a sweep's grid is a cross.
const SweepCrossNote = "The grid is a cross, not every pair: the rule's own \"for\" with each number, and its own number with each \"for\"."

// SweepBound is the number of a rule's condition lapilli verdict --sweep
// tries others for, and, when there is none, why: ok is false then, and
// why says it, as the report does.
func SweepBound(r rules.Rule) (b rules.Bound, why string, ok bool) {
	bs := r.Bounds()
	switch {
	case r.Unsupported == "" && r.Monitor != nil && r.Monitor.Query.Ranked():
		return b, "what a percentile() came to isn't known, only whether it was over a threshold", false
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

// SweepNumbersMost is the most numbers of one condition a sweep moves, so
// that a condition with many costs no more than a few times one with one.
const SweepNumbersMost = 4

// SweepHeldMost is the most parts of a condition held, and of the numbers a
// report lists that it doesn't move, it names; the rest are counted.
const SweepHeldMost = 4

// Why a number of a condition with several isn't moved.
const (
	SweepZero   = "its number is 0"
	SweepPast   = "only 4 numbers of a condition are swept"
	SweepRange  = "numbers past the range's other end aren't tried"
	SweepRecov  = "it is the recovery threshold, held as it is: numbers past it aren't tried"
	SweepNoneOf = "none of its numbers can be moved alone"
)

// A SweepNumber is one number of a Grafana condition with more than one, as
// a sweep names it: what it compares, how, with what, and Bound, which of the
// condition's numbers it is, as a proposal names it. WhyNot says why it isn't
// moved, "" when it is.
type SweepNumber struct {
	Of    string  `json:"of"`
	Op    string  `json:"op"`
	Value float64 `json:"value"`
	Bound int     `json:"bound"`
	// Place is which of the condition's numbers it is, from 1.
	Place  int    `json:"place"`
	WhyNot string `json:"why_not,omitempty"`
}

// A SweepChanged is one of the several numbers as a row that moves more than
// one has it: Number is its place in SweepReport.Numbers, from 1.
type SweepChanged struct {
	Number int     `json:"number"`
	Value  float64 `json:"value"`
}

// A SweepHeld is a part of a condition a sweep holds as it is, and why.
type SweepHeld struct {
	Of  string `json:"of"`
	Why string `json:"why"`
}

// A SweepRun is a pair of a sweep, a number and a "for", and the firings the
// rule gave with them over the period.
type SweepRun struct {
	Number float64
	// Numbers is, for a condition with several (SweepInput.Numbers), the
	// value of each, in their order; Number is then the one that differs
	// from the rule's, when one does.
	Numbers []float64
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
	// BeforeNumbers is, of a condition with several numbers, what each was
	// before the change (Before.Number is not read).
	BeforeNumbers []float64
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
	// Grid asks for every number with every "for" where a sweep would
	// otherwise try a cross (--sweep-grid): a Grafana rule's.
	Grid bool
	// Numbers are a Grafana condition's numbers when it has more than one,
	// Held what it holds as it is, set by the sweep that chose the pairs.
	Numbers []SweepNumber
	Held    []SweepHeld
	// HeldMore is how many more parts are held than Held names.
	HeldMore int
	// Partial asks for the rows judged, when time runs out, rather than
	// none: a Grafana rule's, whose pairs nearest the rule as it is are then
	// replayed first.
	Partial bool
	// Replays is, of a Grafana rule, how many replays the pairs take, one
	// each, and GridReplays how many every number with every "for" takes,
	// when the pairs are a cross.
	Replays, GridReplays int
	// NoKeep says the rule's keep_firing_for isn't swept: a comparison's
	// sweep of a rule that moved its number or "for" leaves it out.
	NoKeep bool
	// KeepOnly says only the keep_firing_for is swept, not the grid: a rule
	// a change moved the keep_firing_for of alone (Tuning.Keep). Its number
	// and "for" are the same on both sides, so there is no grid to try
	// around them. Set by the caller.
	KeepOnly bool
	// BeforeKeep, when it isn't nil, is the keep_firing_for the rule had
	// before a change: added to the keeps tried, and its row marked.
	BeforeKeep *time.Duration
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
	// Op is the comparison of the number swept: ">", "<="; "" with Numbers.
	Op string `json:"op,omitempty"`
	// Numbers are a Grafana condition's numbers when it has more than one:
	// those moved, those a change moved and a few of the rest, NumbersMore
	// the others; a row's Moves and Changed name one by its place here, from
	// 1.
	Numbers     []SweepNumber `json:"numbers,omitempty"`
	NumbersMore int           `json:"numbers_more,omitempty"`
	// Held are parts of the condition no sweep moves, held as they are.
	Held     []SweepHeld `json:"held,omitempty"`
	HeldMore int         `json:"held_more,omitempty"`
	// Replays is, of a Grafana rule, how many replays the pairs took, one
	// each; GridReplays how many every number with every "for" would take,
	// given when the pairs are a cross.
	Replays     int        `json:"replays,omitempty"`
	GridReplays int        `json:"grid_replays,omitempty"`
	Rows        []SweepRow `json:"rows"`
	// Searched is given by lapilli serve alone, of a rule it searched.
	Searched *Searched `json:"searched,omitempty"`
	// LeftOut is how many pairs of the grid weren't tried, for want of room
	// (SweepInput.MaxPairs); absent when none were left out.
	LeftOut int `json:"left_out,omitempty"`
	// Keeps are the rule with its own number and "for" and each
	// keep_firing_for tried, shortest first: the grid's rows are not among
	// them, nor on the front. Absent when none were tried (KeepWhyNot says
	// why).
	Keeps []SweepRow `json:"keep_firing_for,omitempty"`
	// KeepWhyNot says why the keep_firing_fors weren't swept, or weren't all:
	// the rule's source has none to set, or the time ran out.
	KeepWhyNot string `json:"keep_firing_for_why_not,omitempty"`
}

// A SweepRow is a pair of a number and a "for", or, in SweepReport.Keeps,
// the rule's own number and "for" with a keep_firing_for.
type SweepRow struct {
	// Number is the number tried; of a condition with several, that of the
	// one Moves names, absent when none or more than one differ.
	Number float64 `json:"number,omitempty"`
	// Moves is which of the condition's several numbers (SweepReport.Numbers,
	// from 1) the row differs from the rule in, when it is one; absent when
	// none, or more (the rule before a change).
	Moves int `json:"moves,omitempty"`
	// Changed are the numbers of a row that differs from the rule in more
	// than one: the rule before a change, which differs only in numbers a
	// sweep moves.
	Changed []SweepChanged `json:"changed,omitempty"`
	For     time.Duration  `json:"for_ns"`
	// Keep is the keep_firing_for of a row of SweepReport.Keeps; absent in
	// a row of the grid, and for a keep of none.
	Keep time.Duration `json:"keep_firing_for_ns,omitempty"`
	Now  bool          `json:"now"`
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

// Searched is what lapilli serve says beside a backtest or a sweep of a
// Grafana rule it replayed by searching its data source
// (--grafana-searches).
type Searched struct {
	Days  int    `json:"shortened_to_days,omitempty" jsonschema:"the period was shortened to this many days, its last, to fit the caps on searches"`
	Flag  string `json:"shortened_by,omitempty" jsonschema:"the flags whose caps shortened it"`
	Found *int   `json:"replayed_firings,omitempty" jsonschema:"how many firings the replay of the rule as it is found in the period; given only when Grafana's history was copied in over all of it"`
	Real  *int   `json:"history_firings,omitempty" jsonschema:"how many firings Grafana's alert state history recorded in the same period"`
	Note  string `json:"note,omitempty"`
}

// FoundFirings and RealFirings are Found and Real for a page, 0 when not
// given.
func (s Searched) FoundFirings() int { return deref(s.Found) }

// RealFirings is Real, as FoundFirings is Found.
func (s Searched) RealFirings() int { return deref(s.Real) }

func deref(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}

// SearchedNow is what Searched.Note says beside the two counts.
const SearchedNow = "the replay reads what the index holds now"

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
	for k, run := range in.Runs {
		j.AddRun(k, run.Firings)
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
	// keeps are the keep_firing_fors judged (AddKeep), their own labels
	// kept apart so that the grid's rows are counted as they were without
	// them, and why they weren't all.
	keeps      []sweepPair
	keepLabels []map[string]string
	keepSeen   map[string]bool
	keepWhyNot string
}

// A sweepPair is what is kept of a pair once it is judged.
type sweepPair struct {
	number  float64
	numbers []float64
	forOf   time.Duration
	// keep is the keep_firing_for of a pair of the keeps' table.
	keep time.Duration
	done bool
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
	j := &SweepJudge{in: in, seen: map[string]bool{}, keepSeen: map[string]bool{}}
	j.held = in.Options.To.Sub(in.Options.From) >= SweepPeriod
	for _, run := range in.Runs {
		j.pairs = append(j.pairs, sweepPair{number: run.Number, numbers: run.Numbers, forOf: run.For})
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
	j.AddRun(k, fs)
}

// AddRun judges the k-th of the runs the judge was made for with the
// firings it gave.
func (j *SweepJudge) AddRun(k int, fs []firing.Firing) {
	number, forOf := j.pairs[k].number, j.pairs[k].forOf
	in := j.in
	rd := in.Rule
	if in.Bound != nil {
		rd = rd.WithBound(*in.Bound, number)
	}
	rd.For = forOf
	j.count(&j.pairs[k], rd, fs, &j.labels, j.seen)
}

// AddKeep judges the rule as it is, its number and "for" as they are, with
// the keep_firing_for and the firings it gave; the judge's keeps, which
// Report says after the grid's rows.
func (j *SweepJudge) AddKeep(keep time.Duration, fs []firing.Firing) {
	rd := j.in.Rule
	rd.KeepFiringFor = keep
	p := sweepPair{keep: keep}
	j.count(&p, rd, fs, &j.keepLabels, j.keepSeen)
	j.keeps = append(j.keeps, p)
}

// DropKeeps lets go of the keeps judged, when they are not to be said at all.
func (j *SweepJudge) DropKeeps() { j.keeps, j.keepLabels = nil, nil }

// NotKept says why the keeps weren't swept, or weren't all.
func (j *SweepJudge) NotKept(why string) { j.keepWhyNot = why }

// count judges rd's firings and counts them into p, noting the label sets
// they had in labels.
func (j *SweepJudge) count(p *sweepPair, rd rules.Rule, fs []firing.Firing, labels *[]map[string]string, seen map[string]bool) {
	in, o := j.in, j.in.Options
	judged := Judge([]rules.Rule{rd}, fs, in.Incidents, o)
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
		if key := labelKey(f.Labels); !seen[key] {
			seen[key] = true
			*labels = append(*labels, f.Labels)
		}
	}
}

// LeaveOut takes out the runs not judged, counted as left out.
func (j *SweepJudge) LeaveOut() {
	had := len(j.pairs)
	j.pairs = slices.DeleteFunc(j.pairs, func(p sweepPair) bool { return !p.done })
	j.in.LeftOut += had - len(j.pairs)
	j.in.Replays -= had - len(j.pairs)
}

// listNumbers are the numbers of in a report names, in their order: those
// moved, and the first SweepHeldMost of the others. place is where each of in.Numbers that is
// named comes among them.
func listNumbers(in SweepInput) (listed []SweepNumber, place map[int]int) {
	place = map[int]int{}
	others := 0
	for i, n := range in.Numbers {
		switch {
		case n.WhyNot == "":
		case others < SweepHeldMost:
			others++
		default:
			continue
		}
		place[i] = len(listed)
		listed = append(listed, n)
	}
	return listed, place
}

// Report is what the sweep says of the pairs judged.
func (j *SweepJudge) Report() *SweepReport {
	in, o := j.in, j.in.Options
	rep := &SweepReport{Rule: in.Rule.Name, From: o.From, To: o.To, NumberSwept: in.Bound != nil, WhyNot: in.Why, Rows: []SweepRow{}, LeftOut: in.LeftOut}
	if in.Bound != nil {
		rep.Op = in.Bound.Op
	}
	listed, place := listNumbers(in)
	rep.Numbers, rep.NumbersMore = listed, len(in.Numbers)-len(listed)
	rep.Held, rep.HeldMore = in.Held, in.HeldMore
	swept := in.Bound != nil || slices.ContainsFunc(in.Numbers, func(n SweepNumber) bool { return n.WhyNot == "" })
	if len(in.Numbers) > 0 {
		rep.NumberSwept = swept
		if !swept {
			rep.WhyNot = SweepNoneOf
		}
	}
	if in.Cross && swept {
		rep.Grid = "cross"
		rep.GridReplays = in.GridReplays
	}
	rep.Replays = in.Replays
	if j.held {
		rep.CheckFrom = j.checkFrom()
	}
	for k := range j.pairs {
		if !j.pairs[k].done {
			j.AddRun(k, nil)
		}
	}
	about := j.about(false)
	for _, p := range j.pairs {
		row := SweepRow{For: p.forOf}
		if len(in.Numbers) > 0 {
			var moved []int
			for i, n := range in.Numbers {
				if i < len(p.numbers) && p.numbers[i] != n.Value {
					moved = append(moved, i)
				}
			}
			switch {
			case len(moved) == 1:
				row.Moves, row.Number = place[moved[0]]+1, p.numbers[moved[0]]
			case len(moved) > 1:
				for _, i := range moved {
					if at, ok := place[i]; ok {
						row.Changed = append(row.Changed, SweepChanged{at + 1, p.numbers[i]})
					}
				}
			}
			row.Now = len(moved) == 0 && p.forOf == in.Rule.For
		} else if in.Bound != nil {
			row.Number = p.number
			row.Now = p.number == in.Bound.Value && p.forOf == in.Rule.For
		} else {
			row.Now = p.forOf == in.Rule.For
		}
		if in.Before != nil {
			row.Before = p.forOf == in.Before.For && (in.Bound == nil || p.number == in.Before.Number) && (len(in.Numbers) == 0 || slices.Equal(p.numbers, in.BeforeNumbers))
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
	j.reportKeeps(rep)
	return rep
}

// reportKeeps adds the keep_firing_fors tried to rep, shortest first: each
// the rule's own number and "for" with that keep, counted as the grid's
// rows are, over the same incidents, with Now on the rule's own and Before on
// the keep it had before a change.
func (j *SweepJudge) reportKeeps(rep *SweepReport) {
	in := j.in
	rep.KeepWhyNot = j.keepWhyNot
	if len(j.keeps) == 0 {
		return
	}
	keeps := slices.Clone(j.keeps)
	slices.SortStableFunc(keeps, func(a, b sweepPair) int { return cmp.Compare(a.keep, b.keep) })
	about := j.about(true)
	for _, p := range keeps {
		row := SweepRow{For: in.Rule.For, Keep: p.keep, Now: p.keep == in.Rule.KeepFiringFor}
		if in.Bound != nil {
			row.Number = in.Bound.Value
		}
		row.Before = in.BeforeKeep != nil && p.keep == *in.BeforeKeep
		if j.held {
			row.Chosen = j.part(p, p.chosen, about, func(t time.Time) bool { return t.Before(rep.CheckFrom) })
			checked := j.part(p, p.checked, about, func(t time.Time) bool { return !t.Before(rep.CheckFrom) })
			row.Checked = &checked
		} else {
			row.Chosen = j.part(p, p.chosen, about, func(time.Time) bool { return true })
		}
		rep.Keeps = append(rep.Keeps, row)
	}
	if !j.held {
		return
	}
	for _, r := range rep.Keeps {
		if r.Now {
			for i := range rep.Keeps {
				rep.Keeps[i].CheckedVsNow = rep.Keeps[i].Checked.against(*r.Checked)
			}
			break
		}
	}
}

// about is which of the period's incidents are about the rule, the same
// whatever the pair, so that the rows are counted against the same: those an
// alert of the rule could be about, by the label sets its firings had (each
// carries the rule's own with its series'), or by the alerts the incident
// lists; or, when nothing fired in any pair, by the rule's own labels; and
// those a pair caught, as it was about them. An incident that lists an alert
// of the rule by name is about it whatever labels the pairs fired on: its
// tool may have linked it to a series the swept numbers never fired on.
//
// With keeps, the keeps' own firings count too: their label sets, and the
// incidents they caught. The grid's rows are counted without them, so that
// what they say doesn't depend on whether the keeps were tried.
func (j *SweepJudge) about(keeps bool) []bool {
	o, name := j.in.Options, j.in.Rule.Name
	judged := !(o.Signals.NotJudgedRules() && o.NotJudged(name))
	labels := j.labels
	if keeps {
		labels = append(slices.Clone(labels), j.keepLabels...)
	}
	if len(labels) == 0 {
		labels = []map[string]string{j.in.Rule.AlertLabels()}
	}
	about := make([]bool, len(j.incs))
	for i, inc := range j.incs {
		about[i] = slices.ContainsFunc(labels, func(l map[string]string) bool { return o.About(name, l, inc) }) ||
			judged && slices.ContainsFunc(inc.Alerts, func(a incident.Alert) bool { return a.Names(name) }) ||
			slices.ContainsFunc(j.pairs, func(p sweepPair) bool { _, ok := p.caught[i]; return ok }) ||
			keeps && slices.ContainsFunc(j.keeps, func(p sweepPair) bool { _, ok := p.caught[i]; return ok })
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
	return SweepTextIn(w, r, loc, nil)
}

// SweepTextIn is SweepText with the table of keep_firing_fors, and the line
// that says why there is none, said by say; the rest of it is English. nil
// say is English.
func SweepTextIn(w io.Writer, r *SweepReport, loc *time.Location, say Say) error {
	if say == nil {
		say = english
	}
	const stamp = "2006-01-02 15:04"
	fmt.Fprintf(w, "Lapilli sweep  %s  %s → %s %s\n", Clean(r.Rule), r.From.In(loc).Format(stamp), r.To.In(loc).Format(stamp), Zone(loc, r.From, r.To))
	if len(r.Rows) == 0 && len(r.Keeps) == 0 {
		_, err := fmt.Fprintln(w, "Nothing was tried: no number or \"for\" was swept for this rule.")
		return err
	}
	if len(r.Rows) == 0 {
		// A rule only its keep_firing_for was swept for.
		return r.writeKeeps(w, say, say("the rule as it is"), "", "", say("vs now"))
	}
	if len(r.Numbers) > 0 {
		r.writeNumbers(w)
	} else if r.NumberSwept {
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
		if note := r.gridNote(); note != "" {
			fmt.Fprintln(w, note)
		}
	} else {
		fmt.Fprintf(w, "Only the \"for\" is swept: %s.\n", Clean(r.WhyNot))
	}
	for _, line := range r.heldLines(Clean) {
		fmt.Fprintln(w, line)
	}
	if cost := r.costLine(); cost != "" {
		if r.GridReplays > 0 {
			cost += " --sweep-grid asks for it."
		}
		fmt.Fprintln(w, cost)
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
	if len(r.Keeps) > 0 || r.KeepWhyNot != "" && (r.NumberSwept || len(r.Rows) > 1) {
		fmt.Fprintln(w)
		if err := r.writeKeeps(w, say, say("the rule as it is"), "", "", say("vs now")); err != nil {
			return err
		}
	}
	fmt.Fprintln(w)
	if r.CheckFrom.IsZero() {
		_, err := fmt.Fprintln(w, "It picks nothing. A row better than the rule as it is is one to try in a pull request, backtested with --compare.")
		return err
	}
	_, err := fmt.Fprintln(w, "It picks nothing. A row better on the days before that holds on the last 7 is one to try in a pull request, backtested with --compare.")
	return err
}

// writeKeeps writes the keep_firing_fors a sweep tried: the heading, the
// table of them, the rule as it is and the rule before a change marked by
// now and before, a row a comparison's line names by better, vs the head of
// the column that says how a row does against the rule as it is; and, when
// there is one, why they weren't swept, or weren't all.
func (r *SweepReport) writeKeeps(w io.Writer, say Say, now, before, better, vs string) error {
	if len(r.Keeps) > 0 {
		fmt.Fprintln(w, say("With each keep_firing_for, its number and \"for\" as they are:"))
		rows := [][]string{{say("KEEP_FIRING_FOR"), say("firings"), say("black"), say("no record"), say("caught"), say("delay")}}
		if !r.CheckFrom.IsZero() {
			rows[0] = append(rows[0], say("last 7: black"), say("caught"), vs)
		}
		rows[0] = append(rows[0], "")
		for _, row := range r.Keeps {
			mark := ""
			if better != "" && r.isKeepBetter(row) {
				mark = better
			}
			rows = append(rows, r.keepCells(row, now, before, mark))
		}
		var b strings.Builder
		if err := table(&b, rows); err != nil {
			return err
		}
		for _, line := range strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n") {
			fmt.Fprintln(w, strings.TrimRight(line, " "))
		}
		if r.KeepWhyNot != "" {
			fmt.Fprintln(w, say("keep_firing_for swept in part: %s.", keepWhy(say, r.KeepWhyNot)))
		}
		return nil
	}
	if r.KeepWhyNot != "" {
		fmt.Fprintln(w, say("keep_firing_for not swept: %s.", keepWhy(say, r.KeepWhyNot)))
	}
	return nil
}

// keepCells are the cells of a row of the keep_firing_for table: the keep,
// then the grid's cells but its number and "for", which are the rule's own.
func (r *SweepReport) keepCells(row SweepRow, now, before, better string) []string {
	return append([]string{Duration(row.Keep)}, r.rowCells(row, now, before, better)[2:]...)
}

// isKeepBetter says row is a keep_firing_for the line of a comparison names.
func (r *SweepReport) isKeepBetter(row SweepRow) bool {
	b := r.KeepBetter()
	return slices.ContainsFunc(b[:min(len(b), 3)], func(x SweepRow) bool { return x.Keep == row.Keep })
}

// SweepSeveralNote and SweepSeveralCrossNote say how the numbers of a
// condition with several are tried.
const (
	SweepSeveralNote      = "Each number is tried with each \"for\", the others held as they are: not every combination of numbers."
	SweepSeveralCrossNote = "The grid is a cross, not every pair: the rule's own \"for\" with each number, the others held, and its own numbers with each \"for\"."
)

// gridNote says how the pairs were chosen: "" where there is nothing to say,
// every number with every "for".
func (r *SweepReport) gridNote() string {
	switch {
	case len(r.Numbers) > 0 && r.Grid == "cross":
		return SweepSeveralCrossNote
	case len(r.Numbers) > 0 && r.NumberSwept:
		return SweepSeveralNote
	case r.Grid == "cross":
		return SweepCrossNote
	}
	return ""
}

// costLine says how many replays a Grafana rule's sweep took, and how many
// the whole grid would; "" for another rule.
func (r *SweepReport) costLine() string {
	if r.Replays == 0 {
		return ""
	}
	s := fmt.Sprintf("Each pair is a replay of its own: %s.", plural(r.Replays, "replay", "replays"))
	if r.GridReplays > 0 {
		s += fmt.Sprintf(" The whole grid, every number with every \"for\", is %s.", plural(r.GridReplays, "replay", "replays"))
	}
	return s
}

// Label is the number at i of the several, as a row names it at v.
func (r *SweepReport) Label(i int, v float64) string {
	n := r.Numbers[i]
	s := n.Of + " " + n.Op + " " + Number(v)
	// Two parts that read alike are told apart by their place.
	for j, o := range r.Numbers {
		if j != i && o.Of == n.Of && o.Op == n.Op {
			return s + " (number " + fmt.Sprint(n.Place) + ")"
		}
	}
	return s
}

// Moved names the numbers of a row that differ from the rule's: "" when
// none does.
func (r *SweepReport) Moved(row SweepRow) string {
	named := func(n int) bool { return n > 0 && n <= len(r.Numbers) }
	if named(row.Moves) {
		return r.Label(row.Moves-1, row.Number)
	}
	var out []string
	for _, c := range row.Changed {
		if named(c.Number) {
			out = append(out, r.Label(c.Number-1, c.Value))
		}
	}
	return strings.Join(out, ", ")
}

// writeNumbers lists a condition's several numbers and what was tried for
// each.
func (r *SweepReport) writeNumbers(w io.Writer) {
	if r.NumberSwept {
		fmt.Fprintln(w, "Numbers tried, each with the others held as they are:")
	} else {
		fmt.Fprintf(w, "Only the \"for\" is swept: %s.\n", r.WhyNot)
	}
	for i, line := range r.numberLines(Clean) {
		fmt.Fprintf(w, "  %d. %s\n", i+1, line)
	}
	if note := r.gridNote(); note != "" {
		fmt.Fprintln(w, note)
	}
}

// numberLines say of each of the several numbers what was tried for it, with
// the condition's text given through say.
func (r *SweepReport) numberLines(say func(string) string) []string {
	out := make([]string, len(r.Numbers))
	for i, n := range r.Numbers {
		s := say(r.Label(i, n.Value)) + " as it is"
		if n.WhyNot != "" {
			out[i] = s + ": not swept, " + n.WhyNot
			continue
		}
		var ns []float64
		for _, row := range r.Rows {
			if row.Moves == i+1 && !slices.Contains(ns, row.Number) {
				ns = append(ns, row.Number)
			}
		}
		if len(ns) == 0 {
			out[i] = s + ": no other number was tried"
			continue
		}
		out[i] = s + fmt.Sprintf(": %s, from %s to %s", plural(len(ns), "other", "others"), Number(slices.Min(ns)), Number(slices.Max(ns)))
	}
	return out
}

// heldLines say what of the condition is held as it is.
func (r *SweepReport) heldLines(say func(string) string) []string {
	var out []string
	for _, h := range r.Held {
		out = append(out, "Held: "+say(h.Of)+", "+h.Why+".")
	}
	if r.HeldMore > 0 {
		out = append(out, fmt.Sprintf("Held: %d more parts, not named.", r.HeldMore))
	}
	if r.NumbersMore > 0 {
		out = append(out, fmt.Sprintf("%d more numbers of the condition aren't swept, and not named.", r.NumbersMore))
	}
	return out
}

// sameRow reports whether two rows are the same pair.
func sameRow(a, b SweepRow) bool {
	return a.Number == b.Number && a.For == b.For && a.Moves == b.Moves && slices.Equal(a.Changed, b.Changed)
}

// rowCells are the cells of a row of the table, the last one empty but for
// the note of the rule as it is (now), the rule before the change (before)
// and a row better than the change that holds (better, "" when the table
// marks none).
func (r *SweepReport) rowCells(row SweepRow, now, before, better string) []string {
	number := "–"
	if len(r.Numbers) > 0 {
		if m := r.Moved(row); m != "" {
			number = Clean(m)
		}
	} else if r.NumberSwept {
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
		if !slices.ContainsFunc(rows, func(x SweepRow) bool { return sameRow(x, b) }) {
			rows = append(rows, b)
			extra++
		}
	}
	return rows, extra
}

// isBetter says row is one the line names.
func (r *SweepReport) isBetter(row SweepRow) bool {
	b := r.Better()
	return slices.ContainsFunc(b[:min(len(b), 3)], func(x SweepRow) bool { return sameRow(x, row) })
}

// moreOnFront is how many rows of the front the table doesn't show.
func (r *SweepReport) moreOnFront(shown []SweepRow) int {
	n := 0
	for _, row := range r.Rows {
		if row.OnFront && !slices.ContainsFunc(shown, func(x SweepRow) bool { return sameRow(x, row) }) {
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

// SweepNumbers are a Grafana condition's numbers when it has more than one
// (nil when it hasn't), each with why it isn't moved when it isn't, and the
// parts of the condition with no number of their own, held as they are:
// SweepHeldMost of them, and how many more there are.
func SweepNumbers(r rules.Rule) (nums []SweepNumber, held []SweepHeld, more int) {
	if r.Graph == nil || r.Unsupported != "" {
		return nil, nil, 0
	}
	for _, h := range r.Held() {
		if len(held) == SweepHeldMost {
			more++
			continue
		}
		held = append(held, SweepHeld{h.Of, h.Why})
	}
	bs := r.Bounds()
	if len(bs) < 2 {
		return nil, held, more
	}
	moved := 0
	for i, b := range bs {
		n := SweepNumber{Of: r.BoundOf(b), Op: b.Op, Value: b.Value, Bound: b.At, Place: i + 1}
		switch {
		case b.Value == 0:
			n.WhyNot = SweepZero
		case moved == SweepNumbersMost:
			n.WhyNot = SweepPast
		default:
			moved++
		}
		nums = append(nums, n)
	}
	return nums, held, more
}

// SweepValues are the numbers a sweep tries for b of r beside its own, held
// to what the condition holds it beside: a range's other end, not passed,
// and a recovery threshold, which Grafana takes on one side only. Which side
// that is comes from which end b is and how it compares, so that ends that
// are equal aren't passed either. left says which held numbers back.
func SweepValues(r rules.Rule, b rules.Bound) (values []float64, left []SweepHeld) {
	lo, hi := math.Inf(-1), math.Inf(1)
	all := b.Sweep()
	// keep holds the numbers above at, or below it.
	keep := func(at float64, above bool, why SweepHeld) {
		past := func(v float64) bool { return v != b.Value && (above && v <= at || !above && v >= at) }
		if above {
			lo = max(lo, at)
		} else {
			hi = min(hi, at)
		}
		if slices.ContainsFunc(all, past) && !slices.Contains(left, why) {
			left = append(left, why)
		}
	}
	others, lower := r.Ends(b)
	for _, o := range others {
		keep(o, !lower, SweepHeld{r.BoundOf(b) + " " + b.Op + " " + Number(b.Value), SweepRange})
	}
	if r.Graph != nil {
		if t := r.Graph.Steps[r.Graph.Cond].Threshold; t != nil && t.Unload != nil {
			u := *t.Unload
			if len(others) == 0 {
				lower = b.Above()
			}
			at := u.A
			if strings.Contains(u.Type, "range") {
				if at = max(u.A, u.B); lower {
					at = min(u.A, u.B)
				}
			}
			keep(at, b.Above(), SweepHeld{recovery(r.BoundOf(b), u.Type, u.A, u.B), SweepRecov})
		}
	}
	return b.SweepWithin(lo, hi), left
}

// recovery is a recovery threshold of the value of, as a condition reads.
func recovery(of, typ string, a, b float64) string {
	op := map[string]string{"gt": ">", "lt": "<", "gte": ">=", "lte": "<="}[typ]
	if op != "" {
		return of + " " + op + " " + Number(a)
	}
	in := ""
	if strings.HasSuffix(typ, "_included") {
		in = "="
	}
	if strings.HasPrefix(typ, "outside") {
		return of + " <" + in + " " + Number(a) + " || " + of + " >" + in + " " + Number(b)
	}
	return of + " >" + in + " " + Number(a) + " && " + of + " <" + in + " " + Number(b)
}
