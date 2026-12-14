package ledger

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/verdict"
)

// linkLedger is a ledger replayed to the end of 2026-11-02, with Errors on
// checkout and search, a rule told apart by severity, a firing still on,
// and a cloud's alarm.
func linkLedger(t *testing.T) *Ledger {
	t.Helper()
	l := open(t, time.UTC)
	if _, err := l.Put(context.Background(), incident.Incident{ID: "INC-12", Title: "checkout 5xx", Start: vAt(14, 10), End: vAt(14, 40),
		Labels: incident.Labels{"service": {"checkout"}}}, "ana", opts); err != nil {
		t.Fatal(err)
	}
	record(t, l, t0, t0.Add(24*time.Hour), []firing.Firing{
		{Rule: "Errors", Labels: map[string]string{"service": "checkout", "pod": "a"}, Start: vAt(14, 12), End: vAt(14, 30)},
		{Rule: "Errors", Labels: map[string]string{"service": "search", "pod": "b"}, Start: vAt(14, 12), End: vAt(14, 30)},
		{Rule: "Errors", Labels: map[string]string{"service": "checkout", "pod": "a"}, Start: vAt(16, 0), End: vAt(16, 30)},
		{Rule: "HighErrorRate [severity=critical]", Labels: map[string]string{"severity": "critical"}, Start: vAt(10, 0), End: vAt(10, 30)},
		{Rule: "HighErrorRate [severity=warning]", Labels: map[string]string{"severity": "warning"}, Start: vAt(10, 0), End: vAt(10, 30)},
		{Rule: "Stuck", Labels: map[string]string{"service": "cart"}, Start: vAt(9, 0)},
		{Rule: "Long", Labels: map[string]string{"v": strings.Repeat("x", 600)}, Start: vAt(9, 0), End: vAt(9, 5)},
		{Rule: "Twice", Labels: map[string]string{"service": "checkout"}, Start: vAt(12, 0), End: vAt(12, 1)},
		{Rule: "Twice", Labels: map[string]string{"service": "checkout"}, Start: vAt(12, 4), End: vAt(12, 5)},
	})
	putFirings(t, l, "cloudwatch-prod", t0, t0.Add(24*time.Hour), []firing.Firing{
		{Rule: "disk-full", Labels: map[string]string{"alarm_id": "arn:aws:cloudwatch:x:1:alarm:disk-full", "volume": "v1"}, Start: vAt(3, 0), End: vAt(3, 10)},
		{Rule: "disk-full", Labels: map[string]string{"alarm_id": "arn:aws:cloudwatch:x:1:alarm:disk-full", "volume": "v1"}, Start: vAt(5, 0), End: vAt(5, 10)},
	})
	return l
}

func linkOf(t *testing.T, l *Ledger, q LinkQuery) LinkMatch {
	t.Helper()
	if q.Within == nil {
		q.Within = twoMinutes
	}
	m, err := l.FiringsForLink(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func linkLabelsOf(kv ...string) map[string]string {
	m := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[kv[i]] = kv[i+1]
	}
	return m
}

func TestLinkFindsByStart(t *testing.T) {
	l := linkLedger(t)
	// External labels and the alert's name, which the firing doesn't carry,
	// are passed over.
	link := linkLabelsOf("alertname", "Errors", "service", "checkout", "pod", "a", "prometheus", "p-0", "grafana_folder", "x")
	for _, c := range []struct {
		name  string
		start time.Time
		state LinkState
	}{
		{"on the start", vAt(14, 12), LinkFound},
		{"two evaluations before", vAt(14, 10), LinkFound},
		{"two evaluations after", vAt(14, 14), LinkFound},
		{"three", vAt(14, 15), LinkNone},
	} {
		m := linkOf(t, l, LinkQuery{Alert: "Errors", Labels: link, Start: c.start})
		if m.State != c.state {
			t.Errorf("%s: %s, not %s", c.name, m.State, c.state)
		}
		if c.state == LinkFound && (len(m.Firings) != 1 || !m.Exact || !m.Firings[0].Start.Equal(vAt(14, 12)) || m.Firings[0].Labels["service"] != "checkout") {
			t.Errorf("%s: found %+v, exact %v", c.name, m.Firings, m.Exact)
		}
		if c.state == LinkNone && (len(m.Near) == 0 || !m.Near[0].Start.Equal(vAt(14, 12))) {
			t.Errorf("%s: near %+v, not the firing at 14:12 first", c.name, m.Near)
		}
	}
}

func TestLinkFindsByAtAndNow(t *testing.T) {
	l := linkLedger(t)
	link := linkLabelsOf("service", "checkout", "pod", "a")
	m := linkOf(t, l, LinkQuery{Alert: "Errors", Labels: link, At: vAt(14, 20)})
	if m.State != LinkFound || !m.Firings[0].Start.Equal(vAt(14, 12)) {
		t.Errorf("at 14:20: %s %+v", m.State, m.Firings)
	}
	if m := linkOf(t, l, LinkQuery{Alert: "Errors", Labels: link, At: vAt(14, 40)}); m.State != LinkNone {
		t.Errorf("at 14:40, after it ended: %s", m.State)
	}
	// With neither, the latest that started; one still on over those.
	m = linkOf(t, l, LinkQuery{Alert: "Errors", Labels: link})
	if m.State != LinkFound || !m.Firings[0].Start.Equal(vAt(16, 0)) {
		t.Errorf("latest: %s %+v", m.State, m.Firings)
	}
	m = linkOf(t, l, LinkQuery{Alert: "Stuck"})
	if m.State != LinkFound || !m.Firings[0].End.IsZero() {
		t.Errorf("on now: %s %+v", m.State, m.Firings)
	}
}

func TestLinkRulesToldApart(t *testing.T) {
	l := linkLedger(t)
	m := linkOf(t, l, LinkQuery{Alert: "HighErrorRate", Labels: linkLabelsOf("alertname", "HighErrorRate", "severity", "critical"), Start: vAt(10, 0)})
	if m.State != LinkFound || m.Firings[0].Rule != "HighErrorRate [severity=critical]" {
		t.Errorf("by severity: %s %+v", m.State, m.Firings)
	}
	// Without it, both agree and neither is picked.
	m = linkOf(t, l, LinkQuery{Alert: "HighErrorRate", Labels: linkLabelsOf("alertname", "HighErrorRate"), Start: vAt(10, 0)})
	if m.State != LinkSeveral || len(m.Firings) != 2 {
		t.Errorf("without severity: %s %+v", m.State, m.Firings)
	}
}

func TestLinkAgreeingIsNeverFound(t *testing.T) {
	l := linkLedger(t)
	// A label left out of the link: one firing agrees, and isn't picked.
	m := linkOf(t, l, LinkQuery{Alert: "Errors", Labels: linkLabelsOf("service", "checkout"), Start: vAt(14, 12)})
	if m.State != LinkSeveral || len(m.Firings) != 1 {
		t.Errorf("a label left out: %s %+v", m.State, m.Firings)
	}
	m = linkOf(t, l, LinkQuery{Alert: "Errors", Labels: linkLabelsOf("team", "x"), Start: vAt(14, 12)})
	if m.State != LinkSeveral || len(m.Firings) != 2 {
		t.Errorf("no label in common: %s %+v", m.State, m.Firings)
	}
}

func TestLinkTwoAtOneDistance(t *testing.T) {
	l := linkLedger(t)
	m := linkOf(t, l, LinkQuery{Alert: "Twice", Labels: linkLabelsOf("service", "checkout"), Start: vAt(12, 2)})
	if m.State != LinkSeveral || len(m.Firings) != 2 {
		t.Errorf("two exact at one distance: %s %+v", m.State, m.Firings)
	}
	m = linkOf(t, l, LinkQuery{Alert: "Twice", Labels: linkLabelsOf("service", "checkout"), Start: vAt(12, 3)})
	if m.State != LinkFound || !m.Firings[0].Start.Equal(vAt(12, 4)) {
		t.Errorf("the nearer: %s %+v", m.State, m.Firings)
	}
}

func TestLinkCloudAlarm(t *testing.T) {
	l := linkLedger(t)
	// A fixed link says no time: the latest, and not as an exact tie.
	m := linkOf(t, l, LinkQuery{Alert: "disk-full", Source: "cloudwatch-prod"})
	if m.State != LinkFound || m.Exact || !m.Firings[0].Start.Equal(vAt(5, 0)) {
		t.Errorf("fixed: %s exact %v %+v", m.State, m.Exact, m.Firings)
	}
	// By its alarm's id and a time it was on, as OCI's link gives, whatever
	// title the alert has.
	m = linkOf(t, l, LinkQuery{Alert: "another title", Source: "cloudwatch-prod",
		Labels: linkLabelsOf("alarm_id", "arn:aws:cloudwatch:x:1:alarm:disk-full"), At: vAt(3, 5)})
	if m.State != LinkFound || !m.Firings[0].Start.Equal(vAt(3, 0)) {
		t.Errorf("by alarm_id: %s %+v", m.State, m.Firings)
	}
}

func TestLinkNotRecordedAndUnknownRule(t *testing.T) {
	l := linkLedger(t)
	cur := t0.Add(24 * time.Hour)
	m := linkOf(t, l, LinkQuery{Alert: "Errors", Start: cur.Add(5 * time.Minute)})
	if m.State != LinkNotRecorded || !m.Cursor.Equal(cur) {
		t.Errorf("after the cursor: %s %v", m.State, m.Cursor)
	}
	// Within two evaluations of the cursor, the next run may still record it.
	if m := linkOf(t, l, LinkQuery{Alert: "Errors", Start: cur.Add(-time.Minute)}); m.State != LinkNotRecorded {
		t.Errorf("a minute before the cursor: %s", m.State)
	}
	if m := linkOf(t, l, LinkQuery{Alert: "Errors", Start: cur.Add(-time.Hour)}); m.State != LinkNone {
		t.Errorf("an hour before the cursor: %s", m.State)
	}
	for _, q := range []LinkQuery{{Alert: "Nothing", Start: vAt(14, 12)}, {Alert: "", Start: vAt(14, 12)}, {Alert: "errors"}} {
		if m := linkOf(t, l, q); m.State != LinkNone || len(m.Rules) != 0 || len(m.Near) != 0 {
			t.Errorf("%q: %s %v %+v", q.Alert, m.State, m.Rules, m.Near)
		}
	}
}

// A value past the length kept is cut as the firing's was.
func TestLinkLongValue(t *testing.T) {
	l := linkLedger(t)
	m := linkOf(t, l, LinkQuery{Alert: "Long", Labels: linkLabelsOf("v", strings.Repeat("x", 600)), Start: vAt(9, 0)})
	if m.State != LinkFound || !m.Exact {
		t.Errorf("%s %+v", m.State, m.Firings)
	}
	if m := linkOf(t, l, LinkQuery{Alert: "Long", Labels: linkLabelsOf("v", strings.Repeat("x", 599)), Start: vAt(9, 0)}); m.State != LinkNone {
		t.Errorf("another value cut: %s", m.State)
	}
}

func TestLinkMoreThanItLists(t *testing.T) {
	l := open(t, time.UTC)
	var fs []firing.Firing
	for i := range MaxLinkFirings + 1 {
		fs = append(fs, firing.Firing{Rule: "Noisy", Labels: map[string]string{"pod": fmt.Sprint(i)}, Start: vAt(8, 0), End: vAt(8, 5)})
	}
	record(t, l, t0, t0.Add(24*time.Hour), fs)
	m := linkOf(t, l, LinkQuery{Alert: "Noisy", Labels: linkLabelsOf("pod", "3"), Start: vAt(8, 0)})
	if m.State != LinkSeveral || !m.More || len(m.Firings) != 0 {
		t.Errorf("%s more %v, %d listed", m.State, m.More, len(m.Firings))
	}
	// With no time, the latest read stand for them.
	m = linkOf(t, l, LinkQuery{Alert: "Noisy", Labels: linkLabelsOf("pod", "3")})
	if m.More || m.State != LinkFound {
		t.Errorf("no time: %s more %v", m.State, m.More)
	}
}

func TestLinkCaughtAndWindow(t *testing.T) {
	l := linkLedger(t)
	m := linkOf(t, l, LinkQuery{Alert: "Errors", Labels: linkLabelsOf("service", "checkout", "pod", "a"), Start: vAt(14, 12)})
	got, err := l.CaughtByFiring(context.Background(), m.Firings[0], opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "INC-12" || got[0].Delay != 2*time.Minute {
		t.Errorf("caught %+v", got)
	}
	later := linkOf(t, l, LinkQuery{Alert: "Errors", Labels: linkLabelsOf("service", "checkout", "pod", "a"), Start: vAt(16, 0)})
	prev, err := l.PreviousStart(context.Background(), later.Firings[0])
	if err != nil || !prev.Equal(vAt(14, 12)) {
		t.Errorf("previous %v %v", prev, err)
	}
	if title, err := l.ExcusedBy(context.Background(), later.Firings[0]); err != nil || title != "" {
		t.Errorf("excused by %q %v", title, err)
	}
	if _, err := l.PutWindow(context.Background(), Window{Title: "release", Start: vAt(15, 0), End: vAt(17, 0)}, "ana", opts); err != nil {
		t.Fatal(err)
	}
	if title, err := l.ExcusedBy(context.Background(), later.Firings[0]); err != nil || title != "release" {
		t.Errorf("excused by %q %v", title, err)
	}
}

// A firing whose labels were folded past 4 KB is opened by its own link,
// which carries the fold the ledger kept (__lapilli_cut__).
func TestFiringLinkOfFoldedLabels(t *testing.T) {
	l := linkLedger(t)
	at := t0.Add(30 * time.Hour)
	labels := map[string]string{"service": "checkout"}
	for i := range 20 {
		labels["part"+string(rune('a'+i))] = strings.Repeat("x", 900)
	}
	record(t, l, t0.Add(29*time.Hour), at.Add(time.Hour), []firing.Firing{
		{Rule: "Errors", Labels: labels, Start: at, End: at.Add(time.Minute)},
	})
	all, err := l.FiringsForLink(context.Background(), LinkQuery{Alert: "Errors", Labels: labels, Start: at, Within: twoMinutes})
	if err != nil || all.State != LinkFound || !all.Exact {
		t.Fatalf("by the alert's own labels: %+v %v", all, err)
	}
	kept := all.Firings[0].Labels
	if kept[verdict.CutLabel] == "" {
		t.Fatalf("not folded: %v", kept)
	}
	own, err := l.FiringsForLink(context.Background(), LinkQuery{Alert: "Errors", Labels: kept, Start: at, Within: twoMinutes})
	if err != nil || own.State != LinkFound || !own.Exact {
		t.Errorf("by the firing's own link: %+v %v", own, err)
	}
}
