package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type comparedSearches struct {
	Before, After searchReport
	Summary       struct {
		FiringsBefore int `json:"firings_before"`
		FiringsAfter  int `json:"firings_after"`
		Unreplayed    int `json:"unreplayed"`
	}
	Missed []any
	Sweeps []any
}

// --compare with --grafana-searches backtests a change to a rule on
// Elasticsearch: --grafana is searched and no rule or history is read of it,
// both sides search once what they ask alike, and a rule left out on one
// side is left out on both.
func TestVerdictCompareGrafanaSearches(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return errorsHistory{}, nil }
	now = func() time.Time { return t0 }
	g := &searchGrafana{}
	srv := httptest.NewServer(g)
	defer srv.Close()
	token := write(t, "token", "glsa_viewer\n")
	incidents := write(t, "incidents.yaml", "incidents:\n  - {id: INC-1, title: Errors, start: 2026-11-01T23:30:00Z, end: 2026-11-01T23:40:00Z}\n")
	change := func(old, new string) string {
		if !strings.Contains(searchedRules, old) {
			t.Fatal("no " + old)
		}
		return write(t, "after.yaml", strings.Replace(searchedRules, old, new, 1))
	}
	current := write(t, "before.yaml", searchedRules)
	higher := change("params: [5]", "params: [100]")
	longer := change("for: 0s", "for: 5m")
	other := change(`"status:500"`, `"status:503"`)
	elsewhere := change("datasourceUid: es,", "datasourceUid: unknown,")

	// compare is a comparison of proposed with current, and how many
	// evaluations it searched.
	compare := func(code int, proposed string, more ...string) (comparedSearches, string, string, int) {
		t.Helper()
		g.mu.Lock()
		g.searches, g.windows, g.others = 0, nil, nil
		g.mu.Unlock()
		args := append([]string{"verdict", "--rules", proposed, "--compare", current, "--incidents", incidents, "--prometheus", "http://p",
			"--grafana", srv.URL, "--grafana-token-file", token, "--grafana-searches", "1000", "--tz", "UTC", "--since", "2h"}, more...)
		var stdout, stderr bytes.Buffer
		if got := run(args, &stdout, &stderr); got != code {
			t.Fatalf("exit %d, want %d: %s", got, code, stderr.String())
		}
		for _, no := range g.others {
			if strings.Contains(no, "/provisioning/") || strings.Contains(no, "/annotations") || strings.Contains(no, "/ruler/") {
				t.Errorf("asked %s", no)
			}
		}
		var c comparedSearches
		if strings.HasPrefix(stdout.String(), "{") {
			if err := json.Unmarshal(stdout.Bytes(), &c); err != nil {
				t.Fatal(err)
			}
		}
		return c, stdout.String(), stderr.String(), g.searches
	}

	c, _, said, one := compare(0, higher, "--json")
	b, a := c.Before.Rules[0], c.After.Rules[0]
	if c.Summary.FiringsBefore != 1 || c.Summary.FiringsAfter != 0 || !b.Replayed || !a.Replayed ||
		b.SearchedBy != "Elasticsearch plugin 12.9.7" || a.SearchedBy != b.SearchedBy {
		t.Errorf("higher: %+v %+v %+v", c.Summary, b, a)
	}
	if one == 0 || strings.Count(said, "searched through Grafana 13.3.0") != 1 {
		t.Errorf("%d searches, said %s", one, said)
	}
	// One replay's searches, and the same cap holds them.
	if _, _, _, n := compare(0, higher, "--grafana-searches", "150"); n != one || one > 150 {
		t.Errorf("searched %d, then %d", one, n)
	}
	for _, format := range [][]string{nil, {"--markdown"}} {
		_, text, _, _ := compare(0, higher, format...)
		for _, want := range []string{"the replay reads what the index holds now", "Searched through Grafana's query API: Errors logged (Elasticsearch plugin 12.9.7)."} {
			// Markdown writes the names as code.
			if !strings.Contains(strings.ReplaceAll(text, "`", ""), want) {
				t.Errorf("%v: no %q in:\n%s", format, want, text)
			}
		}
	}
	c, _, _, n := compare(0, longer, "--json")
	if n <= one || n >= 2*one || c.Summary.Unreplayed != 0 {
		t.Errorf("longer: %d searches, one replay %d, %+v", n, one, c.Summary)
	}
	// Two queries are two replays' evaluations. The searches that check a
	// data source's batches are shared by the two asked at once, so how many
	// of them there are hangs on which ends first: not more than each alone.
	evaluations := func() int { return len(g.windows) }
	compare(0, higher)
	each := evaluations()
	two := func(n int) bool { return evaluations() == 2*each && n <= 2*one }
	if _, _, _, n := compare(0, other, "--json"); !two(n) {
		t.Errorf("another query: %d searches of %d evaluations, one replay %d of %d", n, evaluations(), one, each)
	}
	if _, redacted, _, _ := compare(0, other, "--json", "--redact"); strings.Contains(redacted, "status:50") || strings.Contains(redacted, "Errors logged") || strings.Contains(redacted, "12.9.7") {
		t.Errorf("redacted:\n%s", redacted)
	}

	// The after side alone past a cap, its search failed, or on a data
	// source Grafana doesn't know: neither side is compared.
	leftOut := func(name, proposed, why string, more ...string) {
		t.Helper()
		c, _, _, _ := compare(0, proposed, append([]string{"--json", "--fail-missed"}, more...)...)
		b, a := c.Before.Rules[0], c.After.Rules[0]
		if b.Replayed || a.Replayed || b.Firings+a.Firings != 0 || c.Summary.FiringsBefore+c.Summary.FiringsAfter != 0 ||
			c.Summary.Unreplayed != 1 || len(c.Missed) != 0 || !strings.Contains(a.Unsupported, why) ||
			!strings.Contains(b.Unsupported, why) || !strings.Contains(b.Unsupported, "on the after side") {
			t.Errorf("%s: %+v before %+v after %+v", name, c.Summary, b, a)
		}
		_, text, _, _ := compare(0, proposed, more...)
		if !strings.Contains(text, "Firings 0 → 0") || !strings.Contains(text, "Could not replay 1 rule") {
			t.Errorf("%s:\n%s", name, text)
		}
	}
	perRule := []string{"--grafana-searches-per-rule", "130"}
	leftOut("capped", longer, "past --grafana-searches-per-rule 130", perRule...)
	g.failQuery = "status:503"
	leftOut("failed", other, "cannot parse status:503")
	_, _, stderr, _ := compare(1, other, "--fail-unreplayed")
	if !strings.Contains(stderr, "(--fail-unreplayed)") {
		t.Error(stderr)
	}
	g.failQuery = ""
	leftOut("unknown data source", elsewhere, "no PromQL expr")

	// A sweep's numbers over the query are read from what was kept: what it
	// asks beyond the replay is the look-back of the longer "for"s, once,
	// and not a replay for each of its pairs. Past the cap, it says so.
	c, _, _, n = compare(0, higher, "--json", "--sweep-changed")
	if len(c.Sweeps) != 1 || n <= one || n >= 2*one {
		t.Errorf("sweeps %v: %d searches, one replay %d", c.Sweeps, n, one)
	}
	if _, _, stderr, n := compare(0, higher, "--json", "--sweep-changed", "--grafana-searches", "150"); n > 150 || !strings.Contains(stderr, "sweeping the numbers around the change:") {
		t.Errorf("%d searches, said %s", n, stderr)
	}
	if _, _, _, n := compare(0, higher, "--json", "--room"); n != one {
		t.Errorf("--room: %d searches, one replay %d", n, one)
	}
	// --changed-only searches the rules that differ alone.
	second := strings.ReplaceAll(searchedRules[strings.Index(searchedRules, "      - uid:"):], "status:500", "status:404")
	second = strings.Replace(strings.Replace(second, "errlog", "missing", 1), "Errors logged", "Pages missing", 1)
	current = write(t, "two.yaml", searchedRules+second)
	proposed := write(t, "two-after.yaml", strings.Replace(searchedRules, "params: [5]", "params: [100]", 1)+second)
	if c, _, _, n := compare(0, proposed, "--json"); !two(n) || c.Summary.FiringsBefore != 2 {
		t.Errorf("both rules: %d searches of %d evaluations, one replay %d of %d, %+v", n, evaluations(), one, each, c.Summary)
	}
	if c, _, _, n := compare(0, proposed, "--json", "--changed-only"); n != one || c.Summary.FiringsBefore != 1 {
		t.Errorf("--changed-only: %d searches, %+v", n, c.Summary)
	}
}
