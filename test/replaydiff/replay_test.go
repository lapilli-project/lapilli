package replaydiff

import (
	"context"
	"flag"
	"fmt"
	"net/http/httptest"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/scenario"
)

var only = flag.String("rule", "", "replay only the rules whose name or file matches")

const dir = "../rulesets/files"

// atLeast is how many rules are compared, or the test fails: 1514 were at
// an evaluation interval of 1m, 1498 at 30s and 1515 at 2m and 4m when this
// was written. A generator or a reader that lost rules would otherwise pass.
const atLeast = 1450

type outcome struct {
	rule             Rule
	skipped, differs string
	firings          int
	resolves         bool
}

func compare(ctx context.Context, promtool string, r Rule) outcome {
	o := outcome{rule: r}
	g, why := Generate(ctx, r)
	if g == nil {
		o.skipped = why
		return o
	}
	srv := httptest.NewServer(g.Data.API(g.Plan.Every))
	defer srv.Close()
	from, to := g.Data.Start.Add(g.Plan.From), g.Data.Start.Add(g.Plan.End)
	ran, fs := replay.Run(ctx, prom.New(srv.URL, "replaydiff"), []replay.Version{{Rules: []rules.Rule{r.Lapilli}}}, from, to, g.Plan.Every, 1)
	if len(ran) != 1 || ran[0].Unsupported != "" {
		o.differs = fmt.Sprintf("Lapilli didn't replay it: %+v", ran)
		return o
	}
	o.firings, o.resolves = len(fs), g.Resolves
	res, err := Witness(ctx, promtool, r, g, fs)
	switch {
	case err != nil:
		o.differs = err.Error()
	case res.State == scenario.Unrun:
		o.differs = "promtool didn't run: " + res.Why
	case res.State == scenario.Failed:
		o.differs = fmt.Sprintf("Prometheus fired otherwise.\nReplayed (from %s):\n%s\npromtool:\n%s", g.Data.Start.Add(g.Plan.From).Sub(g.Data.Start), lines(g.Data.Start, fs), res.Said)
	case len(fs) == 0:
		o.skipped = "its expression holds, but no alert of it fired"
	default:
		o.differs = otherwise(ctx, prom.New(srv.URL, "replaydiff"), r, g, fs)
	}
	return o
}

// otherwise sets other ways of replaying the same series beside whole, the
// firings Prometheus agreed with, at each evaluation from where each starts:
// stepping twice as often as the group evaluates, and over periods that
// start while the rule is firing, in a dip while it fires, and just after
// its condition stops, on an evaluation and between two. "" when all agree.
func otherwise(ctx context.Context, h replay.History, r Rule, g *Generated, whole []firing.Firing) string {
	p, every := g.Plan, g.Plan.Every
	up := func(d time.Duration) time.Duration { return (d + every - 1) / every * every }
	step := every
	rule := r.Lapilli
	if every%(2*time.Second) == 0 {
		// A group's own interval, which a replay stepping more often
		// evaluates it by.
		step, rule.Interval = every/2, every
	}
	starts := []time.Duration{
		p.From,
		p.Long.from + up(r.For) + 5*every,
		p.Long.to - 11*every,
		p.Long.to + every,
	}
	for _, start := range starts {
		for _, v := range []struct {
			name       string
			step, back time.Duration
		}{
			{"", every, 0},
			{"stepping twice an evaluation", step, 0},
			{"stepping twice an evaluation, from between two", step, every - step},
		} {
			from := start - v.back
			if v.name == "" && start == p.From {
				continue // whole itself
			}
			version := rule
			if v.step == every {
				version = r.Lapilli
			}
			ran, fs := replay.Run(ctx, h, []replay.Version{{Rules: []rules.Rule{version}}}, g.Data.Start.Add(from), g.Data.Start.Add(p.End), v.step, 1)
			if len(ran) != 1 || ran[0].Unsupported != "" {
				return fmt.Sprintf("Lapilli didn't replay it: %+v", ran)
			}
			for t := start; t <= p.End; t += every {
				at := g.Data.Start.Add(t)
				if got, want := alerting(fs, at), alerting(whole, at); !slices.Equal(got, want) {
					return fmt.Sprintf("replayed from %s %s: at %s alerting %v, from %s %v", from, v.name, t, got, p.From, want)
				}
			}
		}
	}
	return ""
}

// alerting is the label sets of the firings on at at, sorted.
func alerting(fs []firing.Firing, at time.Time) []string {
	var out []string
	for _, f := range fs {
		if !f.Start.After(at) && (f.End.IsZero() || f.End.After(at)) {
			out = append(out, fmt.Sprint(f.Labels))
		}
	}
	slices.Sort(out)
	return out
}

// replayed compares each rule, and reports those that differ and why any
// was skipped. It returns how many were compared.
func replayed(t *testing.T, all []Rule) int {
	t.Helper()
	name := os.Getenv("PROMTOOL")
	if name == "" {
		t.Skip("PROMTOOL=/path/to/promtool compares the replay with Prometheus's ruler")
	}
	promtool, err := scenario.Resolve(name)
	if err != nil {
		t.Fatal(err)
	}
	if *only != "" {
		re := regexp.MustCompile(*only)
		all = slices.DeleteFunc(all, func(r Rule) bool { return !re.MatchString(r.Alert) && !re.MatchString(r.File) })
	}
	out := make([]outcome, len(all))
	var wg sync.WaitGroup
	sem := make(chan struct{}, runtime.GOMAXPROCS(0))
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	for i, r := range all {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			out[i] = compare(ctx, promtool, r)
		})
	}
	wg.Wait()
	var compared, skipped, differ, firings, unresolved int
	why := map[string][]string{}
	for _, o := range out {
		switch {
		case o.differs != "":
			differ++
			t.Errorf("%s: %s: %s\n  expr: %s\n  for %s, keep_firing_for %s", o.rule.File, o.rule.Alert, o.differs, o.rule.Expr, o.rule.For, o.rule.Keep)
		case o.skipped != "":
			skipped++
			why[o.skipped] = append(why[o.skipped], o.rule.File+": "+o.rule.Alert)
		default:
			compared++
			firings += o.firings
			if !o.resolves {
				unresolved++
			}
		}
	}
	for w, names := range why {
		t.Logf("skipped, %s (%d):\n  %s", w, len(names), strings.Join(names, "\n  "))
	}
	t.Logf("%d alert rules: %d compared and alike (%d firings; %d of them never resolve), %d differ, %d skipped",
		len(all), compared, firings, unresolved, differ, skipped)
	return compared
}

// TestRuleSetsReplay: every alerting rule of the public rule sets, over
// series made to fire and resolve it, replayed, is alerted at each
// evaluation as Prometheus's ruler (promtool test rules) alerts it.
func TestRuleSetsReplay(t *testing.T) {
	all, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) < 1000 {
		t.Fatalf("%d alert rules: the rule sets are not where the test looks", len(all))
	}
	if compared := replayed(t, all); *only == "" && compared < atLeast {
		t.Errorf("%d rules compared, fewer than %d", compared, atLeast)
	}
}

// TestMadeUpReplay: the same for keep_firing_for and groups with intervals
// of their own, which the public rule sets have none of. Every one of these
// is compared.
func TestMadeUpReplay(t *testing.T) {
	all, err := Load("rules")
	if err != nil {
		t.Fatal(err)
	}
	n := len(all)
	if compared := replayed(t, all); *only == "" && (n < 7 || compared != n) {
		t.Errorf("%d of %d rules compared", compared, n)
	}
}
