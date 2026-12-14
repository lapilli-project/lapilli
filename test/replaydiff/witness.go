package replaydiff

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/common/model"
	"go.yaml.in/yaml/v3"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/scenario"
)

// testFile is a promtool test file saying the rule's alerts are those of
// firings, at every evaluation of the period compared: it passes when
// Prometheus's own ruler, over the same series, has the same alerts firing
// at each.
func testFile(r Rule, g *Generated, firings []firing.Firing) ([]byte, error) {
	p, d := g.Plan, g.Data
	var series []map[string]string
	for _, s := range d.Series {
		var b strings.Builder
		for i, v := range s.Values {
			if i > 0 {
				b.WriteByte(' ')
			}
			switch {
			case !s.Missing[i]:
				b.WriteString(strconv.FormatFloat(v, 'g', -1, 64))
			case s.stale(i):
				b.WriteString("stale")
			default:
				b.WriteString("_")
			}
		}
		series = append(series, map[string]string{"series": s.Labels.String(), "values": b.String()})
	}
	skip := r.templated()
	var checks []map[string]any
	for t := p.From; t <= p.End; t += p.Every {
		at := d.Start.Add(t)
		exp := []map[string]any{}
		for _, f := range firings {
			if f.Start.After(at) || !f.End.IsZero() && !f.End.After(at) {
				continue
			}
			l := maps.Clone(f.Labels)
			delete(l, "alertname")
			maps.DeleteFunc(l, func(k, v string) bool { return skip[k] || v == "" })
			exp = append(exp, map[string]any{"exp_labels": l})
		}
		checks = append(checks, map[string]any{"eval_time": duration(t), "alertname": r.Alert, "exp_alerts": exp})
	}
	return yaml.Marshal(map[string]any{
		"rule_files":          []string{"rules.yaml"},
		"evaluation_interval": duration(p.Every),
		"tests": []any{map[string]any{
			"interval": duration(p.Sample), "start_timestamp": d.Start.Format(time.RFC3339),
			"input_series": series, "alert_rule_test": checks,
		}},
	})
}

func duration(d time.Duration) string { return model.Duration(d).String() }

// Witness runs promtool on the rule over the series, expecting the replay's
// firings.
func Witness(ctx context.Context, promtool string, r Rule, g *Generated, firings []firing.Firing) (scenario.Result, error) {
	group, err := r.file()
	if err != nil {
		return scenario.Result{}, err
	}
	test, err := testFile(r, g, firings)
	if err != nil {
		return scenario.Result{}, err
	}
	p := scenario.Promtool{Path: promtool, Timeout: 5 * time.Minute, Output: 1 << 20}
	return p.Run(ctx, group, test), nil
}

// lines describes firings, for a failure's message.
func lines(start time.Time, fs []firing.Firing) string {
	var out []string
	for _, f := range fs {
		end := "still firing"
		if !f.End.IsZero() {
			end = f.End.Sub(start).String()
		}
		keys := slices.Sorted(maps.Keys(f.Labels))
		var l []string
		for _, k := range keys {
			l = append(l, k+"="+f.Labels[k])
		}
		out = append(out, fmt.Sprintf("  %s to %s {%s}", f.Start.Sub(start), end, strings.Join(l, ",")))
	}
	return strings.Join(out, "\n")
}
