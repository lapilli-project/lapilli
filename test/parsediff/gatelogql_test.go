package parsediff

import (
	"strings"
	"testing"
	"time"
)

// What the port's checks take, and what Loki's AST holds past the bounds,
// on hand-written cases: that LokiBreaches finds each kind, in each place a
// selector can be, and that the checks and it agree on the cases that are
// plainly in or out.
func TestLokiBreaches(t *testing.T) {
	week := 7 * 24 * time.Hour
	for _, c := range []struct {
		expr   string
		breach string        // a part of what it reads past the bounds; "" for none
		reach  time.Duration // what it reads back
	}{
		{`sum(count_over_time({app="x"}[5m])) > 1`, "", 5 * time.Minute},
		{`count_over_time({app="x"}[5m] offset 1h)`, "", 65 * time.Minute},
		{`count_over_time({app="x", env=~"p.*"}[5m])`, "", 5 * time.Minute},
		{`count_over_time({app="x"} |= "e" | json | foo > 1 [5m])`, "", 5 * time.Minute},
		{`rate({app="x"} | logfmt | unwrap bytes(n) [2m]) + 1`, "", 2 * time.Minute},
		{`vector(1)`, "", 0},
		{`1 + 2`, "", 0},
		{`count_over_time({app=~".+"}[5m])`, "stream selector", 5 * time.Minute},
		{`count_over_time({app!="x", env=~"p.*"}[5m])`, "stream selector", 5 * time.Minute},
		{`count_over_time({app="", env=~"p.+"}[5m])`, "stream selector", 5 * time.Minute},
		{`count_over_time({app=~"x", env="" , z!~"q"}[5m])`, "stream selector", 5 * time.Minute},
		{`count_over_time({app="x"}[5m]) + count_over_time({app=~"y.*"}[5m])`, "stream selector", 5 * time.Minute},
		{`count_over_time({app=~"y.*"}[5m]) + count_over_time({app="x"}[5m])`, "stream selector", 5 * time.Minute},
		{`label_replace(count_over_time({app=~"y.*"} |= "e" [5m]), "a", "b", "c", "(.*)")`, "stream selector", 5 * time.Minute},
		{`sum by (a) (rate({env="x", app=~".+"} | json [1m]))`, "", time.Minute},
		{`sum(rate({a=~".+", b!="x"}[1m]))`, "stream selector", time.Minute},
		{`count_over_time({app="x"}[8d])`, "", 8 * 24 * time.Hour},
		{`count_over_time({app="x"}[1d] offset 7d)`, "", 8 * 24 * time.Hour},
		{`count_over_time({app="x"}[1d] offset 7d) + count_over_time({app="x"}[9d])`, "", 9 * 24 * time.Hour},
		{`{app="x"}`, "log query", 0},
		{`{app="x"} |= "e"`, "log query", 0},
	} {
		e, ok := ParseLoki(c.expr)
		if !ok {
			t.Errorf("%q not read", c.expr)
			continue
		}
		b, reach := LokiBreaches(e)
		if got := strings.Join(b, "; "); c.breach == "" && got != "" || c.breach != "" && !strings.Contains(got, c.breach) {
			t.Errorf("%q: breaches %q, want %q", c.expr, got, c.breach)
		}
		if reach != c.reach {
			t.Errorf("%q: reach %v, want %v", c.expr, reach, c.reach)
		}
	}
	for _, c := range []struct {
		expr  string
		most  time.Duration
		taken bool
	}{
		{`sum(count_over_time({app="x"}[5m])) > 1`, week, true},
		{`count_over_time({app="x"}[8d])`, week, false},
		{`count_over_time({app="x"}[8d])`, 8 * 24 * time.Hour, true},
		{`count_over_time({app="x"}[1d] offset 7d)`, 8 * 24 * time.Hour, true},
		{`count_over_time({app="x"}[1d] offset 7d1m)`, 8 * 24 * time.Hour, false},
		{`count_over_time({app=~".+"}[5m])`, week, false},
		{`count_over_time({app!="x", env=~".+"}[5m])`, week, false},
		{`count_over_time({app="x"}[5m]) + count_over_time({app=~"y.+"}[5m])`, week, false},
		{`{app="x"} |= "e"`, week, false},
		{`({app="x"})`, week, false},
		{"count_over_time({app=\"x\"}[5m]) # {} [30d]\n", week, true},
		{`/* # */ count_over_time({app=~".+"}[30d])`, week, false},
		{`count_over_time({app='x'}[5m])`, week, false},
	} {
		if got := TakenLogQL(c.expr, c.most); got != c.taken {
			t.Errorf("%q with %v: taken %t, want %t", c.expr, c.most, got, c.taken)
		}
	}
	// Taken and read, within the bounds: nothing to say.
	if p := LogQLPortGate(`sum(count_over_time({app="x"}[5m])) > 1`); len(p) != 0 {
		t.Errorf("%v", p)
	}
}
