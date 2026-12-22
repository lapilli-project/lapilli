package rules

import "testing"

func TestSeverityOf(t *testing.T) {
	both := map[string]string{"severity": "warning", "priority": "P1"}
	for _, c := range []struct {
		labels map[string]string
		names  []string
		want   string
	}{
		{both, nil, "warning"},
		{both, []string{"priority"}, "P1"},
		{both, []string{"severity", "priority"}, "warning"},
		{map[string]string{"priority": "P1"}, nil, ""},
		{map[string]string{"priority": "P1"}, []string{"severity", "priority"}, "P1"},
		{map[string]string{"priority": "", "level": "page"}, []string{"priority", "level"}, "page"},
		{map[string]string{"severity": "critical"}, []string{"priority"}, "critical"},
		{nil, []string{"priority"}, ""},
	} {
		if got := SeverityOf(c.labels, c.names); got != c.want {
			t.Errorf("SeverityOf(%v, %v) = %q, want %q", c.labels, c.names, got, c.want)
		}
	}
}
