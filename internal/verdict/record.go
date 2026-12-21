package verdict

import (
	"slices"
	"time"

	"lapilli.dev/internal/incident"
)

// A firing is judged when the record was kept at its time: an incident
// firings are judged against (written down, or a window --impact found) was
// on at some time in the two weeks before it, the firing caught one, or an
// impact signal was read over its time (--impact): what was read, found or
// not, says whether users were hurt. An incident with no end is taken to
// last Options.UnknownLen, as it is when a firing catches it. A firing with
// no record caught nothing written down, which can't be told from one
// nobody wrote down: it is counted, among the firings, and not judged: it
// is in no precision and makes no rule noisy (RuleResult.Unjudged), and a
// rule none of whose firings is judged has no precision at all
// (RuleResult.NoRecord).
//
// lapilli verdict judges each firing so. lapilli serve judges by day
// (Options.RecordUnit, by default) or by week (--record-by-week): a day's
// firings are judged when the record of the day is kept, an incident on in
// it or in the two weeks before it, or the impact signal read over all of
// it, and by week, the same of the week, so that what it replays is judged
// as what it keeps is. By day, it differs from verdict where an incident
// starts later in the day than a firing, which keeps the day's record, and
// where one ended two weeks before the day began and not two weeks before
// the firing (docs/design/judging.md, "The record, by day").

// RecordLookback is how long before a firing an incident still keeps its
// record: two weeks, the gap lapilli serve's outcomes page asks about ("No
// incident written down in two weeks or more").
const RecordLookback = 14 * 24 * time.Hour

// RecordFrom is from when the incidents that keep the record of any time in
// [from, to) are: two weeks before from. --impact is read from then.
func RecordFrom(from, to time.Time) time.Time { return from.Add(-RecordLookback) }

// A Record is what keeps the record: when each incident firings are judged
// against was on, and from when an impact signal was read, all of it; and,
// in lapilli serve, the days or weeks it is judged by (Options.RecordUnit).
//
// With named impact signals (Options.Signals), a firing's record is kept by
// what could have seen the incident it would catch (JudgesTied): an
// incident with no signal, written down, as before; a window of a signal
// tied to it; or reading the signals tied to it that keep the record, once
// every one of them had started.
type Record struct {
	// starts are the incidents' starts, the earliest first; ends, the
	// latest end of any incident up to each. With named signals, of the
	// incidents with no signal alone.
	starts, ends []time.Time
	// edges are where the record may change: each incident's start, and
	// two weeks after its own end, not only the latest of them (Edges).
	edges      []time.Time
	impactFrom time.Time
	unit       func(time.Time) (time.Time, time.Time)
	// sig are the named signals, and windows the record each one's windows
	// keep, in sig.List's order.
	sig     *Signals
	windows []Record
}

// RecordOf is the record incidents keep, by o: one with no end lasting
// o.UnknownLen, an impact signal read from o.ImpactFrom on (zero for none),
// and judged by o.RecordUnit's days or weeks, when it has them; with named signals,
// each signal's windows apart from the rest, and each signal read from its
// start. A window of a signal not in effect (Options.NotInEffect) keeps no
// rule's record, with named signals in effect or none.
func RecordOf(incs []incident.Incident, o Options) Record {
	kept := make([]incident.Incident, 0, len(incs))
	for _, in := range incs {
		// A window of a signal taken away, dropped by a start or set aside
		// past eight (lapilli serve) keeps no rule's record, as lapilli
		// verdict, which never read it, judges them (docs/design/judging.md,
		// item 5): confirmed, it is written down, and keeps everyone's.
		if o.NotInEffect(in) {
			continue
		}
		kept = append(kept, in)
	}
	if !o.Signals.Named() {
		return recordOf(kept, o, o.ImpactFrom)
	}
	var written []incident.Incident
	by := make([][]incident.Incident, len(o.Signals.List))
	for _, in := range kept {
		// A window confirmed is written down, with its signal: it keeps
		// everyone's record, as an incident written down does.
		if in.Signal == "" || !in.Candidate {
			written = append(written, in)
		} else {
			i := o.Signals.signal(in.Signal)
			by[i] = append(by[i], in)
		}
	}
	r := recordOf(written, o, time.Time{})
	r.sig = o.Signals
	for _, ws := range by {
		r.windows = append(r.windows, recordOf(ws, o, time.Time{}))
	}
	return r
}

func recordOf(incs []incident.Incident, o Options, impactFrom time.Time) Record {
	sorted := slices.Clone(incs)
	slices.SortFunc(sorted, func(a, b incident.Incident) int { return a.Start.Compare(b.Start) })
	r := Record{impactFrom: impactFrom, unit: o.RecordUnit}
	var end time.Time
	for _, in := range sorted {
		if e := in.EndOr(o.UnknownLen); e.After(end) {
			end = e
		}
		r.starts = append(r.starts, in.Start)
		r.ends = append(r.ends, end)
		r.edges = append(r.edges, in.Start, in.EndOr(o.UnknownLen).Add(RecordLookback))
	}
	return r
}

// on reports whether an incident that started before at was on at lo or
// later.
func (r Record) on(lo, at time.Time, before bool) bool {
	i, _ := slices.BinarySearchFunc(r.starts, at, time.Time.Compare)
	if !before { // started at at, too
		for i < len(r.starts) && r.starts[i].Equal(at) {
			i++
		}
	}
	return i > 0 && !r.ends[i-1].Before(lo)
}

// Kept reports whether the record of [from, to) is kept, for any time in
// it: an incident on at some time from two weeks before from to to, or the
// impact signal read over all of it.
func (r Record) Kept(from, to time.Time) bool {
	if !r.impactFrom.IsZero() && !r.impactFrom.After(from) {
		return true
	}
	return r.on(RecordFrom(from, to), to, true)
}

// At reports whether the record was kept at t: an incident on at some time
// in the two weeks before it, or the impact signal read over it.
func (r Record) At(t time.Time) bool {
	if !r.impactFrom.IsZero() && !r.impactFrom.After(t) {
		return true
	}
	return r.on(t.Add(-RecordLookback), t, false)
}

// Judges reports whether a firing that started at t is judged by the
// record: kept at its time, or, judged by day or week, over its day or week.
func (r Record) Judges(t time.Time) bool {
	if r.unit == nil {
		return r.At(t)
	}
	from, to := r.unit(t)
	return r.Kept(from, to)
}

// JudgesTied reports whether a firing that started at t, tied to the named
// signals ties (indexes in Signals.List, as Signals.Ties gives them), is
// judged by the record: an incident with no signal keeps it, as Judges
// says; or a window of a signal tied to it does, as an incident would; or
// it was read: one of the signals tied to it keeps the record, and every
// one of those had started by t, or, judged by day or week, by its unit's
// start.
func (r Record) JudgesTied(t time.Time, ties []int) bool {
	if r.Judges(t) {
		return true
	}
	for _, i := range ties {
		if i < len(r.windows) && r.windows[i].Judges(t) {
			return true
		}
	}
	return r.read(t, ties)
}

// read reports whether the signals tied to a firing at t that keep the
// record were all read from before it: one of them at least.
func (r Record) read(t time.Time, ties []int) bool {
	if r.sig == nil {
		return false
	}
	at := t
	if r.unit != nil {
		at, _ = r.unit(t)
	}
	waits := false
	for _, i := range ties {
		s := r.sig.List[i]
		if !s.Record {
			continue
		}
		if s.Start.IsZero() || s.Start.After(at) {
			return false
		}
		waits = true
	}
	return waits
}

// JudgesAny reports whether any firing in [from, to) would be: the record
// kept at some time in it, or, judged by week, over one of its weeks. With
// named signals, as can be told without the firings: an incident keeps the
// record of some time in it, or a signal that keeps the record started
// before its end.
//
// Judged by day or week (lapilli serve), a signal is read over a unit only
// from the unit its start is on or before the start of: one that started
// in the middle of the span's last day, or week, judges nothing of it.
func (r Record) JudgesAny(from, to time.Time) bool {
	if r.sig != nil {
		if r.judgesAny(from, to) {
			return true
		}
		for _, w := range r.windows {
			if w.judgesAny(from, to) {
				return true
			}
		}
		by := to
		if r.unit != nil {
			by, _ = r.unit(to.Add(-time.Nanosecond))
			by = by.Add(time.Nanosecond) // on the last unit's start, or before it
		}
		return slices.ContainsFunc(r.sig.List, func(s Signal) bool { return s.Record && !s.Start.IsZero() && s.Start.Before(by) })
	}
	return r.judgesAny(from, to)
}

// Named reports whether r judges by named signals.
func (r Record) Named() bool { return r.sig != nil }

func (r Record) judgesAny(from, to time.Time) bool {
	if r.unit == nil {
		// The impact signal read from some time in it on, where its data
		// begins (lapilli verdict), keeps the record of the rest.
		return r.Kept(from, to) || !r.impactFrom.IsZero() && r.impactFrom.Before(to)
	}
	for at, n := from, 0; n == 0 || at.Before(to); n++ {
		a, b := r.unit(at)
		if r.Kept(a, b) {
			return true
		}
		if !b.After(at) || n > 1e5 {
			return false // a week that doesn't end: none further
		}
		at = b
	}
	return false
}

// NoRecordText says, for a person, what a period with no record means, and
// how to keep one.
const NoRecordText = `No incident was written down, or found by --impact, in the period or the two weeks before it: a firing that caught nothing can't be told from one nobody wrote down, so no rule is called noisy and no longer "for" is suggested. Give incidents with --incidents, or read users' impact over the period with --impact; in lapilli serve, write them down, or mark a firing This was real.`

// NoRecordNoDataText says it when --impact was read and keeps no record,
// a selector it reads having no data (Options.ImpactNoData).
const NoRecordNoDataText = `No incident was written down in the period or the two weeks before it, and --impact keeps no record: a selector it reads has no data. A firing that caught nothing can't be told from one nobody wrote down, so no rule is called noisy and no longer "for" is suggested. Give incidents with --incidents, or an --impact whose metrics have data over the period.`

// NoRecordTextFor is what a period with no record means: NoRecordText, or
// NoRecordNoDataText when --impact had no data.
func NoRecordTextFor(noData bool) string {
	if noData {
		return NoRecordNoDataText
	}
	return NoRecordText
}

// SomeUnjudgedSignalsText says it with named impact signals: a firing is
// also judged by the windows of the signals that could have seen it, and
// by reading them, once each had started.
const SomeUnjudgedSignalsText = `%d of the %d firings came with no incident written down in the two weeks before them, no window of a signal that could have seen them, and not every such signal read by then: they are counted, not judged, and are in no rule's precision.`

// NoRecordSignalText says it of the firings of rules an entry ties only to
// signals that keep no record (record: false): reading those never judges a
// firing, only an incident written down or a window of them in the two
// weeks before it does. judged: false leaves a rule out of judging.
const NoRecordSignalText = `%d of the %d firings are of rules whose only signals keep no record (record: false), with no incident written down and no window of those signals in the two weeks before them: they are counted, not judged, and are in no rule's precision. Reading such a signal for longer doesn't judge them. To leave a rule out of judging, say judged: false in its entry in place of signals.`

// UnjudgedElse are the Unjudged firings less those of rules judged only by
// signals that keep no record (UnjudgedNoRecordSignal): those that wait
// for an incident, or for a signal to be read.
func (r *Report) UnjudgedElse() int { return r.Unjudged - r.UnjudgedNoRecordSignal }

// OnlyNoRecordSignal says every firing not judged is of a rule judged only
// by signals that keep no record, and there are some: NoRecordText would
// leave out that reading those signals judges nothing, and what does.
func (r *Report) OnlyNoRecordSignal() bool {
	return r.UnjudgedNoRecordSignal > 0 && r.UnjudgedElse() <= 0
}

// SomeUnjudgedText says, for a person, how many of a period's firings had
// no record at their time.
const SomeUnjudgedText = `%d of the %d firings came with no incident written down in the two weeks before them, and caught none: they are counted, not judged, and are in no rule's precision.`

// Edges are the times at which what keeps the record may change: where an
// incident starts, two weeks after its end, and where an impact signal's
// reading starts, a window's or a signal's. A span of time with none in it
// is kept, or not, all alike: lapilli serve reads a week's days apart only
// where there is one. They are of every incident, not of the latest to
// end up to each.
func (r Record) Edges() []time.Time {
	out := slices.Clone(r.edges)
	if !r.impactFrom.IsZero() {
		out = append(out, r.impactFrom)
	}
	if r.sig != nil {
		for _, s := range r.sig.List {
			if s.Record && !s.Start.IsZero() {
				out = append(out, s.Start)
			}
		}
	}
	for _, w := range r.windows {
		out = append(out, w.Edges()...)
	}
	return out
}

// Key says what judges the firings in [from, to), a unit: two units with
// the same key are judged alike, whatever signals a firing is tied to.
// With no named signal, whether the record of the unit is kept (Kept);
// with them, whether one of an incident's is, as Judges says it at from,
// and, apart for each window of a signal and each signal that keeps the
// record, whether it keeps it, or has started, by from.
func (r Record) Key(from, to time.Time) string {
	if r.sig == nil {
		return string('0' + btoi(r.Kept(from, to)))
	}
	b := []byte{'0' + btoi(r.Judges(from))}
	for _, w := range r.windows {
		b = append(b, '0'+btoi(w.Judges(from)))
	}
	for _, s := range r.sig.List {
		b = append(b, '0'+btoi(s.Record && !s.Start.IsZero() && !s.Start.After(from)))
	}
	return string(b)
}

func btoi(b bool) byte {
	if b {
		return 1
	}
	return 0
}
