package serve

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/source"
	"lapilli.dev/internal/verdict"
)

// One incident, backtested with the rules in effect now (docs/design/
// servequestions.md, "One incident, on its page"): what `lapilli verdict
// --incident` answers, on the incident's page and to an agent, over the
// incident's own hours and not kept.

// incidentChange is a change to one rule an agent asks an incident to be
// backtested with: its expression, its "for", or both.
type incidentChange struct {
	Rule string
	Expr string
	For  *time.Duration
}

// incidentBacktest is an incident replayed against the rules in effect
// now (View), or, with a change to one rule, before and after it
// (Change); Unchanged says the change touches nothing that decides when a
// rule fires, so nothing was replayed. Unreplayed are the rules that
// couldn't be replayed, each with why.
type incidentBacktest struct {
	View       *verdict.IncidentView
	Change     *verdict.IncidentCompareView
	Unchanged  *verdict.IncidentUnchangedView
	Unreplayed []string
	// unreplayed are those rules, named as the ledger names them, and why
	// each, for the page.
	unreplayed []unreplayedLine
	// Searched says, with --grafana-searches, what of the Grafana rules on
	// Elasticsearch and OpenSearch was searched; nil when nothing to say.
	Searched *incidentSearched
	// end is how long after its start the incident ended, as it was
	// replayed (an hour for one with no end written down).
	end time.Duration
}

// incidentRefusal says why an incident can't be backtested, as a refusal
// a person can read; nil when it can. The error is for what couldn't be
// read.
func (s *Server) incidentRefusal(ctx context.Context, in ledger.Incident) (refusal, err error) {
	if !s.replaying() {
		return bad("this lapilli serve replays no rules of its own, so there are none to backtest an incident with"), nil
	}
	if !in.Counts {
		return bad("an incident that isn't judged against can't be backtested"), nil
	}
	if in.Candidate {
		// An impact window not yet confirmed: judged as a window of the
		// signal, not as an incident written down, so the replay has no
		// incident of its own to say of.
		return bad("an impact window not yet confirmed can't be backtested: confirm it as a real outage first"), nil
	}
	began, err := s.l.RunsFrom(ctx)
	if err != nil {
		return nil, err
	}
	if began.IsZero() || in.Start.Before(began) {
		return bad("this incident started before the runs began: no replay of the rules covers its hours"), nil
	}
	if until := s.now().Add(-s.cfg.Settle).Truncate(s.cfg.Step); !in.Start.Before(until) {
		return bad("this incident is too recent to backtest: its hours aren't settled yet"), nil
	}
	if o, err := s.options(ctx); err != nil {
		return nil, err
	} else if in.EndOr(o.UnknownLen).Sub(in.Start) > compareDays*24*time.Hour {
		return bad("this incident lasted over %d days: too long to replay every rule over here", compareDays), nil
	}
	return nil, nil
}

// mayBacktestIncident reports whether the reader may backtest an incident:
// an editor, or an editor of a team that owns it, as one may write a task
// about it (incidentPage's MayPropose). It writes nothing, and so no
// team's rows.
func (s *Server) mayBacktestIncident(r *http.Request, o *owners, in ledger.Incident) bool {
	if s.cfg.ReadOnly {
		return false
	}
	if s.role(r) >= editor {
		return true
	}
	for _, id := range s.editsTeams(r) {
		if t, ok := o.byID[id]; ok && o.ownsIncident(t, in) {
			return true
		}
	}
	return false
}

// backtestIncident replays the rules in effect over the hours of the
// incident with this id and judges it, as `lapilli verdict --incident`
// does: from its start, each rule looking back by its own "for", to its
// end and a pad after (verdict.IncidentPad), and no later than now less
// --settle, against the ledger's incidents, record and people's verdicts
// over those hours. With change, the rule in effect it names is replayed as
// it is and as changed, every other rule alongside, and the answer says how
// the change moves the incident. One comparison runs at a time: it is
// refused, to be asked again, while another does.
func (s *Server) backtestIncident(ctx context.Context, id string, change *incidentChange) (*incidentBacktest, error) {
	in, err := s.l.IncidentByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if no, err := s.incidentRefusal(ctx, in); err != nil {
		return nil, err
	} else if no != nil {
		return nil, no
	}
	if !s.comparing.TryLock() {
		return nil, bad(comparingBusy)
	}
	defer s.comparing.Unlock()
	latest, ok, err := s.l.Latest(ctx)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, bad("the rules haven't been read yet: try again in a minute")
	}
	current, err := s.parse(ctx, latest)
	if err != nil {
		return nil, err
	}
	after := current
	if change != nil {
		if after, err = changedRule(current, *change); err != nil {
			return nil, err
		}
	}
	if change != nil {
		return s.incidentChanged(ctx, in, current, after)
	}
	// The period, as the command line's: it starts early enough for the
	// longest lead, and ends once the rules that fire late would have.
	o, err := s.options(ctx)
	if err != nil {
		return nil, err
	}
	step := s.cfg.Step
	from, to := s.incidentHours(in, o, current, after)
	within := min(s.cfg.Timeout, compareTime)
	out := &incidentBacktest{Unreplayed: []string{}, end: in.EndOr(o.UnknownLen).Sub(in.Start)}
	// Searched first, under its own time, which takes none from the rest.
	searchTime := within / 2
	if c := s.cfg.Searches; c != nil && c.Time > 0 {
		searchTime = min(c.Time, s.cfg.Timeout)
	}
	found := s.searchIncident(ctx, s.searchOrder(ctx, current, in.Incident, o), from, to, searchTime)
	out.Searched = found.said
	rctx, cancel := context.WithTimeout(s.askedFor(ctx), within)
	defer cancel()
	ran, fired := replay.RunEach(rctx, s.withOthers(s.h), [][]replay.Version{{{Rules: current}}}, from, to, step, s.cfg.Parallel)
	found.into(ran[0], &fired[0])
	plain, o, err := s.judgedAgainst(ctx, from, to, o)
	if err != nil {
		return nil, err
	}
	rep := verdict.Judge(ran[0], fired[0], plain, o)
	// Only this incident's near misses are looked for: the others of the
	// hours are judged but not shown.
	only := *rep
	only.Incidents = nil
	for _, x := range rep.Incidents {
		if x.ID == in.ID && x.Start.Equal(in.Start) {
			only.Incidents = append(only.Incidents, x)
		}
	}
	quiet, err := s.l.Windows(ctx, from, to)
	if err != nil {
		return nil, err
	}
	rep.NearMisses = s.incidentNearMisses(rctx, current, found, &only, plain, o, ledger.Excusing(quiet, from, to))
	// And, when it was caught, how much room each rule that caught it had.
	if !s.cfg.NoRooms {
		var roomDone bool
		rep.Rooms, roomDone, _ = source.Rooms(rctx, s.withOthers(s.h), []replay.Version{{Rules: withoutNewRelic(current)}}, &only, o, step, s.cfg.Parallel)
		rep.RoomsCut = !roomDone
	}
	v, ok := verdict.ViewIncident(rep, in.ID, in.Start)
	if !ok {
		return nil, errors.New("the incident isn't among those judged over its hours: try again")
	}
	out.View = v
	out.Unreplayed, out.unreplayed = unreplayedRules(rep)
	return out, nil
}

// incidentHours is the period of one incident's backtest, as the command
// line's: from its start less the longest lead and an hour, to its end and
// an hour or what the rules that fire late need (verdict.IncidentPad), and no
// later than now less --settle.
func (s *Server) incidentHours(in ledger.Incident, o verdict.Options, sets ...[]rules.Rule) (time.Time, time.Time) {
	step := s.cfg.Step
	until := s.now().Add(-s.cfg.Settle).Truncate(step).UTC()
	from := in.Start.Add(-o.MaxLead() - time.Hour).Truncate(step)
	return from, verdict.IncidentTo(in.EndOr(o.UnknownLen), verdict.IncidentPad(step, sets...), step, until)
}

// incidentChanged is the incident's backtest with the rules in effect
// (current) and with after, which the change makes of them, every rule
// replayed on both sides: another may catch the incident either way. The
// caller holds s.comparing.
func (s *Server) incidentChanged(ctx context.Context, in ledger.Incident, current, after []rules.Rule) (*incidentBacktest, error) {
	o, err := s.options(ctx)
	if err != nil {
		return nil, err
	}
	from, to := s.incidentHours(in, o, current, after)
	out := &incidentBacktest{Unreplayed: []string{}, end: in.EndOr(o.UnknownLen).Sub(in.Start)}
	_, gone, came := source.Split(current, after)
	if len(gone)+len(came) == 0 {
		out.Unchanged = verdict.ViewIncidentUnchanged(in.Incident)
		return out, nil
	}
	cmp, err := s.replayCompared(ctx, s.h, s.cfg.Parallel, current, after, 0, from, to, min(s.cfg.Timeout, compareTime), o)
	if err != nil {
		return nil, err
	}
	v, ok := verdict.ViewIncidentChange(cmp, in.ID, in.Start)
	if !ok {
		return nil, errors.New("the incident isn't among those judged over its hours: try again")
	}
	out.Change = v
	out.Unreplayed, out.unreplayed = unreplayedRules(cmp.After)
	return out, nil
}

// changedRule is the rules in effect with the rule the change names
// changed: a Prometheus rule that can be replayed, its expression and "for"
// as given.
func changedRule(current []rules.Rule, c incidentChange) ([]rules.Rule, error) {
	i := slices.IndexFunc(current, func(r rules.Rule) bool { return r.Name == c.Rule })
	if i < 0 {
		return nil, fmt.Errorf("no rule in effect is called %q", c.Rule)
	}
	r := current[i]
	switch {
	case r.Monitor != nil:
		return nil, errors.New(notYetDatadogChange)
	case r.Graph != nil:
		return nil, fmt.Errorf("%s is a Grafana rule: only Prometheus rules are changed here", r.Name)
	case r.Unsupported != "":
		return nil, fmt.Errorf("%s can't be replayed: %s", r.Name, r.Unsupported)
	case c.Expr == "" && c.For == nil:
		return nil, errors.New("give the change: expr, for, or both")
	}
	if c.Expr != "" {
		r.Expr = c.Expr
	}
	if c.For != nil {
		switch d := *c.For; {
		case d < 0:
			return nil, fmt.Errorf("%s: a duration is negative", r.Name)
		case d > compareFor:
			return nil, fmt.Errorf("%s: for is %s at most here", r.Name, verdict.Duration(compareFor))
		}
		r.For = *c.For
	}
	out := slices.Clone(current)
	out[i] = r
	return out, nil
}

// unreplayedRules are the rules of a report that couldn't be replayed, each
// with why, as a person reads them, and their names: a rule judged from its
// history, or one that can't fire, isn't one.
func unreplayedRules(rep *verdict.Report) (said []string, lines []unreplayedLine) {
	said = []string{}
	for _, rr := range rep.Rules {
		if rr.Unsupported != "" && !rr.ByHistory() && !rules.CantFire(rr.Unsupported) {
			said = append(said, verdict.Clean(rr.Rule)+" ("+verdict.Clean(clip(rr.Unsupported, 120))+")")
			// Longer: a reason cut short isn't known, and not translated.
			lines = append(lines, unreplayedLine{rr.Rule, verdict.Clean(clip(rr.Unsupported, 500))})
		}
	}
	return said, lines
}

// unreplayedLine is a rule that couldn't be replayed, and why, as the page
// says it in its language.
type unreplayedLine struct{ Rule, Why string }

// incidentNow is what the incident's page says of a backtest: the rules in
// effect now beside the rules as they caught it then, from the ledger.
type incidentNow struct {
	View     *verdict.IncidentView
	From, To time.Time
	Then     *verdict.Catch // the first catch then; nil when none
	Now      *verdict.Catch // the first catch now; nil when none
	State    string         // same, sooner, later, lost, gained, missed or notknown
	// ThenUnknown says the rule that caught it then couldn't be replayed:
	// notknown, whatever the rules replayed now do.
	ThenUnknown bool
	By          string // how much sooner or later, as a duration
	Unreplayed  []unreplayedLine
	// Searched is incidentBacktest.Searched.
	Searched *incidentSearched
	Near     []nearLine
	// Rooms are how far each rule that catches it now could change and
	// still catch it, Barely that every one that isn't noisy has little.
	Rooms  []roomLine
	Barely bool
	// RoomsCut says the room of a catch wasn't worked out in time.
	RoomsCut bool
	// Afters are the rules that fired only once it was over, each by how
	// long after its end.
	Afters []afterLine
	// Err is why it couldn't be done, as a person asked again may read it.
	Err string
}

// Incident-now states, as the page says them.
const (
	nowSame     = "same"
	nowSooner   = "sooner"
	nowLater    = "later"
	nowLost     = "lost"
	nowGained   = "gained"
	nowMissed   = "missed"
	nowNotKnown = "notknown"
)

// incidentNowOf sets what the backtest says of the incident beside what the
// ledger kept of how it was caught then.
func incidentNowOf(lg string, in ledger.Incident, b *incidentBacktest) *incidentNow {
	v := b.View
	n := &incidentNow{View: v, From: v.From, To: v.To, Searched: b.Searched}
	for _, x := range b.unreplayed {
		n.Unreplayed = append(n.Unreplayed, unreplayedLine{verdict.Clean(x.Rule), x.Why})
	}
	if len(in.CaughtBy) > 0 {
		c := in.CaughtBy[0]
		n.Then = &c
	}
	if len(v.CaughtBy) > 0 {
		c := v.CaughtBy[0]
		n.Now = &c
	}
	// The rule that caught it then, not replayed now: it may catch it as
	// soon as it did, so the rules now can't be said to catch it later, as
	// soon, or not at all; sooner they can.
	thenUnknown := n.Then != nil && slices.ContainsFunc(b.unreplayed, func(x unreplayedLine) bool { return x.Rule == n.Then.Rule })
	n.ThenUnknown = thenUnknown
	switch {
	case n.Then != nil && n.Now != nil:
		switch d := (n.Then.Delay - n.Now.Delay).Round(time.Second); {
		case d > 0:
			n.State, n.By = nowSooner, verdict.Duration(d)
		case thenUnknown:
			n.State = nowNotKnown
		case d < 0:
			n.State, n.By = nowLater, verdict.Duration(-d)
		default:
			n.State = nowSame
		}
	case n.Now != nil:
		n.State = nowGained
	case v.NotKnown, thenUnknown:
		// A rule that couldn't be replayed may catch it, so it isn't said
		// to be lost, nor missed.
		n.State = nowNotKnown
	case n.Then != nil:
		n.State = nowLost
	default:
		n.State = nowMissed
	}
	for _, c := range v.FiredAfter {
		n.Afters = append(n.Afters, afterLine{Rule: c.Rule, After: verdict.Delay(c.Delay - b.end)})
	}
	for _, nm := range v.NearMisses {
		n.Near = append(n.Near, nearText(lg, nm.NearMiss))
	}
	for _, rm := range v.Rooms {
		n.Rooms = append(n.Rooms, roomTexts(lg, rm)...)
	}
	n.Barely, n.RoomsCut = v.Barely, v.RoomsCut && len(v.CaughtBy) > 0
	return n
}

// roomLine is how far one thing about a rule that catches an incident
// could change, as a person reads it: its "for", or one of its numbers.
type roomLine struct {
	Rule, Text string
	// Little says a change Lapilli itself would try would lose the catch.
	Little bool
}

// roomTexts are the lines of a rule's room: each number looked at, then its
// "for".
func roomTexts(l string, rm verdict.Room) []roomLine {
	var out []roomLine
	for _, n := range rm.ByNumber {
		// The expression compared is a rule's own text, a bidi override
		// among it: shown, not acted on.
		n.Of = verdict.Clean(n.Of)
		if n.Replayed {
			// Its values weren't read: only whether the step tried still caught it.
			text := tr(l, `its condition %s, as %s, would have missed it`, n.Compared(), n.NextCompared())
			if n.NextCaught {
				text = tr(l, `its condition %s, as %s, still caught it`, n.Compared(), n.NextCompared())
			}
			out = append(out, roomLine{Rule: rm.Rule, Little: n.Little(), Text: text})
			continue
		}
		line := roomLine{Rule: rm.Rule, Little: n.Little(),
			Text: tr(l, `its condition %s could have been %s at most and still caught it (its value reached %s)`, n.Compared(), n.MostCompared(), verdict.Number(n.Reached))}
		if n.NextMissed() {
			line.Text = tr(l, `its condition %s could have been %s at most and still caught it, but %s missed it (its value reached %s)`, n.Compared(), n.MostCompared(), verdict.Number(n.Next), verdict.Number(n.Reached))
		}
		if n.None() {
			line.Text = tr(l, `its condition %s could not have been stricter and still caught it (its value reached %s)`, n.Compared(), verdict.Number(n.Reached))
		}
		out = append(out, line)
	}
	if f := rm.ByFor; f != nil {
		line := roomLine{Rule: rm.Rule, Little: f.Little(rm.For),
			Text: tr(l, `its "for" of %s could have been %s at most and still caught it`, verdict.Duration(rm.For), verdict.Duration(f.Longest))}
		if f.NextMissed(rm.For) {
			line.Text = tr(l, `its "for" of %s could have been %s at most and still caught it, but %s missed it`, verdict.Duration(rm.For), verdict.Duration(f.Longest), verdict.Duration(f.Next))
		}
		if f.None(rm.For) {
			line.Text = tr(l, `its "for" of %s could not have been longer and still caught it`, verdict.Duration(rm.For))
		}
		out = append(out, line)
	}
	return out
}

// incidentBacktestKey is a backtest of the incident a page is asked to
// show: in the context of the request that renders the page.
type incidentBacktestKey struct{}

// postIncidentBacktest is "Backtest it with the rules in effect now" on an
// incident's page: an editor's, or a team's editor's of an incident their
// team owns. The answer is the incident's page, with the backtest under its
// catches, in the response and kept nowhere.
func (s *Server) postIncidentBacktest(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	id := r.PathValue("id")
	in, err := s.l.IncidentByID(r.Context(), id)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	o, err := s.owners(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	if !s.mayBacktestIncident(r, o, in) {
		// A team's editor of another team's incident is told whose it is to
		// change, not what an editor of every team may.
		if len(s.editsTeams(r)) > 0 {
			s.oops(w, r, ledger.ErrNotYourTeam)
			return
		}
		s.oops(w, r, s.forbidden(editor))
		return
	}
	got := &incidentNow{}
	var b *incidentBacktest
	done, err := s.mayReplay(r.Context(), s.user(r), false)
	if err == nil {
		if c := s.cfg.Searches; c != nil && c.Time > 0 {
			// A longer search leaves little of the server's WriteTimeout
			// after a wait for the turn: counted again from here.
			http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Minute))
		}
		b, err = s.backtestIncident(r.Context(), id, nil)
		done()
		s.refundBusy(s.user(r), false, err)
	}
	switch {
	case err == nil:
		got = incidentNowOf(lang(r), in, b)
	case formError(err):
		// Said on the page, to be asked again: a refusal of the request, not of the reader.
		got.Err = sentence(message(lang(r), err))
	default:
		s.oops(w, r, err)
		return
	}
	gr := r.Clone(context.WithValue(r.Context(), incidentBacktestKey{}, got))
	u := &url.URL{Path: "/incidents/" + id, RawPath: "/incidents/" + url.PathEscape(id), RawQuery: r.URL.RawQuery}
	gr.Method, gr.URL, gr.RequestURI = http.MethodGet, u, u.RequestURI()
	gr.Form, gr.PostForm, gr.Body = nil, nil, http.NoBody
	gr.SetPathValue("id", id)
	tn, err := s.renderTurn(gr.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	defer tn.give()
	gr = gr.WithContext(context.WithValue(gr.Context(), turnKey{}, tn))
	gr, vr := s.withContext(gr, "incident")
	v, err := s.incidentPage(vr)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, gr, "incident", v)
}

type incidentAskedIn struct {
	ID   string `json:"id" jsonschema:"the incident's id, as incidents gives it"`
	Rule string `json:"rule,omitempty" jsonschema:"with expr or for, the rule in effect to change, by its name as rules gives it"`
	Expr string `json:"expr,omitempty" jsonschema:"the rule's expression as changed, a PromQL expression: copy it from rule's definition and change it"`
	For  string `json:"for,omitempty" jsonschema:"the rule's for as changed, such as 15m; 0s for none"`
}

type incidentAskedOut struct {
	View       *verdict.IncidentView          `json:"view,omitempty" jsonschema:"with no change given: the rules in effect now, over the incident's hours"`
	Change     *verdict.IncidentCompareView   `json:"change,omitempty" jsonschema:"with a change given: the incident as the rules are and as changed, and how the change moves it"`
	Unchanged  *verdict.IncidentUnchangedView `json:"unchanged,omitempty" jsonschema:"the change touches nothing that decides when a rule fires: nothing was replayed"`
	Unreplayed []string                       `json:"not_replayed" jsonschema:"rules that couldn't be replayed, each with why: one of them may catch the incident"`
	Then       *verdict.Catch                 `json:"caught_then,omitempty" jsonschema:"the first rule that caught it as the rules stood then, and how soon, from the ledger"`
	Searched   *incidentSearched              `json:"searched,omitempty" jsonschema:"Grafana rules on Elasticsearch and OpenSearch: how many were searched, and how many weren't, for the caps"`
}

// toolIncident is an agent backtesting one incident, with the rules in
// effect or with a change to one of them, as compare is asked: kept
// nowhere, and one comparison at a time.
func (s *Server) toolIncident(ctx context.Context, _ *mcp.CallToolRequest, in incidentAskedIn) (*mcp.CallToolResult, incidentAskedOut, error) {
	out := incidentAskedOut{Unreplayed: []string{}}
	if strings.TrimSpace(in.ID) == "" {
		return nil, out, errors.New("give the incident's id")
	}
	if s.cfg.Alerts {
		return nil, out, errors.New("this lapilli serve judges the ALERTS series, not rules: there are no rules to replay")
	}
	var change *incidentChange
	if in.Rule != "" || in.Expr != "" || in.For != "" {
		if in.Rule == "" {
			return nil, out, errors.New("give the rule to change, by its name")
		}
		change = &incidentChange{Rule: in.Rule, Expr: in.Expr}
		if in.For != "" {
			d, err := ParseDuration(in.For)
			if err != nil {
				return nil, out, fmt.Errorf("for %q: %w", in.For, err)
			}
			change.For = &d
		}
	}
	rec, err := s.l.IncidentByID(ctx, in.ID)
	if err != nil {
		return nil, out, err
	}
	by, _ := actsFor(ctx)
	done, err := s.mayReplay(ctx, by, true)
	if err != nil {
		return nil, out, err
	}
	defer done()
	b, err := s.backtestIncident(ctx, in.ID, change)
	if err != nil {
		s.refundBusy(by, true, err)
		return nil, out, err
	}
	out.View, out.Change, out.Unchanged, out.Unreplayed, out.Searched = b.View, b.Change, b.Unchanged, b.Unreplayed, b.Searched
	if len(rec.CaughtBy) > 0 {
		c := rec.CaughtBy[0]
		out.Then = &c
	}
	return nil, out, nil
}
