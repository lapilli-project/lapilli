package preflight

import (
	"net/url"
	"testing"
	"time"
)

// The preflight's range query is the form prom's client sends: the four
// keys, and nocache=1 where the start is off the step's grid
// (VictoriaMetrics rounds it otherwise). Nothing else is added to it.
func TestPromQueryTakesNocacheAlone(t *testing.T) {
	now := time.Unix(1794424474, 0)
	a := newAllowlist(func() time.Time { return now })
	ok := a.promQuery("vector(1)")
	form := func(extra ...string) url.Values {
		f := url.Values{"query": {"vector(1)"}, "start": {"1794424300"}, "end": {"1794424474"}, "step": {"60"}}
		for i := 0; i+1 < len(extra); i += 2 {
			f[extra[i]] = append(f[extra[i]], extra[i+1])
		}
		return f
	}
	for _, c := range []struct {
		name string
		f    url.Values
		want bool
	}{
		{"as sent", form(), true},
		{"off the grid", form("nocache", "1"), true},
		{"nocache of another value", form("nocache", "0"), false},
		{"nocache twice", form("nocache", "1", "nocache", "1"), false},
		{"another argument", form("timeout", "30s"), false},
		{"another argument beside nocache", form("nocache", "1", "limit", "5"), false},
		{"another query", url.Values{"query": {"up"}, "start": {"1794424300"}, "end": {"1794424474"}, "step": {"60"}, "nocache": {"1"}}, false},
	} {
		if got := ok(c.f); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
