package serve

import (
	"strings"
	"testing"
)

// One incident asked about in a pull request's backtest: the section for it,
// its JSON, the same refusal for what can't be asked, and what it doesn't go
// with.
func TestBacktestOneIncident(t *testing.T) {
	parallel(t)
	b := btServing(t, rulesOf(errorsRule))
	longer := strings.Replace(errorsRule, "for: 2m", "for: 30m", 1)
	ask := func(more map[string]any) (string, map[string]any) {
		m := map[string]any{"days": 3}
		for k, v := range more {
			m[k] = v
		}
		return b.done(t, b.plain, btBody(rulesOf(errorsRule), rulesOf(longer), m))
	}
	md, rep := ask(map[string]any{"incident": "INC-1"})
	for _, w := range []string{"#### `INC-1` with this change", "Before the change", "After the change"} {
		if !strings.Contains(md, w) {
			t.Errorf("no %q in the comment:\n%s", w, md)
		}
	}
	if _, ok := rep["incident_change"].(map[string]any); !ok {
		t.Errorf("no incident_change in the report: %v", rep)
	}
	if sum, _ := rep["summary"].(map[string]any); sum["incident"] == nil {
		t.Errorf("no incident in the summary: %v", sum)
	}
	// A change that loses it fails it under fail_missed, and it alone.
	lost := strings.Replace(errorsRule, "for: 2m", "for: 3h", 1)
	md, rep = b.done(t, b.plain, btBody(rulesOf(errorsRule), rulesOf(lost), map[string]any{"days": 3, "incident": "INC-1", "fail_missed": true}))
	if sum, _ := rep["summary"].(map[string]any); sum["incidents_missed"] != float64(1) || !strings.Contains(md, "Lost") && !strings.Contains(md, "lost") {
		t.Errorf("the change loses INC-1: %v\n%s", sum, md)
	}
	for _, more := range []map[string]any{{"incident": "INC-1", "room": true}, {"incident": "INC-1", "sweep": true},
		{"incident": "INC-1", "by_week": true}, {"incident": "INC-1", "intervals": true}, {"fail_room": true}} {
		if code, m, _ := btAsk(t, b.h, "POST", "/v1/backtests", b.plain, btBody(rulesOf(errorsRule), rulesOf(longer), more)); code != 400 {
			t.Errorf("%v: %d %v", more, code, m)
		}
	}
	// Whatever the reason, the same words.
	var said []string
	for _, id := range []string{"INC-404", "nothing", strings.Repeat("x", 300)} {
		code, m, _ := btAsk(t, b.h, "POST", "/v1/backtests", b.plain, btBody(rulesOf(errorsRule), rulesOf(longer), map[string]any{"incident": id}))
		if code != 400 {
			t.Errorf("%q: %d", id, code)
		}
		said = append(said, strings.TrimSpace(strings.Join(strings.Fields(toString(m)), " ")))
	}
	for _, s := range said {
		if !strings.Contains(s, noSuchIncident) || strings.Contains(s, "INC-404") {
			t.Errorf("not the uniform refusal: %s", s)
		}
	}
}

func toString(m map[string]any) string {
	var sb strings.Builder
	for _, v := range m {
		if s, ok := v.(string); ok {
			sb.WriteString(s)
		}
	}
	return sb.String()
}
