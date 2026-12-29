package serve

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// lapilli serve judges a firing by its day (verdict.Record), or, with
// --record-by-week, by its week: a day's firings are judged when an
// incident its firings are judged against was on in it or in the two weeks
// before it, or the impact signal was read over all of it
// (verdict.Options.ImpactFrom); else they are counted, not judged. A span
// is judged by its days, each by its own: what the rules list and a rule's
// page say of four weeks is the sum of what the overview says of each of
// the days. What it replays is judged so too (options sets
// verdict.Options.RecordUnit), so that it compares like with like. With a
// team picked, by the incidents it owns; a team with no labels owns none
// but those its rules caught, and is judged by everyone's (teamKeeps). The
// tallies read what keeps the record once, with them, never the firings.

// readRecord reads, for t's weeks, what keeps their record: the incidents on
// from two weeks before the first to the end of the last. Judged by day,
// it reads the days of the weeks whose days aren't all judged alike
// (splitDays), and no others.
func (s *Server) readRecord(ctx context.Context, t *tallies) error {
	first, last := t.weeks[0], t.weeks[len(t.weeks)-1]
	incs, err := s.l.RecordIncidents(ctx, verdict.RecordFrom(s.l.Midnight(first), s.l.Midnight(last+7)), s.l.Midnight(last+7), t.o.UnknownLen)
	if err != nil {
		return err
	}
	t.recs, t.mid, t.at = incs, s.l.Midnight, s.now()
	t.record(nil)
	if err := s.splitDays(ctx, t, nil); err != nil {
		return err
	}
	t.judge()
	return nil
}

// keepEveryone keeps the tallies as they are, everyone's, before some are
// left out: what a rule adds is reckoned from them, and kept for every page
// (credit).
func (t *tallies) keepEveryone() {
	if t.everyone != nil {
		return
	}
	t.everyone, t.jeveryone, t.ueveryone = cloneWeeks(t.by), cloneWeeks(t.jby), cloneWeeks(t.ub)
}

func cloneWeeks(by map[int64]map[int64]ledger.Tally) map[int64]map[int64]ledger.Tally {
	out := make(map[int64]map[int64]ledger.Tally, len(by))
	for w, rows := range by {
		out[w] = maps.Clone(rows)
	}
	return out
}

// fired are the firings by week and rule that say whether a rule fired at
// all: by, before only those during a kind of marked window were kept.
func (t *tallies) fired() map[int64]map[int64]ledger.Tally {
	if t.uncut != nil {
		return t.uncut
	}
	return t.by
}

// drop leaves rule id out of week w.
func (t *tallies) drop(w, id int64) {
	delete(t.by[w], id)
	delete(t.jby[w], id)
	delete(t.ub[w], id)
}

// only keeps, of the tallies, the rules a team owns, judged by the
// incidents the team owns: its days read where its own record changes
// within a week, not only where everyone's does. What a rule adds is
// still reckoned against everyone's: see credit.
func (s *Server) only(ctx context.Context, t *tallies, o *owners, team ledger.Team) error {
	t.keepEveryone()
	// Its weeks judged by the incidents it owns (teamKeeps); everyone's, by
	// all.
	t.keptAll, t.team = t.kept, &team
	t.record(teamKeeps(o, &team))
	// Of the team's rules alone: its page holds no other's parts.
	mine := func(id int64) bool { return o.rule[t.rules[id].Name] == team.ID }
	t.parts = slices.DeleteFunc(t.parts, func(x ledger.Tally) bool { return !mine(x.Rule) })
	if err := s.splitDays(ctx, t, mine); err != nil {
		return err
	}
	t.judge()
	for _, w := range t.weeks {
		for id := range t.by[w] {
			if o.rule[t.rules[id].Name] != team.ID {
				t.drop(w, id)
			}
		}
	}
	return nil
}

// splitDays reads, judged by day, each day's tallies of the weeks whose
// record isn't the same on every day of them, in place of the week's: where
// an incident starts or ends its two weeks of keeping the record, or an
// impact signal starts to be read (verdict.Record.Edges), within the week.
// The rest are judged whole, by their first day, as every day of them is
// judged alike; so a page reads a week's rows, and a day's only where the
// record changes, which is where the incidents are. The days of a week
// judged alike by the record in effect, and by the one without "This was
// real" (recL), are put together (classOf), so a part is held for each way
// a week is judged, not for each day. Of the record in effect: read
// again, with a team's, by only.
func (s *Server) splitDays(ctx context.Context, t *tallies, keep func(rule int64) bool) error {
	if !t.o.RecordDay || t.parts == nil {
		return nil
	}
	edges := t.rec.Edges()
	slices.SortFunc(edges, time.Time.Compare)
	var split []int64
	for _, w := range t.weeks {
		a, b := s.l.Midnight(w), s.l.Midnight(w+7)
		// The first edge at or after the week's start.
		i, _ := slices.BinarySearchFunc(edges, a, time.Time.Compare)
		if i < len(edges) && !edges[i].After(b) {
			split = append(split, w)
		}
	}
	if len(split) == 0 {
		return nil
	}
	if t.split == nil {
		t.split = map[int64]bool{}
	}
	now := map[int64]bool{}
	for _, w := range split {
		now[w], t.split[w] = true, true
	}
	parts := make([]ledger.Tally, 0, len(t.parts))
	for _, x := range t.parts {
		if !now[x.At] {
			parts = append(parts, x)
		}
	}
	// By week, rule, the signals the alerts are tied to, and class, put
	// together as they are read, one statement for each run of weeks next
	// to one another, so that no week judged whole is read by its days.
	type key struct {
		w, rule, signals int64
		class            string
	}
	at := map[key]int{}
	for _, run := range runsOf(split) {
		err := s.l.EachDayBy(ctx, run[0], run[1]+6, func(x ledger.Tally) error {
			if keep != nil && !keep(x.Rule) {
				return nil
			}
			w := ledger.Week(x.At)
			k := key{w, x.Rule, x.Signals, t.classOf(x.At)}
			i, ok := at[k]
			if !ok {
				at[k] = len(parts)
				x.Day, x.At = x.At, w
				parts = append(parts, x)
				return nil
			}
			y := parts[i].Add(x)
			y.At, y.Day, y.Rule, y.Signals = w, parts[i].Day, x.Rule, x.Signals
			parts[i] = y
			return nil
		})
		if err != nil {
			return err
		}
	}
	t.parts = parts
	return nil
}

// classOf is a way the firings of a day are judged: what the record in
// effect and the record without "This was real" say of it. Days with the
// same class are judged alike.
func (t *tallies) classOf(day int64) string {
	if c, ok := t.classes[day]; ok {
		return c
	}
	a, b := t.unit(day)
	c := t.rec.Key(a, b) + "/" + t.recL.Key(a, b)
	if t.classes == nil {
		t.classes = map[int64]string{}
	}
	t.classes[day] = c
	return c
}

// units are the units, by their first day, week w's firings are judged by:
// its seven days, or the week.
func (t *tallies) units(w int64) []int64 {
	if !t.o.RecordDay {
		return []int64{w}
	}
	return []int64{w, w + 1, w + 2, w + 3, w + 4, w + 5, w + 6}
}

// unitOf is the first day of the unit a day is judged by: the day, or its
// Monday.
func (t *tallies) unitOf(day int64) int64 { return ledger.UnitOf(t.o, day) }

// unit are the bounds of the unit that starts on day u.
func (t *tallies) unit(u int64) (time.Time, time.Time) {
	return t.mid(u), t.mid(u + ledger.UnitDays(t.o))
}

// record sets what keeps the record, by the incidents keeps says keep it,
// and which of t's weeks have it kept (some unit of one).
func (t *tallies) record(keeps func(ledger.Incident) bool) {
	var plain, lapilli []incident.Incident
	for _, in := range t.recs {
		if keeps == nil || keeps(in) {
			plain = append(plain, in.Incident)
			if !in.Real {
				lapilli = append(lapilli, in.Incident)
			}
		}
	}
	t.rec, t.keeps, t.classes = verdict.RecordOf(plain, t.o), keeps, nil
	t.recL = t.rec
	if len(lapilli) < len(plain) {
		t.recL = verdict.RecordOf(lapilli, t.o)
	}
	t.kept = make(map[int64]bool, len(t.weeks))
	for _, w := range t.weeks {
		for _, u := range t.units(w) {
			a, b := t.unit(u)
			t.kept[w] = t.kept[w] || t.rec.Kept(a, b)
		}
	}
}

// judge works out, of each rule's firings in each week, those judged
// (jby), by the record the last record said: each part of a week by its own
// day, a day's, or the week's first day's where all of its days are alike.
func (t *tallies) judge() {
	t.jby = make(map[int64]map[int64]ledger.Tally, len(t.weeks))
	t.ub = make(map[int64]map[int64]ledger.Tally, len(t.weeks))
	for _, w := range t.weeks {
		t.jby[w] = map[int64]ledger.Tally{}
		t.ub[w] = map[int64]ledger.Tally{}
	}
	if t.parts == nil {
		for w, rows := range t.by {
			for id, x := range rows {
				t.countUseful(w, id, x, t.kept[w] && !t.o.NotJudged(t.rules[id].Name))
			}
		}
		// Read whole, as before tallies were kept by signals: a week's
		// all judged, or none; a rule an entry judges by nothing, none.
		for w, rows := range t.by {
			if t.kept[w] {
				t.jby[w] = maps.Clone(rows)
				maps.DeleteFunc(t.jby[w], func(id int64, _ ledger.Tally) bool { return t.o.NotJudged(t.rules[id].Name) })
			}
		}
		return
	}
	for _, x := range t.parts {
		m := t.jby[x.At]
		if m == nil {
			continue
		}
		t.countUseful(x.At, x.Rule, x, t.judgedPart(x.On(), x.Rule, x.Signals))
		judged := x
		if !t.judgedPart(x.On(), x.Rule, x.Signals) {
			if !t.o.Signals.Named() {
				continue // a week with no record: none of its firings, as before
			}
			// A firing that caught something is judged whatever its
			// signals, as the report has it (verdict.RuleResult.Judged):
			// of a part with no record, its white stones alone.
			judged = ledger.Tally{Firings: x.White, White: x.White, Deploy: x.DeployWhite, DeployWhite: x.DeployWhite,
				Episodes: x.EpisodesWhite, EpisodesWhite: x.EpisodesWhite}
		}
		j := m[x.Rule].Add(judged)
		j.At, j.Day, j.Rule, j.Signals = x.At, 0, x.Rule, 0
		m[x.Rule] = j
	}
}

// countUseful adds to the week's useful and not useful firings of a rule
// those of x, a tally of its firings that week (a part, or the whole): of
// unknown use, black, and judged by the record, not useful.
func (t *tallies) countUseful(w, id int64, x ledger.Tally, judged bool) {
	if t.ub[w] == nil {
		return
	}
	u := t.ub[w][id]
	u.Useful += x.Useful
	u.NotUseful += x.NotUseful
	if judged {
		u.NotUseful += x.Firings - x.Useful - x.NotUseful
	}
	t.ub[w][id] = u
}

// usefulOf are the firings of rule id in week w that were useful and not
// useful.
func (t *tallies) usefulOf(w, id int64) (useful, not int) {
	u := t.ub[w][id]
	return u.Useful, u.NotUseful
}

// judgedPart reports whether the firings of rule id in the unit that starts
// on day u (a day, or a week: Tally.On), their alerts tied to signals
// (ledger.Tally.Signals), are judged: by the unit with no named signal;
// else by the signals tied to them, the rule's entry's or else its alerts'
// (verdict.Record.JudgesTied).
func (t *tallies) judgedPart(u, id int64, signals int64) bool {
	return t.judgedBy(t.rec, u, id, signals)
}

// judgedDay is judgedPart for firings on a day, whichever unit it is in.
func (t *tallies) judgedDay(day, id int64, signals int64) bool {
	return t.judgedPart(t.unitOf(day), id, signals)
}

// judgedBy is judgedPart by the record rec: a rule an entry judges by
// nothing (judged: false) is never judged.
func (t *tallies) judgedBy(rec verdict.Record, u, id int64, signals int64) bool {
	if t.o.NotJudged(t.rules[id].Name) {
		return false
	}
	if !t.o.Signals.Named() {
		a, b := t.unit(u)
		return rec.Kept(a, b)
	}
	return rec.JudgesTied(t.mid(u), t.o.Signals.TiedOf(t.rules[id].Name, signals))
}

// byLapilli is, of the firings of rule id in week w tied to signals, a
// part as tallied, those Lapilli's own judging would count, catch and
// judge (docs/design/judging.md, "How reports count them"): every
// "unrelated" white, those excused for it counted again; the incidents
// "This was real" wrote left out, their firings black, or excused where a
// quiet window matches them, or not judged where only such an incident
// kept the record.
func (t *tallies) byLapilli(x ledger.Tally) (firings, white, judged int) {
	firings = x.Firings + x.UnrelatedExcused - x.RealExcused
	white = x.White + x.Unrelated - x.RealWhite
	switch {
	case t.judgedBy(t.recL, x.On(), x.Rule, x.Signals):
		judged = firings
	case t.o.Signals.Named() && !t.o.NotJudged(t.rules[x.Rule].Name):
		judged = white // what caught something is judged, whatever its signals
	}
	return firings, white, judged
}

// judged are, of rule id's firings in week w, those judged; unjudged, the
// rest (counted, not judged), as t has them after only kept one team's.
func (t *tallies) judged(w, id int64) ledger.Tally { return t.jby[w][id] }

func (t *tallies) unjudged(w, id int64) ledger.Tally { return minus(t.by[w][id], t.jby[w][id]) }

// unjudgedAll is unjudged, as everyone's rules were tallied, before only
// kept one team's.
func (t *tallies) unjudgedAll(w, id int64) ledger.Tally {
	if t.everyone == nil {
		return t.unjudged(w, id)
	}
	return minus(t.everyone[w][id], t.jeveryone[w][id])
}

// firingJudge says, of a firing of rule that started at start, its alert
// tied to signals, whether it is judged should it catch nothing, or only
// counted, as the report says it (ledger.Ledger.FiringJudged). A page that
// lists or draws firings one by one, or by day or hour, asks it, so that
// none of them calls black what the weeks and the summary count unjudged.
type firingJudge func(rule string, start time.Time, signals int64) bool

// judgeOver is what judges the firings from from to to, by the incidents
// keeps keeps (every one when nil), with o.
func (s *Server) judgeOver(ctx context.Context, from, to time.Time, o verdict.Options, keeps func(ledger.Incident) bool) (firingJudge, error) {
	rec, err := s.l.RecordOf(ctx, from, to, o, keeps)
	if err != nil {
		return nil, err
	}
	return func(rule string, start time.Time, signals int64) bool {
		return s.l.FiringJudged(rec, o, rule, start, signals)
	}, nil
}

// spansOf is j as RuleSpansJudged asks it, of one rule.
func (j firingJudge) spansOf(rule string) func(time.Time, int64) bool {
	return func(start time.Time, signals int64) bool { return j(rule, start, signals) }
}

// minus is a's counts less b's.
func minus(a, b ledger.Tally) ledger.Tally {
	a.Firings -= b.Firings
	a.White -= b.White
	a.Refired -= b.Refired
	a.Excused -= b.Excused
	a.Deploy -= b.Deploy
	a.DeployWhite -= b.DeployWhite
	a.Episodes -= b.Episodes
	a.EpisodesWhite -= b.EpisodesWhite
	return a
}

// keptAny reports whether any firing of week w would be judged: an
// incident written down keeps its record, or, with named signals, a
// window of one does, or one that keeps the record had started by its
// start. With no named signal, kept.
func (t *tallies) keptAny(w int64) bool {
	if t.kept[w] || !t.o.Signals.Named() {
		return t.kept[w]
	}
	for _, u := range t.units(w) {
		for i := range t.o.Signals.List {
			if t.rec.JudgesTied(t.mid(u), []int{i}) {
				return true
			}
		}
	}
	return false
}

// someUnjudged reports whether a firing of week w, of the rules t holds,
// was counted and not judged.
func (t *tallies) someUnjudged(w int64) bool {
	for id := range t.by[w] {
		if t.unjudged(w, id).Firings > 0 {
			return true
		}
	}
	return false
}

// fillTallies reads into t each rule's stones in each of its weeks, from
// w1 to w2: by, summed over the signals the firings' alerts are tied to,
// and parts, apart by them, which judge them (keep).
func (s *Server) fillTallies(ctx context.Context, t *tallies, w1, w2 int64) error {
	rows, err := s.l.WeeksBy(ctx, w1, w2)
	if err != nil {
		return err
	}
	if t.epFrom, t.epSome, err = s.l.EpisodesFrom(ctx); err != nil {
		return err
	}
	if t.inputs, err = s.l.ResponseInputs(ctx); err != nil {
		return err
	}
	t.parts = rows
	for _, r := range rows {
		m := t.by[r.At]
		if m == nil {
			continue
		}
		x := m[r.Rule].Add(r)
		x.At, x.Rule, x.Signals = r.At, r.Rule, 0
		m[r.Rule] = x
	}
	return nil
}

// keptWeek reports whether the record of the week of from is kept, as the
// tallies have it when they hold that week, or else as the ledger does,
// for everyone or the team t's are kept to.
func (s *Server) keptWeek(ctx context.Context, t *tallies, from, to time.Time) (bool, error) {
	if _, ok := t.kept[ledger.Week(s.l.Day(from))]; ok {
		return t.keptAny(ledger.Week(s.l.Day(from))), nil
	}
	return s.spanKept(ctx, from, to, t.team)
}

// spanKept reports whether the record of one of [from, to)'s weeks is kept:
// by every incident, or, with team, by those it owns (teamKeeps).
func (s *Server) spanKept(ctx context.Context, from, to time.Time, team *ledger.Team) (bool, error) {
	o, err := s.options(ctx)
	if err != nil {
		return false, err
	}
	own, err := s.owners(ctx)
	if err != nil {
		return false, err
	}
	keeps := teamKeeps(own, team)
	if keeps == nil {
		return s.l.RecordKept(ctx, from, to, o)
	}
	rec, err := s.l.RecordOf(ctx, from, to, o, keeps)
	if err != nil {
		return false, err
	}
	for _, u := range s.l.SpanUnits(o, from, to) {
		if s.l.UnitKept(rec, o, u) {
			return true, nil
		}
	}
	return false, nil
}

// teamKeeps is what keeps a team's record: the incidents it owns; nil, for
// none picked, every one. A team with no labels owns no incident by them,
// only those its rules caught, so its rules' firings that caught nothing
// would never have a record: it is judged by everyone's.
func teamKeeps(own *owners, team *ledger.Team) func(ledger.Incident) bool {
	if team == nil || len(team.Labels) == 0 {
		return nil
	}
	return func(in ledger.Incident) bool { return own.ownsIncident(*team, in) }
}

// suggestionsNow are the last digest's suggestions and the week they were
// worked out for: none once that week's record isn't kept, for everyone or,
// with team, by what it owns: the firings they were worked out from are no
// longer judged, after an upgrade or an incident taken away.
func (s *Server) suggestionsNow(ctx context.Context, team *ledger.Team) ([]verdict.Suggestion, time.Time, error) {
	return s.suggestionsKindNow(ctx, "suggestions", team)
}

// keepSuggestionsNow are suggestionsNow of the keep_firing_fors.
func (s *Server) keepSuggestionsNow(ctx context.Context, team *ledger.Team) ([]verdict.Suggestion, time.Time, error) {
	return s.suggestionsKindNow(ctx, "keep_suggestions", team)
}

// suggestionsKindNow are suggestionsNow of the digest's results of one kind.
func (s *Server) suggestionsKindNow(ctx context.Context, kind string, team *ledger.Team) ([]verdict.Suggestion, time.Time, error) {
	rs, err := s.l.Results(ctx, kind, 1)
	if err != nil || len(rs) == 0 {
		return nil, time.Time{}, err
	}
	kept, err := s.spanKept(ctx, rs[0].From, rs[0].To, team)
	if err != nil || !kept {
		return nil, time.Time{}, err
	}
	ss, ok := s.decodeSuggestions(rs[0])
	if !ok {
		return nil, time.Time{}, nil
	}
	return ss, rs[0].From, nil
}

// suggestionsIn are suggestionsNow, of t's weeks as they are kept: everyone's,
// or the team's they are kept to.
func (s *Server) suggestionsIn(ctx context.Context, t *tallies) ([]verdict.Suggestion, error) {
	return s.suggestionsKindIn(ctx, "suggestions", t)
}

// keepSuggestionsIn are suggestionsIn of the keep_firing_fors.
func (s *Server) keepSuggestionsIn(ctx context.Context, t *tallies) ([]verdict.Suggestion, error) {
	return s.suggestionsKindIn(ctx, "keep_suggestions", t)
}

// suggestionsKindIn are suggestionsIn of the digest's results of one kind.
func (s *Server) suggestionsKindIn(ctx context.Context, kind string, t *tallies) ([]verdict.Suggestion, error) {
	rs, err := s.l.Results(ctx, kind, 1)
	if err != nil || len(rs) == 0 {
		return nil, err
	}
	kept, err := s.keptWeek(ctx, t, rs[0].From, rs[0].To)
	if err != nil || !kept {
		return nil, err
	}
	ss, ok := s.decodeSuggestions(rs[0])
	if !ok {
		return nil, nil
	}
	return ss, nil
}

// recordAround are the incidents that keep the record of [from, to)'s
// units and didn't start in it: what verdict.Judge is given beside the
// period's own, so that, judging by the same days or weeks (o.RecordUnit),
// it says what the ledger's report says. It judges no firing against them.
func (s *Server) recordAround(ctx context.Context, from, to time.Time, o verdict.Options) ([]incident.Incident, error) {
	wf, wt := s.l.UnitsOf(o, from, to)
	around, err := s.l.RecordIncidents(ctx, verdict.RecordFrom(wf, wt), wt, o.UnknownLen)
	out := make([]incident.Incident, 0, len(around))
	for _, in := range around {
		if in.Start.Before(from) || !in.Start.Before(to) {
			out = append(out, in.Incident)
		}
	}
	return out, err
}

// noisyAt is when a rule counts as noisy, by o.
func noisyAt(o verdict.Options) verdict.NoisyAt {
	n := verdict.NoisyAt{Firings: o.NoisyFirings, Precision: o.NoisyPrecision}
	if n.Firings == 0 {
		n.Firings = verdict.NoisyFirings
	}
	if n.Precision == 0 {
		n.Precision = verdict.NoisyPrecision
	}
	return n
}

// decodeKept decodes a result the digest kept; one that doesn't decode is
// logged, and taken as none, until the next digest keeps another.
func (s *Server) decodeKept(r ledger.Result, v any) bool {
	if err := r.Decode(v); err != nil {
		s.log.Warn("a result the digest kept doesn't decode: taken as none", slog.String("kind", r.Kind), slog.Any("err", err))
		return false
	}
	return true
}

// keptSuggestion is a suggestion as the digest's results keep it: with its
// firings after the change by the quarter of an hour, which a report as
// JSON leaves out (verdict.Suggestion.AfterQuarters). One kept before they
// were has none, and decodes with nil.
type keptSuggestion struct {
	verdict.Suggestion
	Quarters []verdict.QuarterAfter `json:"after_quarters"`
}

// keptOf are suggestions as they are kept; never nil, which would be kept
// as null.
func keptOf(ss []verdict.Suggestion) []keptSuggestion {
	out := make([]keptSuggestion, len(ss))
	for i, x := range ss {
		out[i] = keptSuggestion{x, x.AfterQuarters}
	}
	return out
}

// decodeSuggestions reads kept suggestions, with their quarters.
func (s *Server) decodeSuggestions(r ledger.Result) ([]verdict.Suggestion, bool) {
	var ks []keptSuggestion
	if !s.decodeKept(r, &ks) {
		return nil, false
	}
	var out []verdict.Suggestion
	if ks != nil {
		out = make([]verdict.Suggestion, len(ks))
		for i, k := range ks {
			k.Suggestion.AfterQuarters = k.Quarters
			out[i] = k.Suggestion
		}
	}
	return out, true
}

// runsOf are the runs of weeks, as their first and last Mondays, ws, in
// order, is made of: those next to one another.
func runsOf(ws []int64) [][2]int64 {
	var out [][2]int64
	for _, w := range ws {
		if n := len(out); n > 0 && out[n-1][1]+7 == w {
			out[n-1][1] = w
			continue
		}
		out = append(out, [2]int64{w, w})
	}
	return out
}
