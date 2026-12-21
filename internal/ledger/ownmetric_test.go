package ledger

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/graph"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// ownShares are the metrics a rule and a signal both read, in the world
// below: Errors and Mixed read the errors signal's metric, Latency and Mixed
// the latency signal's; Other reads neither.
var ownShares = map[[2]string][]string{
	{"Errors", "errors"}:   {"errors_total"},
	{"Mixed", "errors"}:    {"errors_total"},
	{"Mixed", "latency"}:   {"latency_seconds"},
	{"Latency", "latency"}: {"latency_seconds"},
}

func ownFunc(rule, signal string) []string { return ownShares[[2]string{rule, signal}] }

func ownAt(h, m int) time.Time {
	return t0.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute)
}

func ownFiring(rule, svc string, h, m int) firing.Firing {
	return firing.Firing{Rule: rule, Labels: map[string]string{"service": svc}, Start: ownAt(h, m), End: ownAt(h, m+5)}
}

func ownWindow(signal, id, svc string, h int) incident.Incident {
	return incident.Incident{ID: id, Signal: signal, Candidate: true, Start: ownAt(h, 10), End: ownAt(h, 50), Labels: incident.Labels{"service": {svc}}}
}

// ownLedger keeps a week of two named signals' windows and firings, each of
// a way a catch is judged: errors windows (impact-errors-N) and latency
// ones, by service.
//
//	checkout: an errors window; Errors, Mixed (shares it) and Other (doesn't)
//	cart:     an errors window confirmed as an incident
//	search:   an errors window dismissed
//	pay:      an errors window and an incident written down over it
//	real:     no window; "This was real" wrote an incident
//	both:     an errors and a latency window; Mixed shares both, Errors only one
//	uns:      a latency window Errors was said unrelated to, then an errors window
type ownKept struct {
	l   *Ledger
	fs  []firing.Firing
	end time.Time
}

func ownLedger(t *testing.T) ownKept {
	t.Helper()
	ctx := context.Background()
	l := open(t, time.UTC)
	defs := []SignalDef{
		{Name: "errors", Expr: "errors_total > 1", For: 5 * time.Minute, Record: true},
		{Name: "latency", Expr: "latency_seconds > 2", For: 5 * time.Minute, Record: true},
	}
	if _, err := l.SyncSignals(ctx, defs, nil, opts.Match, opts.Lead); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Put(ctx, incident.Incident{ID: "INC-PAY", Title: "pay down", Start: ownAt(3, 0), End: ownAt(4, 0), Labels: incident.Labels{"service": {"pay"}}}, "ana", opts); err != nil {
		t.Fatal(err)
	}
	fs := []firing.Firing{
		ownFiring("Errors", "checkout", 0, 12), ownFiring("Mixed", "checkout", 0, 14), ownFiring("Other", "checkout", 0, 15), ownFiring("Latency", "checkout", 0, 16),
		ownFiring("Errors", "cart", 1, 12),
		ownFiring("Errors", "search", 2, 12),
		ownFiring("Errors", "pay", 3, 15),
		ownFiring("Errors", "real", 6, 0),
		ownFiring("Mixed", "both", 5, 15), ownFiring("Errors", "both", 5, 20),
		ownFiring("Errors", "uns", 7, 20),
	}
	end := t0.Add(7 * 24 * time.Hour)
	seen := seenOfValues([]string{"service"}, "checkout", "cart", "search", "pay", "both", "uns")
	record := func(errs, lats []incident.Incident) {
		t.Helper()
		f := Found{From: t0, To: end, Firings: fs, Run: Run{Kind: "test", Started: end, Finished: end, From: t0, To: end},
			Signals: []SignalRead{
				{Name: "errors", Criterion: "c1", Since: t0.Add(-time.Hour), From: t0, Windows: errs, Seen: seen},
				{Name: "latency", Criterion: "c2", Since: t0.Add(-time.Hour), From: t0, Windows: lats, Seen: seen},
			}}
		if err := l.Record(ctx, f, opts); err != nil {
			t.Fatal(err)
		}
	}
	errs := []incident.Incident{ownWindow("errors", "impact-errors-1", "checkout", 0), ownWindow("errors", "impact-errors-2", "cart", 1),
		ownWindow("errors", "impact-errors-3", "search", 2), ownWindow("errors", "impact-errors-4", "pay", 3), ownWindow("errors", "impact-errors-5", "both", 5)}
	lats := []incident.Incident{ownWindow("latency", "impact-latency-1", "both", 5), ownWindow("latency", "impact-latency-2", "uns", 7)}
	record(errs, lats)
	// People: the cart window confirmed, the search one dismissed, "This
	// was real" on a firing no window caught; and Errors on uns said
	// unrelated to the latency window, the only one there is, then the
	// errors window found.
	windowOf := func(signal, svc string) string {
		t.Helper()
		ins, err := l.Incidents(ctx, t0, end, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, in := range ins {
			if in.Origin == "impact" && in.Signal == signal && slices.Equal(in.Labels["service"], []string{svc}) {
				return in.ID
			}
		}
		t.Fatalf("no window of %s on %s", signal, svc)
		return ""
	}
	if _, err := l.Decide(ctx, windowOf("errors", "cart"), "confirmed", "", "ana", opts); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Decide(ctx, windowOf("errors", "search"), "dismissed", "", "ana", opts); err != nil {
		t.Fatal(err)
	}
	by := func(rule, svc string) FiringKey {
		for _, f := range firingsOf(t, l) {
			if f.Rule == rule && f.Labels["service"] == svc {
				return keyOfFiring(f)
			}
		}
		t.Fatalf("no firing %s %s", rule, svc)
		return FiringKey{}
	}
	if _, _, err := l.Real(ctx, by("Errors", "real"), editorBy(), opts); err != nil {
		t.Fatal(err)
	}
	if _, err := l.SetVerdict(ctx, by("Errors", "uns"), VerdictChange{Unrelated: yes()}, editorBy(), opts); err != nil {
		t.Fatal(err)
	}
	errs = append(errs, ownWindow("errors", "impact-errors-6", "uns", 7))
	record(errs, lats)
	return ownKept{l: l, fs: fs, end: end}
}

func firingsOf(t *testing.T, l *Ledger) []Firing {
	t.Helper()
	fs, err := l.Firings(context.Background(), FiringQuery{From: t0, To: t0.Add(7 * 24 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	return fs
}

func ownKey(rule string, labels map[string]string, start time.Time) string {
	return fmt.Sprintf("%s %v %s", rule, labels, start.Format(time.RFC3339))
}

// What the ledger reads of the firings judged only by a signal that reads a
// metric the rule reads too: by case, each rule's count and metrics, and
// each firing's.
func TestOwnMetricOfCases(t *testing.T) {
	k := ownLedger(t)
	o := namedOpts(t, k.l, nil)
	o.OwnMetric = ownFunc
	read := map[string]bool{"Errors": true, "Mixed": true, "Latency": true}
	got, err := k.l.OwnMetricOf(context.Background(), t0, k.end, o, read, true)
	if err != nil || got.Cut {
		t.Fatal(got.Cut, err)
	}
	by := map[string]string{}
	for _, f := range firingsOf(t, k.l) {
		if names, ok := got.Firings[f.ID]; ok {
			by[ownKey(f.Rule, f.Labels, f.Start)] = fmt.Sprint(names)
		}
	}
	want := map[string]string{
		// checkout: Errors and Mixed, but not Latency (the window is errors')
		ownKey("Errors", map[string]string{"service": "checkout"}, ownAt(0, 12)): "[errors_total]",
		ownKey("Mixed", map[string]string{"service": "checkout"}, ownAt(0, 14)):  "[errors_total]",
		// both: Mixed reads both signals' metrics; Errors one of them only
		ownKey("Mixed", map[string]string{"service": "both"}, ownAt(5, 15)): "[errors_total latency_seconds]",
		// uns: the latency window it was said unrelated to doesn't count
		ownKey("Errors", map[string]string{"service": "uns"}, ownAt(7, 20)): "[errors_total]",
	}
	if fmt.Sprint(by) != fmt.Sprint(want) {
		t.Errorf("firings\n got %v\nwant %v", by, want)
	}
	if got.Rules["Errors"].White != 2 || fmt.Sprint(got.Rules["Errors"].Names) != "[errors_total]" ||
		got.Rules["Mixed"].White != 2 || fmt.Sprint(got.Rules["Mixed"].Names) != "[errors_total latency_seconds]" || len(got.Rules) != 2 {
		t.Errorf("rules: %+v", got.Rules)
	}
	// Without asking for the firings, only the counts.
	again, err := k.l.OwnMetricOf(context.Background(), t0, k.end, o, read, false)
	if err != nil || again.Firings != nil || again.Rules["Mixed"].White != 2 {
		t.Errorf("counts alone: %+v %v", again, err)
	}
	// A rule not read isn't counted.
	one, err := k.l.OwnMetricOf(context.Background(), t0, k.end, o, map[string]bool{"Mixed": true}, false)
	if err != nil || len(one.Rules) != 1 || one.Rules["Mixed"].White != 2 {
		t.Errorf("one rule: %+v %v", one, err)
	}
	// And a span counts the firings that started in it alone.
	late, err := k.l.OwnMetricOf(context.Background(), ownAt(5, 0), k.end, o, read, false)
	if err != nil || len(late.Rules) != 2 || late.Rules["Errors"].White != 1 || late.Rules["Mixed"].White != 1 {
		t.Errorf("from 05:00: %+v %v", late, err)
	}
	if none, err := k.l.OwnMetricOf(context.Background(), ownAt(8, 0), k.end, o, read, false); err != nil || len(none.Rules) != 0 {
		t.Errorf("after them: %+v %v", none, err)
	}
}

// Nothing is read when no rule shares a metric with a signal, nor without a
// function that says which do: not a query, so a ledger that can't be read
// answers nothing and no error.
func TestOwnMetricOfReadsNothing(t *testing.T) {
	k := ownLedger(t)
	o := namedOpts(t, k.l, nil)
	o.OwnMetric = ownFunc
	rules := OwnRulesOf(o, []string{"Other", "Nobody"})
	if len(rules) != 0 {
		t.Fatalf("rules that share: %v", rules)
	}
	if rs := OwnRulesOf(o, []string{"Other", "Mixed", "Latency"}); !rs["Mixed"] || !rs["Latency"] || rs["Other"] {
		t.Errorf("rules that share: %v", rs)
	}
	if rs := OwnRulesOf(opts, []string{"Mixed"}); rs != nil {
		t.Errorf("with no function: %v", rs)
	}
	k.l.Close()
	if got, err := k.l.OwnMetricOf(context.Background(), t0, k.end, o, rules, true); err != nil || len(got.Rules) != 0 || got.Cut {
		t.Errorf("no rule read: %+v %v", got, err)
	}
	if _, err := k.l.OwnMetricOf(context.Background(), t0, k.end, o, map[string]bool{"Mixed": true}, true); err == nil {
		t.Error("a rule read from a ledger that is closed: no error, so the test shows nothing")
	}
	o.OwnMetric = nil
	if got, err := k.l.OwnMetricOf(context.Background(), t0, k.end, o, map[string]bool{"Mixed": true}, true); err != nil || len(got.Rules) != 0 {
		t.Errorf("no function: %+v %v", got, err)
	}
}

// A bound hit says nothing for the span, not a part of it.
func TestOwnMetricOfBounds(t *testing.T) {
	k := ownLedger(t)
	o := namedOpts(t, k.l, nil)
	o.OwnMetric = ownFunc
	read := map[string]bool{"Errors": true, "Mixed": true, "Latency": true}
	ctx := context.Background()
	whole, err := k.l.OwnMetricOf(ctx, t0, k.end, o, read, true)
	if err != nil || whole.Cut || len(whole.Rules) == 0 {
		t.Fatalf("unbounded: %+v %v", whole, err)
	}
	for name, set := range map[string]func(n int) func(){
		"rows":   func(n int) func() { was := OwnRows; OwnRows = n; return func() { OwnRows = was } },
		"checks": func(n int) func() { was := OwnChecks; OwnChecks = n; return func() { OwnChecks = was } },
		"spans":  func(n int) func() { was := OwnSpans; OwnSpans = n; return func() { OwnSpans = was } },
	} {
		// At the bound exactly it reads in full, one under it is cut.
		count := map[string]int{}
		for n := 1; n < 200; n++ {
			undo := set(n)
			got, err := k.l.OwnMetricOf(ctx, t0, k.end, o, read, true)
			undo()
			if err != nil {
				t.Fatal(err)
			}
			if got.Cut {
				if len(got.Rules) != 0 || len(got.Firings) != 0 {
					t.Errorf("%s %d: cut, yet said %+v", name, n, got)
				}
				continue
			}
			if fmt.Sprint(got.Rules) != fmt.Sprint(whole.Rules) {
				t.Errorf("%s %d: not cut, yet %v, want %v", name, n, got.Rules, whole.Rules)
			}
			count[name] = n
			break
		}
		if count[name] <= 1 {
			t.Errorf("%s: the whole is read with a bound of %d: the test cuts nothing", name, count[name])
		}
	}
}

// What the ledger says of the report and its firings is what verdict.Judge
// says of the same firings, incidents and people's words (docs/design/
// ownmetric.md): the confirmed window, the dismissed one, one written down,
// "This was real", the unrelated word and two signals.
func TestOwnMetricSameAsJudge(t *testing.T) {
	ctx := context.Background()
	k := ownLedger(t)
	o := namedOpts(t, k.l, nil)
	o.OwnMetric = ownFunc
	got, err := k.l.Report(ctx, t0, k.end, o, true)
	if err != nil {
		t.Fatal(err)
	}
	// Judge, of the incidents the ledger judges against and what people said.
	ins, err := k.l.Incidents(ctx, t0, k.end, false)
	if err != nil {
		t.Fatal(err)
	}
	var incs []incident.Incident
	for _, in := range ins {
		if in.Counts {
			incs = append(incs, in.Incident)
		}
	}
	says, err := k.l.ReplayVerdicts(ctx, t0, k.end)
	if err != nil {
		t.Fatal(err)
	}
	jo := o
	jo.From, jo.To, jo.Verdicts = t0, k.end, says
	known := []rules.Rule{{Name: "Errors"}, {Name: "Mixed"}, {Name: "Latency"}, {Name: "Other"}}
	want := verdict.Judge(known, slices.Clone(k.fs), incs, jo)
	if want.WhiteOwnMetric != 4 {
		t.Fatalf("Judge says %d, not the 4 the world is made for: %+v", want.WhiteOwnMetric, want.Firings)
	}
	if got.WhiteOwnMetric != want.WhiteOwnMetric {
		t.Errorf("report: %d, Judge %d", got.WhiteOwnMetric, want.WhiteOwnMetric)
	}
	rules := func(r *verdict.Report) map[string]int {
		m := map[string]int{}
		for _, rr := range r.Rules {
			if rr.WhiteOwnMetric > 0 {
				m[rr.Rule] = rr.WhiteOwnMetric
			}
		}
		return m
	}
	if fmt.Sprint(rules(got)) != fmt.Sprint(rules(want)) {
		t.Errorf("rules: %v, Judge %v", rules(got), rules(want))
	}
	firings := func(r *verdict.Report) map[string]string {
		m := map[string]string{}
		for _, j := range r.Firings {
			if j.OwnMetric != nil {
				m[ownKey(j.Rule, j.Labels, j.Start)] = fmt.Sprint(j.OwnMetric)
			}
		}
		return m
	}
	if fmt.Sprint(firings(got)) != fmt.Sprint(firings(want)) || len(firings(got)) != 4 {
		t.Errorf("firings\n got %v\nwant %v", firings(got), firings(want))
	}
	// Left out, nothing is read and the report is what it was.
	plain, err := k.l.Report(ctx, t0, k.end, namedOpts(t, k.l, nil), true)
	if err != nil {
		t.Fatal(err)
	}
	if plain.WhiteOwnMetric != 0 || len(firings(plain)) != 0 || len(rules(plain)) != 0 {
		t.Errorf("with no function: %d %v", plain.WhiteOwnMetric, firings(plain))
	}
	// ReportFirings gives the same firings the same metrics.
	fs, _, err := k.l.ReportFirings(ctx, t0, k.end, o, nil, nil, 100)
	if err != nil {
		t.Fatal(err)
	}
	if m := firings(&verdict.Report{Firings: fs}); fmt.Sprint(m) != fmt.Sprint(firings(want)) {
		t.Errorf("ReportFirings\n got %v\nwant %v", m, firings(want))
	}
	// And a report without its firings has the counts.
	bare, err := k.l.Report(ctx, t0, k.end, o, false)
	if err != nil {
		t.Fatal(err)
	}
	if bare.WhiteOwnMetric != 4 || len(bare.Firings) != 0 {
		t.Errorf("without firings: %d", bare.WhiteOwnMetric)
	}
}

// A firing that caught by the service graph too was judged by more than a
// window on its own metric: it isn't counted, as verdict.Judge doesn't.
func TestOwnMetricByGraphToo(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	defs := []SignalDef{{Name: "errors", Expr: "errors_total > 1", For: 5 * time.Minute, Record: true}}
	if _, err := l.SyncSignals(ctx, defs, nil, opts.Match, opts.Lead); err != nil {
		t.Fatal(err)
	}
	b := graph.NewBuilder()
	b.Add(ownAt(1, 0), "checkout", "payments-db")
	b.Add(ownAt(2, 0), "checkout", "payments-db")
	g := b.Graph()
	// At 01:00 payments-db's window alone; at 02:00 checkout's too, which
	// calls it.
	fs := []firing.Firing{ownFiring("Errors", "payments-db", 1, 12), ownFiring("Errors", "payments-db", 2, 12)}
	windows := []incident.Incident{ownWindow("errors", "impact-errors-1", "payments-db", 1), ownWindow("errors", "impact-errors-2", "payments-db", 2),
		ownWindow("errors", "impact-errors-3", "checkout", 2)}
	end := t0.Add(7 * 24 * time.Hour)
	if err := l.Record(ctx, Found{From: t0, To: end, Firings: fs, Edges: &EdgesRead{Graph: g, From: t0, To: end}, Run: Run{Kind: "test", Started: end, Finished: end, From: t0, To: end},
		Signals: []SignalRead{{Name: "errors", Criterion: "c1", Since: t0.Add(-time.Hour), From: t0, Windows: windows, Seen: seenOfValues([]string{"service"}, "payments-db", "checkout")}}}, depended(opts, nil)); err != nil {
		t.Fatal(err)
	}
	o := namedOpts(t, l, nil)
	o.OwnMetric = ownFunc
	for name, x := range map[string]struct {
		o    verdict.Options
		want int
	}{"with the graph": {depended(o, nil), 1}, "without it": {o, 2}} {
		got, err := l.OwnMetricOf(ctx, t0, end, x.o, map[string]bool{"Errors": true}, false)
		if err != nil || got.Rules["Errors"].White != x.want {
			t.Errorf("%s: %+v %v, want %d", name, got, err, x.want)
		}
	}
	jo := depended(o, g)
	jo.From, jo.To = t0, end
	if rep := verdict.Judge([]rules.Rule{{Name: "Errors"}}, fs, windows, jo); rep.WhiteOwnMetric != 1 {
		t.Errorf("Judge says %d, want 1", rep.WhiteOwnMetric)
	}
}

// The report says nothing when a bound is hit, and says it was cut.
func TestOwnMetricReportCut(t *testing.T) {
	k := ownLedger(t)
	o := namedOpts(t, k.l, nil)
	o.OwnMetric = ownFunc
	defer func(n int) { OwnRows = n }(OwnRows)
	OwnRows = 1
	rep, err := k.l.Report(context.Background(), t0, k.end, o, true)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OwnMetricCut || rep.WhiteOwnMetric != 0 {
		t.Errorf("cut %v, count %d", rep.OwnMetricCut, rep.WhiteOwnMetric)
	}
	for _, j := range rep.Firings {
		if j.OwnMetric != nil {
			t.Errorf("%s said %v on a read that was cut", j.Rule, j.OwnMetric)
		}
	}
}
