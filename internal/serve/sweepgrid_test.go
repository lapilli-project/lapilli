package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/verdict"
)

// grafanaSwept is a Grafana rules file: one rule with one number, one whose
// condition has two and a part it holds.
func grafanaSwept(one, two string) string {
	rule := func(uid, title, cond string) string {
		return gRule(uid, title, "C", gQuery("A", "prom-a", `{expr: errors, instant: true, datasource: {type: prometheus}}`),
			gQuery("B", "__expr__", `{type: reduce, expression: A, reducer: last}`),
			gQuery("C", "__expr__", cond))
	}
	return "apiVersion: 1\ngroups:\n  - orgId: 1\n    name: g\n    folder: f\n    interval: 1m\n    rules:\n" +
		rule("g1", "GrafanaOne", `{type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [`+one+`]}}]}`) +
		rule("g2", "GrafanaTwo", `{type: math, expression: "`+two+`"}`)
}

// grafanaSweepServer is a server whose rules in effect are grafanaSwept's.
func grafanaSweepServer(t *testing.T) *Server {
	t.Helper()
	s, dir := server(t, func(c *Config) {
		c.UserHeader = "X-Forwarded-Email"
		c.Editors = []string{"*"}
		c.Admins = []string{ana}
		c.Changes = true
		c.ChangesToken = tokenFile(t, changesToken)
		c.MCPCompare = "editors"
		keepRecord(c)
	})
	os.WriteFile(filepath.Join(dir, "grafana.yaml"), []byte(grafanaSwept("0.5", "$B > 0.5 && $B < 10 && $B > $B - 1")), 0o644)
	ctx := context.Background()
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, true)
	return s
}

// A Grafana rule's sweep over serve: a cross or every pair, each number of
// several moved alone, on the rule's page and over MCP. Not parallel: it
// reads the translations a page lacked.
func TestSweepGrafanaGrid(t *testing.T) {
	ctx := context.Background()
	s := grafanaSweepServer(t)
	for _, name := range []string{"GrafanaOne", "GrafanaTwo"} {
		cross, _, err := s.sweepRule(ctx, name, false, false)
		if err != nil {
			t.Fatal(err)
		}
		grid, _, err := s.sweepRule(ctx, name, false, true)
		if err != nil {
			t.Fatal(err)
		}
		// Every pair is held to what a backtest replays, the rest counted; the
		// cross is within it.
		if cross.Grid != "cross" || grid.Grid != "" || cross.LeftOut != 0 || cross.Replays != len(cross.Rows) || len(grid.Rows) != backtestRules ||
			grid.Replays != backtestRules || grid.LeftOut != cross.GridReplays-backtestRules {
			t.Errorf("%s: %d rows of the cross (%d replays, the grid %d), %d of the grid (%d, %d left out)", name, len(cross.Rows), cross.Replays, cross.GridReplays, len(grid.Rows), grid.Replays, grid.LeftOut)
		}
	}

	h := s.Handler()
	// The box is a Grafana rule's alone, and the answer says what it cost, in
	// every language.
	_, body, _ := ui(t, h, http.MethodGet, "/rules/GrafanaTwo?tab=sweep", ana, "none", nil)
	if !strings.Contains(body, `name="grid"`) {
		t.Errorf("no box to ask for every pair: %.400s", body)
	}
	if _, body, _ := ui(t, h, http.MethodGet, "/rules/Errors?tab=sweep", ana, "none", nil); strings.Contains(body, `name="grid"`) {
		t.Error("a Prometheus rule's sweep has a box for the grid")
	}
	missing.Lock()
	clear(missing.m)
	missing.Unlock()
	for _, n := range names {
		for _, form := range []url.Values{{}, {"grid": {"1"}}} {
			r := httptest.NewRequest(http.MethodPost, "/rules/GrafanaTwo/sweep", strings.NewReader(form.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			r.Header.Set("X-Forwarded-Email", ana)
			r.Header.Set("Accept-Language", n.Code)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				t.Fatalf("%s: %d %.400s", n.Code, w.Code, w.Body.String())
			}
			if n.Code != "en" {
				continue
			}
			body := w.Body.String()
			for _, want := range []string{"Each number is tried with the others held as they are.", "$B &gt; 0.5", "Held: <bdi>$B &gt; $B - 1</bdi>", "Replays, one for each pair:"} {
				if !strings.Contains(body, want) {
					t.Errorf("no %q in the answer:\n%s", want, body[strings.Index(body, `id="sweep-rows"`):])
				}
			}
			if left := strings.Contains(body, "pairs weren&#39;t tried"); left != (form.Get("grid") != "") {
				t.Errorf("a grid asked %q said pairs left out %v", form.Get("grid"), left)
			}
			if cross := strings.Contains(body, "The grid is a cross"); cross != (form.Get("grid") == "") {
				t.Errorf("a grid asked %q said a cross %v", form.Get("grid"), cross)
			}
		}
	}
	// A row that moves a number proposes that number, at its place in the
	// condition.
	rep, r, err := s.sweepRule(ctx, "GrafanaTwo", false, true)
	if err != nil {
		t.Fatal(err)
	}
	moved := 0
	for i := range rep.Rows {
		rep.Rows[i].OnFront = true
	}
	for i, v := range sweepViewOf(rep, r).Rows {
		row := rep.Rows[i]
		if !v.ProposeNumber {
			continue
		}
		moved++
		if row.Moves == 0 || v.Bound != rep.Numbers[row.Moves-1].Bound || !strings.HasPrefix(v.Number, "$B ") {
			t.Errorf("%+v proposes %+v", row, v)
		}
	}
	if moved == 0 {
		t.Error("no row proposes a number")
	}
	missing.Lock()
	for k := range missing.m {
		lang, msg, _ := strings.Cut(k, "\x00")
		t.Errorf("%s has no translation for %q", lang, msg)
	}
	missing.Unlock()

	ts := httptest.NewServer(h)
	defer ts.Close()
	cs := connect(t, ts.URL, ana)
	var cross, grid verdict.SweepReport
	if failed, text := call(t, cs, "sweep", map[string]any{"rule": "GrafanaTwo"}, &cross); failed {
		t.Fatal(text)
	}
	if failed, text := call(t, cs, "sweep", map[string]any{"rule": "GrafanaTwo", "grid": true}, &grid); failed {
		t.Fatal(text)
	}
	if len(cross.Numbers) != 2 || cross.Grid != "cross" || grid.Grid != "" || len(grid.Rows) != backtestRules || grid.LeftOut != cross.GridReplays-backtestRules {
		t.Errorf("MCP: %+v\n%+v", cross, grid)
	}
	if failed, text := call(t, cs, "compare", map[string]any{"rules": grafanaSwept("0.6", "$B > 0.5"), "sweep_grid": true}, &struct{}{}); !failed || !strings.Contains(text, "sweep_grid goes with sweep") {
		t.Errorf("sweep_grid without sweep: %v %s", failed, text)
	}
}

// spentAfter answers as h does until it has answered left times, and then as
// a history whose next request would end past the deadline.
type spentAfter struct {
	replay.History
	mu   sync.Mutex
	left int
}

func (h *spentAfter) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	h.mu.Lock()
	h.left--
	spent := h.left < 0
	h.mu.Unlock()
	if spent {
		return nil, prom.ErrPastDeadline
	}
	return h.History.QueryRange(ctx, expr, start, end, step)
}

// A page's and an agent's sweep of a Grafana rule that runs out of time
// answers the rows it judged, the rest said as left out.
func TestSweepGrafanaOutOfTime(t *testing.T) {
	parallel(t)
	s := grafanaSweepServer(t)
	s.h = &spentAfter{History: s.h, left: 40}
	rep, _, err := s.sweepRule(context.Background(), "GrafanaOne", false, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Rows) == 0 || len(rep.Rows) >= backtestRules || rep.LeftOut == 0 || rep.Replays != len(rep.Rows) {
		t.Errorf("%d rows, %d left out, %d replays", len(rep.Rows), rep.LeftOut, rep.Replays)
	}
}

// sweep_grid of a pull request backtest's request: a Grafana rule's every
// pair, within the rules a backtest replays; it goes with sweep.
func TestBacktestSweepGrid(t *testing.T) {
	parallel(t)
	b, _, _ := btGrafana(t, false, nil)
	before := grafanaSwept("0.5", "$B > 0.5 && $B < 10")
	after := grafanaSwept("0.5", "$B > 0.4 && $B < 10")
	ask := func(more map[string]any) (string, map[string]any) {
		m := map[string]any{"days": 3}
		for k, v := range more {
			m[k] = v
		}
		return b.done(t, b.plain, btBody(before, after, m))
	}
	code, m, _ := btAsk(t, b.h, "POST", "/v1/backtests", b.plain, btBody(before, after, map[string]any{"sweep_grid": true}))
	if code != http.StatusBadRequest || m["error"] != "sweep_grid goes with sweep" {
		t.Errorf("sweep_grid without sweep: %d %v", code, m)
	}
	_, cross := ask(map[string]any{"sweep": true})
	md, grid := ask(map[string]any{"sweep": true, "sweep_grid": true})
	one := func(rep map[string]any) map[string]any {
		sweeps, _ := rep["sweeps"].([]any)
		if len(sweeps) != 1 {
			t.Fatalf("sweeps: %v", rep["sweeps"])
		}
		sw, _ := sweeps[0].(map[string]any)
		return sw
	}
	c, g := one(cross), one(grid)
	if c["grid"] != "cross" || g["grid"] != nil || c["numbers"] == nil || c["replays"] == nil || c["grid_replays"] == nil {
		t.Errorf("the cross: %v\nthe grid: %v", c, g)
	}
	// The pairs count toward the rules a backtest replays, with the rule
	// that differs: a grid replays no more than that.
	rows, _ := g["rows"].([]any)
	if left, _ := g["left_out"].(float64); len(rows) > backtestRules-1 || left == 0 {
		t.Errorf("%d rows of the grid, %v left out", len(rows), g["left_out"])
	}
	if !strings.Contains(md, "`$B > 0.4`") {
		t.Errorf("the comment doesn't name the number:\n%s", md)
	}
	// Rows are counts and the rule's own numbers.
	for _, r := range rows {
		row, _ := r.(map[string]any)
		for k := range row {
			if !slices.Contains([]string{"number", "moves", "numbers", "for_ns", "now", "before", "on_front", "chosen", "checked", "checked_vs_now"}, k) {
				t.Errorf("a row has %q", k)
			}
		}
	}
	js, _ := json.Marshal(g)
	if strings.Contains(string(js), `"labels"`) {
		t.Errorf("labels in the sweep: %s", js)
	}
}
