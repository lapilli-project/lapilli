package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/alarmtest"
	"lapilli.dev/internal/source"
)

const (
	nrURL = "https://api.newrelic.com/graphql?account=42"
	nrKey = "NRAK-TESTKEY0123456789"
)

// nrStand sets newNerdGraph to a stand-in of account 42, whose host "a" has
// errors from 01:00 to 01:20 on t0's day and whose host "b" none, and
// returns it with its key's file.
func nrStand(t *testing.T) (*alarmtest.NewRelic, *alarmtest.Transport, string) {
	t.Helper()
	at := func(from, to int) func(time.Time) (any, int) {
		return func(x time.Time) (any, int) {
			if m := int(x.Sub(t0).Minutes()); m >= from && m < to {
				return 9.0, 5
			}
			return 1.0, 5
		}
	}
	s := &alarmtest.NewRelic{Key: nrKey, Account: 42, Data: map[string][]alarmtest.NewRelicSignal{
		"Transaction": {{Facet: "a", At: at(60, 80)}, {Facet: "b", At: at(0, 0)}},
	}}
	tr := &alarmtest.Transport{H: s}
	newNerdGraph = func(f *verdictFlags) (*source.NerdGraph, error) {
		n, err := source.NewNerdGraph(f.newrelic, f.newrelicKey, "lapilli/test")
		if err != nil {
			return nil, err
		}
		n.Transport, n.Now = tr, func() time.Time { return t0.Add(48 * time.Hour) }
		n.Sleep = func(context.Context, time.Duration) error { return nil }
		return n, nil
	}
	return s, tr, write(t, "key", nrKey+"\n")
}

// nrPlan is a Terraform plan's JSON of one condition, critical above
// threshold for five minutes and warning above 3 at least once in ten, and
// one anomaly condition.
func nrPlan(t *testing.T, threshold int, more ...map[string]any) string {
	t.Helper()
	resource := func(name string, values map[string]any) map[string]any {
		return map[string]any{"mode": "managed", "type": "newrelic_nrql_alert_condition", "name": name,
			"address": "newrelic_nrql_alert_condition." + name, "values": values}
	}
	rs := []any{resource("errors", map[string]any{
		"id": "900:111", "policy_id": 900, "account_id": 42, "name": "checkout errors", "type": "static", "enabled": true,
		"aggregation_window": 60, "aggregation_method": "event_flow", "aggregation_delay": "120", "fill_option": "none",
		"nrql":     []any{map[string]any{"query": "SELECT average(errors) FROM Transaction WHERE appName = 'checkout' FACET host"}},
		"critical": []any{map[string]any{"operator": "above", "threshold": threshold, "threshold_duration": 300, "threshold_occurrences": "all"}},
		"warning":  []any{map[string]any{"operator": "above", "threshold": 3, "threshold_duration": 600, "threshold_occurrences": "at_least_once"}},
	}), resource("anomaly", map[string]any{
		"id": "900:222", "policy_id": 900, "name": "checkout anomaly", "type": "baseline", "aggregation_window": 60,
		"nrql":     []any{map[string]any{"query": "SELECT count(*) FROM Transaction"}},
		"critical": []any{map[string]any{"operator": "above", "threshold": 3, "threshold_duration": 300}},
	})}
	for _, m := range more {
		rs = append(rs, m)
	}
	b, err := json.Marshal(map[string]any{"format_version": "1.0", "planned_values": map[string]any{"root_module": map[string]any{"resources": rs}}})
	if err != nil {
		t.Fatal(err)
	}
	return write(t, fmt.Sprintf("plan-%d.json", threshold), string(b))
}

// A facet that is an expression is named by its place, so that --redact,
// which keeps labels' names, doesn't keep the literals it compares.
func TestNewRelicRedactFacetExpression(t *testing.T) {
	alone(t)
	s, _, key := nrStand(t)
	s.Data["Transaction"][0].Facet = []any{"db", "one"}
	s.Data["Transaction"][1].Facet = []any{"globex", "two"}
	plan := nrPlan(t, 5)
	b, err := os.ReadFile(plan)
	if err != nil {
		t.Fatal(err)
	}
	const by = "FACET cases(WHERE host LIKE 'db-primary-7%' AS 'db', WHERE customer = 'Globex Corp' AS 'globex'), if(appName = 'acme-payments-prod', 'acme', 'other')"
	with, err := json.Marshal(by)
	if err != nil {
		t.Fatal(err)
	}
	b = []byte(strings.Replace(string(b), "FACET host", strings.Trim(string(with), `"`), 1))
	incidents := write(t, "incidents.yaml", nrIncidents)
	args := nrPeriod(key, "--rules", write(t, "cases.json", string(b)), "--incidents", incidents, "--json")
	out := func(args []string) string {
		var stdout, stderr strings.Builder
		if code := run(args, &stdout, &stderr); code != 0 {
			t.Fatalf("exit %d\n%s%s", code, stdout.String(), stderr.String())
		}
		return stdout.String()
	}
	if plain := out(args); !strings.Contains(plain, `"facet_1"`) || !strings.Contains(plain, `"facet_2"`) {
		t.Errorf("no facet_1 and facet_2 labels:\n%s", plain)
	}
	red := out(append(args, "--redact"))
	for _, secret := range []string{"db-primary-7", "Globex Corp", "acme-payments-prod", "appName"} {
		if strings.Contains(red, secret) {
			t.Errorf("a redacted report holds %q:\n%s", secret, red)
		}
	}
}

const nrIncidents = "incidents:\n  - {id: INC-7, title: Checkout down, start: 2026-11-02T01:00:00Z, end: 2026-11-02T01:30:00Z}\n"

func nrPeriod(key string, args ...string) []string {
	return append([]string{"verdict", "--newrelic", nrURL, "--newrelic-key-file", key, "--from", "2026-11-02T00:00:00Z", "--to", "2026-11-02T06:00:00Z", "--tz", "UTC"}, args...)
}

func TestNewRelicVerdict(t *testing.T) {
	alone(t)
	s, tr, key := nrStand(t)
	incidents := write(t, "incidents.yaml", nrIncidents)
	var stdout, stderr strings.Builder
	if code := run(nrPeriod(key, "--rules", nrPlan(t, 5), "--incidents", incidents), &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout.String(), stderr.String())
	}
	golden(t, "testdata/newrelic/report.txt", stdout.String())
	if strings.Contains(stdout.String()+stderr.String(), nrKey) {
		t.Error("the key is said")
	}
	if tr.Hosts["api.newrelic.com"] == 0 || len(tr.Hosts) != 1 {
		t.Errorf("hosts %v", tr.Hosts)
	}
	_, docs := s.Asked()
	for _, d := range docs {
		if strings.Contains(d, "mutation") {
			t.Errorf("a write: %s", d)
		}
	}
}

// --alarms reads the account's conditions, and --firings' incidents of one
// replayed are left out, of one that can't be judged as its rule.
func TestNewRelicAlarmsAndFirings(t *testing.T) {
	alone(t)
	s, _, key := nrStand(t)
	cond := func(id, name, typ string) map[string]any {
		return map[string]any{"id": id, "name": name, "type": typ, "enabled": true, "policyId": "900",
			"nrql":   map[string]any{"query": "SELECT average(errors) FROM Transaction FACET host"},
			"signal": map[string]any{"aggregationWindow": 60, "aggregationDelay": 120},
			"terms":  []any{map[string]any{"priority": "CRITICAL", "operator": "ABOVE", "threshold": 5, "thresholdDuration": 300, "thresholdOccurrences": "ALL"}}}
	}
	s.Conditions = []map[string]any{cond("111", "checkout errors", "STATIC"), cond("222", "checkout anomaly", "BASELINE")}
	incidents := write(t, "incidents.yaml", nrIncidents)
	recorded := write(t, "firings.jsonl", `{"rule":"checkout errors","labels":{"alarm_id":"111","severity":"critical"},"start":"2026-11-02T01:07:00Z","end":"2026-11-02T01:20:00Z"}
{"rule":"checkout anomaly","labels":{"alarm_id":"222","severity":"critical"},"start":"2026-11-02T01:03:00Z","end":"2026-11-02T01:25:00Z"}
`)
	var stdout, stderr strings.Builder
	code := run(nrPeriod(key, "--alarms", "nr="+nrURL, "--firings", recorded, "--incidents", incidents, "--json"), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout.String(), stderr.String())
	}
	var rep struct {
		Rules []struct {
			Rule, Source, Unsupported string
			Fired                     int `json:"firings"`
		}
	}
	if err := json.Unmarshal([]byte(stdout.String()), &rep); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range rep.Rules {
		got[r.Rule] = fmt.Sprintf("%d %s %s", r.Fired, r.Source, r.Unsupported)
	}
	// The replayed one fired once, for host a; its recorded incident isn't
	// counted beside it.
	if !strings.HasPrefix(got["checkout errors"], "1 ") || !strings.Contains(got["checkout anomaly"], "recorded elsewhere, not replayed") || len(got) != 2 {
		t.Errorf("%q\n%s", got, stdout.String())
	}
}

// --check-replay sets the replay beside newrelic.jq's firings of the same
// incidents, as NrAiIncident's events.
func TestNewRelicCheckReplay(t *testing.T) {
	alone(t)
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("no jq")
	}
	_, _, key := nrStand(t)
	var events []map[string]any
	// As an account writes them: each event at when New Relic knew, a
	// window and its delay on, and dated by the data, openTime and
	// closeTime. The critical opens at the end of its threshold duration,
	// the warning ("at least once") at the start of the window that
	// breached; both close at the start of the recovery.
	event := func(kind string, at, dated time.Time, severity string) {
		e := map[string]any{"incidentId": "i-" + severity, "event": kind, "timestamp": at.UnixMilli(),
			"conditionId": 111, "conditionName": "checkout errors", "priority": severity, "targetName": "a"}
		e[strings.ToLower(kind)+"Time"] = dated.UnixMilli()
		events = append(events, e)
	}
	event("open", t0.Add(70*time.Minute), t0.Add(65*time.Minute), "critical")
	event("close", t0.Add(85*time.Minute), t0.Add(80*time.Minute), "critical")
	event("Open", t0.Add(65*time.Minute), t0.Add(60*time.Minute), "warning")
	event("Close", t0.Add(85*time.Minute), t0.Add(80*time.Minute), "warning")
	var in strings.Builder
	for _, e := range events {
		b, _ := json.Marshal(e)
		in.Write(b)
		in.WriteByte('\n')
	}
	jq := exec.Command("jq", "-c", "-s", "--argjson", "since", fmt.Sprint(t0.UnixMilli()), "--argjson", "until", fmt.Sprint(t0.Add(6*time.Hour).UnixMilli()),
		"-f", "../../recipes/firings/newrelic.jq")
	jq.Stdin = strings.NewReader(in.String())
	out, err := jq.Output()
	if err != nil {
		t.Fatal(err)
	}
	history := write(t, "history.jsonl", string(out))
	var stdout, stderr strings.Builder
	code := run(nrPeriod(key, "--rules", nrPlan(t, 5), "--check-replay", "--check-firings", history), &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), "2 firings alike, 0 only in the replay, 0 only in what really fired") {
		t.Fatalf("exit %d\n%s%s\n%s", code, stdout.String(), stderr.String(), out)
	}
}

// --compare backtests a change to a condition between two plans.
func TestNewRelicCompare(t *testing.T) {
	alone(t)
	_, _, key := nrStand(t)
	var stdout, stderr strings.Builder
	code := run(nrPeriod(key, "--rules", nrPlan(t, 5), "--compare", nrPlan(t, 20), "--incidents", write(t, "incidents.yaml", nrIncidents)), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout.String(), stderr.String())
	}
	golden(t, "testdata/newrelic/compare.txt", stdout.String())
}

// Without --newrelic nothing changes: a plan's New Relic conditions are
// left out as before, and NerdGraph's answer isn't a rule file.
func TestNewRelicDefaultsUnchanged(t *testing.T) {
	alone(t)
	newHistory = func(context.Context, *verdictFlags) (history, error) { return fakeHistory{}, nil }
	now = func() time.Time { return t0 }
	incidents := write(t, "incidents.yaml", nrIncidents)
	grafana := map[string]any{"mode": "managed", "type": "grafana_rule_group", "name": "g", "address": "grafana_rule_group.g",
		"values": map[string]any{"name": "shop", "folder_uid": "f", "interval_seconds": 60, "rule": []any{map[string]any{
			"name": "errors", "condition": "A", "for": "5m", "data": []any{map[string]any{"ref_id": "A", "datasource_uid": "p",
				"model": `{"expr":"errors > 5","instant":true,"refId":"A"}`, "relative_time_range": []any{map[string]any{"from": 600, "to": 0}}}}}}}}
	report := func(plan string) string {
		var stdout, stderr strings.Builder
		code := run([]string{"verdict", "--rules", plan, "--prometheus", "http://p", "--incidents", incidents, "--from", "2026-11-01T00:00:00Z", "--to", "2026-11-02T00:00:00Z", "--tz", "UTC"}, &stdout, &stderr)
		return fmt.Sprintf("%d\n%s%s", code, stdout.String(), strings.ReplaceAll(stderr.String(), plan, "PLAN"))
	}
	with := nrPlan(t, 5, grafana)
	b, err := os.ReadFile(with)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	root := doc["planned_values"].(map[string]any)["root_module"].(map[string]any)
	root["resources"] = []any{grafana}
	without, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if a, b := report(with), report(write(t, "without.json", string(without))); a != b || !strings.HasPrefix(a, "0\n") || strings.Contains(a, "checkout") {
		t.Errorf("with\n%s\nwithout\n%s", a, b)
	}
	answer := write(t, "conditions.json", `{"data":{"actor":{"account":{"alerts":{"nrqlConditionsSearch":{"nrqlConditions":[]}}}}}}`)
	if out := report(answer); !strings.HasPrefix(out, "1\n") {
		t.Errorf("an answer read without --newrelic:\n%s", out)
	}
}

func TestNewRelicFlags(t *testing.T) {
	alone(t)
	_, _, key := nrStand(t)
	plan, incidents := nrPlan(t, 5), write(t, "incidents.yaml", nrIncidents)
	base := []string{"verdict", "--incidents", incidents}
	nr := []string{"--newrelic", nrURL, "--newrelic-key-file", key}
	cat := func(a []string, b ...string) []string { return append(append([]string{}, a...), b...) }
	for name, c := range map[string]struct {
		args []string
		code int
		want string
	}{
		"not NerdGraph":       {[]string{"--newrelic", "https://example.com/graphql?account=1"}, 2, "want NerdGraph"},
		"no key":              {[]string{"--newrelic", nrURL, "--rules", plan}, 2, "--newrelic-key-file"},
		"a key alone":         {[]string{"--newrelic-key-file", key, "--rules", plan}, 2, "go with --newrelic"},
		"requests":            {cat(nr, "--rules", plan, "--newrelic-requests", "0"), 2, "1 to 3000"},
		"alarms alone":        {[]string{"--alarms", "nr=" + nrURL, "--prometheus", "http://p"}, 2, "goes with --newrelic"},
		"another account":     {cat(nr, "--alarms", "nr=https://api.newrelic.com/graphql?account=43"), 2, "same URL"},
		"no rules":            {nr, 2, "give them with --rules"},
		"with --alerts":       {cat(nr, "--alerts", "--prometheus", "http://p"), 2, "--alerts"},
		"late, New Relic's":   {cat(nr, "--rules", plan, "--late", "checkout=5m"), 1, "New Relic conditions alone"},
		"late, another":       {cat(nr, "--rules", plan, "--late", "nothing=5m", "--from", "2026-11-02T00:00:00Z", "--to", "2026-11-02T01:00:00Z"), 0, ""},
		"impact, no history":  {cat(nr, "--rules", plan, "--impact", "up == 0"), 2, "read history"},
		"the key file's text": {[]string{"--newrelic", nrURL, "--newrelic-key-file", plan, "--rules", plan}, 1, "doesn't hold a key"},
	} {
		var out, errs strings.Builder
		if code := run(cat(base, c.args...), &out, &errs); code != c.code || !strings.Contains(errs.String(), c.want) {
			t.Errorf("%s: %d, want %d and %q\n%s", name, code, c.code, c.want, errs.String())
		}
	}
}

// lapilli serve reads New Relic's conditions with --alarms and replays them
// against --newrelic's account, as lapilli verdict does: what verdict
// refuses, it refuses, at its start.
func TestNewRelicServeFlags(t *testing.T) {
	alone(t)
	_, _, key := nrStand(t)
	nrAlarm := "nr=" + nrURL
	for name, c := range map[string]struct {
		args []string
		code int
		want string
	}{
		"not NerdGraph":    {[]string{"--newrelic", "https://example.com/graphql?account=1", "--newrelic-key-file", key, "--alarms", "nr=https://example.com/graphql?account=1"}, 2, "want NerdGraph"},
		"alarms alone":     {[]string{"--alarms", nrAlarm}, 2, "goes with --newrelic"},
		"no key":           {[]string{"--newrelic", nrURL, "--alarms", nrAlarm}, 2, "--newrelic-key-file"},
		"key alone":        {[]string{"--newrelic-key-file", key, "--alarms", nrAlarm}, 2, "go with --newrelic"},
		"requests":         {[]string{"--newrelic", nrURL, "--newrelic-key-file", key, "--newrelic-requests", "0", "--alarms", nrAlarm}, 2, "1 to 3000"},
		"no alarms":        {[]string{"--newrelic", nrURL, "--newrelic-key-file", key, "--prometheus", "http://p"}, 2, "--alarms SOURCE=URL"},
		"another account":  {[]string{"--newrelic", nrURL, "--newrelic-key-file", key, "--alarms", "nr=https://api.newrelic.com/graphql?account=43"}, 2, "same URL"},
		"key file missing": {[]string{"--newrelic", nrURL, "--newrelic-key-file", filepath.Join(t.TempDir(), "none"), "--alarms", nrAlarm}, 1, "the New Relic key"},
		"key file's text":  {[]string{"--newrelic", nrURL, "--newrelic-key-file", nrPlan(t, 5), "--alarms", nrAlarm}, 1, "doesn't hold a key"},
	} {
		var out, errs strings.Builder
		if code := run(append([]string{"serve"}, c.args...), &out, &errs); code != c.code || !strings.Contains(errs.String(), c.want) {
			t.Errorf("%s: %d, want %d and %q\n%s", name, code, c.code, c.want, errs.String())
		}
	}
}
