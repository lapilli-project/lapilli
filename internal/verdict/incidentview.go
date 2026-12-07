package verdict

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/rules"
)

// The changes --incident with --compare names, as the JSON says them.
const (
	ChangeCaughtBoth = "caught_both"
	ChangeLost       = "lost"
	ChangeGained     = "gained"
	ChangeMissedBoth = "missed_both"
	// ChangeNotKnown is for an incident one side of which isn't known: a
	// rule there couldn't be replayed, and none replayed caught it. Whether
	// it is caught there, and so how the change moves it, isn't known.
	ChangeNotKnown = "not_known"
	// ChangeUnchanged is for a change to nothing that decides when a rule
	// fires: nothing was replayed, so no side is shown, and the change
	// can't move the incident.
	ChangeUnchanged = "unchanged"
)

// IncidentSide is what one set of rules did about one incident: the rules
// that caught it, those that fired once it was over, and whether, with
// nothing caught, that is known.
type IncidentSide struct {
	CaughtBy   []Catch `json:"caught_by"`
	FiredAfter []Catch `json:"fired_after"`
	NotKnown   bool    `json:"not_known"`
}

// IncidentNearMiss is a near miss as the view of an incident has it: no
// rule's stones are in it.
type IncidentNearMiss struct {
	NearMiss
	// Before and After hide the stones of NearMiss, which over a window
	// of hours say nothing of the rule.
	Before *RuleResult `json:"before,omitempty"`
	After  *RuleResult `json:"after,omitempty"`
}

// IncidentView is the verdict on one incident (lapilli verdict --incident):
// the rules that caught it and what else came near it. No rule's stones
// are in it: over a window of hours, they say nothing of the rule.
type IncidentView struct {
	Incident   incident.Incident  `json:"incident"`
	From       time.Time          `json:"from"`
	To         time.Time          `json:"to"`
	CaughtBy   []Catch            `json:"caught_by"`
	FiredAfter []Catch            `json:"fired_after"`
	NearMisses []IncidentNearMiss `json:"near_misses"`
	// Rooms are, with --room, how far each rule that caught it could have
	// changed and still caught it.
	Rooms []Room `json:"rooms,omitempty"`
	// Barely says every rule that isn't noisy that caught it has little
	// room: see Report.Barely.
	Barely bool `json:"caught_barely,omitempty"`
	// RoomsCut says the room wasn't worked out in time or within the bounds.
	RoomsCut bool `json:"rooms_cut,omitempty"`
	NotKnown bool `json:"not_known"`

	// match is how the report judged it, for the text.
	match []string
}

// IncidentCompareView is the same incident judged by the rules in place
// and by those proposed, and how the change moves it. A comparison has no
// near misses.
type IncidentCompareView struct {
	Incident incident.Incident `json:"incident"`
	From     time.Time         `json:"from"`
	To       time.Time         `json:"to"`
	Before   IncidentSide      `json:"before"`
	After    IncidentSide      `json:"after"`
	// Change is one of the Change constants. SoonerNS, when caught both
	// ways, is how much sooner the first catch comes after the change:
	// negative when later.
	Change   string         `json:"change"`
	SoonerNS *time.Duration `json:"sooner_ns,omitempty"`
	// LeftAlone says what the sides hold of the rules the change leaves
	// alone, which a comparison of only the rules that differ (lapilli
	// serve's backtests) doesn't replay: LeftAloneJudged, their catches of
	// the incident are on both sides, as serve judged them; LeftAloneNotKnown,
	// they couldn't be read for this incident, and only the catches of the
	// rules that differ are shown, so that nothing is said of the incident
	// being missed both ways, gained, or caught as soon. Blank when every
	// rule was replayed.
	LeftAlone string `json:"left_alone,omitempty"`
	// ServeCaught, with LeftAloneJudged, says a rule lapilli serve runs that
	// the change doesn't hold caught the incident, on both sides: nothing of
	// which rule, nor how soon, so that no delay of it reaches SoonerNS.
	ServeCaught bool `json:"serve_caught,omitempty"`

	match []string
}

// What IncidentCompareView.LeftAlone says.
const (
	LeftAloneJudged   = "judged"
	LeftAloneNotKnown = "not_known"
)

// IncidentAlone is what the rules a change leaves alone did about the one
// incident a comparison is asked about, when they weren't replayed with the
// rules that differ (lapilli serve): Known says it was read, and Catches are
// their catches, with how long from the incident's start, none counted
// twice. Catches are those of rules the change holds; Serve says a rule
// that lapilli serve runs, which the change doesn't hold, caught it too:
// no name, no delay. Not Known, nothing is said of them.
type IncidentAlone struct {
	Known   bool
	Catches []Catch
	Serve   bool
}

// IncidentUnchangedView is the incident when the change touches nothing
// that decides when a rule fires (lapilli verdict --incident with
// --compare): nothing was replayed, so it has no catches to show, and none
// are made up.
type IncidentUnchangedView struct {
	Incident incident.Incident `json:"incident"`
	Change   string            `json:"change"`
	Replayed bool              `json:"replayed"`
}

// ViewIncidentUnchanged is the view of in when the change can't move it.
func ViewIncidentUnchanged(in incident.Incident) *IncidentUnchangedView {
	return &IncidentUnchangedView{Incident: in, Change: ChangeUnchanged}
}

// Text writes the incident and that the change can't move it, times in loc.
func (v *IncidentUnchangedView) Text(w io.Writer, loc *time.Location) error {
	fmt.Fprintln(w, "Lapilli")
	incidentBody(w, v.Incident, loc)
	_, err := fmt.Fprintln(w, "Nothing that decides when a rule fires differs: it is caught as before, and nothing was replayed.")
	return err
}

// side is what the report holds of an incident, with its catches and
// those after it never null, and none called noisy: that is worked out
// over a period of weeks, and says nothing over the hours of one incident.
func (i IncidentResult) side() IncidentSide {
	return IncidentSide{CaughtBy: quiet(i.CaughtBy), FiredAfter: quiet(i.FiredAfter), NotKnown: i.NotKnown}
}

// quiet is a copy of cs, never nil, with no catch called noisy.
func quiet(cs []Catch) []Catch {
	out := make([]Catch, len(cs))
	for i, c := range cs {
		c.Noisy = false
		out[i] = c
	}
	return out
}

// IncidentOf finds an incident of the report by its id and start: the one
// a person wrote down, not a window found in an impact signal that has the
// same id.
func (r *Report) IncidentOf(id string, start time.Time) (IncidentResult, bool) {
	i := slices.IndexFunc(r.Incidents, func(in IncidentResult) bool {
		return in.ID == id && in.Start.Equal(start) && !in.Candidate
	})
	if i < 0 {
		return IncidentResult{}, false
	}
	return r.Incidents[i], true
}

// ViewIncident is the report's verdict on the incident with this id and
// start, with the near misses found for it; false when the report has no
// such incident.
func ViewIncident(r *Report, id string, start time.Time) (*IncidentView, bool) {
	in, ok := r.IncidentOf(id, start)
	if !ok {
		return nil, false
	}
	v := &IncidentView{Incident: in.Incident, From: r.From, To: r.To, NearMisses: []IncidentNearMiss{}, NotKnown: in.NotKnown,
		match: matchOf(r.Settings)}
	s := in.side()
	v.CaughtBy, v.FiredAfter = s.CaughtBy, s.FiredAfter
	for _, nm := range r.NearMisses {
		// By id and start: another incident of the hours may have the id.
		if nm.Incident == id && nm.Start.Equal(start) {
			v.NearMisses = append(v.NearMisses, IncidentNearMiss{NearMiss: nm})
		}
	}
	for _, rm := range r.Rooms {
		if rm.Incident == id && rm.Start.Equal(start) {
			v.Rooms = append(v.Rooms, rm)
		}
	}
	v.Barely, v.RoomsCut = r.Barely(in), r.RoomsCut
	return v, true
}

// ViewIncidentChange is the comparison's verdict on the incident with this
// id and start; false when it has no such incident.
func ViewIncidentChange(c *Comparison, id string, start time.Time) (*IncidentCompareView, bool) {
	return viewIncidentChange(c, id, start, nil)
}

// viewIncidentChange is ViewIncidentChange, with what the rules left alone
// did about the incident when they weren't replayed (alone, nil when they
// were): their catches are on both sides, and where they aren't known, the
// view says only the catches of the rules that differ are shown.
func viewIncidentChange(c *Comparison, id string, start time.Time, alone *IncidentAlone) (*IncidentCompareView, bool) {
	if c.Before == nil || c.After == nil {
		return nil, false
	}
	b, ok := c.Before.IncidentOf(id, start)
	if !ok {
		return nil, false
	}
	a, ok := c.After.IncidentOf(id, start)
	if !ok {
		return nil, false
	}
	v := &IncidentCompareView{Incident: b.Incident, From: c.From, To: c.To, Before: b.side(), After: a.side(),
		match: matchOf(c.After.Settings)}
	dep := c.countsDependency()
	bc, ac := b.CaughtBy, a.CaughtBy
	switch {
	case alone == nil:
	case alone.Known:
		// The rules left alone catch it on both sides alike.
		v.LeftAlone = LeftAloneJudged
		bc, ac = withAlone(bc, alone.Catches), withAlone(ac, alone.Catches)
		v.Before.CaughtBy, v.After.CaughtBy = quiet(bc), quiet(ac)
		v.ServeCaught = alone.Serve
	default:
		v.LeftAlone = LeftAloneNotKnown
	}
	was, now := counted(bc, dep), counted(ac, dep)
	if v.ServeCaught {
		was, now = true, true
	}
	// How the change moves it is decided as --fail-missed does, so what is
	// shown is what the exit status holds: an incident the gate counts as
	// not known isn't called lost.
	switch fate := c.fates()(b.Incident, was, now); {
	case fate == fateLostNotKnown, fate == fateGainedNotKnown, !was && !now && (b.NotKnown || a.NotKnown):
		// A side that couldn't be replayed may catch it: nothing is said
		// of how the change moves it.
		v.Change = ChangeNotKnown
		switch fate {
		case fateLostNotKnown:
			// The gate's reason: a rule after the change that couldn't be
			// replayed (a paused one among them), which may catch it.
			v.After.NotKnown = true
		case fateGainedNotKnown:
			v.Before.NotKnown = true
		}
	case was && now:
		v.Change = ChangeCaughtBoth
		// With a rule of serve's among the catches, how soon the first comes
		// isn't said: its delay is not given out, and hiding it from a
		// difference would be telling it.
		if x, ok := firstCounted(bc, dep); ok && !v.ServeCaught {
			if y, ok := firstCounted(ac, dep); ok {
				d := x.Delay - y.Delay
				v.SoonerNS = &d
			}
		}
	case fate == fateLost:
		v.Change = ChangeLost
	case fate == fateGained:
		v.Change = ChangeGained
	case was:
		// Caught before, and after by a rule the gate asked that this
		// comparison doesn't hold: not lost.
		v.Change = ChangeCaughtBoth
	default:
		v.Change = ChangeMissedBoth
	}
	if v.LeftAlone == LeftAloneNotKnown {
		// What a rule left alone did isn't known: a catch by the rules that
		// differ stands, how soon it comes may not (a rule left alone may
		// have come sooner), and an incident they miss, or gain, may be
		// caught by one on both sides.
		switch v.Change {
		case ChangeCaughtBoth:
			v.SoonerNS = nil
		case ChangeMissedBoth, ChangeGained:
			v.Change = ChangeNotKnown
		}
	}
	return v, true
}

// withAlone is the catches cs with those of alone that cs doesn't have, by
// rule, the soonest first.
func withAlone(cs, alone []Catch) []Catch {
	out := slices.Clone(cs)
	for _, a := range alone {
		if !slices.ContainsFunc(out, func(c Catch) bool { return c.Rule == a.Rule }) {
			out = append(out, a)
		}
	}
	sortCatches(out)
	return out
}

// firstCounted is the earliest catch that counts as one: by a rule's
// labels or a link, or by the service graph too when dependency says so.
func firstCounted(cs []Catch, dependency bool) (Catch, bool) {
	var first Catch
	found := false
	for _, c := range cs {
		if (dependency || len(c.Dependency) == 0) && (!found || c.Delay < first.Delay) {
			first, found = c, true
		}
	}
	return first, found
}

// incidentHead writes what is said of the incident first: its name, when
// it was and the labels it has.
func incidentHead(w io.Writer, in incident.Incident, from, to time.Time, loc *time.Location) {
	const stamp = "2006-01-02 15:04"
	fmt.Fprintf(w, "Lapilli  %s → %s %s\n", from.In(loc).Format(stamp), to.In(loc).Format(stamp), Zone(loc, from, to))
	incidentBody(w, in, loc)
}

// incidentBody writes the incident's name, when it was and its labels.
func incidentBody(w io.Writer, in incident.Incident, loc *time.Location) {
	const stamp = "2006-01-02 15:04"
	fmt.Fprintf(w, "Incident %s\n", incidentName(in))
	when := "from " + in.Start.In(loc).Format(stamp)
	if in.End.IsZero() {
		when += ", no end written down"
	} else {
		when += " to " + in.End.In(loc).Format(stamp) + " (" + lasted(in) + ")"
	}
	fmt.Fprintf(w, "  %s\n", when)
	if len(in.Labels) > 0 {
		var ls []string
		for k, vs := range in.Labels {
			vs = slices.Clone(vs)
			slices.Sort(vs)
			ls = append(ls, Clean(k)+"="+Clean(strings.Join(vs, ",")))
		}
		slices.Sort(ls)
		fmt.Fprintf(w, "  labels %s\n", strings.Join(ls, " "))
	}
}

// catchLines writes the rules that caught an incident, each with how long
// from its start (before it, within the lead, is negative).
func catchLines(w io.Writer, title string, cs []Catch, match []string, indent string) {
	fmt.Fprintf(w, "%s%s\n", indent, title)
	for _, c := range cs {
		fmt.Fprintf(w, "%s  %s %s%s\n", indent, Clean(c.Rule), Delay(c.Delay), c.marks(match))
	}
}

// sideLines writes one side's catches, and what fired after, or that
// nothing caught it.
func sideLines(w io.Writer, s IncidentSide, match []string, indent string) {
	if len(s.CaughtBy) > 0 {
		catchLines(w, "caught by", s.CaughtBy, match, indent)
	} else if s.NotKnown {
		fmt.Fprintf(w, "%s? not known: nothing replayed caught it, and a rule couldn't be replayed\n", indent)
	} else {
		if len(s.FiredAfter) > 0 {
			// As the report words it: it did fire, but not in time.
			fmt.Fprintf(w, "%s✗ nothing in time\n", indent)
		} else {
			fmt.Fprintf(w, "%s✗ nothing fired\n", indent)
		}
	}
	if len(s.FiredAfter) > 0 {
		catchLines(w, "fired once it was over, from its start", s.FiredAfter, match, indent)
	}
}

// Text writes the verdict on one incident for a person, times in loc.
func (v *IncidentView) Text(w io.Writer, loc *time.Location) error {
	incidentHead(w, v.Incident, v.From, v.To, loc)
	sideLines(w, IncidentSide{CaughtBy: v.CaughtBy, FiredAfter: v.FiredAfter, NotKnown: v.NotKnown}, v.match, "")
	nms := make([]NearMiss, len(v.NearMisses))
	for i, nm := range v.NearMisses {
		nms[i] = nm.NearMiss
	}
	if err := nearMissesWith(w, english, nms, false); err != nil {
		return err
	}
	return roomLines(w, v.Rooms, v.Barely, v.RoomsCut && len(v.CaughtBy) > 0)
}

// Line is how the change moves the incident, in one line.
func (v *IncidentCompareView) Line() string { return v.line(Clean) }

// line is Line with each rule's name as say writes it.
func (v *IncidentCompareView) line(say func(string) string) string {
	switch v.Change {
	case ChangeCaughtBoth:
		switch s := v.sooner(); {
		case s > 0:
			return "Caught both ways: the first catch comes " + Duration(s) + " sooner after the change."
		case s < 0:
			return "Caught both ways: the first catch comes " + Duration(-s) + " later after the change."
		}
		if v.LeftAlone == LeftAloneNotKnown {
			return "Caught both ways: how much sooner or later the first catch comes isn't known, as what the rules left alone did about it isn't."
		}
		if v.ServeCaught {
			return "Caught both ways: how much sooner or later the first catch comes isn't said, as a rule lapilli serve runs caught it too."
		}
		return "Caught both ways: the first catch comes as soon."
	case ChangeLost:
		return "Lost: " + v.firstRule(v.Before, say) + " caught it before the change, and no rule catches it after."
	case ChangeGained:
		return "Gained: " + v.firstRule(v.After, say) + " catches it after the change, and no rule did before."
	case ChangeNotKnown:
		if v.LeftAlone == LeftAloneNotKnown && !v.Before.NotKnown && !v.After.NotKnown {
			return "Not known: what the rules left alone did about it isn't known, so whether it is caught on either side isn't."
		}
		return "Not known: " + v.unknownSides() + ", so whether it is caught there isn't known."
	case ChangeUnchanged:
		return "Unchanged: nothing that decides when a rule fires differs, so the change can't move it."
	}
	return "Missed both ways."
}

// unknownSides says which side had a rule that couldn't be replayed, with
// nothing replayed catching the incident.
func (v *IncidentCompareView) unknownSides() string {
	switch {
	case v.Before.NotKnown && v.After.NotKnown:
		return "a rule couldn't be replayed before the change, nor after it"
	case v.Before.NotKnown:
		return "a rule couldn't be replayed before the change"
	}
	return "a rule couldn't be replayed after the change"
}

func (v *IncidentCompareView) sooner() time.Duration {
	if v.SoonerNS == nil {
		return 0
	}
	return v.SoonerNS.Round(time.Second)
}

// firstRule names the rule of a side that caught the incident soonest;
// with more, how many more.
func (v *IncidentCompareView) firstRule(s IncidentSide, say func(string) string) string {
	if len(s.CaughtBy) == 0 {
		return ""
	}
	first, _ := firstCounted(s.CaughtBy, true)
	name := say(first.Rule)
	if n := len(s.CaughtBy) - 1; n > 0 {
		name += fmt.Sprintf(" (and %d more)", n)
	}
	return name
}

// Text writes the verdict on one incident before and after a change, times
// in loc.
func (v *IncidentCompareView) Text(w io.Writer, loc *time.Location) error {
	incidentHead(w, v.Incident, v.From, v.To, loc)
	fmt.Fprintln(w, "before")
	sideLines(w, v.Before, v.match, "  ")
	fmt.Fprintln(w, "after")
	sideLines(w, v.After, v.match, "  ")
	fmt.Fprintln(w, v.Line())
	return nil
}

// IncidentTo is where the period of one incident's backtest ends: its end
// and pad after, up to a whole step, and no later than now (a step's
// start).
func IncidentTo(end time.Time, pad, step time.Duration, now time.Time) time.Time {
	to := end.Add(pad)
	if t := to.Truncate(step); t.Before(to) {
		to = t.Add(step)
	}
	if to.After(now) {
		to = now
	}
	return to
}

// IncidentPad is how long after an incident's end its period goes on, when
// the rules are known: an hour, or longer when a rule that fires only
// after its "for", on metrics that arrive late, would fire later, and one
// more step. Without it, a rule whose condition held from the incident's
// start, but for longer than an hour after its end, would be said not to
// have fired.
func IncidentPad(step time.Duration, sets ...[]rules.Rule) time.Duration {
	var longFor, lag time.Duration
	for _, rs := range sets {
		for _, r := range rs {
			longFor, lag = max(longFor, r.For), max(lag, r.Slowest())
		}
	}
	return max(time.Hour, longFor+lag+step)
}
