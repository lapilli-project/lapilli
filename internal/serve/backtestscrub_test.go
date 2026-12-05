package serve

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
)

// leakHistory answers a query of "top" and "bottom", and one of
// http_requests_total, with a series labelled with a value the pull request
// doesn't know, and one with no labels beside it.
type leakHistory struct {
	*history
}

func (h *leakHistory) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	if expr == "top" || expr == "bottom" || strings.Contains(expr, "http_requests_total") {
		mk := func(l map[string]string) prom.Series {
			s := prom.Series{Labels: l}
			for t := start; !t.After(end); t = t.Add(step) {
				s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
			}
			return s
		}
		return []prom.Series{mk(map[string]string{"customer": "acme-secret-customer"}), mk(nil)}, nil
	}
	return h.history.QueryRange(ctx, expr, start, end, step)
}

// A Grafana rule of a pull request whose condition repeats labels says why
// its evaluation errs in Lapilli's words, with no label of a series it read
// (docs/design/backtests.md), in the comment's report on both sides of a
// rule, and no field a result has that the report doesn't list.
func TestBacktestGrafanaErrorsGiveNoLabelValues(t *testing.T) {
	parallel(t)
	b := btServer(t, &leakHistory{history: &history{}}, "", func(c *Config) {
		os.WriteFile(filepath.Join(c.RulesPath, "grafana.yaml"), []byte(inEffectGrafana), 0o644)
	})
	math := "          - refId: M\n            datasourceUid: __expr__\n            model: {type: math, expression: '$A / $B'}\n"
	cond := "          - refId: C\n            datasourceUid: __expr__\n            model: {type: threshold, expression: M, conditions: [{evaluator: {type: gt, params: [0]}}]}\n"
	for name, rule := range map[string]string{
		// Series with no labels beside one with labels, from the history's own.
		"stand-in": gRule("p1", "Quotient", "C",
			gQuery("A", "prom-a", `{expr: top, instant: true, datasource: {type: prometheus}}`),
			gQuery("B", "prom-a", `{expr: bottom, instant: true, datasource: {type: prometheus}}`), math, cond),
		"real query": gRule("p2", "Quotient2", "C",
			gQuery("A", "prom-a", `{expr: 'sum by (customer) (http_requests_total) or sum(http_requests_total)', instant: true, datasource: {type: prometheus}}`),
			gQuery("B", "prom-a", `{expr: 'sum by (customer) (http_requests_total) or sum(http_requests_total)', instant: true, datasource: {type: prometheus}}`), math, cond),
	} {
		md, rep := b.done(t, b.plain, btAdding(added("grafana.yaml", prGrafana(rule), false)))
		js := jsonOf(rep)
		if strings.Contains(js, "acme-secret-customer") || strings.Contains(md, "acme-secret-customer") {
			t.Errorf("%s: a label value of serve's history is in the result:\n%s\n%s", name, md, js)
		}
		if name == "stand-in" && !strings.Contains(js, `"why":"its condition gives two results of the same labels"`) {
			t.Errorf("%s: the report says no why in Lapilli's words: %s", name, js)
		}
	}
}

// What is kept of a rule's result in the report is listed: a field it has
// that isn't in the list (serve's own: the team that owns it, where its
// firings were recorded) isn't given out by being there.
func TestBacktestReportKeepsAListedSetOfARuleResult(t *testing.T) {
	m := map[string]any{
		"before": map[string]any{"rules": []any{map[string]any{"rule": "A", "firings": 1.0, "team": "payments", "source": "grafana", "future": 1.0}}},
		"rules":  []any{map[string]any{"rule": "A", "before": map[string]any{"rule": "A", "team": "payments", "grafana_errors": map[string]any{"count": 1.0, "why": "x"}}, "after": nil}},
	}
	keepRuleResults(m)
	js := jsonOf(m)
	for _, no := range []string{"payments", "grafana\"", "future"} {
		if strings.Contains(js, no) {
			t.Errorf("%q is given out: %s", no, js)
		}
	}
	if !strings.Contains(js, `"firings":1`) || !strings.Contains(js, `"grafana_errors"`) {
		t.Errorf("what is listed is kept: %s", js)
	}
}

// One incident asked about, held to by a pull request that holds only
// Errors: a rule serve runs that the pull request doesn't hold is neither
// named nor timed, in the comment or the JSON, and its delay isn't in
// sooner_ns; that a rule serve runs caught it is said.
func TestBacktestIncidentNamesNoRuleOfServes(t *testing.T) {
	parallel(t)
	// MoreErrors is serve's own, as the pull request holds Errors alone, and
	// catches the incident 4 minutes in.
	b := btServing(t, rulesOf(errorsRule, moreErrorsRule))
	lost := strings.Replace(errorsRule, "for: 2m", "for: 3h", 1)
	one := map[string]any{"days": 3, "incident": "INC-1"}

	// The rule the pull request holds loses it, and serve's rule still
	// catches it: caught both ways, with no word of which or how soon.
	md, rep := b.done(t, b.plain, btBody(rulesOf(errorsRule), rulesOf(lost), one))
	ic := incidentOf(t, rep)
	if strings.Contains(md, "MoreErrors") || strings.Contains(jsonOf(rep), "MoreErrors") || strings.Contains(md, "+4m") || strings.Contains(jsonOf(rep), "240000000000") {
		t.Errorf("serve's own rule is named or timed:\n%s\n%s", md, jsonOf(rep))
	}
	if ic["change"] != "caught_both" || ic["left_alone"] != "judged" || ic["serve_caught"] != true || ic["sooner_ns"] != nil {
		t.Errorf("incident_change %v", ic)
	}
	sec := incidentSection(t, md)
	if !strings.Contains(sec, "| Before the change | `Errors` +1m; a rule lapilli serve runs caught it |") ||
		!strings.Contains(sec, "| After the change | a rule lapilli serve runs caught it |") ||
		!strings.Contains(sec, "Caught both ways: how much sooner or later the first catch comes isn't said") {
		t.Errorf("named only the rule the pull request holds:\n%s", sec)
	}
	if sum, _ := rep["summary"].(map[string]any); sum["incident"].(map[string]any)["sooner_ns"] != nil {
		t.Errorf("summary %v", sum)
	}

	// Held to the incidents, it is not named either.
	md, _ = b.done(t, b.plain, btBody(rulesOf(errorsRule), rulesOf(lost), map[string]any{"days": 3, "fail_missed": true}))
	if strings.Contains(md, "MoreErrors") {
		t.Errorf("fail_missed names it:\n%s", md)
	}

	// A rule the pull request holds, left alone, is named as before, and
	// serve's own isn't beside it.
	md, rep = b.done(t, b.plain, btBody(rulesOf(errorsRule, moreErrorsRule), rulesOf(lost, moreErrorsRule), one))
	if ic := incidentOf(t, rep); ic["serve_caught"] != nil || !strings.Contains(incidentSection(t, md), "| After the change | `MoreErrors` +4m |") {
		t.Errorf("a rule the pull request holds:\n%s\n%v", md, ic)
	}
}
