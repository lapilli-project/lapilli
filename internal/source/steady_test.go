package source

import (
	"reflect"
	"testing"
	"time"

	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
)

func TestSteady(t *testing.T) {
	a := rules.Rule{Name: "HighErrors", Group: "checkout", Expr: "errors > 5", For: time.Minute}
	b := rules.Rule{Name: "Slow", Group: "checkout", Expr: "latency > 1", For: time.Minute}
	c := rules.Rule{Name: "Full", Group: "payments", Expr: "disk > 0.9", For: time.Minute}
	a2 := a
	a2.For = 5 * time.Minute
	dup := rules.Rule{Name: "Slow", Group: "payments", Expr: "latency > 2", For: time.Minute}
	v := func(rs ...rules.Rule) replay.Version { return replay.Version{Rules: rs} }
	for _, tc := range []struct {
		name string
		in   []replay.Version
		want []rules.Rule
	}{
		{"none", nil, nil},
		{"one version, as it is", []replay.Version{v(a, dup)}, []rules.Rule{a, dup}},
		{"a changed rule is left out", []replay.Version{v(a, b), v(a2, b)}, []rules.Rule{b}},
		{"an added rule is left out", []replay.Version{v(a), v(a, b)}, []rules.Rule{a}},
		{"a removed rule is not in the last", []replay.Version{v(a, b), v(a)}, []rules.Rule{a}},
		{"one gone and back is left out", []replay.Version{v(a, b), v(a), v(a, b)}, []rules.Rule{a}},
		{"a name shared in one version only", []replay.Version{v(a, b), v(a, b, dup), v(a, b)}, []rules.Rule{a}},
		{"a name shared in the last version only", []replay.Version{v(a, b), v(a, b, dup)}, []rules.Rule{a}},
		{"the same definition is kept, in the last order", []replay.Version{v(a, b, c), v(c, a, b)}, []rules.Rule{c, a, b}},
		{"nothing steady", []replay.Version{v(a), v(a2)}, nil},
	} {
		if got := Steady(tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
