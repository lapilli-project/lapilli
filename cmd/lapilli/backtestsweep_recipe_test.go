package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// SWEEP=true gives lapilli --sweep-changed: a pull request that moves a
// rule's "for" has the numbers around it in the comment.
func TestBacktestRecipeSweep(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	prom := promStandIn(t)
	now := time.Now()
	incidents := fmt.Sprintf("incidents:\n  - id: INC-7\n    title: Checkout down\n    start: %s\n    end: %s\n",
		now.Add(-3*time.Hour).Format(time.RFC3339), now.Add(-2*time.Hour).Format(time.RFC3339))
	repo := newPRRepo(t, map[string]string{"alerts/shop.yaml": shopRules("5m"), "incidents.yaml": incidents})
	repo.pullRequest(map[string]string{"alerts/shop.yaml": shopRules("10m")})
	rr := newRecipeRun(t, backtestHosts[0], repo)
	out, err := rr.run([]string{"PATHS=alerts", "INCIDENTS=incidents.yaml", "SWEEP=true"}, "--prometheus", prom.URL, "--tz", "UTC")
	if err != nil || !strings.Contains(rr.body(), "Around `CheckoutErrors`'s change") || !strings.Contains(rr.body(), "← before the change") {
		t.Errorf("SWEEP=true: %v\n%s\n%s", err, rr.body(), out)
	}
	rr.host.set(func(h *commentHost) { h.comments = nil })
	if out, err := rr.run([]string{"PATHS=alerts", "INCIDENTS=incidents.yaml"}, "--prometheus", prom.URL, "--tz", "UTC"); err != nil || strings.Contains(rr.body(), "Around ") {
		t.Errorf("without SWEEP: %v\n%s\n%s", err, rr.body(), out)
	}
	rr.host.set(func(h *commentHost) { h.comments = nil })
	// grid: --sweep-grid too, which a Prometheus rule's sweep is already.
	out, err = rr.run([]string{"PATHS=alerts", "INCIDENTS=incidents.yaml", "SWEEP=grid"}, "--prometheus", prom.URL, "--tz", "UTC")
	if err != nil || !strings.Contains(rr.body(), "Around `CheckoutErrors`'s change") {
		t.Errorf("SWEEP=grid: %v\n%s\n%s", err, rr.body(), out)
	}
	if out, err := rr.run([]string{"PATHS=alerts", "SWEEP=maybe"}); err == nil || !strings.Contains(out, "SWEEP maybe: want true or false") {
		t.Errorf("a SWEEP that isn't true or false: %v\n%s", err, out)
	}
}

// SWEEP through serve: the request has sweep when asked, and none when not;
// a serve that doesn't know it is sent the request again without it alone.
func TestBacktestServeRecipeSweep(t *testing.T) {
	parallel(t)
	needRecipeTools(t)
	repo := newPRRepo(t, map[string]string{"alerts/shop.yaml": shopRules("5m")})
	repo.pullRequest(map[string]string{"alerts/shop.yaml": shopRules("2h")})
	sha := repo.git("rev-parse", "pr")
	srv := newServeStandIn(t)
	rr := serveRun(t, backtestHosts[0], repo, srv)
	ci, _ := headOf(t, "github", sha)
	rr.env = append(append(rr.env, ci...), githubMerge(repo.git("rev-parse", "HEAD"))...)
	accepted := serveAnswer{202, nil, `{"id":"` + serveID + `","key":"` + serveKey + `","position":0,"requests":80}`}
	unknown := func(f string) serveAnswer {
		return serveState(400, map[string]any{"error": `the body isn't a backtest's request: json: unknown field "` + f + `"`})
	}
	for _, c := range []struct {
		name     string
		post     []serveAnswer
		settings []string
		sweep    any // what the last request had
		room     any
		says     string
	}{
		{"none", []serveAnswer{accepted}, nil, nil, nil, ""},
		{"sweep", []serveAnswer{accepted}, []string{"SWEEP=true"}, true, nil, ""},
		{"sweep off", []serveAnswer{accepted}, []string{"SWEEP=false"}, nil, nil, ""},
		{"sweep and room", []serveAnswer{accepted}, []string{"SWEEP=1", "ROOM=1"}, true, true, ""},
		{"sweep the grid", []serveAnswer{accepted}, []string{"SWEEP=grid"}, true, nil, ""},
		// A serve without the grid sweeps the cross.
		{"serve takes no grid", []serveAnswer{unknown("sweep_grid"), accepted}, []string{"SWEEP=grid"}, true, nil, "asking again without it"},
		// Only the field serve names is left out; the one it takes stays.
		{"serve takes no sweep", []serveAnswer{unknown("sweep"), accepted}, []string{"SWEEP=true", "ROOM=true"}, nil, true, "asking again without it"},
		{"serve takes neither", []serveAnswer{unknown("room"), unknown("sweep"), accepted}, []string{"SWEEP=true", "ROOM=true"}, nil, nil, "asking again without it"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv.answers(c.post, []serveAnswer{serveDone(serveMarkdown(changedSummary))})
			rr.host.set(func(h *commentHost) { h.comments, h.statuses = nil, nil })
			out, err := rr.run(append([]string{"PATHS=alerts"}, c.settings...))
			if err != nil || c.says != "" && !strings.Contains(out, c.says) || c.says == "" && strings.Contains(out, "asking again") {
				t.Fatalf("%v, want it to end well saying %q\n%s", err, c.says, out)
			}
			sent := srv.sent()
			if grid := slices.Contains(c.settings, "SWEEP=grid") && len(c.post) == 1; (sent["sweep_grid"] == true) != grid {
				t.Errorf("sweep_grid %v sent", sent["sweep_grid"])
			}
			if sent["sweep"] != c.sweep || sent["room"] != c.room {
				t.Errorf("sweep %v and room %v sent, want %v and %v", sent["sweep"], sent["room"], c.sweep, c.room)
			}
		})
	}
}
