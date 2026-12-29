package source

import (
	"context"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// episodes answers any query with an alert that is on for two minutes at the
// start of each of n periods of every, from the third hour: a condition that
// comes and goes around its number.
type episodes struct {
	every time.Duration
	n     int
}

func (e episodes) QueryRange(_ context.Context, _ string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	s := prom.Series{Labels: map[string]string{"pod": "p"}}
	for t := start; !t.After(end); t = t.Add(step) {
		d := t.Sub(t0.Add(3 * time.Hour))
		if d >= 0 && d < time.Duration(e.n)*e.every && d%e.every < 2*time.Minute {
			s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
		}
	}
	return []prom.Series{s}, nil
}

func keepOptions() verdict.Options {
	return verdict.Options{From: t0, To: t0.Add(24 * time.Hour), Lead: 15 * time.Minute, RefireWithin: time.Hour, UnknownLen: time.Hour}
}

// replayed runs rs over h and judges it, as lapilli verdict does before it asks for suggestions.
func replayed(t *testing.T, h replay.History, rs []rules.Rule, incs []incident.Incident, o verdict.Options) *verdict.Report {
	t.Helper()
	known, fs := replay.Run(context.Background(), h, []replay.Version{{Rules: rs}}, o.From, o.To, time.Minute, 1)
	return verdict.Judge(known, fs, incs, o)
}

// An incident that starts as the flapping does, within the lead of its first
// firing, and one long before it so that the record covers the day.
var flapIncidents = []incident.Incident{
	{ID: "INC-0", Start: t0.Add(time.Hour), End: t0.Add(90 * time.Minute)},
	{ID: "INC-1", Start: t0.Add(3*time.Hour + 5*time.Minute), End: t0.Add(4 * time.Hour)},
}

func TestSuggestKeepShortestThatHalves(t *testing.T) {
	o := keepOptions()
	rs := []rules.Rule{{Name: "Flaps", Expr: "x > 0"}}
	// On two minutes in every five: the gaps are three minutes, a keep of
	// 5m holds them all.
	h := episodes{every: 5 * time.Minute, n: 12}
	rep := replayed(t, h, rs, flapIncidents, o)
	if r := rep.Rules[0]; r.Firings != 12 || r.Refired != 11 {
		t.Fatalf("%+v, want 12 firings, 11 refired", r)
	}
	got, done := SuggestKeep(context.Background(), h, rs, rep, flapIncidents, o, time.Minute, 2, nil)
	if !done || len(got) != 1 {
		t.Fatalf("%+v done %v, want one suggestion", got, done)
	}
	s := got[0]
	if s.Rule != "Flaps" || s.KeepFiringFor != 0 || s.NewKeepFiringFor != 5*time.Minute || s.For != 0 || s.NewFor != 0 ||
		s.Before.Firings != 12 || s.After.Firings != 1 || s.Incidents != 1 || s.Later != 0 {
		t.Errorf("%+v", s)
	}

	// Its firings after it, by the quarter of an hour, add up to it.
	quarters := func(s verdict.Suggestion) (caught, all int) {
		for _, q := range s.AfterQuarters {
			if q.At%900 != 0 {
				t.Errorf("a quarter at %d", q.At)
			}
			caught, all = caught+q.Caught, all+q.Caught+q.Nothing+q.Unjudged
		}
		return
	}
	if caught, all := quarters(s); all != s.After.Firings || caught != s.After.White {
		t.Errorf("%+v: %d firings, %d caught, by quarter", s.AfterQuarters, all, caught)
	}
	// Those a quiet window excused are left out, as they are of After.
	got, _ = SuggestKeep(context.Background(), h, rs, rep, nil, o, time.Minute, 1, func(firing.Firing) bool { return true })
	for _, s := range got {
		if _, all := quarters(s); all != s.After.Firings || s.AfterQuarters == nil {
			t.Errorf("excused: %+v, After %+v", s.AfterQuarters, s.After)
		}
	}

	// On two minutes in every ten: gaps of eight, which 5m doesn't hold and
	// 10m does.
	h = episodes{every: 10 * time.Minute, n: 12}
	rep = replayed(t, h, rs, flapIncidents, o)
	got, _ = SuggestKeep(context.Background(), h, rs, rep, flapIncidents, o, time.Minute, 1, nil)
	if len(got) != 1 || got[0].NewKeepFiringFor != 10*time.Minute || got[0].After.Firings != 1 {
		t.Errorf("%+v, want a keep of 10m", got)
	}

	// A keep of its own is passed: only longer ones are tried.
	rs[0].KeepFiringFor = 10 * time.Minute
	rep = replayed(t, h, rs, flapIncidents, o)
	if rep.Rules[0].Firings != 1 {
		t.Fatalf("with a keep of 10m: %+v", rep.Rules[0])
	}
	if got, _ := SuggestKeep(context.Background(), h, rs, rep, flapIncidents, o, time.Minute, 1, nil); len(got) != 0 {
		t.Errorf("%+v, want none for a rule that fires once", got)
	}
}

func TestSuggestKeepPassesOver(t *testing.T) {
	o := keepOptions()
	h := episodes{every: 5 * time.Minute, n: 12}
	rs := []rules.Rule{{Name: "Flaps", Expr: "x > 0"}}
	rep := replayed(t, h, rs, flapIncidents, o)
	ask := func(what string, rs []rules.Rule, rep *verdict.Report) {
		t.Helper()
		if got, done := SuggestKeep(context.Background(), h, rs, rep, flapIncidents, o, time.Minute, 1, nil); len(got) != 0 || !done {
			t.Errorf("%s: %+v done %v, want none", what, got, done)
		}
	}
	// A name shared by two rules has no one keep to change.
	ask("a duplicated name", append(slicesClone(rs), rules.Rule{Name: "Flaps", Expr: "y > 0", Group: "other"}), rep)
	// A source that can't set one.
	for what, r := range map[string]rules.Rule{
		"google": {Name: "Flaps", Expr: "x > 0", Cloud: "google"},
		"loki":   {Name: "Flaps", Expr: "x > 0", Logs: rules.LokiRuler},
		"hand":   {Name: "Flaps", Expr: "x > 0", KeepFiringFor: 100 * 365 * 24 * time.Hour},
	} {
		ask(what, []rules.Rule{r}, rep)
	}
	// No record: which catches a keep would lose can't be known.
	norec := replayed(t, h, rs, nil, o)
	if !norec.NoRecord {
		t.Fatalf("a period with no incident has a record: %+v", norec.Rules)
	}
	ask("no record", rs, norec)
	// Too few firings to make a rule noisy.
	few := episodes{every: 5 * time.Minute, n: 9}
	ask("too few firings", rs, replayed(t, few, rs, flapIncidents, o))
	// Mostly not refired: two hours between firings.
	far := episodes{every: 2 * time.Hour, n: 10}
	repFar := replayed(t, far, rs, flapIncidents, o)
	if r := repFar.Rules[0]; r.Firings < 10 || 2*r.Refired > r.Firings {
		t.Fatalf("%+v", r)
	}
	if got, _ := SuggestKeep(context.Background(), far, rs, repFar, flapIncidents, o, time.Minute, 1, nil); len(got) != 0 {
		t.Errorf("not refired: %+v", got)
	}
	// A rule not replayed.
	un := []rules.Rule{{Name: "Flaps", Expr: "x > 0", Unsupported: "no"}}
	ask("unsupported", un, replayed(t, h, un, flapIncidents, o))
}

// A keep joins the firings of a run into the first of them, which was on
// before an incident that began later in the run, by more than the lead:
// the alert was on anyway, and the catch the later firing had is lost.
func TestSuggestKeepLosesACatch(t *testing.T) {
	o := keepOptions()
	rs := []rules.Rule{{Name: "Flaps", Expr: "x > 0"}}
	h := episodes{every: 5 * time.Minute, n: 12}
	incs := []incident.Incident{flapIncidents[0],
		{ID: "INC-1", Start: t0.Add(3*time.Hour + 20*time.Minute), End: t0.Add(4 * time.Hour)}}
	rep := replayed(t, h, rs, incs, o)
	if len(rep.Incidents[1].CaughtBy) != 1 {
		t.Fatalf("the rule caught %+v, want INC-1 caught", rep.Incidents[1])
	}
	if got, done := SuggestKeep(context.Background(), h, rs, rep, incs, o, time.Minute, 1, nil); len(got) != 0 || !done {
		t.Errorf("%+v done %v, want none: the keep's one firing began 20m before the incident", got, done)
	}
}

func slicesClone(rs []rules.Rule) []rules.Rule { return append([]rules.Rule(nil), rs...) }

// rolledOut is a Responder that says every firing was useful, by a change
// made a given time after it began.
type rolledOut struct{ after time.Duration }

func (a rolledOut) Respond(f firing.Firing, _ time.Duration, _ time.Time, _, _ bool, _ string) verdict.FiringResponse {
	yes := true
	return verdict.FiringResponse{Kind: verdict.ResponseChanged, Useful: &yes,
		Change: &verdict.ResponseChange{Kind: "rollout", At: f.Start.Add(a.after)}}
}

func (rolledOut) Totals() verdict.ResponseTotals { return verdict.ResponseTotals{} }

// Where rules are found noisy by what was done about them, a keep must keep
// every useful firing too: one that rested on a change before any firing the
// keep leaves is dropped, though it keeps every incident.
func TestSuggestKeepByUseful(t *testing.T) {
	h := episodes{every: 5 * time.Minute, n: 12}
	rs := []rules.Rule{{Name: "Flaps", Expr: "x > 0"}}
	// No incident near the firings: they are useful by the changes alone.
	incs := flapIncidents[:1]
	for after, want := range map[time.Duration]int{time.Minute: 1, -time.Hour: 0} {
		o := keepOptions()
		o.Responder, o.NoisyBy, o.ResponseStep = rolledOut{after}, verdict.NoisyByUseful, time.Minute
		rep := replayed(t, h, rs, incs, o)
		got, _ := SuggestKeep(context.Background(), h, rs, rep, incs, o, time.Minute, 1, nil)
		if len(got) != want {
			t.Errorf("a change %s after: %+v, want %d suggestions", after, got, want)
		}
	}
}
