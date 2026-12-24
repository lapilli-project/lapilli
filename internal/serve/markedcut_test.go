package serve

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// cutServer has two weeks of firings of Hourly, every three hours, and one
// of Direct, which catches what Hourly does; an incident on the first
// week's Thursday, before which its days are counted, not judged; and a
// sale over that week's Wednesday and Thursday.
func cutServer(t *testing.T, set func(*Config)) *Server {
	t.Helper()
	ctx := context.Background()
	mon := time.Date(2026, 10, 19, 0, 0, 0, 0, time.UTC)
	s, _ := server(t, func(c *Config) {
		c.Impact, c.Incidents = "", ""
		if set != nil {
			set(c)
		}
	})
	thu := mon.Add(3*24*time.Hour + 12*time.Hour)
	labels := map[string]string{"service": "a"}
	var fs []firing.Firing
	for h := 0; h < 13*24; h += 3 {
		at := mon.Add(time.Duration(h) * time.Hour)
		fs = append(fs, firing.Firing{Rule: "Hourly", Labels: labels, Start: at, End: at.Add(time.Minute)})
	}
	fs = append(fs, firing.Firing{Rule: "Direct", Labels: labels, Start: thu.Add(time.Minute), End: thu.Add(5 * time.Minute)})
	keep(t, s, mon, mon.Add(14*24*time.Hour), fs)
	if _, err := s.l.Put(ctx, incident.Incident{ID: "I-1", Start: thu, End: thu.Add(time.Hour), Labels: incident.Labels{"service": {"a"}}}, "ana", s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	if _, err := s.l.PutMarked(ctx, ledger.Marked{Kind: "sale", Title: "Sale", Start: mon.Add(2 * 24 * time.Hour), End: mon.Add(4*24*time.Hour - time.Second)}, "ana", s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	if err := s.l.JudgePending(ctx, s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	return s
}

type cutLine struct {
	Name                              string
	Firings, White, Black, Unjudged   int
	Alone, Incidents, First, Episodes int
	Noisy                             bool
	Precision                         string
	Notifications                     int
	Responses                         *verdict.RuleResponses
}

func cutLines(t *testing.T, s *Server, path string) map[string]cutLine {
	t.Helper()
	code, js, _ := get(t, s.Handler(), path)
	var v struct{ Lines []cutLine }
	if err := json.Unmarshal([]byte(js), &v); code != 200 || err != nil {
		t.Fatalf("%s: %d %v\n%s", path, code, err, js)
	}
	out := map[string]cutLine{}
	for _, l := range v.Lines {
		out[l.Name] = l
	}
	return out
}

// The rules inside a kind of marked window, or outside it, are judged as
// their firings there are: those not judged are the days' without a record,
// inside and outside adding up to the whole weeks', none below nought.
func TestMarkedCutJudged(t *testing.T) {
	parallel(t)
	s := cutServer(t, nil)
	all, in, out := cutLines(t, s, "/api/v1/rules?weeks=12")["Hourly"], cutLines(t, s, "/api/v1/rules?weeks=12&during=sale")["Hourly"], cutLines(t, s, "/api/v1/rules?weeks=12&outside=sale")["Hourly"]
	// Wednesday's eight firings have no record; Thursday's eight do.
	if in.Firings != 16 || in.Unjudged != 8 {
		t.Errorf("during the sale: %d fired, %d of them not judged", in.Firings, in.Unjudged)
	}
	if out.Unjudged != 16 || in.Unjudged+out.Unjudged != all.Unjudged || in.Firings+out.Firings != all.Firings || in.White+out.White != all.White {
		t.Errorf("outside it: %+v; in all %+v", out, all)
	}
	for _, x := range []cutLine{all, in, out} {
		if want := pct(x.White, x.Firings-x.Unjudged); x.Precision != want {
			t.Errorf("precision %s, want %s: %+v", x.Precision, want, x)
		}
	}
	for _, path := range []string{"during=sale", "outside=sale", "during=deploy"} {
		tl, err := s.tallies(context.Background(), weeks)
		if err != nil {
			t.Fatal(err)
		}
		kinds := map[string][2]string{"during=sale": {"sale", ""}, "outside=sale": {"", "sale"}, "during=deploy": {"deploy", ""}}[path]
		if err := s.markedOnly(context.Background(), tl, weeks, kinds[0], kinds[1]); err != nil {
			t.Fatal(err)
		}
		for _, x := range s.sparkOf("en", tl, tl.id("Hourly")) {
			if x.unjudged < 0 || x.black < 0 {
				t.Errorf("%s: a week's bar has %d not judged, %d nothing", path, x.unjudged, x.black)
			}
		}
	}
}

// Of a rule that fires inside the sale in one week and outside it in
// another: with --noisy-by useful, it is noisy as over the whole weeks,
// though too few of its firings are inside. Notifications, of the whole
// weeks, aren't given beside a part of the firings, nor is an
// order by deploys.
func TestMarkedCutOtherWeeks(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := server(t, func(c *Config) { c.Impact, c.Incidents, c.Options.NoisyBy = "", "", verdict.NoisyByUseful })
	mon := time.Date(2026, 10, 19, 0, 0, 0, 0, time.UTC)
	labels := map[string]string{"service": "a"}
	fired := func(rule string, at time.Time) firing.Firing {
		return firing.Firing{Rule: rule, Labels: labels, Start: at, End: at.Add(time.Minute)}
	}
	var fs []firing.Firing
	for h := range 4 {
		fs = append(fs, fired("Two", mon.Add(time.Duration(10+3*h)*time.Hour)))
	}
	for h := range 20 {
		fs = append(fs, fired("Two", mon.Add(8*24*time.Hour+time.Duration(3*h)*time.Hour)))
	}
	keep(t, s, mon, mon.Add(14*24*time.Hour), fs)
	in := incident.Incident{ID: "I-1", Start: mon.Add(time.Hour), End: mon.Add(2 * time.Hour), Labels: incident.Labels{"service": {"b"}}}
	if _, err := s.l.Put(ctx, in, "ana", s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	if _, err := s.l.PutMarked(ctx, ledger.Marked{Kind: "sale", Title: "Sale", Start: mon, End: mon.Add(24 * time.Hour)}, "ana", s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	if err := s.l.JudgePending(ctx, s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	if _, err := s.l.Notify(ctx, ledger.Notification{At: mon.Add(9 * 24 * time.Hour), Source: "alertmanager", Receiver: "oncall", Group: "g", Reason: "first",
		Alerts: []ledger.Alert{{Rule: "Two", Labels: labels, Start: mon.Add(9 * 24 * time.Hour)}}}); err != nil {
		t.Fatal(err)
	}
	all, cut := cutLines(t, s, "/api/v1/rules?weeks=12")["Two"], cutLines(t, s, "/api/v1/rules?weeks=12&during=sale")["Two"]
	if !all.Noisy || !cut.Noisy || cut.Firings != 4 || all.Firings != 24 {
		t.Errorf("noisy by what was done: inside %+v, in all %+v", cut, all)
	}
	if all.Notifications == 0 || cut.Notifications != 0 {
		t.Errorf("notifications: %d in all, %d inside", all.Notifications, cut.Notifications)
	}
	_, js, _ := get(t, s.Handler(), "/api/v1/rules?weeks=12&during=sale")
	var v struct{ Sorts []string }
	if err := json.Unmarshal([]byte(js), &v); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(v.Sorts, "deploys") {
		t.Errorf("sorts %v", v.Sorts)
	}
}

// What a rule adds to the others is reckoned over the whole weeks, and kept
// for every page: a list inside a kind of marked window, or outside it,
// asked for first, changes none of them.
func TestMarkedCutKeepsCredit(t *testing.T) {
	parallel(t)
	want := cutLines(t, cutServer(t, nil), "/api/v1/rules?weeks=12")
	for _, q := range []string{"during=sale", "outside=sale", "during=deploy"} {
		s := cutServer(t, nil)
		cutLines(t, s, "/api/v1/rules?weeks=12&"+q)
		if got := cutLines(t, s, "/api/v1/rules?weeks=12"); !reflect.DeepEqual(got, want) {
			t.Errorf("after ?%s: %+v\nwant %+v", q, got, want)
		}
	}
}

// Inside and outside add up to the whole weeks with named signals, by week
// (--record-by-week) and for a team alike; and with --noisy-by useful,
// whose counts aren't kept by kind, a rule is noisy as it is over the whole
// weeks, and what was done about its firings isn't shown beside a part of
// them.
func TestMarkedCutAddsUp(t *testing.T) {
	parallel(t)
	for name, set := range map[string]func(*Config){
		"as it is": nil,
		"by week":  func(c *Config) { c.RecordByWeek = true },
		"signals": func(c *Config) {
			c.Signals = []ledger.SignalDef{{Name: "probe", Expr: "probe_success == 0", For: 2 * time.Minute, Match: []string{"service"}, Record: true}}
			c.ImpactRules = []verdict.RuleEntry{{Rules: "^Hourly$", Signals: []string{"probe"}}}
		},
		"useful": func(c *Config) { c.Options.NoisyBy = verdict.NoisyByUseful },
	} {
		s := cutServer(t, set)
		if _, err := s.l.PutTeam(context.Background(), ledger.Team{Name: "shop", Rules: "^Hourly$", Labels: incident.Labels{"service": {"a"}}}, "ana"); err != nil {
			t.Fatal(err)
		}
		for _, team := range []string{"", "&team=shop"} {
			all := cutLines(t, s, "/api/v1/rules?weeks=12"+team)["Hourly"]
			in := cutLines(t, s, "/api/v1/rules?weeks=12&during=sale"+team)["Hourly"]
			out := cutLines(t, s, "/api/v1/rules?weeks=12&outside=sale"+team)["Hourly"]
			t.Logf("%s%s: %d of %d not judged; %d of %d, %d of %d", name, team, all.Unjudged, all.Firings, in.Unjudged, in.Firings, out.Unjudged, out.Firings)
			if in.Unjudged < 0 || out.Unjudged < 0 || in.Unjudged+out.Unjudged != all.Unjudged || in.Firings+out.Firings != all.Firings || in.Firings != 16 {
				t.Errorf("%s%s: in %+v\nout %+v\nall %+v", name, team, in, out, all)
			}
			if name == "useful" && (!all.Noisy || in.Noisy != all.Noisy || all.Responses == nil || in.Responses != nil || out.Responses != nil) {
				t.Errorf("useful%s: in %+v\nout %+v\nall %+v", team, in, out, all)
			}
		}
	}
}
