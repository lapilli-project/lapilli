package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/source"
	"lapilli.dev/internal/verdict"
)

// lane runs the backtests queued, the oldest first, one at a time, while
// this replica leads: beside the worker and not in it, so a run waits for
// no backtest, and a backtest for no run. What it asks of the history is
// counted apart from the runs' (asked), and goes through its own Limiter,
// at its share of --max-rate.
func (s *Server) lane(ctx context.Context) {
	p := s.btPort
	ctx = replay.Tracking(prom.Counting(ctx, &p.asked), &p.progress)
	t := time.NewTicker(backtestPoll)
	defer t.Stop()
	for ctx.Err() == nil {
		b, body, ok, err := s.l.StartBacktest(ctx, s.now())
		switch {
		case ok && err != nil:
			s.log.Error("backtest lane: reading a backtest's request", "id", b.ID, "err", err)
			s.endBacktest(ctx, b, ledger.BacktestFailed, "its request couldn't be read back", 0, nil, s.now())
			continue
		case ok:
			s.runBacktest(ctx, b, body)
			continue
		case err != nil && ctx.Err() == nil && !errors.Is(err, ledger.ErrNotLeading):
			s.log.Error("backtest lane: taking a backtest", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-p.wake:
		}
	}
}

// laneHook is called as the lane runs each backtest: nil but in tests.
var laneHook func(ledger.Backtest)

// trustNamed is the entry of --backtest-trust named so, nil for none.
func (s *Server) trustNamed(name string) *trusted {
	for _, t := range s.btPort.trust {
		if t.Name == name {
			return t
		}
	}
	return nil
}

// runBacktest runs a backtest taken: its request read again, replayed
// over its period with serve's access, judged by serve's record, and kept
// as the Markdown and JSON lapilli verdict --compare --changed-only would
// write, made fit to post where anyone may read it. One that the job
// cancelled, or that ran out of --backtest-timeout, ends so; one this
// replica stopped leading during is left to the next leader, which runs it
// again from its start.
func (s *Server) runBacktest(ctx context.Context, b ledger.Backtest, body []byte) {
	p := s.btPort
	p.busy.Store(true)
	defer p.busy.Store(false)
	start := s.now()
	base := p.asked.Requests.Load()
	made := func() int { return int(p.asked.Requests.Load() - base) }
	fail := func(why string) { s.endBacktest(ctx, b, ledger.BacktestFailed, why, made(), nil, start) }
	// What a request makes the lane do that it didn't foresee ends that
	// backtest, not the leader.
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("backtest lane: a backtest stopped", "id", b.ID, "panic", fmt.Sprintf("%T", r))
			fail("lapilli serve couldn't run it")
		}
	}()
	if laneHook != nil {
		laneHook(b)
	}
	var req backtestRequest
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		fail("its request couldn't be read back")
		return
	}
	t := s.trustNamed(b.Trust)
	if t == nil {
		fail("its entry is no longer in --backtest-trust")
		return
	}
	// Held to what the rules in effect read now, which may have changed
	// since it was queued.
	eff, err := s.readsInEffect(ctx)
	switch {
	case err != nil && ctx.Err() != nil:
		return // no longer leading: the next leader runs it again
	case err != nil:
		s.log.Error("backtest lane: reading the rules in effect", "err", err)
		fail("lapilli serve's rules in effect couldn't be read: try again")
		return
	}
	pr, why := s.prepare(ctx, req, t.Trust, eff)
	if why != "" {
		fail(why)
		return
	}
	// The Lokis it asks keep the lane's share while it runs, as
	// --prometheus does.
	asking := p.pacesOf(pr.gone, pr.came)
	sctx := s.laneSearching(ctx, pr, asking)
	p.asking.Store(&asking)
	defer p.asking.Store(nil)
	o, err := s.options(ctx)
	if err != nil {
		s.log.Error("backtest lane: reading the settings", "err", err)
		fail("lapilli serve's settings couldn't be read")
		return
	}
	from, to := s.periodOf(pr, o)
	rctx, cancel := context.WithCancel(sctx)
	defer cancel()
	var cancelled atomic.Bool
	watching := make(chan struct{})
	go func() {
		defer close(watching)
		poll := time.NewTicker(backtestPoll)
		defer poll.Stop()
		told := s.now()
		for {
			select {
			case <-rctx.Done():
				return
			case <-poll.C:
			}
			// What it asked, kept every backtestTold, and whether its job
			// cancelled it, looked at each poll.
			n := -1
			if s.now().Sub(told) >= backtestTold {
				n, told = made(), s.now()
			}
			c, err := s.backtestLooked(ctx, b.ID, n)
			if err == nil && c {
				cancelled.Store(true)
				cancel()
				return
			}
		}
	}()
	cmp, judged, err := s.backtestCompared(rctx, pr, from, to, o)
	// Held to the incidents, the record of the rules left alone read, and
	// those it can't settle replayed, while the job can still cancel it.
	var held *leftAloneHeld
	// An incident asked about is held too, whether the run fails on it or
	// not: a rule left alone may still catch it, which says whether it is
	// lost.
	if err == nil && (pr.failMissed || pr.incident != nil) {
		// Within what is left of --backtest-timeout, not another of it.
		held, err = s.holdPrepared(rctx, cmp, pr, from, to, o, s.backtestTimeout()-s.now().Sub(start))
	}
	// Room last, so that holding the change to the incidents never loses
	// time to it: within half of what is left, and not at all with under a
	// minute (said as cut).
	if err == nil && pr.room && !unfinishedCompared(cmp) {
		if s.cfg.NoRooms {
			// --rooms=false: the history is asked nothing for room, and the
			// comment says so.
			s.readRecording(cmp, pr)
			cmp.SetRoomsOff()
		} else {
			s.backtestRooms(rctx, cmp, pr, judged, s.backtestTimeout()-s.now().Sub(start))
		}
	}
	// The sweep after the room, within half of what is left then, so that
	// neither the incidents nor the room lose time to it.
	if err == nil && pr.sweep && !unfinishedCompared(cmp) {
		s.backtestSweeps(rctx, cmp, pr, judged, s.backtestTimeout()-s.now().Sub(start))
	}
	cancel()
	<-watching
	switch {
	case cancelled.Load():
		s.endBacktest(ctx, b, ledger.BacktestCancelled, "", made(), nil, start)
		return
	case ctx.Err() != nil:
		return // no longer leading: the next leader runs it again
	case err != nil:
		s.log.Error("backtest lane: replaying", "id", b.ID, "err", err)
		fail("lapilli serve couldn't read its record: try again")
		return
	}
	if unfinishedCompared(cmp) {
		fail(fmt.Sprintf("it didn't finish within --backtest-timeout %s: give fewer days, or fewer rules (a Grafana rule's mean or count over many series asks more of Prometheus than the requests planned say, as ranges halved past its query.max-samples; --grafana-points=false asks fewer points)", verdict.Duration(s.backtestTimeout())))
		return
	}
	result, why := s.backtestResult(ctx, cmp, pr, held, o, t.IncidentTitles)
	switch {
	case why != "" && ctx.Err() != nil:
		return // no longer leading: the next leader runs it again
	case why != "":
		fail(why)
		return
	}
	s.endBacktest(ctx, b, ledger.BacktestDone, "", made(), result, start)
}

// backtestLooked says what a backtest running has asked (n, -1 for not
// now), and whether its job cancelled it.
func (s *Server) backtestLooked(ctx context.Context, id string, n int) (bool, error) {
	if n < 0 {
		b, ok, err := s.l.Backtest(ctx, id)
		return err == nil && (!ok || b.Cancel), err
	}
	return s.l.BacktestMade(ctx, id, n)
}

// backtestCompared replays a backtest's rules over [from, to), with serve's
// access through the lane, judged by serve's record, its firings kept for
// the Markdown's counts.
func (s *Server) backtestCompared(ctx context.Context, pr *prepared, from, to time.Time, o verdict.Options) (*verdict.Comparison, verdict.Options, error) {
	if len(pr.gone)+len(pr.came) == 0 && len(pr.recording) == 0 {
		return &verdict.Comparison{From: from, To: to, Same: len(pr.same), ChangedOnly: true,
			Rules: []verdict.RuleChange{}, Incidents: []verdict.IncidentChange{}}, o, nil
	}
	return s.replayComparedBy(ctx, s.btPort.lane, s.btPort.parallel, pr.gone, pr.came, len(pr.same), from, to, s.backtestTimeout(), o)
}

// minRoomTime is the least time left that room is looked at in.
const minRoomTime = time.Minute

// roomLookedAt and roomLookedBy are how many incidents, and rules for each,
// source.CompareRooms looks at: the first twenty, five rules each.
const (
	roomLookedAt = 20
	roomLookedBy = 5
	// roomMostFor is the longest "for" a rule a backtest replays has (the
	// request's own limit): a step beyond it isn't tried.
	roomMostFor = 48 * time.Hour
)

// roomPicked are the incidents of rep that a rule of only caught and wasn't
// noisy, the first twenty, and the first five rules of only that caught
// each (source.CompareRooms picks the same).
func roomPicked(rep *verdict.Report, only map[string]bool) ([]verdict.IncidentResult, map[source.RoomPair]bool) {
	out := []verdict.IncidentResult{}
	pairs := map[source.RoomPair]bool{}
	for _, ir := range rep.Incidents {
		if len(out) >= roomLookedAt {
			break
		}
		var by []string
		for _, c := range ir.CaughtBy {
			if !c.Noisy && only[c.Rule] && !slices.Contains(by, c.Rule) && len(by) < roomLookedBy {
				by = append(by, c.Rule)
			}
		}
		if len(by) == 0 {
			continue
		}
		out = append(out, ir)
		for _, r := range by {
			pairs[source.RoomPair{ID: ir.ID, Start: ir.Start, Rule: r}] = true
		}
	}
	return out, pairs
}

// roomFits are the rules of only that room looks at that fit in avail, the
// rules a backtest replays less those that differ, in the order the rules
// are given; room is first and the sweep has what is left. Each counts as
// source.RoomCost says. left is how many rules didn't fit.
func roomFits(rep *verdict.Report, only map[string]bool, cost map[string]int, avail int) (fits map[string]bool, spent, left int) {
	_, pairs := roomPicked(rep, only)
	var order []string
	for _, ir := range rep.Incidents {
		for _, c := range ir.CaughtBy {
			if pairs[source.RoomPair{ID: ir.ID, Start: ir.Start, Rule: c.Rule}] && !slices.Contains(order, c.Rule) {
				order = append(order, c.Rule)
			}
		}
	}
	fits = map[string]bool{}
	for _, r := range order {
		c := max(cost[r], 1)
		if spent+c > avail {
			left++
			continue
		}
		spent += c
		fits[r] = true
	}
	return fits, spent, left
}

// backtestRooms looks at how much room the catches of the rules that differ
// have within half of left, the time the backtest has left after holding
// the change to the incidents; with less than minRoomTime of it, none is
// looked at and the comment says it was cut. Each rule looked at counts
// (source.RoomCost) toward the rules a backtest replays with those that differ, so
// that room learns of the history no more than a pull request that wrote
// those rules would: what is past them is left out and said as cut, not as
// time; what room uses the sweep doesn't have. The "for" one step longer is
// not tried past roomMostFor, the longest "for" the request itself has: that
// rule is said to have none longer. The rules that read a recording rule
// that differ are read first, so that they are looked at as the rules that
// differ are.
func (s *Server) backtestRooms(ctx context.Context, cmp *verdict.Comparison, pr *prepared, judged verdict.Options, left time.Duration) {
	s.readRecording(cmp, pr)
	budget := left / 2
	if budget < minRoomTime {
		cmp.SetRooms(nil, nil, true, true)
		return
	}
	if cmp.Before == nil || cmp.After == nil {
		cmp.SetRooms(nil, nil, false, false)
		return
	}
	only, searching := map[string]bool{}, searchedNames(pr.gone, pr.came)
	for _, rc := range cmp.Rules {
		// No room is worked out for a searched rule.
		if rc.After != nil && !searching[rc.Rule] {
			only[rc.Rule] = true
		}
	}
	// Each side replays its own version of a rule: the dearer counts, as the
	// rules a backtest replays are of one side.
	cost := map[string]int{}
	for _, r := range slices.Concat(pr.gone, pr.came) {
		cost[r.Name] = max(cost[r.Name], source.RoomCost(r))
	}
	fits, spent, over := roomFits(cmp.After, only, cost, backtestRules-max(len(pr.gone), len(pr.came)))
	pr.roomSpent = spent
	if over > 0 {
		only = fits
	}
	picked, pairs := roomPicked(cmp.After, only)
	was := []verdict.IncidentResult{}
	for _, ir := range picked {
		if i := slices.IndexFunc(cmp.Before.Incidents, func(b verdict.IncidentResult) bool { return b.ID == ir.ID && b.Start.Equal(ir.Start) }); i >= 0 {
			was = append(was, cmp.Before.Incidents[i])
		}
	}
	rctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	now, doneNow, errNow := source.RoomsOf(rctx, s.withOthers(s.btPort.lane), []replay.Version{{Rules: pr.came}}, cmp.After, judged, s.cfg.Step, s.btPort.parallel,
		source.RoomOptions{Only: only, Incidents: picked, MaxFor: roomMostFor})
	prior, doneThen, errThen := source.RoomsOf(rctx, s.withOthers(s.btPort.lane), []replay.Version{{Rules: pr.gone}}, cmp.Before, judged, s.cfg.Step, s.btPort.parallel,
		source.RoomOptions{Only: only, Incidents: was, Pairs: pairs, MaxFor: roomMostFor})
	cmp.SetRooms(prior, now, !doneNow, !doneThen)
	cmp.SetRoomsOver(over)
	if err := errors.Join(errNow, errThen); err != nil && rctx.Err() == nil {
		s.log.Warn("backtest lane: looking at room in the catches", "err", err)
	}
}

// minSweepTime is the least time left that the rules a change tunes are
// swept in.
const minSweepTime = time.Minute

// backtestSweeps sweeps the numbers around the rules the change tunes
// (source.CompareSweeps) within half of left, the time the backtest has left
// after holding the change to the incidents and looking at room; with less
// than minSweepTime of it, none is swept and the comment says it was cut.
// The pairs of numbers and "for"s count toward the rules a backtest replays
// with those that differ: what the rules that differ leave of
// backtestRules is shared among the rules swept, each keeping the pairs
// nearest its change, so that a sweep learns of the history no more than a
// pull request that wrote those rules would.
func (s *Server) backtestSweeps(ctx context.Context, cmp *verdict.Comparison, pr *prepared, judged verdict.Options, left time.Duration) {
	s.readRecording(cmp, pr)
	// A searched rule isn't swept here: a sweep would search past what was
	// counted.
	gone, came := withoutSearched(pr.gone), withoutSearched(pr.came)
	tuned, more := verdict.Tunings(gone, came)
	if len(tuned) == 0 {
		cmp.SetSweeps(nil, 0, false)
		return
	}
	pairs := backtestRules - max(len(pr.gone), len(pr.came)) - pr.roomSpent
	budget := left / 2
	if pairs < 2 {
		// No room in the 50 rules a backtest replays: said as left out, not as
		// time that ran out.
		cmp.SetSweeps(nil, len(tuned)+more, false)
		return
	}
	if budget < minSweepTime {
		cmp.SetSweeps(nil, len(tuned)+more, true)
		return
	}
	rctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	if _, err := source.CompareSweeps(rctx, s.withOthers(s.btPort.lane), gone, came, cmp, judged, s.cfg.Step, pairs, pr.sweepGrid); err != nil && rctx.Err() == nil {
		s.log.Warn("backtest lane: sweeping the numbers around the change", "err", err)
	}
}

// readRecording sets what the comparison says of the recording rules that
// differ and the rules that read them, once.
func (s *Server) readRecording(cmp *verdict.Comparison, pr *prepared) {
	if pr.recordingRead {
		return
	}
	pr.recordingRead = true
	cmp.Recording, cmp.JudgedBy, cmp.ChangedOnly = slices.Clone(pr.recording), verdict.JudgedByServe, true
	cmp.ReadRecording(pr.reads)
}

// unreadByServe is, in a backtest's comment, why a rule whose query the
// history didn't answer couldn't be replayed: nothing of where the history
// is, nor what it said.
const unreadByServe = "query failed: the history couldn't be read by lapilli serve"

// scrubFor is what a reason a rule couldn't be replayed is said as in a
// backtest's comment: the request's own words as they are (a rule that
// doesn't parse), and every other in Lapilli's words alone, of a fixed few,
// as what the history answered may hold what it holds (a label's values,
// where it is).
func scrubFor(own map[string]bool) func(string) string {
	return func(why string) string {
		switch {
		case own[why]:
			return why
		case strings.HasPrefix(why, rules.TooWide):
			return strings.TrimSuffix(rules.TooWide, ": ")
		case strings.HasPrefix(why, rules.QueryFailed):
			return "query failed: the history refused it as written"
		}
		if strings.HasPrefix(why, rules.SearchLeftOut) {
			// A search's error quotes what Grafana answered.
			return rules.SearchLeftOut + "a search failed, or what it asked or was answered passed a bound"
		}
		return "it couldn't be replayed"
	}
}

// backtestResult is what a backtest came to, kept and given back to its
// job: the Markdown lapilli verdict --compare --changed-only --markdown
// writes, its summary line among it, judged by serve's record and saying
// so, and its JSON. What either says is the request's own (its rules'
// names, labels and severities, its expectations), numbers, the
// incidents' ids and titles, and Lapilli's words: no label of a series a
// rule read (an alert's labels), which a rule could make of whatever
// serve's access reads; no reason of the history's; nothing of serve's
// settings. Held to the incidents (fail_missed), it says which incidents
// the change leaves caught by no rule, as lapilli verdict --fail-missed
// does, the rules left alone judged by serve's record, and replayed where it
// can't settle them (holdPrepared, holdMissed).
func (s *Server) backtestResult(ctx context.Context, cmp *verdict.Comparison, pr *prepared, held *leftAloneHeld, o verdict.Options, titles bool) ([]byte, string) {
	// A copy: what the rules that read them were replayed through is set on
	// the comparison's, not on the request's.
	s.readRecording(cmp, pr)
	if len(pr.passedOver) > 0 {
		cmp.PassedOver = pr.passedOver
	}
	cmp.Summarize(true)
	// With nothing that differs, nothing is held, as lapilli verdict holds
	// nothing then: its summary says nothing changed.
	if pr.expect != nil && cmp.Before != nil && cmp.After != nil {
		// While people slept by the hours of the rule's team, where it has
		// its own, as serve's checks count it (docs/design/expectations.md).
		hours := func(string) *verdict.Hours { return o.Hours }
		if own, err := s.owners(ctx); err == nil {
			hours = own.schedules(o.Hours).of
		}
		// The scenarios a request names are the pull request's files,
		// which serve isn't sent and never reads, nor runs: each is said
		// as not run through serve, whatever --promtool serve has
		// (docs/design/expectations.md, step 4).
		cmp.Scenarios = verdict.NotThroughServe
		if err := cmp.ExpectBy(pr.expect, pr.before, hours); err != nil {
			return nil, "expect: " + clip(verdict.Clean(err.Error()), 600)
		}
	}
	if pr.failMissed || pr.incident != nil {
		s.holdMissed(cmp, held)
	}
	// The one incident asked about: how the change moves it, and, held to the
	// incidents, the only one the run fails on.
	if pr.incident != nil {
		// What the rules left alone did about it is on both sides of its
		// view, as serve judged them (holdPrepared), or said not known.
		alone := &verdict.IncidentAlone{}
		if cmp.Before != nil {
			if r, ok := cmp.Before.IncidentOf(pr.incident.ID, pr.incident.Start); ok {
				alone = held.aloneOf(r.Incident)
			}
		}
		switch {
		case cmp.Summary.NothingChanged || cmp.Before == nil || cmp.After == nil:
			cmp.SetIncidentUnchanged(pr.incident.ID)
		case !cmp.SetIncidentBy(pr.incident.ID, pr.incident.Start, pr.failMissed, alone):
			return nil, "the incident isn't among those judged over its hours: try again"
		default:
			onlyIncident(cmp, pr.incident.ID, pr.incident.Start)
			if !titles {
				cmp.IncidentChange.Incident.Title = ""
			}
			hideGraphPath(cmp.IncidentChange.Before.CaughtBy)
			hideGraphPath(cmp.IncidentChange.Before.FiredAfter)
			hideGraphPath(cmp.IncidentChange.After.CaughtBy)
			hideGraphPath(cmp.IncidentChange.After.FiredAfter)
		}
	}
	cmp.FailLittleRoom = pr.failRoom
	// After holdMissed: an incident is lost in a week as --fail-missed says
	// it is, as lapilli verdict cuts it.
	if pr.byWeek {
		cmp.ByWeeks()
	}
	verdict.ForComment(cmp, unreadByServe, scrubFor(pr.reasons), nil)
	// A room says what the rule says and whether a step caught the incident
	// again, no value the history answered (RoomsFromRuleOnly), as near
	// misses are left out: what a backtest learns of the history comes a bit
	// at a time, as a rule fires or doesn't.
	if cmp.RoomCounts != nil {
		cmp.RoomsFromRuleOnly()
	}
	cmp.Unreplayed = cmp.UnreplayedRules()
	if pr.intervals {
		cmp.WithIntervals()
	}
	severity := map[string]string{}
	for _, r := range slices.Concat(pr.gone, pr.came) {
		if v := rules.SeverityOf(r.Labels, s.cfg.Options.SeverityLabels); v != "" {
			severity[r.Name] = v
		}
	}
	for _, rep := range []*verdict.Report{cmp.Before, cmp.After} {
		if rep == nil {
			continue
		}
		for i := range rep.Firings {
			f := &rep.Firings[i]
			f.Labels = nil
			if v, ok := severity[f.Rule]; ok {
				f.Labels = map[string]string{"severity": v}
			}
		}
	}
	// Of the incidents, those caught differently, and those caught by no
	// rule after the change, by their ids: a title written in a tracker is
	// said only where the entry says so.
	// A catch through the service graph says so and not by which services,
	// which serve's graph says and the request must not read back.
	for _, rep := range []*verdict.Report{cmp.Before, cmp.After} {
		if rep == nil {
			continue
		}
		for i := range rep.Incidents {
			hideGraphPath(rep.Incidents[i].CaughtBy)
		}
	}
	for _, list := range [][]verdict.IncidentChange{cmp.Incidents, cmp.Missed, cmp.MissedByDependency} {
		for i := range list {
			if !titles {
				list[i].Title = ""
			}
			list[i].Signal = ""
			hideGraphPath(list[i].Before)
			hideGraphPath(list[i].After)
		}
	}
	// How far this deployment's backtests have held: counts, no names.
	cmp.TrackRecord = s.trackRecordShown(ctx)
	// How many incidents are about a swept rule is what a rule that never
	// fired could learn which incidents its labels match from.
	cmp.SweepNoAbout = true
	// Of one incident's hours, not where they end.
	cmp.NoEnd = pr.incident != nil
	var md bytes.Buffer
	if err := verdict.CompareMarkdown(&md, cmp, pr.loc); err != nil {
		return nil, "its comment couldn't be written"
	}
	// The Markdown is written from the rows as they were made: the JSON
	// carries of each room the parts that are new alone.
	keepNewRoomParts(cmp)
	js, err := reportForPullRequest(cmp)
	if err == nil && pr.incident != nil {
		js, err = withoutEnd(js)
	}
	if err != nil {
		return nil, "its report couldn't be written"
	}
	out, err := json.Marshal(map[string]any{"state": ledger.BacktestDone, "markdown": md.String(), "report": json.RawMessage(js)})
	if err == nil && len(out) > ledger.MaxBacktestResult {
		out, err = json.Marshal(map[string]any{"state": ledger.BacktestDone, "markdown": md.String(), "report": nil,
			"note": fmt.Sprintf("the report is past %d MiB, and is left out: the Markdown alone", ledger.MaxBacktestResult>>20)})
	}
	if err != nil || len(out) > ledger.MaxBacktestResult {
		return nil, "its result is past 1 MiB"
	}
	return out, ""
}

// onlyIncident leaves in the comparison the incident it is asked about alone:
// the hours it is replayed over reach before it and past it, where other
// incidents may be, whose ids and starts a request asked of one incident
// must not read back.
func onlyIncident(c *verdict.Comparison, id string, start time.Time) {
	one := func(in incident.Incident) bool { return in.ID == id && in.Start.Equal(start) }
	for _, rep := range []*verdict.Report{c.Before, c.After} {
		if rep != nil {
			rep.Incidents = slices.DeleteFunc(slices.Clone(rep.Incidents), func(r verdict.IncidentResult) bool { return !one(r.Incident) })
		}
	}
	c.Incidents = slices.DeleteFunc(slices.Clone(c.Incidents), func(ic verdict.IncidentChange) bool { return !one(ic.Incident) })
	if c.Summary != nil {
		c.Summary.Incidents, c.Summary.IncidentsChanged = len(c.Before.Incidents), len(c.Incidents)
	}
}

// withoutEnd is a report's JSON less where the hours of one incident end,
// the comparison's and each side's (to): when the incident ended, and a pad
// after.
func withoutEnd(js []byte) ([]byte, error) {
	var m map[string]any
	if err := json.Unmarshal(js, &m); err != nil {
		return nil, err
	}
	delete(m, "to")
	for _, side := range []string{"before", "after", "incident_change"} {
		if x, ok := m[side].(map[string]any); ok {
			delete(x, "to")
		}
	}
	return json.Marshal(m)
}

// keepNewRoomParts leaves in each row of rooms the parts that are little now
// and weren't before (verdict.CompareRoom's New), as the row says them:
// not every number and "for" of the rule, which a job has no use for.
func keepNewRoomParts(c *verdict.Comparison) {
	if len(c.Rooms) == 0 {
		return
	}
	rows := make([]verdict.CompareRoom, len(c.Rooms))
	for i, r := range c.Rooms {
		after, before := r.After, r.Before
		var keepAfter, keepBefore = map[int]bool{}, map[int]bool{}
		for _, p := range r.New {
			keepAfter[p.Part] = true
			if p.Was >= 0 {
				keepBefore[p.Was] = true
			}
		}
		after = onlyRoomParts(after, keepAfter)
		if before != nil {
			b := onlyRoomParts(*before, keepBefore)
			before = &b
		}
		r.After, r.Before = after, before
		rows[i] = r
	}
	c.Rooms = rows
}

// onlyRoomParts is a room with the parts of keep alone: a part is a number,
// in the order the room has them, then the "for".
func onlyRoomParts(rm verdict.Room, keep map[int]bool) verdict.Room {
	var nums []verdict.RoomNumber
	for i, n := range rm.ByNumber {
		if keep[i] {
			nums = append(nums, n)
		}
	}
	if !keep[len(rm.ByNumber)] {
		rm.ByFor = nil
	}
	rm.ByNumber = nums
	return rm
}

// keepKeys leaves in x, an object, the keys of names alone: what is kept of
// a report is listed, so that a field added later is not given out by being
// there.
func keepKeys(x any, names ...string) {
	if o, ok := x.(map[string]any); ok {
		for k := range o {
			if !slices.Contains(names, k) {
				delete(o, k)
			}
		}
	}
}

// hideGraphPath leaves a catch made through the service graph saying that it
// was, with no service on the way.
func hideGraphPath(cs []verdict.Catch) {
	for i := range cs {
		if len(cs[i].Dependency) > 0 {
			cs[i].Dependency = []string{verdict.ThroughGraph}
		}
	}
}

// reportForPullRequest is a comparison's JSON as verdict.JSON writes it,
// less what a job has no use for and serve's record or settings would say:
// each side's firings (the counts stay) and incidents (the comparison's
// own, caught differently, and those caught by no rule after the change,
// stay, each its id, start and catches, and its title where
// CompareMarkdown said it), the thresholds and hours it was judged by, the
// impact signals, and what only lapilli verdict works out.
func reportForPullRequest(c *verdict.Comparison) ([]byte, error) {
	var b bytes.Buffer
	if err := verdict.JSON(&b, c); err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(b.Bytes(), &m); err != nil {
		return nil, err
	}
	for _, side := range []string{"before", "after"} {
		if rep, ok := m[side].(map[string]any); ok {
			for _, k := range []string{"firings", "incidents", "settings", "noisy_at", "hours", "impact_short", "near_misses", "near_misses_cut",
				"unrecorded", "suggestions", "keep_firing_for_suggestions", "extras", "rules_changed"} {
				delete(rep, k)
			}
		}
	}
	keepRuleResults(m)
	// The one incident asked about: its id, its title where the entry says
	// so, its start, and each side's catches by rule, delay and marks.
	if ic, ok := m["incident_change"].(map[string]any); ok {
		// Not where its hours end (to), which says when it ended; its start
		// is there, and the verdict needs no more.
		keepKeys(ic, "incident", "from", "before", "after", "change", "sooner_ns", "left_alone", "serve_caught")
		keepKeys(ic["incident"], "id", "title", "start")
		if in, ok := ic["incident"].(map[string]any); ok && in["title"] == "" {
			delete(in, "title")
		}
		for _, side := range []string{"before", "after"} {
			keepKeys(ic[side], "caught_by", "fired_after", "not_known")
			sd, _ := ic[side].(map[string]any)
			for _, list := range []string{"caught_by", "fired_after"} {
				cs, _ := sd[list].([]any)
				for _, c := range cs {
					keepKeys(c, "rule", "delay_ns", "noisy", "linked", "loose", "lacked", "dependency")
				}
			}
		}
	}
	// A sweep's row is counts of firings, whether each incident was caught
	// and how soon, and the round numbers and "for"s of the rule: what is
	// kept of it is listed, so that a field added later is not given out by
	// being there.
	if sweeps, ok := m["sweeps"].([]any); ok {
		keep := func(x any, names ...string) {
			if o, ok := x.(map[string]any); ok {
				for k := range o {
					if !slices.Contains(names, k) {
						delete(o, k)
					}
				}
			}
		}
		for _, x := range sweeps {
			keep(x, "rule", "from", "to", "check_from", "number_swept", "why_not", "op", "grid", "numbers", "numbers_more", "held", "held_more", "replays", "grid_replays", "rows", "left_out", "keep_firing_for", "keep_firing_for_why_not")
			sw, _ := x.(map[string]any)
			// What a condition with several numbers compares, and what it
			// holds, are the rule's own, as its numbers are.
			nums, _ := sw["numbers"].([]any)
			for _, y := range nums {
				keep(y, "of", "op", "value", "bound", "place", "why_not")
			}
			held, _ := sw["held"].([]any)
			for _, y := range held {
				keep(y, "of", "why")
			}
			rows, _ := sw["rows"].([]any)
			// The keep_firing_fors are rows too, the keep in nanoseconds.
			keeps, _ := sw["keep_firing_for"].([]any)
			rows = append(rows[:len(rows):len(rows)], keeps...)
			for _, y := range rows {
				keep(y, "number", "moves", "changed", "for_ns", "keep_firing_for_ns", "now", "before", "on_front", "chosen", "checked", "checked_vs_now")
				row, _ := y.(map[string]any)
				changed, _ := row["changed"].([]any)
				for _, z := range changed {
					keep(z, "number", "value")
				}
				for _, part := range []string{"chosen", "checked"} {
					keep(row[part], "firings", "black", "no_record", "caught", "delay_ns")
				}
			}
		}
	}
	// A room's values the history gave stay out of the JSON too, as the
	// Markdown leaves them.
	if rooms, ok := m["rooms"].([]any); ok {
		for _, x := range rooms {
			row, _ := x.(map[string]any)
			for _, side := range []string{"before", "after"} {
				r, _ := row[side].(map[string]any)
				if f, ok := r["by_for"].(map[string]any); ok {
					delete(f, "longest_ns")
					delete(f, "held_ns")
					delete(f, "from_ns")
				}
				nums, _ := r["by_number"].([]any)
				for _, y := range nums {
					// What is kept of a number is the rule's own (its
					// operator, bound, expression, whether it is on the
					// right of unless, the stricter one tried and whether a
					// replay still caught it, and that its values weren't
					// read): never what the history's values reached or
					// the most they allowed.
					if n, ok := y.(map[string]any); ok {
						for k := range n {
							switch k {
							case "op", "bound", "of", "unless", "next", "next_caught", "replayed":
							default:
								delete(n, k)
							}
						}
					}
				}
			}
		}
	}
	// What is kept of an incident is listed, so that a field added later is
	// not given out by being there: its id, start, title (blank unless the
	// entry says titles) and each catch's rule, delay and marks.
	for _, list := range []string{"incidents", "missed", "missed_by_dependency"} {
		incs, _ := m[list].([]any)
		for _, x := range incs {
			in, ok := x.(map[string]any)
			if !ok {
				continue
			}
			for k := range in {
				switch k {
				case "id", "title", "start", "before", "after":
				default:
					delete(in, k)
				}
			}
			if in["title"] == "" {
				delete(in, "title")
			}
			for _, side := range []string{"before", "after"} {
				catches, _ := in[side].([]any)
				for _, y := range catches {
					if c, ok := y.(map[string]any); ok {
						for k := range c {
							switch k {
							case "rule", "delay_ns", "noisy", "linked", "loose", "lacked", "dependency":
							default:
								delete(c, k)
							}
						}
					}
				}
			}
		}
	}
	return json.Marshal(m)
}

// keepRuleResults leaves of each rule's result in a report (m, the report's
// JSON) what is listed, so that a field added later is not given out by
// being there: its counts, whether it was replayed and why not (Lapilli's
// words or the scrubbed ones), and how its Grafana evaluation erred; not its
// team, nor where its firings were recorded from, which serve's settings
// made.
func keepRuleResults(m map[string]any) {
	keep := func(x any) {
		keepKeys(x, "rule", "group", "severity", "firings", "white", "black", "white_by_dependency", "refired", "late", "replayed",
			"noisy", "unjudged", "no_record", "unsupported", "unseen", "for_outlasts", "grafana_errors", "incidents", "first",
			"alone", "spare", "off_hours", "off_hours_black", "asleep", "asleep_black", "precision_interval", "episodes",
			"unrelated", "action_yes", "action_no", "not_judged", "judged_by_nothing")
	}
	for _, side := range []string{"before", "after"} {
		rep, _ := m[side].(map[string]any)
		rs, _ := rep["rules"].([]any)
		for _, x := range rs {
			keep(x)
		}
	}
	changed, _ := m["rules"].([]any)
	for _, x := range changed {
		if rc, ok := x.(map[string]any); ok {
			keep(rc["before"])
			keep(rc["after"])
		}
	}
}

// endBacktest keeps how a backtest ended, logs its one line, and counts
// it.
func (s *Server) endBacktest(ctx context.Context, b ledger.Backtest, state, why string, made int, result []byte, start time.Time) {
	if err := s.l.EndBacktest(ctx, b.ID, state, why, made, result, s.now()); err != nil {
		if ctx.Err() == nil && !errors.Is(err, ledger.ErrNotLeading) {
			s.log.Error("backtest lane: keeping a backtest's end", "id", b.ID, "err", err)
		}
		return
	}
	s.backtestEnded(b.Trust, state)
	s.backtestLog(b, state, made, s.now().Sub(start))
}

// backtestResults are how a backtest ends, or is refused, as /metrics
// counts them.
var backtestResults = []string{ledger.BacktestDone, ledger.BacktestFailed, ledger.BacktestCancelled, ledger.BacktestSuperseded, "refused"}

// backtestMetrics writes the backtests ended since start, by entry and
// how, and those waiting now, by entry: never a repository, a branch or a
// rule.
func (s *Server) backtestMetrics(ctx context.Context, w io.Writer) {
	p := s.btPort
	if p == nil {
		return
	}
	p.mu.Lock()
	ended := maps.Clone(p.ended)
	p.mu.Unlock()
	fmt.Fprint(w, "# HELP lapilli_serve_backtests_total Pull request backtests since lapilli serve started, by entry of --backtest-trust and how they ended: done, failed, cancelled, superseded, or refused before they were queued.\n# TYPE lapilli_serve_backtests_total counter\n")
	for _, t := range p.trust {
		for _, how := range backtestResults {
			fmt.Fprintf(w, "lapilli_serve_backtests_total{trust=%q,result=%q} %d\n", t.Name, how, ended[[2]string{t.Name, how}])
		}
	}
	waiting, err := s.l.BacktestsWaiting(ctx)
	if err != nil {
		return
	}
	fmt.Fprint(w, "# HELP lapilli_serve_backtests_waiting Pull request backtests waiting, by entry of --backtest-trust.\n# TYPE lapilli_serve_backtests_waiting gauge\n")
	for _, t := range p.trust {
		fmt.Fprintf(w, "lapilli_serve_backtests_waiting{trust=%q} %d\n", t.Name, waiting[t.Name])
	}
}

// discoverIssuers asks each issuer --backtest-trust names for its keys at
// start, so that one set up wrong is in the log at once.
func (s *Server) discoverIssuers(ctx context.Context) {
	done := map[string]bool{}
	for _, t := range s.btPort.trust {
		if t.ci == nil || done[t.Issuer+"\x00"+t.JWKSURL] {
			continue
		}
		done[t.Issuer+"\x00"+t.JWKSURL] = true
		if err := t.ci.Discover(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("backtest port: an issuer --backtest-trust names couldn't be read", "trust", t.Name, "err", err)
		}
	}
}

// backtestServer is the backtest port's server, as the other ports' are.
func (s *Server) backtestServer(ctx context.Context) *http.Server {
	return &http.Server{Handler: s.BacktestHandler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: time.Minute, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 16 << 10, ErrorLog: s.httpLog(),
		BaseContext: func(net.Listener) context.Context { return ctx }}
}

// httpLog is what each http.Server writes net/http's own errors to: serve's
// log, as warnings, in whatever format the log has.
func (s *Server) httpLog() *log.Logger {
	return slog.NewLogLogger(s.log.Handler(), slog.LevelWarn)
}
