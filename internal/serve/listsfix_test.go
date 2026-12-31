package serve

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

func cardOf(body string) string {
	// To what follows the card: its timeline is a section inside it.
	return textOnly(between(body, `<section class="card verdict`, `<h2 class="layer">`))
}

func textOnly(s string) string {
	return strings.Join(strings.Fields(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(s, " ")), " ")
}

// What an incident's card says rests on what was worked out: that no rule
// came near only once near misses were looked for, that nothing needs
// changing only once its room was. And its timeline puts when the alert came
// over the firing that caught it, not one that caught another incident.
func TestIncidentCardSaysWhatIsKnown(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := server(t, nil)
	o := s.cfg.Options
	h := s.Handler()
	at := func(h, m int) time.Time { return time.Date(2026, 11, 1, h, m, 0, 0, time.UTC) }
	keep(t, s, at(0, 0).Add(-48*time.Hour), at(23, 0), []firing.Firing{
		{Rule: "Errs", Start: at(9, 50), End: at(9, 58), Labels: map[string]string{"service": "search"}},
		{Rule: "Errs", Start: at(10, 3), End: at(10, 20), Labels: map[string]string{"service": "pay"}},
	})
	for _, x := range []incident.Incident{
		{ID: "S-1", Title: "search down", Start: at(9, 45), End: at(9, 59), Labels: incident.Labels{"service": {"search"}}},
		{ID: "P-1", Title: "pay down", Start: at(10, 0), End: at(10, 30), Labels: incident.Labels{"service": {"pay"}}},
		{ID: "M-1", Title: "none", Start: at(12, 0), End: at(12, 30), Labels: incident.Labels{"service": {"zzz"}}},
	} {
		if _, err := s.l.Put(ctx, x, "ana", o); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.l.JudgePending(ctx, o); err != nil {
		t.Fatal(err)
	}
	_, body, _ := get(t, h, "/incidents/M-1")
	if c := cardOf(body); strings.Contains(c, "came near it.") || !strings.Contains(c, "Nothing fired in time.") || !strings.Contains(c, "Whether a rule came near it hasn&#39;t been worked out.") {
		t.Errorf("with near misses not looked for: %s", c)
	}
	in, err := s.l.IncidentByID(ctx, "M-1")
	if err != nil {
		t.Fatal(err)
	}
	seen := nearSeen{Incidents: map[string]int64{"M-1": in.Updated.Unix()}, Cursor: at(23, 0).Unix()}
	if err := s.setNearSeen(ctx, ledger.Week(s.l.Day(in.Start)), seen); err != nil {
		t.Fatal(err)
	}
	_, body, _ = get(t, h, "/incidents/M-1")
	if c := cardOf(body); !strings.Contains(c, "None of the rules looked at came near it.") || strings.Contains(c, "worked out") {
		t.Errorf("with near misses looked for: %s", c)
	}
	_, body, _ = get(t, h, "/incidents/S-1")
	if c := cardOf(body); strings.Contains(c, "Nothing needs changing") || !strings.Contains(c, "How close it came to being missed isn&#39;t known") {
		t.Errorf("caught, its room not worked out: %s", c)
	}

	_, body, _ = get(t, h, "/incidents/P-1")
	tl := between(body, `<table class="timeline"`, "</table>")
	bars := regexp.MustCompile(`<rect class="caught" x="([^"]*)"`).FindAllStringSubmatch(tl, -1)
	label := regexp.MustCompile(`<text class="bar-label" x="([^"]*)"[^>]*>3m after<`).FindAllStringSubmatch(tl, -1)
	if len(bars) != 2 || len(label) != 1 || label[0][1] != bars[1][1] {
		t.Errorf("bars %v, label %v", bars, label)
	}

	// Each near miss has a reason of its own for what a viewer can't do.
	week := s.l.Midnight(ledger.Week(s.l.Day(at(12, 0))))
	nm := func(r string) verdict.NearMiss {
		return verdict.NearMiss{Incident: "M-1", Rule: r, For: 5 * time.Minute, Held: 3 * time.Minute, NewFor: 2 * time.Minute, Delay: 2 * time.Minute}
	}
	if err := s.l.ReplaceResult(ctx, "near_misses", now, week, week.Add(7*24*time.Hour), []verdict.NearMiss{nm("Errs"), nm("B"), nm("C")}); err != nil {
		t.Fatal(err)
	}
	s.cfg.Editors = []string{"bo@example.com"}
	_, body = getAs(t, h, "/incidents/M-1", "dee@example.com")
	ids := map[string]bool{}
	for _, m := range regexp.MustCompile(`\sid="([^"]*)"`).FindAllStringSubmatch(body, -1) {
		if ids[m[1]] {
			t.Errorf("id %q twice", m[1])
		}
		ids[m[1]] = true
	}
	if n := strings.Count(body, `aria-describedby="near-why-`); n != 3 || !ids["near-why-0"] || !ids["near-why-2"] {
		t.Errorf("%d reasons, %v", n, ids)
	}
}

// A change its rule has already is not offered: a rule whose "for" is what
// the near miss asks for or shorter, or that is gone.
func TestNearMissAlreadyDone(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := changesServer(t, nil)
	h := s.Handler()
	start := time.Date(2026, 11, 1, 14, 0, 0, 0, time.UTC)
	if _, err := s.l.Put(ctx, incident.Incident{ID: "Z-1", Title: "z", Start: start, End: start.Add(30 * time.Minute), Labels: incident.Labels{"service": {"zz"}}}, "ana", s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	if err := s.l.JudgePending(ctx, s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	week := s.l.Midnight(ledger.Week(s.l.Day(start)))
	const form = `value="near miss"`
	for _, x := range []struct {
		rule   string
		newFor time.Duration
		offers bool
		says   string
	}{
		{"Errors", time.Minute, true, "Propose it"}, // its "for" is 2m
		{"Errors", 2 * time.Minute, false, "is 2m now: there is nothing to change."},
		{"Errors", 5 * time.Minute, false, "is 2m now: there is nothing to change."},
		{"Gone", time.Minute, false, "No rule of this name is in effect now"},
	} {
		if err := s.l.ReplaceResult(ctx, "near_misses", now, week, week.Add(7*24*time.Hour), []verdict.NearMiss{{Incident: "Z-1", Rule: x.rule, For: 10 * time.Minute, Held: 3 * time.Minute, NewFor: x.newFor, Delay: 2 * time.Minute}}); err != nil {
			t.Fatal(err)
		}
		_, body := getAs(t, h, "/incidents/Z-1", ana)
		if c := cardOf(body); strings.Contains(body, form) != x.offers || !strings.Contains(c, x.says) {
			t.Errorf("%s to %s: offered %v: %s", x.rule, x.newFor, strings.Contains(body, form), c)
		}
	}
}

// A missed incident's row says what came after its end and what nearly
// caught it, each with its own count.
func TestMissedRowAfterAndNear(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s := lateServer(t)
	week := s.l.Midnight(ledger.Week(s.l.Day(time.Date(2026, 11, 1, 14, 30, 0, 0, time.UTC))))
	nm := func(r string) verdict.NearMiss {
		return verdict.NearMiss{Incident: "INC-L", Rule: r, Late: true, From: 30 * time.Minute, Fired: 32 * time.Minute, For: 2 * time.Minute, NewFor: time.Minute, Delay: 31 * time.Minute}
	}
	if err := s.l.ReplaceResult(ctx, "near_misses", now, week, week.Add(7*24*time.Hour), []verdict.NearMiss{nm("Errors"), nm("Slow")}); err != nil {
		t.Fatal(err)
	}
	_, body, _ := get(t, s.Handler(), "/incidents?weeks=12")
	var row string
	for _, r := range strings.Split(body, "<tr ") {
		if strings.Contains(r, "INC-L") {
			row = textOnly(r)
		}
	}
	if !regexp.MustCompile(`Errors : with .* it would have fired .* and 1 more .* after its end: Errors \S+`).MatchString(row) {
		t.Errorf("row: %s", row)
	}
}

// A rule whose alert has been on since before the period is in a group of
// its own, not among those that didn't fire.
func TestStillFiringGroup(t *testing.T) {
	parallel(t)
	v := rulesFor(t, stuckServer(t, 72*time.Hour), "weeks=1")
	var in []string
	for _, g := range v.Groups {
		for _, r := range g.Rows {
			if r.Name == "Stuck" {
				in = append(in, g.Name)
				if g.Count != 1 {
					t.Errorf("its group counts %d", g.Count)
				}
			}
		}
	}
	if len(in) != 1 || in[0] != "Still firing" {
		t.Errorf("Stuck is in %v", in)
	}
}

func TestListFindingsAndBars(t *testing.T) {
	parallel(t)
	if f := rulesFinding("en", []ruleRow{{ruleLine: ruleLine{Unsupported: "x"}}}, false, false); f.Kind != "unknown" {
		t.Errorf("a rule that can't be backtested: %+v", f)
	}
	if f := incidentsFinding("en", summaryIncidents{Total: 1, NoisyOnly: 1}, 0); f.Kind != "warn" || strings.Contains(string(f.Text), "1 of 1") {
		t.Errorf("the one incident, caught by a noisy rule: %+v", f)
	}
	for _, w := range []spark{{white: 1, black: 98, unjudged: 1}, {white: 50, black: 1, unjudged: 1}, {black: 3}, {white: 40, unjudged: 40}} {
		b := trendOf([]spark{w}, 1)[0]
		for _, p := range [][3]int{{w.white, b.YesY, b.Yes}, {w.black, b.NoY, b.No}, {w.unjudged, b.UnjudgedY, b.Unjudged}} {
			if p[0] > 0 && (p[2] < 3 || p[1] < 0 || p[1]+p[2] > trendHigh) {
				t.Errorf("%+v: a bar at %d, %d tall", w, p[1], p[2])
			}
		}
	}
}
