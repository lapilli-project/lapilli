package rules

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"lapilli.dev/internal/nrql"
)

// New Relic's NRQL alert conditions (docs/design/newrelic.md): NerdGraph's
// answer to nrqlConditionsSearch, and the newrelic_nrql_alert_condition
// resources of Terraform's JSON, read by one reader into one rule for each
// priority of each condition that can open an incident. Only a run with a
// New Relic (WithNewRelic) reads either.

// CloudNewRelic is the Cloud of a New Relic condition: a cloud's or a
// monitoring tool's own.
const CloudNewRelic = "newrelic"

// newRelicType is the Terraform resource a NRQL condition is managed as, in
// New Relic's provider.
const newRelicType = "newrelic_nrql_alert_condition"

// The longest of the durations New Relic takes of a condition, past which
// one isn't replayed.
const (
	nrMaxWindow     = 24 * time.Hour
	nrMinWindow     = 30 * time.Second
	nrMaxDuration   = 48 * time.Hour
	nrMaxTimeLimit  = 31 * 24 * time.Hour
	nrDefaultLimit  = 72 * time.Hour
	nrMaxConditions = 10_000
	nrMaxName       = 512
)

type newRelicKey struct{}

// NewRelicDocs is the account a document of New Relic's conditions kept as an
// --alarms document is read under: none that exists, as the condition of
// another account's data names its own, and one of its own account's
// names none.
const NewRelicDocs = math.MaxInt32

// WithNewRelic is ctx under which New Relic's conditions are read, of the
// account asked: a condition that reads another account's data isn't
// replayed. 0 reads none.
func WithNewRelic(ctx context.Context, account int64) context.Context {
	if account <= 0 {
		return ctx
	}
	return context.WithValue(ctx, newRelicKey{}, account)
}

func newRelicOf(ctx context.Context) (int64, bool) {
	a, ok := ctx.Value(newRelicKey{}).(int64)
	return a, ok
}

// newRelicSearch is the nrqlConditionsSearch of NerdGraph's answer, when doc
// is one.
func newRelicSearch(doc map[string]any) (map[string]any, bool) {
	m := doc
	for _, k := range []string{"data", "actor", "account", "alerts", "nrqlConditionsSearch"} {
		next, ok := m[k].(map[string]any)
		if !ok {
			return nil, false
		}
		m = next
	}
	return m, true
}

// isNewRelicAnswer reports whether doc is NerdGraph's answer to
// nrqlConditionsSearch, in a run with a New Relic.
func isNewRelicAnswer(ctx context.Context, doc map[string]any) bool {
	if _, ok := newRelicOf(ctx); !ok {
		return false
	}
	_, ok := newRelicSearch(doc)
	return ok
}

// newRelicConditions reads NerdGraph's answer to nrqlConditionsSearch.
func newRelicConditions(doc map[string]any, search map[string]any, account int64) ([]Rule, error) {
	if len(list(doc["errors"])) > 0 {
		return nil, errors.New("NerdGraph's answer holds errors: what it lists may be in part")
	}
	l := list(search["nrqlConditions"])
	if len(l) > nrMaxConditions {
		return nil, fmt.Errorf("more than %d NRQL conditions", nrMaxConditions)
	}
	var out []Rule
	for _, c := range l {
		m, ok := c.(map[string]any)
		if !ok {
			return nil, errors.New("a NRQL condition that isn't an object")
		}
		out = append(out, newRelicRules(m, account)...)
	}
	TellConditionsApart(out)
	return out, nil
}

// newRelicRules are the rules of one condition, as NerdGraph writes it: one
// for each priority that can open an incident of it.
func newRelicRules(m map[string]any, account int64) []Rule {
	id := str(m["id"])
	name := conditionName(str(m["name"]), id)
	terms := list(m["terms"])
	exp, _ := m["expiration"].(map[string]any)
	sig, _ := m["signal"].(map[string]any)
	q, _ := m["nrql"].(map[string]any)

	var why []string
	not := func(format string, args ...any) { why = append(why, fmt.Sprintf(format, args...)) }
	base := nrql.Condition{ID: id}
	enabled, has := m["enabled"].(bool)
	switch strings.ToUpper(str(m["type"])) {
	case "STATIC", "":
	case "BASELINE":
		not("it is an anomaly condition, whose band is New Relic's own model of the signal")
	case "OUTLIER":
		not("it is an outlier condition, which New Relic's own clustering of signals decides")
	default:
		not("its type, %.40s, isn't one Lapilli replays", str(m["type"]))
	}

	// The signal's settings, with New Relic's defaults for those not given.
	secs := func(v any, def, least, most time.Duration, what string) time.Duration {
		if v == nil || v == "" {
			return def
		}
		f, ok := toFloat(v)
		if !ok || f != math.Trunc(f) || f < least.Seconds() || f > most.Seconds() {
			not("its %s isn't a number of seconds between %s and %s", what, least, most)
			return def
		}
		return time.Duration(f) * time.Second
	}
	base.Window = secs(sig["aggregationWindow"], time.Minute, nrMinWindow, nrMaxWindow, "aggregation window")
	switch base.Method = strings.ToUpper(str(sig["aggregationMethod"])); base.Method {
	case "":
		base.Method = nrql.EventFlow
	case nrql.EventFlow, nrql.EventTimer, nrql.Cadence:
	default:
		not("its aggregation method, %.40s, isn't one Lapilli knows", base.Method)
	}
	base.Delay = secs(sig["aggregationDelay"], 2*time.Minute, 0, nrMaxWindow, "aggregation delay")
	base.Timer = secs(sig["aggregationTimer"], time.Minute, 0, nrMaxWindow, "aggregation timer")
	switch base.Fill = strings.ToUpper(str(sig["fillOption"])); base.Fill {
	case "":
		base.Fill = nrql.FillNone
	case nrql.FillNone, nrql.FillLast:
	case nrql.FillStatic:
		f, ok := toFloat(sig["fillValue"])
		if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
			not("it fills gaps with a value that isn't a number")
		}
		base.FillValue = f
	default:
		not("its gap filling, %.40s, isn't one Lapilli knows", base.Fill)
	}
	if v := sig["slideBy"]; v != nil && v != "" && v != 0 {
		not("it uses sliding windows, whose threshold duration New Relic doesn't document")
	}
	base.EvaluationDelay = secs(sig["evaluationDelay"], 0, 0, nrMaxWindow, "evaluation delay")
	if set(sig["evaluationOffset"]) || set(q["evaluationOffset"]) {
		not("it times its windows by the deprecated evaluation offset")
	}
	base.Expiration = secs(exp["expirationDuration"], 0, 0, nrMaxDuration, "loss-of-signal duration")
	if base.Expiration > 0 {
		base.OpenOnExpiration, base.CloseOnExpiration = truthy(exp["openViolationOnExpiration"]), truthy(exp["closeViolationsOnExpiration"])
	}
	base.TimeLimit = secs(m["violationTimeLimitSeconds"], nrDefaultLimit, 0, nrMaxTimeLimit, "incident time limit")

	// The query, and the account whose data it reads.
	if v := q["dataAccountId"]; set(v) {
		if a, ok := toFloat(v); !ok || int64(a) != account {
			not("it reads another account's data (%.20s)", str(v))
		}
	}
	query, err := nrql.Parse(str(q["query"]))
	if err != nil {
		not("%v", err)
	}
	base.Query = query

	// The terms, one a priority.
	byPriority := map[string][]map[string]any{}
	var order []string
	for _, t := range terms {
		tm, ok := t.(map[string]any)
		if !ok {
			not("a term that isn't an object")
			continue
		}
		p := strings.ToLower(str(tm["priority"]))
		if p != nrql.Critical && p != nrql.Warning {
			not("a term of a priority other than critical and warning")
			continue
		}
		if len(byPriority[p]) == 0 {
			order = append(order, p)
		}
		byPriority[p] = append(byPriority[p], tm)
	}
	if base.OpenOnExpiration && len(byPriority[nrql.Critical]) == 0 {
		order = append(order, nrql.Critical)
	}
	if len(order) == 0 {
		// Listed all the same: its history is judged.
		order = []string{nrql.Critical}
	}
	slices.SortFunc(order, func(a, b string) int { return strings.Compare(a, b) }) // critical, then warning
	digest := conditionDigest(m)
	var out []Rule
	for _, p := range order {
		c := base
		c.Priority = p
		reasons := slices.Clone(why)
		ts := byPriority[p]
		var dur time.Duration
		var once bool
		switch {
		case len(ts) > 1:
			reasons = append(reasons, "it has two "+p+" terms")
		case len(ts) == 1:
			term, err := readTerm(ts[0], c.Window)
			if err != nil {
				reasons = append(reasons, err.Error())
			} else {
				c.Term, dur, once = term, term.Duration, term.AtLeastOnce
			}
		case !c.OpenOnExpiration || p != nrql.Critical:
			reasons = append(reasons, "it has no threshold")
		}
		group := str(m["policyId"])
		r := Rule{Name: name, Group: group, Labels: map[string]string{"severity": p}, Cloud: CloudNewRelic, NRQL: &c, Digest: digest,
			Interval: c.Window, Says: Says{Summary: cut(str(m["name"])), Description: cut(str(m["description"])), Runbook: cut(str(m["runbookUrl"]))}}
		if !once {
			r.For = dur
		}
		switch {
		case has && !enabled:
			r.Unsupported = Disabled
		case len(reasons) > 0:
			r.Unsupported = reasons[0]
		}
		out = append(out, r)
	}
	return out
}

// set reports whether a setting has a value other than none: nil, "" or 0.
func set(v any) bool {
	if v == nil || v == "" {
		return false
	}
	f, ok := toFloat(v)
	return !ok || f != 0
}

// readTerm reads one threshold of a condition of window w.
func readTerm(m map[string]any, w time.Duration) (*nrql.Term, error) {
	if pr, ok := m["prediction"].(map[string]any); ok && len(pr) > 0 && (set(pr["predictBy"]) || truthy(pr["preferPredictionViolation"])) {
		return nil, errors.New("its threshold is held to New Relic's forecast (predictive alerts)")
	}
	t := &nrql.Term{Operator: strings.ToUpper(str(m["operator"]))}
	if !slices.Contains(nrql.Operators, t.Operator) {
		return nil, fmt.Errorf("its operator, %.40s, isn't one Lapilli knows", t.Operator)
	}
	v, ok := toFloat(m["threshold"])
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil, errors.New("its threshold isn't a number")
	}
	t.Threshold = v
	d, ok := toFloat(m["thresholdDuration"])
	if !ok || d != math.Trunc(d) || d <= 0 || d > nrMaxDuration.Seconds() {
		return nil, fmt.Errorf("its threshold duration isn't a number of seconds up to %s", nrMaxDuration)
	}
	t.Duration = time.Duration(d) * time.Second
	switch occ := strings.ToUpper(str(m["thresholdOccurrences"])); occ {
	case "", "ALL":
	case "AT_LEAST_ONCE":
		t.AtLeastOnce = true
	default:
		return nil, fmt.Errorf("its threshold occurrences, %.40s, isn't one Lapilli knows", occ)
	}
	if t.Duration%w != 0 || t.Duration < w {
		return nil, fmt.Errorf("its threshold duration, %s, isn't a whole number of its windows of %s", t.Duration, w)
	}
	return t, nil
}

// conditionName is a condition's name as serve takes one, and as
// recipes/firings/newrelic.jq writes it for its firings: the characters
// that don't show taken out, 512 characters at most, and with nothing left,
// "condition ID".
func conditionName(name, id string) string {
	n := strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(name, "�"))
	if rs := []rune(n); len(rs) > nrMaxName {
		n = string(rs[:nrMaxName])
	}
	if n == "" {
		n = strings.TrimSpace("condition " + id)
	}
	return n
}

// conditionDigest changes when anything of a condition that decides its
// firings does: not its name, description or runbook.
func conditionDigest(m map[string]any) string {
	keep := map[string]any{}
	for _, k := range []string{"type", "enabled", "nrql", "terms", "signal", "expiration", "violationTimeLimitSeconds", "baselineDirection", "signalSeasonality"} {
		if v, ok := m[k]; ok {
			keep[k] = v
		}
	}
	sum := sha256.Sum256(canonical(keep, nil))
	return hex.EncodeToString(sum[:16])
}

// tellStep, if set, is told of each condition of a name that
// TellConditionsApart visits to count its policy. The test counts them:
// each once, however many share a name.
var tellStep func()

// TellConditionsApart names conditions of one name apart by their policy,
// keeping the name their alerts carry, and by their ID where the policy is
// one too. The two priorities of one condition keep one name.
func TellConditionsApart(rs []Rule) {
	type at struct{ source, name string }
	ids := map[at]map[string]string{} // condition to its policy
	key := func(r Rule) string {
		if r.NRQL.ID != "" {
			return r.NRQL.ID
		}
		return r.Address + "\x00" + r.Group
	}
	where := func(r Rule) at {
		src := r.Namespace
		if src == "" {
			src = r.Source
		}
		return at{src, r.AlertName()}
	}
	for _, r := range rs {
		if r.NRQL == nil {
			continue
		}
		if ids[where(r)] == nil {
			ids[where(r)] = map[string]string{}
		}
		ids[where(r)][key(r)] = r.Group
	}
	// The conditions of a name in each policy, counted once for all: a file
	// may hold many of one name.
	type in struct {
		at
		policy string
	}
	inPolicy := map[in]int{}
	for w, conditions := range ids {
		for _, p := range conditions {
			if tellStep != nil {
				tellStep()
			}
			inPolicy[in{w, p}]++
		}
	}
	for i := range rs {
		r := &rs[i]
		if r.NRQL == nil {
			continue
		}
		same := ids[where(*r)]
		if len(same) < 2 {
			continue
		}
		name := r.AlertName()
		shared := inPolicy[in{where(*r), r.Group}]
		parts := []string{}
		if r.Group != "" {
			parts = append(parts, "policy "+r.Group)
		}
		if shared > 1 && r.NRQL.ID != "" {
			parts = append(parts, "id "+r.NRQL.ID)
		}
		if len(parts) == 0 {
			continue
		}
		r.Alert = name
		r.Name = name + " [" + strings.Join(parts, ", ") + "]"
	}
}

// newRelicFromTerraform is a newrelic_nrql_alert_condition resource's
// values as NerdGraph writes the condition.
func newRelicFromTerraform(v map[string]any) map[string]any {
	upper := func(x any) any { return strings.ToUpper(str(x)) }
	policy := str(v["policy_id"])
	id := str(v["id"])
	if _, after, ok := strings.Cut(id, ":"); ok {
		id = after
	} else if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		id = ""
	}
	q := first(v["nrql"])
	data := q["data_account_id"]
	if !set(data) {
		data = v["account_id"]
	}
	out := map[string]any{
		"id": id, "name": v["name"], "type": upper(v["type"]), "policyId": policy,
		"description": v["description"], "runbookUrl": v["runbook_url"],
		"violationTimeLimitSeconds": v["violation_time_limit_seconds"],
		"nrql":                      map[string]any{"query": q["query"], "dataAccountId": data, "evaluationOffset": q["evaluation_offset"]},
		"signal": map[string]any{"aggregationWindow": v["aggregation_window"], "aggregationMethod": upper(v["aggregation_method"]),
			"aggregationDelay": v["aggregation_delay"], "aggregationTimer": v["aggregation_timer"], "fillOption": upper(v["fill_option"]),
			"fillValue": v["fill_value"], "slideBy": v["slide_by"], "evaluationDelay": v["evaluation_delay"]},
		"expiration": map[string]any{"expirationDuration": v["expiration_duration"], "openViolationOnExpiration": v["open_violation_on_expiration"],
			"closeViolationsOnExpiration": v["close_violations_on_expiration"], "ignoreOnExpectedTermination": v["ignore_on_expected_termination"]},
	}
	if e, ok := v["enabled"].(bool); ok {
		out["enabled"] = e
	}
	var terms []any
	for _, p := range []string{"critical", "warning"} {
		for _, b := range list(v[p]) {
			terms = append(terms, terraformTerm(b, p, false))
		}
	}
	// The deprecated term blocks: duration in minutes, time_function all or
	// any.
	for _, b := range list(v["term"]) {
		m, _ := b.(map[string]any)
		p := str(m["priority"])
		if p == "" {
			p = "critical"
		}
		terms = append(terms, terraformTerm(b, p, true))
	}
	out["terms"] = terms
	return out
}

func terraformTerm(b any, priority string, old bool) map[string]any {
	m, _ := b.(map[string]any)
	op := strings.ToUpper(str(m["operator"]))
	if op == "" {
		op = "ABOVE"
	}
	t := map[string]any{"priority": strings.ToUpper(priority), "operator": op, "threshold": m["threshold"],
		"thresholdDuration": m["threshold_duration"], "thresholdOccurrences": strings.ToUpper(str(m["threshold_occurrences"]))}
	if old {
		if d, ok := toFloat(m["duration"]); ok && !set(m["threshold_duration"]) {
			t["thresholdDuration"] = d * 60
		}
		switch str(m["time_function"]) {
		case "any":
			t["thresholdOccurrences"] = "AT_LEAST_ONCE"
		case "all":
			t["thresholdOccurrences"] = "ALL"
		}
	}
	if p := first(m["prediction"]); p != nil {
		t["prediction"] = map[string]any{"predictBy": p["predict_by"], "preferPredictionViolation": p["prefer_prediction_violation"]}
	}
	return t
}
