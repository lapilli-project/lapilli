package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// --by-week cuts --compare's report by week, counted back from the period's
// end: in the text after the summary, in Markdown as a folded table, in
// --json as by_week and the summary's weeks. Left out without it, and
// refused without --compare.
func TestCompareByWeek(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return fakeHistory{}, nil }
	now = func() time.Time { return t0 }
	rulesWith := func(forDur string) string {
		return `groups:
  - name: shop
    rules:
      - alert: CheckoutErrors
        expr: errors > 5
        for: ` + forDur + `
`
	}
	inPlace := write(t, "base.yaml", rulesWith("5m"))
	// Held 2h, CheckoutErrors never fires: errors > 5 lasts an hour.
	slower := write(t, "slower.yaml", rulesWith("2h"))
	incidents := write(t, "incidents.yaml", fmt.Sprintf("incidents:\n  - id: INC-7\n    title: Checkout down\n    start: %s\n    end: %s\n",
		t0.Add(-3*time.Hour).Format(time.RFC3339), t0.Add(-2*time.Hour).Format(time.RFC3339)))
	lapilli := func(args ...string) (int, string, string) {
		var out, errs strings.Builder
		code := run(append([]string{"verdict", "--prometheus", "http://p", "--tz", "UTC", "--since", "14d", "--rules", slower, "--compare", inPlace, "--incidents", incidents}, args...), &out, &errs)
		return code, out.String(), errs.String()
	}

	code, out, errs := lapilli("--by-week")
	if code != 0 {
		t.Fatalf("text: exit %d\n%s", code, errs)
	}
	for _, want := range []string{"\nWeek by week\n", "2026-10-26 → 2026-11-02", "1 → 0", "Every one of the 2 weeks has under 3 judged firings (white or black)", "An incident is lost in the week starting 2026-10-26."} {
		if !strings.Contains(out, want) {
			t.Errorf("text: no %q in\n%s", want, out)
		}
	}

	code, out, errs = lapilli("--by-week", "--json")
	if code != 0 {
		t.Fatalf("json: exit %d\n%s", code, errs)
	}
	var c struct {
		Summary struct {
			Weeks struct {
				Weeks  int         `json:"weeks"`
				TooFew int         `json:"too_few"`
				LostIn []time.Time `json:"lost_in"`
			} `json:"weeks"`
		} `json:"summary"`
		ByWeek []struct {
			Short  bool `json:"short"`
			Before struct {
				Firings int `json:"firings"`
			} `json:"before"`
			After struct {
				Firings int `json:"firings"`
			} `json:"after"`
			IncidentsLost int `json:"incidents_lost"`
		} `json:"by_week"`
	}
	if err := json.Unmarshal([]byte(out), &c); err != nil {
		t.Fatal(err)
	}
	if len(c.ByWeek) != 2 || c.ByWeek[0].Short || c.ByWeek[0].IncidentsLost != 0 || c.ByWeek[1].IncidentsLost != 1 || c.ByWeek[1].Before.Firings != 1 || c.ByWeek[1].After.Firings != 0 {
		t.Errorf("by_week = %+v", c.ByWeek)
	}
	if w := c.Summary.Weeks; w.Weeks != 2 || w.TooFew != 2 || len(w.LostIn) != 1 || !w.LostIn[0].Equal(t0.Add(-7*24*time.Hour)) {
		t.Errorf("weeks = %+v", w)
	}

	code, out, errs = lapilli("--by-week", "--markdown")
	if code != 0 || !strings.Contains(out, "<details><summary>Week by week</summary>") || !strings.Contains(out, `"weeks":{"weeks":2`) {
		t.Errorf("markdown: exit %d\n%s\n%s", code, out, errs)
	}

	// Without the flag, none of it.
	for _, extra := range []string{"", "--json", "--markdown"} {
		args := []string{}
		if extra != "" {
			args = append(args, extra)
		}
		if code, out, errs = lapilli(args...); code != 0 || strings.Contains(out, "Week by week") || strings.Contains(out, "by_week") || strings.Contains(out, `"weeks"`) {
			t.Errorf("without --by-week %q: exit %d\n%s\n%s", extra, code, out, errs)
		}
	}
}

func TestByWeekRefusals(t *testing.T) {
	alone(t)
	rules := write(t, "rules.yaml", "groups:\n  - name: g\n    rules:\n      - alert: A\n        expr: up == 0\n")
	var out, errs strings.Builder
	if code := run([]string{"verdict", "--rules", rules, "--prometheus", "http://p", "--by-week"}, &out, &errs); code == 0 || !strings.Contains(errs.String(), "--by-week cuts --compare's report by week: it goes with --compare") {
		t.Errorf("without --compare: exit %d\n%s", code, errs.String())
	}
	errs.Reset()
	if code := run([]string{"serve", "--by-week", "--prometheus", "http://p"}, &out, &errs); code == 0 || !strings.Contains(errs.String(), "lapilli serve doesn't take --by-week") {
		t.Errorf("serve: exit %d\n%s", code, errs.String())
	}
}
