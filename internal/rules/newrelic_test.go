package rules

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/nrql"
)

// A condition as NerdGraph's documented nrqlConditionsSearch writes one, of
// made-up data.
func nrCondition(change func(map[string]any)) map[string]any {
	c := map[string]any{
		"id": "111", "name": "checkout errors", "type": "STATIC", "enabled": true, "policyId": "900",
		"description": "errors of checkout", "runbookUrl": "https://example.com/runbook",
		"nrql":   map[string]any{"query": "SELECT percentage(count(*), WHERE error IS TRUE) FROM Transaction WHERE appName = 'checkout' FACET host"},
		"signal": map[string]any{"aggregationWindow": 60, "aggregationMethod": "EVENT_FLOW", "aggregationDelay": 120, "fillOption": "NONE"},
		"terms": []any{
			map[string]any{"priority": "CRITICAL", "operator": "ABOVE", "threshold": 5, "thresholdDuration": 300, "thresholdOccurrences": "ALL"},
			map[string]any{"priority": "WARNING", "operator": "ABOVE", "threshold": 2, "thresholdDuration": 600, "thresholdOccurrences": "AT_LEAST_ONCE"},
		},
		"expiration": map[string]any{"expirationDuration": 600, "openViolationOnExpiration": false, "closeViolationsOnExpiration": true},
	}
	if change != nil {
		change(c)
	}
	return c
}

func nrAnswer(t *testing.T, conditions ...map[string]any) []byte {
	t.Helper()
	l := []any{}
	for _, c := range conditions {
		l = append(l, c)
	}
	b, err := json.Marshal(map[string]any{"data": map[string]any{"actor": map[string]any{"account": map[string]any{"alerts": map[string]any{
		"nrqlConditionsSearch": map[string]any{"nextCursor": nil, "nrqlConditions": l, "totalCount": len(l)}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func nrRules(t *testing.T, doc []byte) []Rule {
	t.Helper()
	rs, err := parseContext(WithNewRelic(OneInput(Together(context.Background())), 42), doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

func TestNewRelicRules(t *testing.T) {
	rs := nrRules(t, nrAnswer(t, nrCondition(nil)))
	if len(rs) != 2 {
		t.Fatalf("%+v", rs)
	}
	r, w := rs[0], rs[1]
	if r.Name != "checkout errors" || r.Group != "900" || r.Labels["severity"] != "critical" || r.Cloud != "newrelic" || r.Expr != "" ||
		r.For != 5*time.Minute || r.Interval != time.Minute || r.Unsupported != "" || r.Says.Runbook != "https://example.com/runbook" {
		t.Errorf("critical %+v", r)
	}
	c := r.NRQL
	if c.ID != "111" || c.Window != time.Minute || c.Delay != 2*time.Minute || c.Expiration != 10*time.Minute || !c.CloseOnExpiration ||
		c.TimeLimit != 72*time.Hour || c.Term.Operator != "ABOVE" || c.Term.Threshold != 5 || c.Term.AtLeastOnce {
		t.Errorf("condition %+v %+v", c, c.Term)
	}
	if w.Labels["severity"] != "warning" || w.For != 0 || !w.NRQL.Term.AtLeastOnce || w.NRQL.Term.Duration != 10*time.Minute || w.Digest != r.Digest {
		t.Errorf("warning %+v %+v", w, w.NRQL.Term)
	}
	if want := []string{UnseenArrival, UnseenSignalLoss}; !slices.Equal(r.Unseen(), want) {
		t.Errorf("unseen %v", r.Unseen())
	}
	// A change of what decides firings changes the digest; a change of the
	// name doesn't.
	renamed := nrRules(t, nrAnswer(t, nrCondition(func(c map[string]any) { c["name"], c["description"] = "other", "x" })))
	moved := nrRules(t, nrAnswer(t, nrCondition(func(c map[string]any) { c["signal"].(map[string]any)["aggregationDelay"] = 60 })))
	if renamed[0].Digest != r.Digest || moved[0].Digest == r.Digest {
		t.Errorf("digests %s %s %s", r.Digest, renamed[0].Digest, moved[0].Digest)
	}
}

func TestNewRelicNotReplayed(t *testing.T) {
	signal := func(k string, v any) func(map[string]any) {
		return func(c map[string]any) { c["signal"].(map[string]any)[k] = v }
	}
	term := func(k string, v any) func(map[string]any) {
		return func(c map[string]any) {
			c["terms"] = c["terms"].([]any)[:1]
			c["terms"].([]any)[0].(map[string]any)[k] = v
		}
	}
	query := func(k string, v any) func(map[string]any) {
		return func(c map[string]any) { c["nrql"].(map[string]any)[k] = v }
	}
	for _, c := range []struct {
		says   string
		change func(map[string]any)
	}{
		{"anomaly condition", func(c map[string]any) { c["type"] = "BASELINE" }},
		{"outlier condition", func(c map[string]any) { c["type"] = "OUTLIER" }},
		{"forecast", term("prediction", map[string]any{"predictBy": 3600})},
		{"sliding windows", signal("slideBy", 30)},
		{"SINCE clause", query("query", "SELECT count(*) FROM T SINCE 1 day ago")},
		{"subquery", query("query", "SELECT max(c) FROM (SELECT count(*) AS c FROM T)")},
		{"timeslice", query("query", "SELECT average(newrelic.timeslice.value) FROM Metric")},
		{"another account's data (43)", query("dataAccountId", 43)},
		{"evaluation offset", query("evaluationOffset", 3)},
		{"aggregation window", signal("aggregationWindow", 1)},
		{"aggregation method", signal("aggregationMethod", "SOMETHING")},
		{"gap filling", signal("fillOption", "SOMETHING")},
		{"isn't a number", func(c map[string]any) { signal("fillOption", "STATIC")(c) }},
		{"operator", term("operator", "ROUGHLY")},
		{"threshold isn't a number", term("threshold", "many")},
		{"whole number of its windows", term("thresholdDuration", 90)},
		{"threshold occurrences", term("thresholdOccurrences", "SOMETIMES")},
		{"two critical terms", func(c map[string]any) { c["terms"] = append(c["terms"].([]any)[:1], c["terms"].([]any)[0]) }},
		{"no threshold", func(c map[string]any) { c["terms"] = []any{} }},
		{"loss-of-signal duration", func(c map[string]any) { c["expiration"].(map[string]any)["expirationDuration"] = 1e9 }},
	} {
		rs := nrRules(t, nrAnswer(t, nrCondition(c.change)))
		if !strings.Contains(rs[0].Unsupported, c.says) || len(rs[0].Unseen()) != 0 {
			t.Errorf("%s: %q", c.says, rs[0].Unsupported)
		}
	}
	if rs := nrRules(t, nrAnswer(t, nrCondition(func(c map[string]any) { c["enabled"] = false; c["type"] = "BASELINE" }))); rs[0].Unsupported != Disabled {
		t.Errorf("disabled: %q", rs[0].Unsupported)
	}
	if rs := nrRules(t, nrAnswer(t, nrCondition(query("dataAccountId", 42)))); rs[0].Unsupported != "" {
		t.Errorf("its own account: %q", rs[0].Unsupported)
	}
	// A condition that opens on loss of signal alone is a critical rule
	// without a threshold.
	rs := nrRules(t, nrAnswer(t, nrCondition(func(c map[string]any) {
		c["terms"] = []any{}
		c["expiration"].(map[string]any)["openViolationOnExpiration"] = true
	})))
	if len(rs) != 1 || rs[0].Unsupported != "" || rs[0].NRQL.Term != nil || rs[0].Labels["severity"] != "critical" {
		t.Errorf("loss alone: %+v", rs)
	}
}

// Two conditions of one name are told apart, and their alerts keep the name.
func TestNewRelicSameNames(t *testing.T) {
	rs := nrRules(t, nrAnswer(t,
		nrCondition(nil),
		nrCondition(func(c map[string]any) { c["id"], c["policyId"] = "222", "901" }),
		nrCondition(func(c map[string]any) { c["id"] = "333" })))
	var names []string
	for _, r := range rs {
		names = append(names, r.Name)
		if r.Alert != "checkout errors" {
			t.Errorf("alert %q", r.Alert)
		}
	}
	want := []string{"checkout errors [policy 900, id 111]", "checkout errors [policy 900, id 111]",
		"checkout errors [policy 901]", "checkout errors [policy 901]", "checkout errors [policy 900, id 333]", "checkout errors [policy 900, id 333]"}
	if !slices.Equal(names, want) {
		t.Errorf("%q", names)
	}
	TellConditionsApart(rs)
	if rs[0].Name != want[0] || rs[2].Name != want[2] {
		t.Errorf("told apart again: %q %q", rs[0].Name, rs[2].Name)
	}
}

// The provider's resource reads as NerdGraph's answer of the same condition
// does.
func TestNewRelicTerraform(t *testing.T) {
	values := map[string]any{
		"id": "900:111", "policy_id": 900, "account_id": 42, "name": "checkout errors", "type": "static", "enabled": true,
		"description": "errors of checkout", "runbook_url": "https://example.com/runbook",
		"violation_time_limit_seconds": 259200,
		"aggregation_window":           60, "aggregation_method": "event_flow", "aggregation_delay": "120", "fill_option": "none",
		"expiration_duration": 600, "open_violation_on_expiration": false, "close_violations_on_expiration": true,
		"nrql":     []any{map[string]any{"query": "SELECT percentage(count(*), WHERE error IS TRUE) FROM Transaction WHERE appName = 'checkout' FACET host"}},
		"critical": []any{map[string]any{"operator": "above", "threshold": 5, "threshold_duration": 300, "threshold_occurrences": "all"}},
		"warning":  []any{map[string]any{"operator": "above", "threshold": 2, "threshold_duration": 600, "threshold_occurrences": "at_least_once"}},
	}
	plan := func(typ string, v map[string]any) []byte {
		b, err := json.Marshal(map[string]any{"format_version": "1.0", "planned_values": map[string]any{"root_module": map[string]any{
			"resources": []any{map[string]any{"mode": "managed", "type": typ, "name": "x", "address": typ + ".x", "values": v}}}}})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	got := nrRules(t, plan(newRelicType, values))
	want := nrRules(t, nrAnswer(t, nrCondition(nil)))
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	for i := range got {
		g, w := got[i], want[i]
		if g.Name != w.Name || g.Group != w.Group || g.For != w.For || g.Unsupported != w.Unsupported || g.Address != newRelicType+".x" ||
			!reflect.DeepEqual(g.Labels, w.Labels) || !reflect.DeepEqual(g.Says, w.Says) {
			t.Errorf("%d: %+v\nwant %+v", i, g, w)
		}
		gc, wc := *g.NRQL, *w.NRQL
		if gq, wq := gc.Query.History(time.Unix(0, 0), time.Unix(60, 0), gc.Window), wc.Query.History(time.Unix(0, 0), time.Unix(60, 0), wc.Window); gq != wq {
			t.Errorf("queries %s / %s", gq, wq)
		}
		gc.Query, wc.Query = nil, nil
		if !reflect.DeepEqual(gc, wc) {
			t.Errorf("%d: %+v %+v\nwant %+v %+v", i, gc, gc.Term, wc, wc.Term)
		}
	}
	// The deprecated term blocks: minutes, and any or all.
	old := map[string]any{"policy_id": 900, "name": "old", "nrql": values["nrql"],
		"term": []any{map[string]any{"priority": "critical", "operator": "above", "threshold": 5, "duration": 5, "time_function": "any"}}}
	o := nrRules(t, plan(newRelicType, old))
	if len(o) != 1 || o[0].Unsupported != "" || o[0].NRQL.ID != "" || o[0].NRQL.Term.Duration != 5*time.Minute || !o[0].NRQL.Term.AtLeastOnce {
		t.Errorf("term blocks: %+v %+v", o[0], o[0].NRQL.Term)
	}
	if o[0].NRQL.Method != nrql.EventFlow {
		t.Error(o[0].NRQL.Method)
	}
	// Without a New Relic, neither is read.
	for _, doc := range [][]byte{plan(newRelicType, values), nrAnswer(t, nrCondition(nil))} {
		if rs, err := parseContext(OneInput(Together(context.Background())), doc, nil); err == nil {
			t.Errorf("read without a New Relic: %+v", rs)
		}
	}
}

func TestNewRelicErrorsAnswer(t *testing.T) {
	doc := []byte(`{"data":{"actor":{"account":{"alerts":{"nrqlConditionsSearch":{"nrqlConditions":[]}}}}},"errors":[{"message":"x"}]}`)
	if _, err := parseContext(WithNewRelic(context.Background(), 1), doc, nil); err == nil || !strings.Contains(err.Error(), "in part") {
		t.Errorf("%v", err)
	}
}

// Guard: conditions sharing a name are named apart with each one visited
// once, not once for every other (a file may hold many thousands).
func TestNewRelicSameNamesLinear(t *testing.T) {
	const n = 1000
	rs := make([]Rule, n)
	for i := range rs {
		rs[i] = Rule{Name: "a", Alert: "a", Group: strconv.Itoa(i % 2), Source: "s", NRQL: &nrql.Condition{ID: strconv.Itoa(i)}}
	}
	steps := 0
	tellStep = func() { steps++ }
	defer func() { tellStep = nil }()
	TellConditionsApart(rs)
	if steps != n {
		t.Errorf("%d conditions of one name took %d visits", n, steps)
	}
	if got, want := rs[3].Name, "a [policy 1, id 3]"; got != want {
		t.Errorf("name %q, want %q", got, want)
	}
}
