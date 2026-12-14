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

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/scenario"
)

var only = flag.String("rule", "", "replay only the rules whose name or file matches")

const dir = "../rulesets/files"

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
	}
	return o
}

// TestRuleSetsReplay: every alerting rule of the public rule sets, over
// series made to fire and resolve it, replayed, is alerted at each
// evaluation as Prometheus's ruler (promtool test rules) alerts it.
func TestRuleSetsReplay(t *testing.T) {
	name := os.Getenv("PROMTOOL")
	if name == "" {
		t.Skip("PROMTOOL=/path/to/promtool compares the replay with Prometheus's ruler")
	}
	promtool, err := scenario.Resolve(name)
	if err != nil {
		t.Fatal(err)
	}
	all, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) < 1000 {
		t.Fatalf("%d alert rules: the rule sets are not where the test looks", len(all))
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
}
