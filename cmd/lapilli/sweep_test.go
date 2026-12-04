package main

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
)

// loadHistory is the history of one metric, load, that answers a "load > N"
// as a Prometheus does, with the values above N at each step. Its value is
// 0.5 but for some bumps, each a number of days before t0, an hour into the
// day, and as long: incidents are at 20, 19, 18, 17, 16 and 4 days before,
// as the metric peaks (0.95) or, at 18 and 17, only rises (0.85); noise at
// 12 and 11 days before and at 3 (0.82), and at 6 (0.95).
type loadHistory struct{}

var loadOver = regexp.MustCompile(`load > ([0-9.]+)`)

func (loadHistory) QueryRange(_ context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	n := 0.0
	if m := loadOver.FindStringSubmatch(expr); m != nil {
		n, _ = strconv.ParseFloat(m[1], 64)
	} else if expr != "load" {
		return nil, fmt.Errorf("unknown expression %q", expr)
	}
	bump := func(t time.Time, days int, v float64, length time.Duration) bool {
		at := t0.Add(-time.Duration(days) * 24 * time.Hour).Add(time.Hour)
		return !t.Before(at) && t.Before(at.Add(length))
	}
	value := func(t time.Time) float64 {
		switch {
		case bump(t, 20, 0, 40*time.Minute), bump(t, 19, 0, 40*time.Minute), bump(t, 16, 0, 40*time.Minute), bump(t, 4, 0, 40*time.Minute), bump(t, 6, 0, 40*time.Minute):
			return 0.95
		case bump(t, 18, 0, 40*time.Minute), bump(t, 17, 0, 40*time.Minute):
			return 0.85
		case bump(t, 12, 0, 30*time.Minute), bump(t, 11, 0, 30*time.Minute), bump(t, 3, 0, 30*time.Minute):
			return 0.82
		}
		return 0.5
	}
	s := prom.Series{Labels: map[string]string{"service": "checkout"}}
	for t := start; !t.After(end); t = t.Add(step) {
		if v := value(t); v > n {
			s.Samples = append(s.Samples, prom.Sample{T: t, V: v})
		}
	}
	if len(s.Samples) == 0 {
		return nil, nil
	}
	return []prom.Series{s}, nil
}

func sweepIncidentsFile(t *testing.T) string {
	var b strings.Builder
	b.WriteString("incidents:\n")
	for _, d := range []int{20, 19, 18, 17, 16, 4} {
		at := t0.Add(-time.Duration(d) * 24 * time.Hour).Add(time.Hour)
		fmt.Fprintf(&b, "  - id: INC-%d\n    title: Checkout slow\n    start: %s\n    end: %s\n", d, at.Format(time.RFC3339), at.Add(40*time.Minute).Format(time.RFC3339))
	}
	return write(t, "incidents.yaml", b.String())
}

const sweepRules = `groups:
  - name: shop
    rules:
      - alert: CheckoutBusy
        expr: load > 0.9
        for: 5m
        labels: {severity: page}
      - alert: CheckoutTwoNumbers
        expr: load > 0.9 and load < 5
        for: 5m
      - alert: CheckoutAny
        expr: load > 0
        for: 5m
`

func TestSweep(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return loadHistory{}, nil }
	now = func() time.Time { return t0 }
	rulesFile := write(t, "rules.yaml", sweepRules)
	incidents := sweepIncidentsFile(t)
	lapilli := func(args ...string) (int, string, string) {
		var out, errs strings.Builder
		code := run(append([]string{"verdict", "--prometheus", "http://p", "--tz", "UTC", "--rules", rulesFile, "--incidents", incidents, "--step", "5m"}, args...), &out, &errs)
		return code, out.String(), errs.String()
	}

	t.Run("text", func(t *testing.T) {
		code, out, errs := lapilli("--sweep", "CheckoutBusy", "--since", "21d")
		if code != 0 || errs != "" {
			t.Fatalf("exit %d\n%s\n%s", code, out, errs)
		}
		for _, want := range []string{"Lapilli sweep  CheckoutBusy", "Numbers tried: > 0.9 as it is, and 8 others, from 0.72 to 1.08.",
			"the last 7 days are kept apart", "last 7: black", "← the rule as it is",
			"It picks nothing. A row better on the days before that holds on the last 7 is one to try in a pull request, backtested with --compare.\n"} {
			if !strings.Contains(out, want) {
				t.Errorf("no %q in\n%s", want, out)
			}
		}
		if !strings.HasSuffix(out, "backtested with --compare.\n") {
			t.Errorf("the text doesn't end with its closing sentence:\n%s", out)
		}
	})

	t.Run("json", func(t *testing.T) {
		code, out, errs := lapilli("--sweep", "CheckoutBusy", "--since", "21d", "--json")
		if code != 0 || errs != "" {
			t.Fatalf("exit %d\n%s\n%s", code, out, errs)
		}
		var got struct {
			Rule        string    `json:"rule"`
			CheckFrom   time.Time `json:"check_from"`
			NumberSwept bool      `json:"number_swept"`
			Op          string    `json:"op"`
			Rows        []struct {
				Number  float64 `json:"number"`
				ForNS   int64   `json:"for_ns"`
				Now     bool    `json:"now"`
				OnFront bool    `json:"on_front"`
				Chosen  struct {
					Firings, Black, About, Caught int
					DelayNS                       *int64 `json:"delay_ns"`
				} `json:"chosen"`
				Checked *struct {
					Firings, Black, About, Caught int
				} `json:"checked"`
				CheckedVsNow string `json:"checked_vs_now"`
			} `json:"rows"`
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		// Nine numbers, and the "for"s: the rule's own, 5m, with 0, 10m,
		// 15m, 30m and 1h, those a whole number of its evaluations, five
		// minutes apart as --step says (not 1m and 2m).
		if got.Rule != "CheckoutBusy" || !got.NumberSwept || got.Op != ">" || len(got.Rows) != 9*6 || !got.CheckFrom.Equal(t0.Add(-7*24*time.Hour)) {
			t.Fatalf("%s %v %s %d rows, check from %s", got.Rule, got.NumberSwept, got.Op, len(got.Rows), got.CheckFrom)
		}
		nows := 0
		for _, r := range got.Rows {
			if r.Checked == nil || r.CheckedVsNow == "" {
				t.Errorf("a row without the last 7 days: %+v", r)
			}
			if !r.Now {
				continue
			}
			nows++
			// 0.9 and 5m: it catches the incidents 20, 19 and 16 days
			// before; the other two only rise to 0.85. Its black stones
			// are the 0.95 bump 6 days before, in the last 7 days.
			if r.Number != 0.9 || r.ForNS != int64(5*time.Minute) || !r.OnFront || r.Chosen.About != 5 || r.Chosen.Caught != 3 || r.Chosen.Black != 0 ||
				r.Checked.About != 1 || r.Checked.Caught != 1 || r.Checked.Black != 1 || r.CheckedVsNow != "same" {
				t.Errorf("the rule as it is: %+v %+v", r, r.Checked)
			}
		}
		if nows != 1 {
			t.Errorf("%d rows as the rule is", nows)
		}
		// A looser number catches the two that only rise, with the black
		// stones of the 0.82 bumps in the days chosen on.
		for _, r := range got.Rows {
			if r.Number == 0.8 && r.ForNS == int64(5*time.Minute) && (r.Chosen.Caught != 5 || r.Chosen.Black != 2) {
				t.Errorf("0.8 and 5m: %+v", r.Chosen)
			}
		}
	})

	t.Run("too few incidents", func(t *testing.T) {
		few := write(t, "few.yaml", "incidents:\n  - id: INC-1\n    start: "+t0.Add(-20*24*time.Hour+time.Hour).Format(time.RFC3339)+"\n    end: "+t0.Add(-20*24*time.Hour+2*time.Hour).Format(time.RFC3339)+"\n")
		var out, errs strings.Builder
		code := run([]string{"verdict", "--prometheus", "http://p", "--tz", "UTC", "--rules", rulesFile, "--incidents", few, "--step", "5m", "--since", "21d", "--sweep", "CheckoutBusy"}, &out, &errs)
		if code != 0 || !strings.Contains(out.String(), "Only 1 incident is about this rule on the days chosen on: what the rows catch is too few to go by") {
			t.Errorf("exit %d\n%s\n%s", code, out.String(), errs.String())
		}
	})

	t.Run("held back", func(t *testing.T) {
		code, out, errs := lapilli("--sweep", "CheckoutBusy", "--since", "10d")
		if code != 0 || errs != "" || !strings.Contains(out, "Nothing is held back") || !strings.Contains(out, "--since 14d") || strings.Contains(out, "last 7: black") {
			t.Errorf("exit %d\n%s\n%s", code, out, errs)
		}
		code, out, _ = lapilli("--sweep", "CheckoutBusy", "--since", "10d", "--json")
		if code != 0 || strings.Contains(out, "check_from") || strings.Contains(out, `"checked"`) {
			t.Errorf("json: exit %d\n%s", code, out)
		}
	})

	t.Run("the for alone", func(t *testing.T) {
		for rule, why := range map[string]string{"CheckoutTwoNumbers": "more than one number", "CheckoutAny": "its number is 0"} {
			code, out, errs := lapilli("--sweep", rule, "--since", "21d")
			if code != 0 || errs != "" || !strings.Contains(out, `Only the "for" is swept: `) || !strings.Contains(out, why) {
				t.Errorf("%s: exit %d\n%s\n%s", rule, code, out, errs)
			}
			code, out, _ = lapilli("--sweep", rule, "--since", "21d", "--json")
			if code != 0 || !strings.Contains(out, `"number_swept": false`) || !strings.Contains(out, `"why_not"`) || strings.Contains(out, `"op"`) {
				t.Errorf("%s json: exit %d\n%s", rule, code, out)
			}
		}
	})

	// A Grafana rule's number is swept as a cross, not the grid: its own "for"
	// with each number, and its own number with each "for", each a replay of
	// its own, and each row what lapilli verdict says of the rule written with
	// that number and "for".
	t.Run("a Grafana rule", func(t *testing.T) {
		grafana := func(number, forOf string) string {
			return `apiVersion: 1
groups:
  - orgId: 1
    name: shop
    folder: checkout
    interval: 1m
    rules:
      - uid: busy
        title: CheckoutGrafanaBusy
        condition: C
        for: ` + forOf + `
        noDataState: OK
        execErrState: OK
        data:
          - {refId: A, datasourceUid: prom, relativeTimeRange: {from: 600, to: 0}, model: {expr: load, instant: true, refId: A}}
          - refId: B
            datasourceUid: __expr__
            model: {type: reduce, expression: A, reducer: last, refId: B}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [` + number + `]}}], refId: C}
`
		}
		file := write(t, "grafana.yaml", grafana("0.9", "5m"))
		var out, errs strings.Builder
		code := run([]string{"verdict", "--prometheus", "http://p", "--tz", "UTC", "--rules", file, "--incidents", incidents, "--sweep", "CheckoutGrafanaBusy", "--since", "21d", "--step", "1m", "--json"}, &out, &errs)
		if code != 0 {
			t.Fatalf("exit %d\n%s\n%s", code, out.String(), errs.String())
		}
		var rep struct {
			Grid        string `json:"grid"`
			NumberSwept bool   `json:"number_swept"`
			Op          string
			Rows        []struct {
				Number  float64 `json:"number"`
				ForNS   int64   `json:"for_ns"`
				Now     bool
				Chosen  struct{ Firings, Caught int }
				Checked struct{ Firings, Caught int }
			}
		}
		if err := json.Unmarshal([]byte(out.String()), &rep); err != nil || !rep.NumberSwept || rep.Grid != "cross" || rep.Op != ">" {
			t.Fatalf("%v: %+v\n%s", err, rep, out.String())
		}
		own := int64(5 * time.Minute)
		numbers, fors := map[float64]bool{}, map[int64]bool{}
		for _, row := range rep.Rows {
			if row.Number != 0.9 && row.ForNS != own {
				t.Errorf("a pair off the cross: %+v", row)
			}
			numbers[row.Number], fors[row.ForNS] = true, true
		}
		if len(numbers) < 5 || len(numbers) > 9 || len(fors) < 4 || len(rep.Rows) != len(numbers)+len(fors)-1 {
			t.Errorf("%d rows, %d numbers, %d fors: %+v", len(rep.Rows), len(numbers), len(fors), rep.Rows)
		}
		// Each row is what verdict says of the rule written with its number and "for".
		checked := 0
		fired := map[int]bool{}
		for _, row := range rep.Rows {
			fired[row.Chosen.Firings+row.Checked.Firings] = true
			if row.Now {
				continue
			}
			checked++
			f := write(t, "row.yaml", grafana(strconv.FormatFloat(row.Number, 'g', -1, 64), time.Duration(row.ForNS).String()))
			var o, e strings.Builder
			if code := run([]string{"verdict", "--prometheus", "http://p", "--tz", "UTC", "--rules", f, "--incidents", incidents, "--since", "21d", "--step", "1m", "--json"}, &o, &e); code != 0 {
				t.Fatalf("exit %d\n%s", code, e.String())
			}
			var v struct{ Rules []struct{ Firings int } }
			if err := json.Unmarshal([]byte(o.String()), &v); err != nil || len(v.Rules) != 1 || v.Rules[0].Firings != row.Chosen.Firings+row.Checked.Firings {
				t.Errorf("number %v for %s: verdict fired %+v, the sweep %d", row.Number, time.Duration(row.ForNS), v.Rules, row.Chosen.Firings+row.Checked.Firings)
			}
		}
		if checked == 0 || len(fired) < 3 {
			t.Errorf("%d rows checked against verdict, %d different counts of firings: the test sees little", checked, len(fired))
		}
		// In the text, which says the grid is a cross.
		out.Reset()
		errs.Reset()
		code = run([]string{"verdict", "--prometheus", "http://p", "--tz", "UTC", "--rules", file, "--incidents", incidents, "--sweep", "CheckoutGrafanaBusy", "--since", "21d", "--step", "1m"}, &out, &errs)
		if code != 0 || !strings.Contains(out.String(), "Numbers tried: > 0.9 as it is") || !strings.Contains(out.String(), "The grid is a cross, not every pair:") {
			t.Errorf("text: exit %d\n%s\n%s", code, out.String(), errs.String())
		}
	})

	t.Run("the rule's name", func(t *testing.T) {
		code, _, errs := lapilli("--sweep", "NoSuchRule")
		if code != 1 || !strings.Contains(errs, "--sweep NoSuchRule: no alert rule has that name") {
			t.Errorf("unknown: exit %d\n%s", code, errs)
		}
		twice := write(t, "twice.yaml", `groups:
  - name: shop
    rules:
      - alert: CheckoutBusy
        expr: load > 0.9
      - alert: CheckoutBusy
        expr: load > 0.9
`)
		var out, errs2 strings.Builder
		code = run([]string{"verdict", "--prometheus", "http://p", "--rules", twice, "--incidents", incidents, "--sweep", "CheckoutBusy"}, &out, &errs2)
		if code != 1 || !strings.Contains(errs2.String(), "2 rules have that name") {
			t.Errorf("twice: exit %d\n%s", code, errs2.String())
		}
		told := write(t, "told.yaml", `groups:
  - name: shop
    rules:
      - alert: CheckoutBusy
        expr: load > 0.9
        labels: {severity: page}
      - alert: CheckoutBusy
        expr: load > 0.9
        labels: {severity: ticket}
`)
		out.Reset()
		errs2.Reset()
		code = run([]string{"verdict", "--prometheus", "http://p", "--rules", told, "--incidents", incidents, "--sweep", "CheckoutBusy"}, &out, &errs2)
		if code != 1 || !strings.Contains(errs2.String(), "told apart: give one of CheckoutBusy [severity=") {
			t.Errorf("told apart: exit %d\n%s", code, errs2.String())
		}
	})

	t.Run("refusals", func(t *testing.T) {
		for _, c := range []struct {
			args []string
			want string
		}{
			{[]string{"--compare", rulesFile}, "doesn't go with --compare"},
			{[]string{"--markdown"}, "doesn't go with --markdown"},
			{[]string{"--csv"}, "doesn't go with --csv"},
			{[]string{"--metrics"}, "doesn't go with --metrics"},
			{[]string{"--expect", rulesFile}, "doesn't go with --expect"},
			{[]string{"--draft-expectations", "draft.yaml"}, "doesn't go with --draft-expectations"},
			{[]string{"--push", "http://pushgateway:9091"}, "doesn't go with --push"},
			{[]string{"--slack-webhook-file", rulesFile}, "doesn't go with --slack-webhook-file"},
			{[]string{"--rules", rulesFile + "@2026-10-01T00:00:00Z"}, "--rules FILE@TIME"},
			{[]string{"--alerts"}, "doesn't go with --alerts"},
			{[]string{"--firings", rulesFile}, "doesn't go with --firings"},
		} {
			code, _, errs := lapilli(append([]string{"--sweep", "CheckoutBusy"}, c.args...)...)
			if code != 2 || !strings.Contains(errs, c.want) {
				t.Errorf("%v: exit %d\n%s", c.args, code, errs)
			}
		}
		// Without what went wrong, nothing is judged.
		var out, errs strings.Builder
		code := run([]string{"verdict", "--prometheus", "http://p", "--rules", rulesFile, "--sweep", "CheckoutBusy"}, &out, &errs)
		if code != 2 || !strings.Contains(errs.String(), "give the incidents, --incidents FILE or --impact PROMQL") {
			t.Errorf("no incidents: exit %d\n%s", code, errs.String())
		}
		// lapilli serve doesn't take it.
		out.Reset()
		errs.Reset()
		code = run([]string{"serve", "--rules", rulesFile, "--prometheus", "http://p", "--sweep", "CheckoutBusy"}, &out, &errs)
		if code != 2 || !strings.Contains(errs.String(), "lapilli serve doesn't take --sweep") {
			t.Errorf("serve: exit %d\n%s", code, errs.String())
		}
		// A name it is given.
		code, _, errs2 := lapilli("--sweep", "")
		if code != 2 || !strings.Contains(errs2, "--sweep needs the name of an alert rule") {
			t.Errorf("empty: exit %d\n%s", code, errs2)
		}
	})
}

// The rule as it is, in a sweep's rows, is what lapilli verdict says of it,
// also where its "for" isn't a whole number of steps: a replay looks back by
// the "for" from the period's start, so its evaluations are half a step off
// the steps' own.
func TestSweepRowOfTheRuleAsItIsIsWhatVerdictSays(t *testing.T) {
	for _, c := range []struct {
		name, clause string
		delay        time.Duration
	}{
		{"for", "for: 30s", time.Minute},
		{"keep_firing_for", "keep_firing_for: 90s", 30 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			sweepRowIsVerdict(t, sweepCase{
				rules:     "groups:\n  - name: shop\n    rules:\n      - alert: CheckoutBusy\n        expr: load > 0.9\n        " + c.clause + "\n",
				name:      "CheckoutBusy",
				history:   loadHistory{},
				incidents: sweepIncidentsFile(t),
				delay:     &c.delay,
			})
		})
	}
	// A Grafana rule whose alert is on when the period starts: a replay
	// looks back by the "for" and writes its states from there, and so does
	// each pair of the sweep.
	t.Run("a Grafana alert on at the period start", func(t *testing.T) {
		start := t0.Add(-21 * 24 * time.Hour)
		sweepRowIsVerdict(t, sweepCase{
			rules: `apiVersion: 1
groups:
  - orgId: 1
    name: shop
    folder: checkout
    interval: 1m
    rules:
      - uid: busy
        title: CheckoutGrafanaBusy
        condition: C
        for: 5m
        keep_firing_for: 3m
        noDataState: OK
        execErrState: OK
        data:
          - {refId: A, datasourceUid: prom, relativeTimeRange: {from: 600, to: 0}, model: {expr: load, instant: true, refId: A}}
          - refId: B
            datasourceUid: __expr__
            model: {type: reduce, expression: A, reducer: last, refId: B}
          - refId: C
            datasourceUid: __expr__
            model: {type: threshold, expression: B, conditions: [{evaluator: {type: gt, params: [0.9]}}], refId: C}
`,
			name:    "CheckoutGrafanaBusy",
			history: onAtStartHistory{until: start.Add(30 * time.Minute)},
			incidents: write(t, "start-incidents.yaml", fmt.Sprintf("incidents:\n  - id: INC-1\n    start: %s\n    end: %s\n",
				start.Add(10*time.Minute).Format(time.RFC3339), start.Add(25*time.Minute).Format(time.RFC3339))),
		})
	})
}

// onAtStartHistory is a metric "load" that is high until a time, before the
// period starts too, and low after it.
type onAtStartHistory struct{ until time.Time }

func (h onAtStartHistory) QueryRange(_ context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	if expr != "load" {
		return nil, fmt.Errorf("unknown expression %q", expr)
	}
	s := prom.Series{Labels: map[string]string{"service": "checkout"}}
	for t := start; !t.After(end); t = t.Add(step) {
		v := 0.5
		if t.Before(h.until) {
			v = 0.95
		}
		s.Samples = append(s.Samples, prom.Sample{T: t, V: v})
	}
	return []prom.Series{s}, nil
}

// sweepCase is a rule file and what it is judged against, for a sweep's row
// to be set beside what lapilli verdict says.
type sweepCase struct {
	rules, name string
	history     history
	incidents   string
	// delay, when set, is the delay the test expects of the catch: so it
	// sees something.
	delay *time.Duration
}

func sweepRowIsVerdict(t *testing.T, c sweepCase) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return c.history, nil }
	now = func() time.Time { return t0 }
	rulesFile := write(t, "rules.yaml", c.rules)
	incidents := c.incidents
	lapilli := func(args ...string) []byte {
		var out, errs strings.Builder
		code := run(append([]string{"verdict", "--prometheus", "http://p", "--tz", "UTC", "--rules", rulesFile, "--incidents", incidents, "--since", "21d", "--step", "1m", "--json"}, args...), &out, &errs)
		if code != 0 {
			t.Fatalf("exit %d\n%s\n%s", code, out.String(), errs.String())
		}
		return []byte(out.String())
	}
	var verdict struct {
		Rules []struct {
			Firings int
		}
		Incidents []struct {
			CaughtBy []struct {
				Delay int64 `json:"delay_ns"`
			} `json:"caught_by"`
		}
	}
	if err := json.Unmarshal(lapilli(), &verdict); err != nil {
		t.Fatal(err)
	}
	var caught int
	var delay int64
	for _, in := range verdict.Incidents {
		for _, c := range in.CaughtBy {
			caught++
			delay = c.Delay
		}
	}
	if caught == 0 || c.delay != nil && delay != int64(*c.delay) {
		t.Fatalf("verdict: %d caught, a delay of %s: the test sees nothing", caught, time.Duration(delay))
	}
	var sweep struct {
		Rows []struct {
			Now    bool `json:"now"`
			Chosen struct {
				Firings, Caught int
				DelayNS         int64 `json:"delay_ns"`
			} `json:"chosen"`
			Checked struct {
				Firings, Caught int
			} `json:"checked"`
		}
	}
	if err := json.Unmarshal(lapilli("--sweep", c.name), &sweep); err != nil {
		t.Fatal(err)
	}
	for _, row := range sweep.Rows {
		if !row.Now {
			continue
		}
		if got := row.Chosen.Firings + row.Checked.Firings; got != verdict.Rules[0].Firings {
			t.Errorf("the rule as it is fired %d times in the sweep, %d in verdict", got, verdict.Rules[0].Firings)
		}
		if got := row.Chosen.Caught + row.Checked.Caught; got != caught {
			t.Errorf("the rule as it is caught %d incidents in the sweep, %d in verdict", got, caught)
		}
		if row.Chosen.DelayNS != delay {
			t.Errorf("the rule as it is caught after %s in the sweep, %s in verdict", time.Duration(row.Chosen.DelayNS), time.Duration(delay))
		}
		return
	}
	t.Error("no row is the rule as it is")
}
