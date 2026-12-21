package ledger

import (
	"context"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/verdict"
)

// The ledger counts the unjudged firings of rules an entry ties only to
// signals that keep no record as lapilli verdict does, of the same firings
// and signals: in the report and in each rule (UnjudgedNoRecordSignal).
func TestUnjudgedNoRecordSignalSameAsJudge(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	recordUnnamed(t, l)
	defs := []SignalDef{tieImpact, tiePayments}
	startedBefore(t, l, defs, paymentsOnly)
	o := namedOpts(t, l, paymentsOnly)
	// The windows from before tie to impact, which Errors isn't tied to:
	// its firing is no longer white by them.
	if _, err := l.SyncSignalSet(ctx, fixed(SignalSet{Defs: defs, Entries: paymentsOnly, Lead: 20 * time.Minute}, opts.Match)); err != nil {
		t.Fatal(err)
	}
	if err := l.JudgePending(ctx, o); err != nil {
		t.Fatal(err)
	}
	o.From, o.To = t0, t0.Add(14*24*time.Hour)
	got, err := l.Report(ctx, o.From, o.To, o, true)
	if err != nil {
		t.Fatal(err)
	}
	var plain []firing.Firing
	for _, f := range got.Firings {
		plain = append(plain, f.Firing)
	}
	want := verdict.Judge(nil, plain, nil, o)
	if want.UnjudgedNoRecordSignal != 2 || want.Unjudged != 2 {
		t.Fatalf("verdict.Judge: %d of %d unjudged, %d of them by a signal that keeps no record; want 2, 2", want.Unjudged, len(want.Firings), want.UnjudgedNoRecordSignal)
	}
	if got.UnjudgedNoRecordSignal != want.UnjudgedNoRecordSignal || got.Unjudged != want.Unjudged {
		t.Errorf("the ledger: %d of %d unjudged by a signal that keeps no record, verdict %d of %d", got.UnjudgedNoRecordSignal, got.Unjudged, want.UnjudgedNoRecordSignal, want.Unjudged)
	}
	if len(got.Rules) != len(want.Rules) {
		t.Fatalf("rules: %d, want %d", len(got.Rules), len(want.Rules))
	}
	for i, r := range want.Rules {
		if g := got.Rules[i]; g.Rule != r.Rule || g.UnjudgedNoRecordSignal != r.UnjudgedNoRecordSignal || g.Unjudged != r.Unjudged {
			t.Errorf("%s: ledger %d of %d, verdict %d of %d", r.Rule, g.UnjudgedNoRecordSignal, g.Unjudged, r.UnjudgedNoRecordSignal, r.Unjudged)
		}
	}
}

// A firing of a rule tied only to a signal that keeps no record is judged
// when an incident was written down in the two weeks before it, though
// reading the signal doesn't judge it; the ledger says so as verdict.Judge
// does, and counts as unjudged by it only the firing with none before it.
func TestStandInJudgedByIncidentSameAsJudge(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	written := incident.Incident{ID: "INC-1", Start: t0.Add(time.Hour), End: t0.Add(2 * time.Hour), Labels: incident.Labels{"service": {"search"}}}
	if _, err := l.SyncFile(ctx, []incident.Incident{written}, opts); err != nil {
		t.Fatal(err)
	}
	fs := []firing.Firing{
		// Not what the incident is of, three days after it: judged, black.
		{Rule: "Errors", Labels: map[string]string{"service": "checkout"}, Start: t0.Add(3 * 24 * time.Hour), End: t0.Add(3*24*time.Hour + 10*time.Minute)},
		// Five weeks after it: nothing before it to judge it by.
		{Rule: "Errors", Labels: map[string]string{"service": "checkout"}, Start: t0.Add(35 * 24 * time.Hour), End: t0.Add(35*24*time.Hour + 10*time.Minute)},
	}
	to := t0.Add(42 * 24 * time.Hour)
	record(t, l, t0, to, fs)
	startedBefore(t, l, []SignalDef{tiePayments}, paymentsOnly)
	o := namedOpts(t, l, paymentsOnly)
	o.From, o.To = t0, to
	got, err := l.Report(ctx, o.From, o.To, o, true)
	if err != nil {
		t.Fatal(err)
	}
	want := verdict.Judge(nil, fs, []incident.Incident{written}, o)
	for name, r := range map[string]*verdict.Report{"ledger": got, "verdict": want} {
		if len(r.Firings) != 2 || r.Firings[0].NoRecord || !r.Firings[1].NoRecord || r.Firings[0].White {
			t.Errorf("%s: firings %+v; want the first judged and black, the second unjudged", name, r.Firings)
		}
		if r.Unjudged != 1 || r.UnjudgedNoRecordSignal != 1 {
			t.Errorf("%s: %d unjudged, %d of them by a signal that keeps no record; want 1, 1", name, r.Unjudged, r.UnjudgedNoRecordSignal)
		}
	}
}
