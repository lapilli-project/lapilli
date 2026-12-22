package serve

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/content"
	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// labelled is a server whose ledger holds firings of a team that names its
// severity "priority": disk's two (P1, and severity warning), cpu's one
// (severity critical, no priority) and queue's (P2), in the week of 10-26,
// and one of cpu's two weeks before, so that week is whole.
func labelled(t *testing.T, change func(*Config)) *Server {
	t.Helper()
	s, _ := server(t, func(c *Config) {
		c.Incidents, c.Impact = "", ""
		if change != nil {
			change(c)
		}
	})
	ctx := context.Background()
	fire := func(rule, instance string, at time.Time, labels map[string]string) firing.Firing {
		labels["instance"] = instance
		return firing.Firing{Rule: rule, Labels: labels, Start: at, End: at.Add(10 * time.Minute)}
	}
	fs := []firing.Firing{
		fire("cpu", "c0", dayAt("2026-10-14", 10), map[string]string{"severity": "critical"}),
		fire("disk", "d1", dayAt("2026-10-27", 10), map[string]string{"priority": "P1", "severity": "warning"}),
		fire("disk", "d2", dayAt("2026-10-28", 10), map[string]string{"priority": "P1", "severity": "warning"}),
		fire("cpu", "c1", dayAt("2026-10-28", 11), map[string]string{"severity": "critical"}),
		fire("queue", "q1", dayAt("2026-10-29", 10), map[string]string{"priority": "P2"}),
	}
	if _, err := s.l.PutFirings(ctx, "cw", dayAt("2026-10-12", 0), dayAt("2026-11-02", 0), fs, ledger.FiringsCopier, s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	if err := s.l.JudgePending(ctx, s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	return s
}

const labelGoals = `goals:
  - name: by-default
    measure: critical.firings
    at_most: 10
  - name: by-name
    measure: critical.firings
    critical: [critical]
    at_most: 10
`

// --severity-labels and --critical-severities: the summary, the goals, the
// lists, the rule's page and /metrics read a recorded rule's severity from
// the labels named; without them, from severity.
func TestSeverityNames(t *testing.T) {
	parallel(t)
	named := func(c *Config) {
		c.Options.SeverityLabels, c.CriticalSeverities = []string{"priority"}, []string{"P1"}
	}
	for _, c := range []struct {
		name              string
		change            func(*Config)
		critical          []string
		bySeverity        map[string]int
		byDefault, byName float64
		disk, left        string
	}{
		{"default", nil, []string{"critical"}, map[string]int{"warning": 2, "critical": 1, "": 1}, 1, 1,
			"warning", "Left empty, <bdi>critical</bdi>."},
		{"named", named, []string{"P1"}, map[string]int{"P1": 2, "critical": 1, "P2": 1}, 2, 1,
			"P1", "Left empty, <bdi>P1</bdi>."},
	} {
		t.Run(c.name, func(t *testing.T) {
			parallel(t)
			s := labelled(t, c.change)
			declare(t, s, labelGoals)
			h := s.Handler()
			code, body, _ := get(t, h, "/api/v1/summary?from=2026-10-26&to=2026-10-26")
			var sum summary
			if err := json.Unmarshal([]byte(body), &sum); code != 200 || err != nil {
				t.Fatalf("%d %v %s", code, err, body)
			}
			if !slices.Equal(sum.Settings.Critical, c.critical) {
				t.Errorf("critical: %v, want %v", sum.Settings.Critical, c.critical)
			}
			row := sum.Rows[0]
			got := map[string]int{}
			for sev, n := range row.BySeverity {
				got[sev] = n.Firings
			}
			if !maps.Equal(got, c.bySeverity) {
				t.Errorf("by severity: %v, want %v", got, c.bySeverity)
			}
			if n := c.bySeverity[c.critical[0]]; row.Critical.Firings != n {
				t.Errorf("critical firings: %d, want %d", row.Critical.Firings, n)
			}
			values := map[string]float64{}
			for _, g := range row.Goals {
				if g.Value != nil {
					values[g.Name] = *g.Value
				}
			}
			if want := map[string]float64{"by-default": c.byDefault, "by-name": c.byName}; !maps.Equal(values, want) {
				t.Errorf("goals: %v, want %v", values, want)
			}
			if _, body, _ := get(t, h, "/metrics"); !strings.Contains(body, `rule="disk",severity="`+c.disk+`"`) {
				t.Errorf("/metrics: disk isn't %s", c.disk)
			}
			_, body, _ = get(t, h, "/api/v1/rules")
			var out struct {
				Lines []struct{ Name, Severity string }
			}
			if err := json.Unmarshal([]byte(body), &out); err != nil {
				t.Fatal(err)
			}
			lines := map[string]string{}
			for _, r := range out.Lines {
				lines[r.Name] = r.Severity
			}
			if lines["disk"] != c.disk || lines["cpu"] != "critical" {
				t.Errorf("rules: %v", lines)
			}
			if code, body, _ := get(t, h, "/rules/disk"); code != 200 || !strings.Contains(body, "<bdi>"+c.disk+"</bdi>") {
				t.Errorf("/rules/disk: %d, no %s", code, c.disk)
			}
			if _, body, _ := get(t, h, "/goals?add=1"); !strings.Contains(body, c.left) {
				t.Errorf("/goals: no %q", c.left)
			}
		})
	}
}

// Two recorded rules told apart by severity alone stay two whatever
// --severity-labels names.
func TestSeverityNamesKeepRulesApart(t *testing.T) {
	parallel(t)
	s, _ := server(t, func(c *Config) { c.Incidents, c.Impact, c.Options.SeverityLabels = "", "", []string{"priority"} })
	ctx := context.Background()
	at := dayAt("2026-10-28", 10)
	fire := func(severity string) firing.Firing {
		return firing.Firing{Rule: "disk", Labels: map[string]string{"severity": severity, "priority": "P1"}, Start: at, End: at.Add(time.Minute)}
	}
	if _, err := s.l.PutFirings(ctx, "cw", dayAt("2026-10-26", 0), dayAt("2026-11-02", 0),
		[]firing.Firing{fire("warning"), fire("critical")}, ledger.FiringsCopier, s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	table, err := s.l.RuleTableBy(ctx, s.cfg.Options.SeverityLabels)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for r := range maps.Values(table) {
		got = append(got, r.Severity)
	}
	if !slices.Equal(got, []string{"P1", "P1"}) {
		t.Errorf("rules: %v", got)
	}
}

// A replayed or judged rule's severity is read from the labels named.
func TestSeverityNamesOfRules(t *testing.T) {
	rs := []rules.Rule{{Name: "a", Labels: map[string]string{"priority": "P1", "severity": "warning"}}, {Name: "b", Labels: map[string]string{"severity": "page"}}}
	for _, c := range []struct {
		names []string
		want  map[string]string
	}{
		{nil, map[string]string{"a": "warning", "b": "page"}},
		{[]string{"priority"}, map[string]string{"a": "P1", "b": "page"}},
	} {
		if got := judgedSeverities(rs, c.names); !maps.Equal(got, c.want) {
			t.Errorf("%v: %v, want %v", c.names, got, c.want)
		}
	}
}

const priorityFile = `groups:
  - name: shop
    rules:
      - alert: Errors
        expr: errors > 5
        labels: {priority: P1}
        annotations: {message: "Orders are failing."}
`

// A replayed rule's severity, kept by a run, is the named label's; an
// annotation of --text-annotations is shown as its description, and it
// has text.
func TestSeverityAndTextNamesReplayed(t *testing.T) {
	parallel(t)
	for _, named := range []bool{false, true} {
		ctx := context.Background()
		s, dir := server(t, func(c *Config) {
			c.CheckContent = true
			if named {
				c.Options.SeverityLabels, c.TextAnnotations = []string{"priority"}, []string{"message"}
			}
		})
		if err := os.WriteFile(filepath.Join(dir, "shop.yaml"), []byte(priorityFile), 0o644); err != nil {
			t.Fatal(err)
		}
		raw := ""
		if err := s.look(ctx, &raw); err != nil {
			t.Fatal(err)
		}
		s.jobs(ctx, true)
		table, err := s.l.RuleTable(ctx)
		if err != nil {
			t.Fatal(err)
		}
		severity := ""
		for _, r := range table {
			if r.Name == "Errors" {
				severity = r.Severity
			}
		}
		if want := map[bool]string{true: "P1"}[named]; severity != want {
			t.Errorf("named %v: kept severity %q, want %q", named, severity, want)
		}
		st, err := s.content(ctx)
		if err != nil {
			t.Fatal(err)
		}
		noText := slices.ContainsFunc(st.findings["Errors"], func(f contentFinding) bool { return f.Kind == content.NoText })
		if noText == named {
			t.Errorf("named %v: no text %v", named, noText)
		}
		_, body, _ := get(t, s.Handler(), "/rules/Errors")
		if shown := strings.Contains(body, "Orders are failing."); named && !shown {
			t.Error("the annotation isn't shown")
		}
		if v := saysViewOf(st.says["Errors"], nil, nil, s.cfg.TextAnnotations, ""); (v.Description == "Orders are failing.") != named {
			t.Errorf("named %v: description %q", named, v.Description)
		}
	}
}

// A backtest's firings carry of their labels the severity alone, as the
// labels named read it, and its comment counts it. The report it serves
// leaves the firings out, so they are read off the comparison.
func TestSeverityNamesBacktest(t *testing.T) {
	parallel(t)
	const before = `groups:
  - name: shop
    rules:
      - alert: Errors
        expr: errors > 5
        for: 2m
        labels: {priority: P1}
`
	after := strings.Replace(before, "for: 2m", "for: 10m", 1)
	rule := rules.Rule{Name: "Errors", Labels: map[string]string{"priority": "P1"}}
	for _, named := range []bool{false, true} {
		b := btServer(t, nil, "", func(c *Config) {
			if named {
				c.Options.SeverityLabels = []string{"priority"}
			}
		})
		var want map[string]string
		if named {
			want = map[string]string{"severity": "P1"}
		}
		md, _ := b.done(t, b.plain, btBody(before, after, map[string]any{"days": 3}))
		if counted := strings.Contains(md, "| Severity `P1` |"); counted != named {
			t.Errorf("named %v: severity counted %v: %s", named, counted, md)
		}
		report := func() *verdict.Report {
			return &verdict.Report{Firings: []verdict.Judged{{Firing: firing.Firing{Rule: "Errors", Labels: map[string]string{"priority": "P1", "service": "checkout"}}}}}
		}
		cmp := &verdict.Comparison{Before: report(), After: report()}
		pr := &prepared{gone: []rules.Rule{rule}, came: []rules.Rule{rule}, loc: time.UTC}
		if _, why := b.s.backtestResult(context.Background(), cmp, pr, &leftAloneHeld{}, b.s.cfg.Options, false); why != "" {
			t.Fatal(why)
		}
		for side, rep := range map[string]*verdict.Report{"before": cmp.Before, "after": cmp.After} {
			if got := rep.Firings[0].Labels; !maps.Equal(got, want) {
				t.Errorf("named %v, %s: labels %v, want %v", named, side, got, want)
			}
		}
	}
}

// priorityAlerts is history, and ALERTS of one alert whose severity is in
// priority.
type priorityAlerts struct{ history }

func (h *priorityAlerts) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	if expr != alertsSeries {
		return h.history.QueryRange(ctx, expr, start, end, step)
	}
	s := prom.Series{Labels: map[string]string{"alertname": "Errors", "alertstate": "firing", "priority": "P1"}}
	for at := now.Add(-30 * time.Hour); !at.After(now.Add(-29 * time.Hour)); at = at.Add(step) {
		if !at.Before(start) && !at.After(end) {
			s.Samples = append(s.Samples, prom.Sample{T: at, V: 1})
		}
	}
	return []prom.Series{s}, nil
}

// With no rules to replay, a rule read from ALERTS has the named label's
// severity.
func TestSeverityNamesOfAlerts(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		names []string
		want  string
	}{{nil, ""}, {[]string{"priority"}, "P1"}} {
		ctx := context.Background()
		s, _ := serverWith(t, &priorityAlerts{}, func(cfg *Config) {
			cfg.RulesPath, cfg.Alerts, cfg.Options.SeverityLabels = "", true, c.names
		})
		s.jobs(ctx, true)
		table, err := s.l.RuleTable(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for r := range maps.Values(table) {
			got = append(got, r.Name+"="+r.Severity)
		}
		if want := []string{"Errors=" + c.want}; !slices.Equal(got, want) {
			t.Errorf("%v: %v, want %v", c.names, got, want)
		}
	}
}
