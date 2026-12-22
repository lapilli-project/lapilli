package replay

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// keepIn is the sweep of a rule that flaps, firing every four minutes for an
// hour, with an incident across the middle of it that the rule's alerts are
// listed in.
func keepIn(r rules.Rule) verdict.SweepInput {
	o := verdict.Options{From: t0, To: t0.Add(time.Hour), Lead: 15 * time.Minute, RefireWithin: time.Hour, UnknownLen: time.Hour}
	incs := []incident.Incident{{ID: "INC-1", Start: t0.Add(10 * time.Minute), End: t0.Add(40 * time.Minute), Alerts: []incident.Alert{{Rule: r.Name}}}}
	return verdict.SweepInput{Rule: r, Incidents: incs, Options: o}
}

// A sweep tries the rule with each keep_firing_for beside its grid: its own
// marked now, shortest first, a longer keep with fewer firings and the same
// catch. The grid's rows are what they were without them.
func TestSweepKeeps(t *testing.T) {
	r := rules.Rule{Name: "Flap", Expr: "x > 0", For: 0}
	h := stepped{"x > 0": flapping}
	with, err := SweepRule(context.Background(), h, keepIn(r), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	in := keepIn(r)
	in.NoKeep = true
	without, err := SweepRule(context.Background(), h, in, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var keeps []time.Duration
	for _, k := range with.Keeps {
		keeps = append(keeps, k.Keep)
	}
	if want := []time.Duration{0, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour}; !slices.Equal(keeps, want) {
		t.Fatalf("keeps tried %v, want %v", keeps, want)
	}
	if !with.Keeps[0].Now || slices.ContainsFunc(with.Keeps[1:], func(k verdict.SweepRow) bool { return k.Now || k.Before }) {
		t.Errorf("the rule's own keep is the one marked now: %+v", with.Keeps)
	}
	if with.Keeps[0].Chosen.Firings != 15 || with.Keeps[1].Chosen.Firings != 1 {
		t.Errorf("firings with no keep and with 5m: %d, %d, want 15, 1", with.Keeps[0].Chosen.Firings, with.Keeps[1].Chosen.Firings)
	}
	if with.Keeps[0].Chosen.Caught != 1 || with.Keeps[1].Chosen.Caught != 1 {
		t.Errorf("caught with no keep and with 5m: %d, %d, want 1, 1", with.Keeps[0].Chosen.Caught, with.Keeps[1].Chosen.Caught)
	}
	if with.KeepWhyNot != "" || without.Keeps != nil {
		t.Errorf("why not %q, keeps without: %v", with.KeepWhyNot, without.Keeps)
	}
	// The grid is what it was: byte for byte.
	a, _ := json.Marshal(with.Rows)
	b, _ := json.Marshal(without.Rows)
	if string(a) != string(b) || with.NumberSwept != without.NumberSwept {
		t.Errorf("the grid's rows changed:\n%s\n%s", a, b)
	}
	// Its own keep's row is the grid's row for the rule as it is.
	for _, row := range with.Rows {
		if row.Now && !reflect.DeepEqual(row.Chosen, with.Keeps[0].Chosen) {
			t.Errorf("the rule as it is: %+v in the grid, %+v among the keeps", row.Chosen, with.Keeps[0].Chosen)
		}
	}
}

// The keep a rule had before a change is a row, marked; a keep shorter than
// an evaluation of the rule is not tried.
func TestSweepKeepsBeforeAndEvery(t *testing.T) {
	r := rules.Rule{Name: "Flap", Expr: "x > 0", KeepFiringFor: 5 * time.Minute}
	h := stepped{"x > 0": flapping}
	in := keepIn(r)
	before := 7 * time.Minute
	in.BeforeKeep, in.KeepOnly = &before, true
	rep, err := SweepRule(context.Background(), h, in, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Rows) != 0 {
		t.Errorf("a keep-only sweep has no grid: %d rows", len(rep.Rows))
	}
	var was, now []time.Duration
	for _, k := range rep.Keeps {
		if k.Before {
			was = append(was, k.Keep)
		}
		if k.Now {
			now = append(now, k.Keep)
		}
	}
	if !slices.Equal(was, []time.Duration{before}) || !slices.Equal(now, []time.Duration{5 * time.Minute}) {
		t.Errorf("before %v, now %v: %+v", was, now, rep.Keeps)
	}
	// Ten-minute evaluations: no keep under them but the rule's own.
	r2 := rules.Rule{Name: "Flap", Expr: "x > 0", KeepFiringFor: time.Minute}
	if got := keepsOf(r2, nil, 10*time.Minute); !slices.Equal(got, []time.Duration{time.Minute, 10 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour}) {
		t.Errorf("keeps at 10m: %v", got)
	}
}

// A rule whose source can't set one is told why, and has no rows.
func TestSweepKeepsNotSettable(t *testing.T) {
	h := stepped{"x > 0": flapping}
	for name, c := range map[string]struct {
		r   rules.Rule
		why string
	}{
		"google":  {rules.Rule{Name: "Flap", Expr: "x > 0", Cloud: "google"}, verdict.SweepKeepNoSource},
		"by hand": {rules.Rule{Name: "Flap", Expr: "x > 0", KeepFiringFor: 100 * 365 * 24 * time.Hour}, verdict.SweepKeepByHand},
	} {
		rep, err := SweepRule(context.Background(), h, keepIn(c.r), time.Minute)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if rep.KeepWhyNot != c.why || rep.Keeps != nil || len(rep.Rows) == 0 {
			t.Errorf("%s: why %q, %d keeps, %d rows", name, rep.KeepWhyNot, len(rep.Keeps), len(rep.Rows))
		}
	}
}

// Out of time, the grid's report stands and says the keeps weren't tried.
func TestSweepKeepsOutOfTime(t *testing.T) {
	r := rules.Rule{Name: "Flap", Expr: "x > 0"}
	// As many queries as the grid asks.
	count := &askLogStepped{stepped: stepped{"x > 0": flapping}}
	in := keepIn(r)
	in.NoKeep = true
	if _, err := SweepRule(context.Background(), count, in, time.Minute); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	h := &stopAfter{stepped{"x > 0": flapping}, count.n, cancel}
	rep, err := SweepRule(ctx, h, keepIn(r), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if rep.KeepWhyNot != verdict.SweepKeepTime || rep.Keeps != nil || len(rep.Rows) == 0 {
		t.Errorf("why %q, %d keeps, %d rows", rep.KeepWhyNot, len(rep.Keeps), len(rep.Rows))
	}
}

// askLogStepped counts the queries it is asked.
type askLogStepped struct {
	stepped
	n int
}

func (h *askLogStepped) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	h.n++
	return h.stepped.QueryRange(ctx, expr, start, end, step)
}

// stopAfter answers n queries, and ends its context at the next.
type stopAfter struct {
	stepped
	n      int
	cancel context.CancelFunc
}

func (h *stopAfter) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	if h.n == 0 {
		h.cancel()
		return nil, context.Canceled
	}
	h.n--
	return h.stepped.QueryRange(ctx, expr, start, end, step)
}

// A Grafana rule's keeps are a replay each; where time runs out and the sweep
// is partial, the keeps judged so far are the answer, and it says so.
func TestSweepKeepsGrafana(t *testing.T) {
	h := history{"x": {warm(at(map[string]string{"pod": "a"}, 1, 1, 0, 0, 1, 1, 0, 0, 1, 1, 1, 1), 0)}}
	r := grafanaRule(t, "        noDataState: OK")[0].Rules[0]
	in := keepIn(r)
	in.Options.To = t0.Add(11 * time.Minute)
	rep, err := SweepRule(context.Background(), h, in, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Keeps) != 6 || !rep.Keeps[0].Now || rep.Keeps[0].Chosen.Firings != 3 || rep.Keeps[2].Chosen.Firings != 1 {
		t.Errorf("%d keeps: %+v", len(rep.Keeps), rep.Keeps)
	}
	if rep.KeepWhyNot != "" {
		t.Errorf("why not: %q", rep.KeepWhyNot)
	}
}

// cutAfter answers n queries of h, then ends its context.
type cutAfter struct {
	h      History
	n      int
	cancel context.CancelFunc
}

func (c *cutAfter) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	if c.n == 0 {
		c.cancel()
		return nil, context.Canceled
	}
	c.n--
	return c.h.QueryRange(ctx, expr, start, end, step)
}

// A partial sweep that runs out of time among the keeps keeps those judged,
// the rule's own first; one that isn't partial has none.
func TestSweepKeepsGrafanaPartial(t *testing.T) {
	h := history{"x": {warm(at(map[string]string{"pod": "a"}, 1, 1, 0, 0, 1, 1, 0, 0, 1, 1, 1, 1), 0)}}
	r := grafanaRule(t, "        noDataState: OK")[0].Rules[0]
	count := &askLogHistory{History: h}
	in := keepIn(r)
	in.Options.To = t0.Add(11 * time.Minute)
	in.NoKeep = true
	if _, err := SweepRule(context.Background(), count, in, time.Minute); err != nil {
		t.Fatal(err)
	}
	grid := count.n
	count.n = 0
	in.NoKeep = false
	if _, err := SweepRule(context.Background(), count, in, time.Minute); err != nil {
		t.Fatal(err)
	}
	per := (count.n - grid) / 6
	for _, partial := range []bool{true, false} {
		ctx, cancel := context.WithCancel(context.Background())
		in.Partial = partial
		rep, err := SweepRule(ctx, &cutAfter{h, grid + 2*per, cancel}, in, time.Minute)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case partial && (len(rep.Keeps) < 1 || len(rep.Keeps) > 3 || !rep.Keeps[0].Now || rep.KeepWhyNot != verdict.SweepKeepPart):
			t.Errorf("partial: %d keeps, why %q", len(rep.Keeps), rep.KeepWhyNot)
		case !partial && (rep.Keeps != nil || rep.KeepWhyNot != verdict.SweepKeepTime):
			t.Errorf("not partial: %d keeps, why %q", len(rep.Keeps), rep.KeepWhyNot)
		}
	}
}

// askLogHistory counts the queries it is asked.
type askLogHistory struct {
	History
	n int
}

func (h *askLogHistory) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	h.n++
	return h.History.QueryRange(ctx, expr, start, end, step)
}
