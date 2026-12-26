package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// An applied change checked against the incidents since (docs/design/
// rollback.md, step 2): for checkWeeks after it took effect, an incident
// the rule as it was would have caught and the rule as changed missed is
// said on the change's page, beside its undo. The check writes no rule and
// proposes nothing: the undo approved in advance is takeback.go's.

const (
	// checkFor is how long after a change took effect an incident may start
	// and be checked, and checkLate how much longer one is looked for, so
	// that one written down late is seen.
	checkFor  = 28 * 24 * time.Hour
	checkLate = 7 * 24 * time.Hour
	// checkARound is how many incidents are replayed in a round at most.
	checkARound = 3
	// checkRetry is the wait before a check that failed is tried again,
	// doubled each time up to checkRetryMost.
	checkRetry     = time.Hour
	checkRetryMost = 24 * time.Hour
	// What a change's record is bounded by: its incidents, the other rules
	// named for one, and why one couldn't be checked.
	checkIncidentsMost = 100
	checkOthersMost    = 5
	checkReasonMost    = 200
	// checkVersionsMost is how many versions of the rules are read, the
	// latest first, for the rule as it was.
	checkVersionsMost = 100
	// checkProposalsMost is how many applied proposals are looked at, the
	// latest first.
	checkProposalsMost = 500
)

// What a check of one incident came to.
const (
	checkCaught  = "caught"  // the rule as changed caught it
	checkSame    = "same"    // as it was does no better
	checkMissed  = "missed"  // as it was catches it, and nothing did
	checkCovered = "covered" // as it was catches it, and other rules did
	checkFailed  = "failed"  // nothing is decided, and it is tried again
)

// Why a change can't be checked at all.
const (
	checkNoRule   = "norule"   // the rule as it was isn't kept
	checkSearched = "searched" // its rule is replayed by searching
)

// appliedCheck is what is kept of a change's checks, one value in the
// ledger's meta for each proposal (checkKey).
type appliedCheck struct {
	// Changed says the rule changed since, so it is no longer checked.
	Changed bool   `json:"changed,omitempty"`
	Cant    string `json:"cant,omitempty"`
	// Pad is how long after an incident's end its hours go on with these
	// rules (verdict.IncidentPad), so that the rule as it was is read again
	// only once an incident is past it.
	Pad       time.Duration              `json:"pad_ns,omitempty"`
	Incidents map[string]checkedIncident `json:"incidents,omitempty"`
}

type checkedIncident struct {
	// Updated is when the incident was last changed, as checked: it is
	// checked again once it is edited.
	Updated int64    `json:"updated"`
	Outcome string   `json:"outcome"`
	Others  []string `json:"others,omitempty"`
	// Delay is how soon the rule as it was catches it.
	Delay  time.Duration `json:"delay_ns,omitempty"`
	At     int64         `json:"at"`
	Tries  int           `json:"tries,omitempty"`
	Reason string        `json:"reason,omitempty"`
}

func checkKey(id int64) string { return "applied_check." + strconv.FormatInt(id, 10) }

func (s *Server) appliedCheckKept(ctx context.Context, id int64) (appliedCheck, string, error) {
	var c appliedCheck
	raw, err := s.l.Meta(ctx, checkKey(id))
	if err != nil {
		return c, "", err
	}
	// One that doesn't read is checked afresh.
	if raw != "" && json.Unmarshal([]byte(raw), &c) != nil {
		c = appliedCheck{}
	}
	return c, raw, nil
}

// checkable reports whether a proposal's change is one that is checked: a
// "for", a threshold or a rule turned off, in effect.
func checkable(p ledger.Proposal) bool {
	return p.State == ledger.StateApplied && p.AfterHash != "" &&
		(p.Kind == ledger.KindFor || p.Kind == ledger.KindThreshold || p.Kind == ledger.KindDisable)
}

// checkIncidents are the incidents a change that took effect at when is
// checked against: those that started in checkFor after it, but impact
// windows nobody has decided.
func (s *Server) checkIncidents(ctx context.Context, when time.Time) ([]ledger.Incident, error) {
	ins, err := s.l.Incidents(ctx, when, when.Add(checkFor), false)
	return slices.DeleteFunc(ins, func(in ledger.Incident) bool { return in.Candidate }), err
}

// caughtOf is whether rule is among what the ledger says caught in, and the
// other rules that are; a catch through the service graph alone only where
// it counts (--depends-count-catches).
func caughtOf(in ledger.Incident, rule string, o verdict.Options) (own bool, others []string) {
	for _, c := range in.CaughtBy {
		switch {
		case !countedCatch(c, o):
		case c.Rule == rule:
			own = true
		case len(others) < checkOthersMost && !slices.Contains(others, c.Rule):
			others = append(others, c.Rule)
		}
	}
	return own, others
}

func countedCatch(c verdict.Catch, o verdict.Options) bool {
	return len(c.Dependency) == 0 || o.Depends != nil && o.Depends.CountCatches
}

// checkHeads are the changes in effect that are checked, in brief, the
// latest to take effect first.
func (s *Server) checkHeads(ctx context.Context) ([]ledger.Proposal, error) {
	hs, err := s.l.ProposalList(ctx, ledger.ProposalPick{States: []string{ledger.StateApplied},
		Kinds: []string{ledger.KindFor, ledger.KindThreshold, ledger.KindDisable}}, checkProposalsMost)
	if err != nil {
		return nil, err
	}
	var out []ledger.Proposal
	for _, h := range hs {
		if checkable(h.Proposal) {
			out = append(out, h.Proposal)
		}
	}
	return out, nil
}

// checkApplied checks the changes in effect against the incidents since,
// replaying checkARound at most: each with the one rule changed, as it was
// and as it is, over the incident's hours. A comparison running leaves it
// for the next round. One change that can't be read doesn't keep the
// others from being checked: the first such error is returned at the end.
func (s *Server) checkApplied(ctx context.Context, o verdict.Options) error {
	if !s.cfg.Changes {
		return nil
	}
	ps, err := s.checkHeads(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	ps = slices.DeleteFunc(ps, func(p ledger.Proposal) bool { return !now.Before(p.Updated.Add(checkFor + checkLate)) })
	if len(ps) == 0 {
		return nil
	}
	e, err := s.inEffect(ctx)
	if err != nil {
		return err
	}
	latest, ok, err := s.l.Latest(ctx)
	if err != nil || !ok {
		return err
	}
	cursor, err := s.l.Cursor(ctx)
	if err != nil {
		return err
	}
	slices.Reverse(ps) // the oldest first: its weeks end first
	left := checkARound
	var first error
	for _, p := range ps {
		if !s.still(ctx) {
			break
		}
		hash := e.fires[p.Rule]
		// A version read before the change took effect, still as it was,
		// says nothing of a change since.
		if hash == p.BeforeHash && hash != p.AfterHash && latest.Since.Before(p.Updated) {
			continue
		}
		err := s.checkOne(ctx, p, e, hash != p.AfterHash, cursor, o, &left)
		switch {
		case err == nil:
		case ctx.Err() != nil, errors.Is(err, context.Canceled), errors.Is(err, ledger.ErrNotLeading):
			return err
		case first == nil:
			first = fmt.Errorf("proposal %d: %w", p.ID, err)
		}
	}
	return first
}

// checkOne checks one change and keeps what it came to, when it changed.
func (s *Server) checkOne(ctx context.Context, p ledger.Proposal, e inForce, changed bool, cursor time.Time, o verdict.Options, left *int) error {
	c, raw, err := s.appliedCheckKept(ctx, p.ID)
	if err != nil {
		return err
	}
	c.Changed = changed
	if !changed {
		if err := s.checkChange(ctx, p, e, &c, cursor, o, left); err != nil {
			return err
		}
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if string(b) == raw || raw == "" && string(b) == "{}" {
		return nil
	}
	return s.l.SetMeta(ctx, checkKey(p.ID), string(b))
}

// checkChange checks one change's incidents that are due into c, while left
// replays are.
func (s *Server) checkChange(ctx context.Context, p ledger.Proposal, e inForce, c *appliedCheck, cursor time.Time, o verdict.Options, left *int) error {
	ins, err := s.checkIncidents(ctx, p.Updated)
	if err != nil {
		return err
	}
	// Those deleted, or no longer counted, are let go.
	kept := map[string]checkedIncident{}
	for _, in := range ins {
		if x, ok := c.Incidents[in.ID]; ok {
			kept[in.ID] = x
		}
	}
	c.Incidents = kept
	now := s.now()
	var both []rules.Rule // as it was, and as it is; read once needed
	for _, in := range ins {
		if c.Cant != "" {
			return nil
		}
		x, seen := c.Incidents[in.ID]
		if seen && x.Updated != in.Updated.Unix() {
			x, seen = checkedIncident{}, false
		}
		if seen && (x.Outcome != checkFailed || now.Before(time.Unix(x.At, 0).Add(checkWait(x.Tries)))) {
			continue
		}
		if _, old := c.Incidents[in.ID]; !old && len(c.Incidents) >= checkIncidentsMost {
			continue
		}
		// Its firings are in the ledger once the runs, and --settle, are
		// past its end and the pad after.
		end := in.EndOr(o.UnknownLen)
		past := func(pad time.Duration) bool {
			to := verdict.IncidentTo(end, pad, s.cfg.Step, end.Add(pad+s.cfg.Step))
			return !cursor.Before(to) && !now.Add(-s.cfg.Settle).Before(to)
		}
		if !past(max(c.Pad, verdict.IncidentPad(s.cfg.Step))) {
			continue
		}
		next := checkedIncident{Updated: in.Updated.Unix(), At: now.Unix()}
		if own, _ := caughtOf(in, p.Rule, o); own {
			next.Outcome = checkCaught
			c.Incidents[in.ID] = next
			continue
		}
		if *left <= 0 {
			continue
		}
		if !s.still(ctx) || !s.comparing.TryLock() {
			*left = 0
			continue
		}
		replayed, err := func() (bool, error) {
			defer s.comparing.Unlock()
			if both == nil {
				if both, c.Cant, err = s.checkedRules(ctx, p.ID, e); err != nil || c.Cant != "" {
					return false, err
				}
				c.Pad = verdict.IncidentPad(s.cfg.Step, both)
			}
			// A long "for", or metrics that come late, take the pad further.
			if !past(c.Pad) {
				return false, nil
			}
			return true, s.checkIncident(ctx, p, both, in, o, &next)
		}()
		if err != nil {
			return err
		}
		if !replayed {
			continue
		}
		*left--
		if next.Outcome == checkFailed {
			next.Tries = x.Tries + 1
		}
		c.Incidents[in.ID] = next
	}
	return nil
}

// checkWait is how long after its tries'th failure a check is tried again.
func checkWait(tries int) time.Duration {
	d := checkRetry
	for i := 1; i < tries && d < checkRetryMost; i++ {
		d *= 2
	}
	return min(d, checkRetryMost)
}

// checkedRules are the rule as it was before the change and, but for one
// turned off, as it is, prepared as a backtest prepares both; or why the
// change can't be checked.
func (s *Server) checkedRules(ctx context.Context, id int64, e inForce) ([]rules.Rule, string, error) {
	p, err := s.l.ProposalByID(ctx, id)
	if err != nil {
		return nil, "", err
	}
	if ev := proposalEvidence(p); ev.Backtest != nil && ev.Backtest.Searched != nil {
		return nil, checkSearched, nil
	}
	vs, err := s.l.Versions(ctx, time.Time{}, p.Updated, false)
	if err != nil {
		return nil, "", err
	}
	var before *rules.Rule
	for i := len(vs) - 1; i >= 0 && i >= len(vs)-checkVersionsMost && before == nil; i-- {
		all, names, err := s.named(ctx, vs[i].ID)
		if err != nil {
			return nil, "", err
		}
		for j := range all {
			if names[j] == p.Rule && ruleHash(all[j]) == p.BeforeHash {
				before = &all[j]
				break
			}
		}
	}
	if before == nil {
		return nil, checkNoRule, nil
	}
	both := []rules.Rule{*before}
	if p.Kind != ledger.KindDisable {
		after, ok := e.byHash[p.AfterHash]
		if !ok {
			return nil, checkNoRule, nil
		}
		both = append(both, after)
	}
	for i := range both {
		both[i].Name = p.Rule
	}
	s.replayedAs().Apply(both)
	s.askedInOnePlace().AskInOnePlace(both[:1], both[1:])
	for _, r := range both {
		// One Grafana's history has no expression for is read to see
		// whether it would be searched.
		r, err := s.asBacktested(ctx, r)
		if err != nil {
			return nil, "", err
		}
		if searched(r) {
			return nil, checkSearched, nil
		}
	}
	return both, "", nil
}

// checkIncident replays the rule as it was and as it is over one
// incident's hours, and sets what that came to in x. The caller holds
// s.comparing. The error is only for work that was stopped.
func (s *Server) checkIncident(ctx context.Context, p ledger.Proposal, both []rules.Rule, in ledger.Incident, o verdict.Options, x *checkedIncident) error {
	fail := func(why string) {
		x.Outcome, x.Reason = checkFailed, clip(verdict.Clean(why), checkReasonMost)
	}
	for _, r := range both {
		if r.Unsupported != "" {
			fail(r.Unsupported)
			return nil
		}
	}
	gone, came := both[:1], both[1:]
	from, to := s.incidentHours(in, o, gone, came)
	cmp, _, err := s.replayComparedBy(ctx, s.h, s.cfg.Parallel, gone, came, 0, from, to, min(s.cfg.Timeout, autoWithinMost), o)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, ledger.ErrNotLeading):
		return err
	case err != nil:
		fail(err.Error())
		return nil
	}
	for _, rep := range []*verdict.Report{cmp.Before, cmp.After} {
		for _, rr := range rep.Rules {
			if rr.Rule == p.Rule && rr.Unsupported != "" {
				fail(rr.Unsupported)
				return nil
			}
		}
	}
	v, ok := verdict.ViewIncidentChange(cmp, in.ID, in.Start)
	if !ok {
		fail("the incident isn't among those judged over its hours")
		return nil
	}
	caught := func(cs []verdict.Catch) (verdict.Catch, bool) {
		for _, c := range cs {
			if c.Rule == p.Rule && countedCatch(c, o) {
				return c, true
			}
		}
		return verdict.Catch{}, false
	}
	was, wasOK := caught(v.Before.CaughtBy)
	_, isOK := caught(v.After.CaughtBy)
	if !wasOK || isOK {
		x.Outcome = checkSame
		return nil
	}
	x.Delay = was.Delay
	if _, x.Others = caughtOf(in, p.Rule, o); len(x.Others) > 0 {
		x.Outcome = checkCovered
	} else {
		x.Outcome = checkMissed
	}
	return nil
}

// checkView is what a change's checks say now, as its page and the API
// give them: of the incidents as they are, so that one deleted, no longer
// counted or edited since its check isn't said of.
type checkView struct {
	// Until is when the incidents checked stop starting.
	Until time.Time `json:"until"`
	// Over says no more are checked: the week after Until is past.
	Over      bool            `json:"over,omitempty"`
	Changed   bool            `json:"rule_changed,omitempty"`
	Cant      string          `json:"cant,omitempty"`
	Incidents []checkIncident `json:"incidents"`
	// Waiting are those not checked yet.
	Waiting int `json:"waiting,omitempty"`
}

type checkIncident struct {
	ID      string        `json:"id"`
	Outcome string        `json:"outcome"`
	Others  []string      `json:"other_rules,omitempty"`
	Delay   time.Duration `json:"delay_ns,omitempty"`
	At      time.Time     `json:"checked"`
	Tries   int           `json:"tries,omitempty"`
	Reason  string        `json:"reason,omitempty"`
}

func (v *checkView) with(outcome string) []checkIncident {
	var out []checkIncident
	for _, x := range v.Incidents {
		if x.Outcome == outcome {
			out = append(out, x)
		}
	}
	return out
}

// Missed, Covered and Failed are the incidents of each outcome, and Fine
// how many showed nothing.
func (v *checkView) Missed() []checkIncident  { return v.with(checkMissed) }
func (v *checkView) Covered() []checkIncident { return v.with(checkCovered) }
func (v *checkView) Failed() []checkIncident  { return v.with(checkFailed) }
func (v *checkView) Fine() int                { return len(v.with(checkCaught)) + len(v.with(checkSame)) }

// checkOf is what is said of a change's checks; nil for a proposal that
// isn't checked.
func (s *Server) checkOf(ctx context.Context, p ledger.Proposal) (*checkView, error) {
	if !s.cfg.Changes || !s.replaying() || !checkable(p) {
		return nil, nil
	}
	c, _, err := s.appliedCheckKept(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	o, err := s.options(ctx)
	if err != nil {
		return nil, err
	}
	ins, err := s.checkIncidents(ctx, p.Updated)
	if err != nil {
		return nil, err
	}
	v := &checkView{Until: p.Updated.Add(checkFor).UTC(), Over: !s.now().Before(p.Updated.Add(checkFor + checkLate)),
		Changed: c.Changed, Cant: c.Cant, Incidents: []checkIncident{}}
	if ev := proposalEvidence(p); ev.Backtest != nil && ev.Backtest.Searched != nil {
		v.Cant = checkSearched
	}
	for _, in := range ins {
		x, ok := checkedNow(c, in, p.Rule, o)
		if !ok {
			v.Waiting++
			continue
		}
		v.Incidents = append(v.Incidents, x)
	}
	return v, nil
}

// checkedNow is what a change's record says of an incident as it is now;
// false when it wasn't checked as it is. Who caught it is the ledger's, as
// it has it now.
func checkedNow(c appliedCheck, in ledger.Incident, rule string, o verdict.Options) (checkIncident, bool) {
	k, ok := c.Incidents[in.ID]
	if !ok || k.Updated != in.Updated.Unix() {
		return checkIncident{}, false
	}
	x := checkIncident{ID: in.ID, Outcome: k.Outcome, Delay: k.Delay, At: time.Unix(k.At, 0).UTC(), Tries: k.Tries, Reason: k.Reason}
	own, others := caughtOf(in, rule, o)
	switch {
	case own:
		x.Outcome, x.Delay, x.Tries, x.Reason = checkCaught, 0, 0, ""
	case k.Outcome == checkMissed || k.Outcome == checkCovered:
		x.Outcome, x.Others = checkMissed, others
		if len(others) > 0 {
			x.Outcome = checkCovered
		}
	}
	return x, true
}

// missedByChange is a change said on an incident's page: the rule as it
// was would have caught it.
type missedByChange struct {
	ID   int64
	Rule string
}

// changesMissing are the changes in effect that missed an incident nothing
// else caught, as their checks found.
func (s *Server) changesMissing(ctx context.Context, in ledger.Incident, o verdict.Options) ([]missedByChange, error) {
	if !s.cfg.Changes || !s.replaying() || !in.Counts || in.Candidate {
		return nil, nil
	}
	ps, err := s.checkHeads(ctx)
	if err != nil {
		return nil, err
	}
	var out []missedByChange
	for _, p := range ps {
		if in.Start.Before(p.Updated) || !in.Start.Before(p.Updated.Add(checkFor)) {
			continue
		}
		c, _, err := s.appliedCheckKept(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		if x, ok := checkedNow(c, in, p.Rule, o); ok && x.Outcome == checkMissed {
			out = append(out, missedByChange{ID: p.ID, Rule: p.Rule})
		}
	}
	return out, nil
}
