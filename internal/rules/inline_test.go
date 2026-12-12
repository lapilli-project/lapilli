package rules

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// wasX and isX are what the recording rule r:a is written as, in place and
// proposed: the same name, its query changed.
const (
	wasX = `label_replace((rate(e[5m])), "__name__", "r:a", "", "")`
	isX  = `label_replace((rate(e[10m])), "__name__", "r:a", "", "")`
	// tail is what follows and, or unless, in a matcher.
	tail = ` on(lapilli_match) label_replace(vector(1), "lapilli_match", "1", "", ""), "lapilli_match", "", "", "")`
)

var changedA = struct{ was, is []Recording }{
	was: []Recording{{Record: "r:a", Expr: "rate(e[5m])"}},
	is:  []Recording{{Record: "r:a", Expr: "rate(e[10m])"}},
}

// onX is a template with ‹X› for what r:a is written as on a side.
func onX(tmpl, x string) string { return strings.ReplaceAll(tmpl, "‹X›", x) }

func TestInlineForms(t *testing.T) {
	m := func(label, re string) string {
		return `label_replace(label_replace(‹X›, "lapilli_match", "1", ` + label + `, ` + re + `) `
	}
	for _, c := range []struct{ name, expr, want string }{
		{"instant", `r:a > 1`, `(‹X›) > 1`},
		{"call", `sum(r:a)`, `sum((‹X›))`},
		{"equal", `r:a{job="api"}`, `(` + m(`"job"`, `"api"`) + `and` + tail + `)`},
		{"unequal", `r:a{job!="web"}`, `(` + m(`"job"`, `"web"`) + `unless` + tail + `)`},
		{"regexp", `r:a{job=~"a.*"}`, `(` + m(`"job"`, `"a.*"`) + `and` + tail + `)`},
		{"not regexp", `r:a{job!~"a.*"}`, `(` + m(`"job"`, `"a.*"`) + `unless` + tail + `)`},
		{"quoted metacharacters", `r:a{job="a.b"}`, `(` + m(`"job"`, `"a\\.b"`) + `and` + tail + `)`},
		{"empty value", `r:a{job=""}`, `(` + m(`"job"`, `""`) + `and` + tail + `)`},
		{"quoted label", `r:a{"job.name"="x"}`, `(` + m(`"job.name"`, `"x"`) + `and` + tail + `)`},
		{"single quotes", `r:a{job='x'}`, `(` + m(`"job"`, `"x"`) + `and` + tail + `)`},
		{"range", `max_over_time(r:a[10m])`, `max_over_time((‹X›)[10m:60s])`},
		{"range and offset", `max_over_time(r:a[10m] offset 5m)`, `max_over_time((‹X›)[10m:60s] offset 5m)`},
		{"offset", `r:a offset 10m > 1`, `last_over_time((‹X›)[60s:60s] offset 10m) > 1`},
		{"at then offset", `r:a @ 100 offset 1m`, `last_over_time((‹X›)[60s:60s] @ 100 offset 1m)`},
		{"at end", `r:a @ end()`, `last_over_time((‹X›)[60s:60s] @ end())`},
		{"at then a subtraction", `r:a @ 1800-up`, `last_over_time((‹X›)[60s:60s] @ 1800)-up`},
		{"at then a subtraction of itself", `r:a @ 100-r:a`, `last_over_time((‹X›)[60s:60s] @ 100)-(‹X›)`},
		{"at then an addition", `r:a@100+up`, `last_over_time((‹X›)[60s:60s] @100)+up`},
		{"offset after a sign and a space", `r:a offset - 5m`, `last_over_time((‹X›)[60s:60s] offset - 5m)`},
		{"offset then a subtraction", `r:a offset 5m-up`, `last_over_time((‹X›)[60s:60s] offset 5m)-up`},
		{"at a negative time", `r:a @ -100`, `last_over_time((‹X›)[60s:60s] @ -100)`},
		{"at an exponent", `r:a @ 1e+3 - up`, `last_over_time((‹X›)[60s:60s] @ 1e+3) - up`},
		{"at start then a subtraction", `r:a @ start()-up`, `last_over_time((‹X›)[60s:60s] @ start())-up`},
		{"absent", `absent(r:a{job="x"})`, `label_replace(absent((` + m(`"job"`, `"x"`) + `and` + tail + `)), "job", "x", "", "")`},
		{"absent with spaces", `absent( r:a{job="x"} )`, `label_replace(absent( (` + m(`"job"`, `"x"`) + `and` + tail + `) ), "job", "x", "", "")`},
		{"absent_over_time", `absent_over_time(r:a{job="x"}[5m])`, `label_replace(absent_over_time((` + m(`"job"`, `"x"`) + `and` + tail + `)[5m:60s]), "job", "x", "", "")`},
		{"absent of no matcher", `absent(r:a)`, `absent((‹X›))`},
		{"absent of a pattern", `absent(r:a{job=~"x"})`, `absent((` + m(`"job"`, `"x"`) + `and` + tail + `))`},
		{"absent of an empty value", `absent(r:a{job=""})`, `absent((` + m(`"job"`, `""`) + `and` + tail + `))`},
		{"absent of parentheses", `absent( ( r:a{job="x"} ) )`, `label_replace(absent( ( (` + m(`"job"`, `"x"`) + `and` + tail + `) ) ), "job", "x", "", "")`},
		{"absent of a sum of parentheses", `absent(1 + (r:a{job="x"}))`, `absent(1 + ((` + m(`"job"`, `"x"`) + `and` + tail + `)))`},
		{"parentheses in another call", `sum((r:a{job="x"}))`, `sum(((` + m(`"job"`, `"x"`) + `and` + tail + `)))`},
		{"absent of more", `absent(r:a{job="x"} > 1)`, `absent((` + m(`"job"`, `"x"`) + `and` + tail + `) > 1)`},
		{"absent in a call", `sum(absent(r:a{job="x"}))`, `sum(label_replace(absent((` + m(`"job"`, `"x"`) + `and` + tail + `)), "job", "x", "", ""))`},
		{"group_left", `sum(up) * on() group_left r:a`, `sum(up) * on() group_left label_replace((‹X›), "lapilli_match", "", "", "")`},
		{"group_right", `r:a * on() group_right sum(up)`, `(‹X›) * on() group_right sum(up)`},
		{"group_right of it", `sum(up) * on() group_right r:a`, `sum(up) * on() group_right label_replace((‹X›), "lapilli_match", "", "", "")`},
		{"group_left with a list", `sum(up) * on(a) group_left (b) r:a`, `sum(up) * on(a) group_left (b) (‹X›)`},
		{"group_left with an empty list", `sum(up) * on(a) group_left() r:a`, `sum(up) * on(a) group_left() (‹X›)`},
		{"group_left, any case", "sum(up) * on() GROUP_LEFT\n r:a", "sum(up) * on() GROUP_LEFT\n label_replace((‹X›), \"lapilli_match\", \"\", \"\", \"\")"},
		{"negative offset", `r:a offset -5m`, `last_over_time((‹X›)[60s:60s] offset -5m)`},
		{"subquery", `max_over_time(r:a[10m:30s])`, `max_over_time((‹X›)[10m:30s])`},
		{"subquery default step", `max_over_time(r:a[10m:])`, `max_over_time((‹X›)[10m:])`},
		{"subquery offset is the subquery's", `max_over_time(r:a[10m:30s] offset 5m)`, `max_over_time((‹X›)[10m:30s] offset 5m)`},
		{"subquery of an offset read", `max_over_time(r:a offset 5m [10m:30s])`, `max_over_time(last_over_time((‹X›)[60s:60s] offset 5m) [10m:30s])`},
		{"__name__", `{__name__="r:a"}`, `(‹X›)`},
		{"__name__ and a matcher", `{__name__="r:a", job="x"}`, `(` + m(`"job"`, `"x"`) + `and` + tail + `)`},
		{"quoted name", `{"r:a"}`, `(‹X›)`},
		{"quoted name and a matcher", `{"r:a", job="x"}`, `(` + m(`"job"`, `"x"`) + `and` + tail + `)`},
		{"twice", `r:a / r:a`, `(‹X›) / (‹X›)`},
		{"another name", `up{job="x"} and r:a`, `up{job="x"} and (‹X›)`},
		{"in a string", `label_replace(r:a, "x", "r:a", "", "")`, `label_replace((‹X›), "x", "r:a", "", "")`},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, b, a, reads := Inlining{Every: time.Minute}.Recorded([]Rule{{Name: "A", Expr: c.expr}}, nil, nil, changedA.was, changedA.is)
			if len(b) != 1 || len(a) != 1 || len(reads) != 1 || reads[0].Why != "" {
				t.Fatalf("b %v a %v reads %+v", b, a, reads)
			}
			if want := onX(c.want, wasX); b[0].Expr != want {
				t.Errorf("before:\n%s\nwant\n%s", b[0].Expr, want)
			}
			if want := onX(c.want, isX); a[0].Expr != want {
				t.Errorf("after:\n%s\nwant\n%s", a[0].Expr, want)
			}
		})
	}
}

func TestInlineLeavesAlone(t *testing.T) {
	for _, c := range []struct{ name, expr string }{
		{"another name", `up{job="x"} > 1`},
		{"a name that is similar", `r:ab > 1`},
		{"in a string", `label_replace(up, "x", "r:a", "", "")`},
		{"not a rule", `sum(`},
	} {
		s, b, a, reads := Inlining{}.Recorded([]Rule{{Name: "A", Expr: c.expr}}, nil, nil, changedA.was, changedA.is)
		if len(s) != 1 || len(b) != 0 || len(a) != 0 || len(reads) != 0 {
			t.Errorf("%s: %v %v %v %v", c.name, s, b, a, reads)
		}
	}
}

func TestInlineChain(t *testing.T) {
	was := []Recording{{Record: "r:a", Expr: "rate(e[5m])"}, {Record: "r:b", Expr: "sum by (job)(r:a)", Labels: map[string]string{"t": "x"}}}
	is := []Recording{{Record: "r:a", Expr: "rate(e[10m])"}, {Record: "r:b", Expr: "sum by (job)(r:a)", Labels: map[string]string{"t": "x"}}}
	s, b, a, reads := Inlining{Every: time.Minute}.Recorded([]Rule{{Name: "A", Expr: `r:b > 1`}, {Name: "Plain", Expr: `up`}}, nil, nil, was, is)
	chain := func(x string) string {
		return `(label_replace(label_replace((sum by (job)((` + x + `))), "__name__", "r:b", "", ""), "t", "x", "", "")) > 1`
	}
	if len(s) != 1 || s[0].Name != "Plain" || len(b) != 1 || len(a) != 1 {
		t.Fatalf("%v %v %v", s, b, a)
	}
	if b[0].Expr != chain(wasX) || a[0].Expr != chain(isX) {
		t.Errorf("%s\n%s", b[0].Expr, a[0].Expr)
	}
	if want := []RecordingRead{{Rule: "A", Records: []string{"r:a", "r:b"}, Alike: true}}; !reflect.DeepEqual(reads, want) {
		t.Errorf("%+v", reads)
	}
}

func TestInlineTakenAwayAddedOffSeveral(t *testing.T) {
	in := Inlining{Every: time.Minute}
	empty := `((vector(1) unless vector(1)))`
	one := func(x string) string { return `(` + x + `)` }
	t.Run("taken away", func(t *testing.T) {
		_, b, a, _ := in.Recorded([]Rule{{Name: "A", Expr: `r:a`}}, nil, nil, changedA.was, nil)
		if b[0].Expr != one(wasX) || a[0].Expr != empty {
			t.Errorf("%s | %s", b[0].Expr, a[0].Expr)
		}
	})
	t.Run("all off", func(t *testing.T) {
		_, b, a, _ := in.Recorded([]Rule{{Name: "A", Expr: `r:a`}}, nil, nil, changedA.was, []Recording{{Record: "r:a", Expr: "rate(e[5m])", Off: true}})
		if b[0].Expr != one(wasX) || a[0].Expr != empty {
			t.Errorf("%s | %s", b[0].Expr, a[0].Expr)
		}
	})
	t.Run("off before", func(t *testing.T) {
		_, b, a, _ := in.Recorded([]Rule{{Name: "A", Expr: `r:a`}}, nil, nil, []Recording{{Record: "r:a", Expr: "rate(e[5m])", Off: true}}, changedA.is)
		if b[0].Expr != `r:a` || a[0].Expr != one(isX) {
			t.Errorf("%s | %s", b[0].Expr, a[0].Expr)
		}
	})
	t.Run("added", func(t *testing.T) {
		s, b, a, reads := in.Recorded([]Rule{{Name: "A", Expr: `r:a{job="x"}`}}, nil, nil, nil, changedA.is)
		if len(s) != 0 || b[0].Expr != `r:a{job="x"}` || !strings.HasPrefix(a[0].Expr, "(label_replace(label_replace(") || len(reads) != 1 || !reads[0].Alike {
			t.Errorf("%v | %v | %v | %+v", s, b, a, reads)
		}
	})
	t.Run("several of one name", func(t *testing.T) {
		was := []Recording{{Record: "r:a", Expr: "z", Interval: 30 * time.Second}, {Record: "r:a", Expr: "y", Interval: 2 * time.Minute}}
		_, b, a, _ := in.Recorded([]Rule{{Name: "A", Expr: `r:a[5m]`}}, nil, nil, was, changedA.is)
		y := `label_replace((y), "__name__", "r:a", "", "")`
		z := `label_replace((z), "__name__", "r:a", "", "")`
		// Ordered by their Key (their group, then their query), joined by or.
		if want := `((` + y + `) or (` + z + `))[5m:30s]`; b[0].Expr != want {
			t.Errorf("%s\nwant %s", b[0].Expr, want)
		}
		if want := `(` + isX + `)[5m:60s]`; a[0].Expr != want {
			t.Errorf("%s\nwant %s", a[0].Expr, want)
		}
	})
	t.Run("alike on a side only", func(t *testing.T) {
		same := []Recording{{Record: "r:a", Expr: "rate(e[5m])"}}
		_, b, a, reads := in.Recorded([]Rule{{Name: "A", Expr: `r:a`}}, nil, nil, same, same)
		if len(b) != 0 || len(a) != 0 || len(reads) != 0 {
			t.Errorf("%v %v %+v", b, a, reads)
		}
	})
}

func TestInlineComments(t *testing.T) {
	was := []Recording{{Record: "r:a", Expr: "rate(e[5m]) # a ) and a # comment\n/ 2 # )"}}
	_, b, _, reads := Inlining{Every: time.Minute}.Recorded([]Rule{{Name: "A", Expr: "r:a # r:a )\n> 1"}}, nil, nil, was, changedA.is)
	blank := func(n int) string { return strings.Repeat(" ", n) }
	want := "(label_replace((rate(e[5m]) " + blank(len("# a ) and a # comment")) + "\n/ 2), \"__name__\", \"r:a\", \"\", \"\")) # r:a )\n> 1"
	if len(b) != 1 || b[0].Expr != want || reads[0].Why != "" {
		t.Errorf("%q\nwant %q\n%+v", b[0].Expr, want, reads)
	}
}

func TestInlineScalar(t *testing.T) {
	was := []Recording{{Record: "r:s", Expr: " ( scalar(sum(up)) ) "}}
	_, b, _, reads := Inlining{Every: time.Minute}.Recorded([]Rule{{Name: "A", Expr: `r:s > 1`}}, nil, nil, was, nil)
	want := `(label_replace(vector(( scalar(sum(up)) )), "__name__", "r:s", "", "")) > 1`
	if len(b) != 1 || b[0].Expr != want {
		t.Errorf("%v\nwant %s\n%+v", b, want, reads)
	}
}

// A $ in a label's value, or in the name, is a $, not a group of the
// regular expression label_replace expands it with.
func TestInlineEscapesDollars(t *testing.T) {
	was := []Recording{{Record: "r:a", Expr: "rate(e[5m])", Labels: map[string]string{"unit": "$USD", "n": "${1}", "plain": "a b"}}}
	_, b, _, _ := Inlining{Every: time.Minute}.Recorded([]Rule{{Name: "A", Expr: `r:a`}}, nil, nil, was, nil)
	want := `(label_replace(label_replace(label_replace(label_replace((rate(e[5m])), "__name__", "r:a", "", ""), "n", "$${1}", "", ""), "plain", "a b", "", ""), "unit", "$$USD", "", ""))`
	if len(b) != 1 || b[0].Expr != want {
		t.Errorf("%v\nwant %s", exprsOf(b), want)
	}
}

func TestInlineWhy(t *testing.T) {
	in := Inlining{Every: time.Minute, Except: map[string]string{"Kept": "by hand"}}
	big := "x" + strings.Repeat(" + x", 5000)
	for _, c := range []struct {
		name     string
		rule     Rule
		was, is  []Recording
		why      string
		records  []string
		inTheSet bool // left in same
	}{
		{"pattern", Rule{Name: "A", Expr: `{__name__=~"r:.+"}`}, changedA.was, changedA.is, whyNamePattern, nil, true},
		{"pattern that matches nothing", Rule{Name: "A", Expr: `{__name__=~"q:.+"}`}, changedA.was, changedA.is, "", nil, false},
		{"not equal name", Rule{Name: "A", Expr: `{__name__!="up"}`}, changedA.was, changedA.is, whyNamePattern, nil, true},
		{"no name", Rule{Name: "A", Expr: `{job="x"}`}, changedA.was, changedA.is, whyNamePattern, nil, true},
		{"a pattern and a name", Rule{Name: "A", Expr: `r:a + {__name__=~"r:.*"}`}, changedA.was, changedA.is, whyNamePattern, []string{"r:a"}, true},
		{"Grafana rule", Rule{Name: "A", Graph: &Graph{Queries: map[string]string{"A": "r:a > 1"}}}, changedA.was, changedA.is, whyGrafanaRule, []string{"r:a"}, true},
		{"Excepted", Rule{Name: "Kept", Expr: `r:a`}, changedA.was, changedA.is, "by hand", []string{"r:a"}, true},
		{"reads itself", Rule{Name: "A", Expr: `r:a`}, []Recording{{Record: "r:a", Expr: "r:a + 1"}}, []Recording{{Record: "r:a", Expr: "r:a + 2"}}, whyReadsItself, []string{"r:a"}, true},
		{"reads itself through another", Rule{Name: "A", Expr: `r:a`}, []Recording{{Record: "r:a", Expr: "r:b"}, {Record: "r:b", Expr: "r:a"}}, nil, whyReadsItself, []string{"r:a", "r:b"}, true},
		{"reads no series", Rule{Name: "A", Expr: `r:a`}, []Recording{{Record: "r:a", Expr: "vector(1)"}}, nil, whyReadsNothing, []string{"r:a"}, true},
		{"LogQL recording", Rule{Name: "A", Expr: `r:a`}, []Recording{{Record: "r:a", Expr: `sum(rate({a="b"}[5m]))`, From: RecordedLogQL}}, changedA.is, whyNotPromQL, []string{"r:a"}, true},
		{"Grafana recording", Rule{Name: "A", Expr: `r:a`}, changedA.was, []Recording{{Record: "r:a", Expr: "0f0f", From: RecordedGrafana}}, whyNotPromQL, []string{"r:a"}, true},
		{"too long", Rule{Name: "A", Expr: `r:a`}, []Recording{{Record: "r:a", Expr: big}}, nil, whyTooLong, []string{"r:a"}, true},
		{"too long by reading it often", Rule{Name: "A", Expr: strings.Repeat("r:a + ", 400) + "1"}, changedA.was, changedA.is, whyTooLong, []string{"r:a"}, true},
		{"scalar in an expression", Rule{Name: "A", Expr: `r:a`}, []Recording{{Record: "r:a", Expr: "scalar(sum(e)) * 2"}}, nil, whyScalar, []string{"r:a"}, true},
		{"scalar of a part", Rule{Name: "A", Expr: `r:a`}, []Recording{{Record: "r:a", Expr: "sum(e) > scalar(sum(f))"}}, nil, whyScalar, []string{"r:a"}, true},
		{"a group with a limit", Rule{Name: "A", Expr: `r:a`}, []Recording{{Record: "r:a", Expr: "rate(e[5m])", Limit: 10}}, nil, whyLimit, []string{"r:a"}, true},
		{"a read that can't be told", Rule{Name: "A", Expr: `r:a offset (5*60)`}, changedA.was, changedA.is, whyUnreadable, []string{"r:a"}, true},
		{"a read that can't be told in a recording rule", Rule{Name: "A", Expr: `r:b`}, []Recording{{Record: "r:a", Expr: "rate(e[5m])"}, {Record: "r:b", Expr: "r:a offset (5*60)"}}, changedA.is, whyUnreadable, []string{"r:a", "r:b"}, true},
		{"a name given twice", Rule{Name: "A", Expr: `r:a{__name__="r:a"}`}, changedA.was, changedA.is, whyUnreadable, []string{"r:a"}, true},
		{"a pattern and a read that can't be told", Rule{Name: "A", Expr: `r:a offset (5*60) + {__name__=~"r:.*"}`}, changedA.was, changedA.is, whyNamePattern, []string{"r:a"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, b, a, reads := in.Recorded([]Rule{c.rule}, nil, nil, c.was, c.is)
			if c.why == "" && c.records == nil && !c.inTheSet {
				if len(reads) != 0 || len(s) != 1 {
					t.Fatalf("%+v", reads)
				}
				return
			}
			if len(reads) != 1 || reads[0].Why != c.why || !reflect.DeepEqual(reads[0].Records, c.records) || reads[0].Alike {
				t.Fatalf("%+v", reads)
			}
			if len(s) != 1 || s[0].Expr != c.rule.Expr || len(b) != 0 || len(a) != 0 {
				t.Errorf("left %v %v %v", s, b, a)
			}
		})
	}
	t.Run("a LogQL alert isn't looked at", func(t *testing.T) {
		s, _, _, reads := in.Recorded([]Rule{{Name: "A", Logs: LokiRuler, Expr: `sum(rate({a="r:a"}[5m]))`}, {Name: "B", Logs: LokiRuler, Expr: `r:a`}}, nil, nil, changedA.was, changedA.is)
		if len(s) != 2 || len(reads) != 0 {
			t.Errorf("%v %+v", s, reads)
		}
	})
	t.Run("a rule that fails fails on both sides", func(t *testing.T) {
		// Its before version can be written; its after version reads a
		// pattern: neither is.
		bf := Rule{Name: "A", Expr: `r:a`}
		af := Rule{Name: "A", Expr: `r:a + {__name__=~"r:.*"}`}
		_, b, a, reads := in.Recorded(nil, []Rule{bf}, []Rule{af}, changedA.was, changedA.is)
		if len(b) != 1 || len(a) != 1 || b[0].Expr != bf.Expr || a[0].Expr != af.Expr || len(reads) != 1 || reads[0].Why != whyNamePattern {
			t.Errorf("%v %v %+v", b, a, reads)
		}
	})
}

func TestInlineWhereRulesGo(t *testing.T) {
	in := Inlining{Every: time.Minute}
	same := []Rule{{Name: "S1", Expr: `up`}, {Name: "S2", Expr: `r:a > 1`}, {Name: "S3", Expr: `down`}, {Name: "S4", Expr: `r:a{x="y"}`}}
	before := []Rule{{Name: "Z", Expr: `r:a`}, {Name: "B", Expr: `vector(1)`}}
	after := []Rule{{Name: "Z", Expr: `r:a + 1`}, {Name: "C", Expr: `r:a`}}
	s, b, a, reads := in.Recorded(same, before, after, changedA.was, changedA.is)
	names := func(rs []Rule) (o []string) {
		for _, r := range rs {
			o = append(o, r.Name)
		}
		return
	}
	if got := names(s); !reflect.DeepEqual(got, []string{"S1", "S3"}) {
		t.Errorf("same %v", got)
	}
	if got := names(b); !reflect.DeepEqual(got, []string{"Z", "B", "S2", "S4"}) {
		t.Errorf("before %v", got)
	}
	if got := names(a); !reflect.DeepEqual(got, []string{"Z", "C", "S2", "S4"}) {
		t.Errorf("after %v", got)
	}
	if b[0].Expr != `(`+wasX+`)` || a[0].Expr != `(`+isX+`) + 1` || b[2].Expr != `(`+wasX+`) > 1` || a[2].Expr != `(`+isX+`) > 1` || b[1].Expr != `vector(1)` {
		t.Errorf("%v\n%v", exprsOf(b), exprsOf(a))
	}
	want := []RecordingRead{
		{Rule: "C", Records: []string{"r:a"}},
		{Rule: "S2", Records: []string{"r:a"}, Alike: true},
		{Rule: "S4", Records: []string{"r:a"}, Alike: true},
		{Rule: "Z", Records: []string{"r:a"}},
	}
	if !reflect.DeepEqual(reads, want) {
		t.Errorf("%+v", reads)
	}
}

func exprsOf(rs []Rule) (o []string) {
	for _, r := range rs {
		o = append(o, r.Expr)
	}
	return
}

func TestInlineDoesNotChangeItsInputs(t *testing.T) {
	g := &Graph{Queries: map[string]string{"A": "r:a"}}
	same := []Rule{{Name: "S", Expr: `r:a`, Labels: map[string]string{"a": "b"}}, {Name: "G", Graph: g}}
	before := []Rule{{Name: "B", Expr: `r:a`}}
	after := []Rule{{Name: "B", Expr: `r:a`}}
	was := []Recording{{Record: "r:a", Expr: "rate(e[5m])", Labels: map[string]string{"k": "v"}}, {Record: "r:a", Expr: "x"}}
	is := []Recording{{Record: "r:a", Expr: "rate(e[10m])"}}
	copies := func() string { return fmt.Sprintf("%#v|%#v|%#v|%#v|%#v|%#v", same, before, after, was, is, *g) }
	was0 := copies()
	s, b, a, _ := Inlining{Every: time.Minute}.Recorded(same, before, after, was, is)
	if copies() != was0 {
		t.Errorf("an input changed:\n%s\n%s", was0, copies())
	}
	if len(s) != 1 || s[0].Name != "G" || len(b) != 2 || len(a) != 2 || b[0].Expr == `r:a` {
		t.Errorf("%v %v %v", s, b, a)
	}
}

// With a real promtool on PATH, what Recorded writes for a read of a
// recording rule is checked against what promtool records and reads back:
// the same series, with the same values.
func TestInlineRealPromtool(t *testing.T) {
	path, err := exec.LookPath("promtool")
	if err != nil {
		t.Skip("no promtool on PATH")
	}
	rec := []Recording{
		{Record: "job:errors:rate", Expr: "rate(errors_total[5m])", Interval: time.Minute},
		{Record: "job:errors:double", Expr: "2 * job:errors:rate", Labels: map[string]string{"tier": "gold"}, Interval: time.Minute},
		// What Google's operator makes of a Rules object in the namespace shop.
		{Record: "job:ns:sum", Expr: `sum(rate(ns_errors_total{namespace="shop"}[5m]))`, Labels: map[string]string{"namespace": "shop"}, Interval: time.Minute},
		{Record: "job:errors:priced", Expr: "rate(errors_total[5m])", Labels: map[string]string{"unit": "$USD", "n": "$1"}, Interval: time.Minute},
	}
	// Each read, the recorded series it is checked against, and how many
	// series it returns, so that two empty results can't agree.
	reads := []struct {
		name, expr string
		count      int
	}{
		{"equal", `job:errors:rate{job="api"}`, 1},
		{"unequal", `job:errors:rate{job!="api"}`, 1},
		{"regexp", `job:errors:rate{job=~"a.*"}`, 1},
		{"not regexp", `job:errors:rate{job!~"a.*"}`, 1},
		{"empty", `job:errors:rate{region=""}`, 1},
		{"two", `job:errors:rate{job="web",region!=""}`, 1},
		{"range", `max_over_time(job:errors:rate[10m])`, 2},
		{"offset", `job:errors:rate offset 10m`, 2},
		{"chain", `job:errors:double`, 2},
		{"chain matched", `job:errors:double{tier="gold", job="web"}`, 1},
		{"at then a subtraction", `job:errors:rate @ 1800-up`, 1},
		{"absent", `absent(job:errors:rate{job="x"})`, 1},
		{"absent of what is there", `absent(job:errors:rate{job="api"})`, 0},
		{"absent of two labels", `absent(job:errors:rate{job="x", region="eu", zone=~"z.*"})`, 1},
		{"absent of a label twice", `absent(job:errors:rate{job="x", job="y"})`, 1},
		{"absent of a label twice by another operator", `absent(job:errors:rate{job="x", job=~"y"})`, 1},
		{"absent of an unequal then an equal", `absent(job:errors:rate{job!="x", job="y"})`, 1},
		{"absent of an empty value", `absent(job:errors:rate{job="", region="x"})`, 1},
		{"absent of an offset", `absent(job:errors:rate{job="x"} offset 5m)`, 1},
		{"absent of an at", `absent(job:errors:rate{job="x"} @ 1800)`, 1},
		{"absent of parentheses", `absent((job:errors:rate{job="x"}))`, 1},
		{"absent_over_time", `absent_over_time(job:errors:rate{job="x", region="eu"}[5m])`, 1},
		{"absent_over_time of what is there", `absent_over_time(job:errors:rate{job="api"}[5m])`, 0},
		{"group_left", `job:errors:double * on(job) group_left job:errors:rate`, 2},
		{"scoped by namespace", `job:ns:sum{namespace="shop"} > 0`, 1},
		{"dollars in labels", `job:errors:priced{unit="$USD"}`, 2},
	}
	var rules strings.Builder
	rules.WriteString("groups:\n  - name: g\n    interval: 1m\n    rules:\n")
	for _, r := range rec {
		fmt.Fprintf(&rules, "      - record: %s\n        expr: %s\n", r.Record, r.Expr)
		if len(r.Labels) > 0 {
			rules.WriteString("        labels:\n")
			for k, v := range r.Labels {
				fmt.Fprintf(&rules, "          %s: %s\n", k, v)
			}
		}
	}
	var tests strings.Builder
	tests.WriteString("rule_files: [rules.yml]\nevaluation_interval: 1m\ntests:\n  - interval: 1m\n    input_series:\n")
	tests.WriteString("      - series: 'errors_total{job=\"api\"}'\n        values: '0+60x60'\n")
	tests.WriteString("      - series: 'errors_total{job=\"web\", region=\"eu\"}'\n        values: '0+120x60'\n")
	tests.WriteString("      - series: 'up{job=\"api\"}'\n        values: '1x60'\n")
	tests.WriteString("      - series: 'ns_errors_total{namespace=\"shop\"}'\n        values: '0+60x60'\n")
	tests.WriteString("      - series: 'ns_errors_total{namespace=\"other\"}'\n        values: '0+600x60'\n")
	tests.WriteString("    promql_expr_test:\n")
	// Nothing in place before, so that what is written is the proposed rules'
	// (the after side), which promtool records as the rule file says.
	in := Inlining{Every: time.Minute}
	for _, r := range reads {
		_, _, a, got := in.Recorded([]Rule{{Name: "A", Expr: r.expr}}, nil, nil, nil, rec)
		if len(a) != 1 || got[0].Why != "" {
			t.Fatalf("%s: %+v", r.name, got)
		}
		b := a[0].Expr
		for _, q := range []struct{ expr string }{
			{"(" + r.expr + ") != (" + b + ")"},
			{"(" + r.expr + ") unless (" + b + ")"},
			{"(" + b + ") unless (" + r.expr + ")"},
		} {
			fmt.Fprintf(&tests, "      - expr: %q\n        eval_time: 30m\n        exp_samples: []\n", q.expr)
		}
		// The count is of what promtool recorded, and of what is written.
		fmt.Fprintf(&tests, "      - expr: %q\n        eval_time: 30m\n        exp_samples:\n          - value: %d\n", "count("+r.expr+") or vector(0)", r.count)
		fmt.Fprintf(&tests, "      - expr: %q\n        eval_time: 30m\n        exp_samples:\n          - value: %d\n", "count("+b+") or vector(0)", r.count)
	}
	dir := t.TempDir()
	for name, body := range map[string]string{"rules.yml": rules.String(), "test.yml": tests.String()} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out, err := exec.CommandContext(context.Background(), path, "test", "rules", filepath.Join(dir, "test.yml")).CombinedOutput()
	if err != nil {
		t.Fatalf("promtool: %v\n%s\n%s", err, out, tests.String())
	}
	t.Logf("%s", strings.TrimSpace(string(out)))
}

// chainOf is n recording rules, each reading the one before it, the first
// reading x; with head, the first one's query is y.
func chainOf(n int, head string) []Recording {
	rs := make([]Recording, n)
	for i := range rs {
		e := fmt.Sprintf("r%d", i-1)
		if i == 0 {
			e = head
		}
		rs[i] = Recording{Record: fmt.Sprintf("r%d", i), Expr: e}
	}
	return rs
}

// What a long chain costs is counted, not timed: each recording rule's reads
// are found once, and the names reached from a name are walked once however
// many rules read it.
func TestInlineLongChainWorkIsCounted(t *testing.T) {
	const n, alerts = 16000, 1000
	was, is := chainOf(n, "x"), chainOf(n, "y")
	d := Inlining{Every: time.Minute}.differing(was, is)
	if len(d.differ) != n {
		t.Fatalf("%d names differ, want %d", len(d.differ), n)
	}
	if d.scans > len(was)+len(is) {
		t.Errorf("%d scans of reads for %d recording rules", d.scans, len(was)+len(is))
	}
	same := make([]Rule, alerts)
	for i := range same {
		same[i] = Rule{Name: fmt.Sprintf("A%d", i), Expr: fmt.Sprintf("r%d > 1", n-1)}
	}
	for range same {
		if got := d.reach([]string{fmt.Sprintf("r%d", n-1)}); len(got) != n {
			t.Fatalf("reach is %d names", len(got))
		}
	}
	if d.visits > n {
		t.Errorf("%d names walked for %d names", d.visits, n)
	}
	_, _, _, reads := Inlining{Every: time.Minute}.Recorded(same, nil, nil, was, is)
	if len(reads) != alerts {
		t.Fatalf("%d reads", len(reads))
	}
	for _, r := range reads {
		if len(r.Records) != n {
			t.Fatalf("%s reads %d names", r.Rule, len(r.Records))
		}
	}
}

// A recording rule with a great many labels is refused for its size without
// writing all of them first.
func TestInlineManyLabelsAreRefusedForSize(t *testing.T) {
	l := map[string]string{}
	for i := 0; i < 40000; i++ {
		l[fmt.Sprintf("l%d", i)] = "v"
	}
	_, _, _, reads := Inlining{Every: time.Minute}.Recorded([]Rule{{Name: "A", Expr: "r:a"}}, nil, nil, []Recording{{Record: "r:a", Expr: "x", Labels: l}}, nil)
	if len(reads) != 1 || reads[0].Why != whyTooLong {
		t.Errorf("%+v", reads)
	}
}

// A chain of recording rules more than 32 deep is refused, before it is
// followed: a chain of a hundred thousand costs no more than 32 steps of it,
// and no recursion.
func TestInlineDeepChainIsRefused(t *testing.T) {
	const n = 100000
	_, b, a, reads := Inlining{Every: time.Minute}.Recorded([]Rule{{Name: "A", Expr: fmt.Sprintf("r%d > 1", n-1)}}, nil, nil, chainOf(n, "x"), chainOf(n, "y"))
	if len(reads) != 1 || reads[0].Why != whyTooDeep || len(reads[0].Records) != n || len(b) != 0 || len(a) != 0 {
		t.Fatalf("%+v", reads)
	}
}

func TestInlineChainDepthIsExact(t *testing.T) {
	in := Inlining{Every: time.Minute}
	was, is := chainOf(40, "x"), chainOf(40, "y")
	for _, order := range [][]string{{"r31", "r32", "r39"}, {"r39", "r32", "r31"}} {
		var same []Rule
		for _, n := range order {
			same = append(same, Rule{Name: n, Expr: n + " > 1"})
		}
		_, b, _, reads := in.Recorded(same, nil, nil, was, is)
		got := map[string]string{}
		for _, r := range reads {
			got[r.Rule] = r.Why
		}
		// r31 is 32 rules deep, r32 is 33.
		if want := map[string]string{"r31": "", "r32": whyTooDeep, "r39": whyTooDeep}; !reflect.DeepEqual(got, want) {
			t.Errorf("%v: %v", order, got)
		}
		if len(b) != 1 || b[0].Name != "r31" {
			t.Errorf("%v: written %v", order, exprsOf(b))
		}
	}
}

// A recording rule that reads names by a pattern reads a name that differs
// when the pattern may match it: so it differs too, and an alert that reads
// it is listed, with the pattern as why.
func TestInlineRecordingRuleReadsByPattern(t *testing.T) {
	in := Inlining{Every: time.Minute}
	for _, c := range []struct {
		name, expr string
		differs    bool
	}{
		{"a pattern that matches", `sum({__name__=~"r:a"})`, true},
		{"a pattern that matches by a prefix", `sum({__name__=~"r:.+", job="x"})`, true},
		{"a name it can't be told", `sum({job="x"})`, true},
		{"a pattern that matches nothing", `sum({__name__=~"q:.+"})`, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := []Recording{{Record: "r:p", Expr: c.expr}}
			_, b, a, reads := in.Recorded([]Rule{{Name: "A", Expr: `r:p > 1`}}, nil, nil, append(p, changedA.was...), append(p, changedA.is...))
			if !c.differs {
				if len(reads) != 0 || len(b) != 0 || len(a) != 0 {
					t.Errorf("%+v", reads)
				}
				return
			}
			want := []RecordingRead{{Rule: "A", Records: []string{"r:a", "r:p"}, Why: whyNamePattern}}
			if !reflect.DeepEqual(reads, want) || len(b) != 0 || len(a) != 0 {
				t.Errorf("%+v", reads)
			}
		})
	}
}

// An alert that reads by a pattern of names is listed as reading by one,
// and not under the names that differ it may match.
func TestInlineAlertReadsByPatternListsNoNames(t *testing.T) {
	was := []Recording{{Record: "job:errors:ratio", Expr: "rate(e[5m])"}, {Record: "job:other:ratio", Expr: "rate(f[5m])"}, {Record: "x:y", Expr: "rate(g[5m])"}, {Record: "job:up", Expr: "job:errors:ratio"}}
	is := []Recording{{Record: "job:errors:ratio", Expr: "rate(e[10m])"}, {Record: "job:other:ratio", Expr: "rate(f[5m])"}, {Record: "x:y", Expr: "rate(g[5m])"}, {Record: "job:up", Expr: "job:errors:ratio"}}
	for _, c := range []struct {
		name, expr string
		records    []string
	}{
		{"a pattern", `max({__name__=~"job:.+:ratio"}) > 0.1`, nil},
		{"a pattern through a recording rule", `max({__name__=~"job:up"}) > 0.1`, nil},
		{"not equal", `max({__name__!="x:y"}) > 0.1`, nil},
		{"no name", `max({job="x"}) > 0.1`, nil},
		{"a name and a pattern", `max({__name__=~"job:up"}) > 0.1 and job:errors:ratio > 0`, []string{"job:errors:ratio"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, _, _, reads := Inlining{Every: time.Minute}.Recorded([]Rule{{Name: "A", Expr: c.expr}}, nil, nil, was, is)
			if len(reads) != 1 || reads[0].Why != whyNamePattern || !reads[0].ByPattern || !reflect.DeepEqual(reads[0].Records, c.records) {
				t.Errorf("%+v", reads)
			}
		})
	}
}

// A recording rule that records less often than Prometheus looks back leaves
// gaps: what is written leaves them too, with only the look back.
func TestInlineSlowGroupLooksBackFiveMinutes(t *testing.T) {
	for _, c := range []struct {
		name  string
		every time.Duration
		expr  string
		want  string
	}{
		{"instant", 10 * time.Minute, `r:a > 1`, `last_over_time((‹X›)[5m:600s]) > 1`},
		{"offset", 10 * time.Minute, `r:a offset 10m`, `last_over_time((‹X›)[5m:600s] offset 10m)`},
		{"at", 10 * time.Minute, `r:a @ 100`, `last_over_time((‹X›)[5m:600s] @ 100)`},
		{"range", 10 * time.Minute, `max_over_time(r:a[30m])`, `max_over_time((‹X›)[30m:600s])`},
		{"five minutes", 5 * time.Minute, `r:a > 1`, `(‹X›) > 1`},
		{"five minutes offset", 5 * time.Minute, `r:a offset 1m`, `last_over_time((‹X›)[300s:300s] offset 1m)`},
	} {
		t.Run(c.name, func(t *testing.T) {
			is := []Recording{{Record: "r:a", Expr: "rate(e[10m])", Interval: c.every}}
			_, _, a, _ := Inlining{Every: time.Minute}.Recorded([]Rule{{Name: "A", Expr: c.expr}}, nil, nil, nil, is)
			if len(a) != 1 {
				t.Fatalf("%v", a)
			}
			if want := onX(c.want, `label_replace((rate(e[10m])), "__name__", "r:a", "", "")`); a[0].Expr != want {
				t.Errorf("%s\nwant %s", a[0].Expr, want)
			}
		})
	}
}

// With a real promtool on PATH, a recording rule of a ten minute group is
// read as promtool records it: present within five minutes of a time it
// recorded, absent after.
func TestInlineRealPromtoolSlowGroup(t *testing.T) {
	path, err := exec.LookPath("promtool")
	if err != nil {
		t.Skip("no promtool on PATH")
	}
	rec := []Recording{{Record: "r:slow", Expr: "rate(errors_total[5m])", Interval: 10 * time.Minute}}
	rules := "groups:\n  - name: slow\n    interval: 10m\n    rules:\n      - record: r:slow\n        expr: rate(errors_total[5m])\n"
	var tests strings.Builder
	// The groups are evaluated every ten minutes, as promtool evaluates them
	// at each evaluation_interval, whatever their own.
	tests.WriteString("rule_files: [rules.yml]\nevaluation_interval: 10m\ntests:\n  - interval: 1m\n    input_series:\n")
	tests.WriteString("      - series: 'errors_total{job=\"api\"}'\n        values: '0+60x80'\n    promql_expr_test:\n")
	for _, c := range []struct {
		expr string
		at   string
		n    int
	}{
		{`r:slow`, "33m", 1},
		{`r:slow`, "37m", 0},
		{`r:slow`, "40m", 1},
		{`r:slow offset 10m`, "43m", 1},
		{`r:slow offset 10m`, "47m", 0},
		{`r:slow @ 1800`, "50m", 1},
		{`r:slow @ 2220`, "50m", 0},
	} {
		_, _, a, got := Inlining{Every: time.Minute}.Recorded([]Rule{{Name: "A", Expr: c.expr}}, nil, nil, nil, rec)
		if len(a) != 1 || got[0].Why != "" {
			t.Fatalf("%s: %+v", c.expr, got)
		}
		for _, e := range []string{c.expr, a[0].Expr} {
			fmt.Fprintf(&tests, "      - expr: %q\n        eval_time: %s\n        exp_samples:\n          - value: %d\n", "count("+e+") or vector(0)", c.at, c.n)
		}
		if c.n > 0 {
			fmt.Fprintf(&tests, "      - expr: %q\n        eval_time: %s\n        exp_samples: []\n", "("+c.expr+") != ("+a[0].Expr+")", c.at)
		}
	}
	dir := t.TempDir()
	for name, body := range map[string]string{"rules.yml": rules, "test.yml": tests.String()} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out, err := exec.CommandContext(context.Background(), path, "test", "rules", filepath.Join(dir, "test.yml")).CombinedOutput()
	if err != nil {
		t.Fatalf("promtool: %v\n%s\n%s", err, out, tests.String())
	}
	t.Logf("%s", strings.TrimSpace(string(out)))
}

// The labels of absent of a selector are those of its = matchers, as
// Prometheus 3.5.0 gives them, quirks and all: a label named by a second
// matcher, of any kind, in any order, comes to none, and an empty value is no label.
func TestAbsentLabels(t *testing.T) {
	ms := func(s ...string) (o []nameMatcher) {
		for _, m := range s {
			p := strings.Fields(m)
			o = append(o, nameMatcher{p[0], p[1], p[2]})
		}
		return
	}
	for _, c := range []struct {
		name string
		ms   []nameMatcher
		want map[string]string
	}{
		{"one", ms("job = x"), map[string]string{"job": "x"}},
		{"two labels", ms("job = x", "region = eu", "zone =~ z.*"), map[string]string{"job": "x", "region": "eu"}},
		{"twice", ms("job = x", "job = y"), map[string]string{}},
		{"twice by another operator", ms("job = x", "job =~ y"), map[string]string{}},
		{"unequal first", ms("job != x", "job = y"), map[string]string{}},
		{"three times", ms("job = x", "job = y", "job = z"), map[string]string{}},
		{"another label", ms("job = x", "region = _"), map[string]string{"job": "x", "region": "_"}},
	} {
		got, ok := absentLabels(c.ms)
		if !ok || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v %v", c.name, got, ok)
		}
	}
	if got, _ := absentLabels([]nameMatcher{{"job", "=", ""}}); len(got) != 0 {
		t.Errorf("an empty value: %v", got)
	}
	if _, ok := absentLabels([]nameMatcher{{"job.name", "=", "x"}}); ok {
		t.Error("a label that isn't a legacy name was taken")
	}
}

// A Google Rules object scopes its recording rules as its alert rules, and
// labels what they record with the namespace: read so, the two sides are
// alike, and what the alert reads is written with the scope.
func TestInlineGoogleRulesScopeRecordingRules(t *testing.T) {
	doc := func(w string) []Doc {
		return []Doc{{Source: "r.yml", Data: []byte(`apiVersion: monitoring.googleapis.com/v1
kind: Rules
metadata: {namespace: shop, name: r}
spec:
  groups:
  - name: g
    interval: 1m
    rules:
    - record: job:errors:sum
      expr: sum(rate(errors_total[` + w + `]))
    - alert: Errors
      expr: job:errors:sum > 0
`)}}
	}
	var was, is []Recording
	alerts, err := FromDocsRecorded(context.Background(), doc("5m"), &was)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := FromDocsRecorded(context.Background(), doc("10m"), &is); err != nil {
		t.Fatal(err)
	}
	if len(was) != 1 || was[0].Expr != `sum(rate(errors_total{namespace="shop"}[5m]))` || !reflect.DeepEqual(was[0].Labels, map[string]string{"namespace": "shop"}) || was[0].Unwritable != "" {
		t.Fatalf("%+v", was)
	}
	_, _, a, reads := Inlining{Every: time.Minute}.Recorded(alerts, nil, nil, was, is)
	if len(a) != 1 || len(reads) != 1 || reads[0].Why != "" {
		t.Fatalf("%v %+v", a, reads)
	}
	want := `(label_replace(label_replace(label_replace(label_replace((sum(rate(errors_total{namespace="shop"}[10m]))), "__name__", "job:errors:sum", "", ""), "namespace", "shop", "", ""), "lapilli_match", "1", "namespace", "shop") and on(lapilli_match) label_replace(vector(1), "lapilli_match", "1", "", ""), "lapilli_match", "", "", "")) > 0`
	if a[0].Expr != want {
		t.Errorf("%s\nwant %s", a[0].Expr, want)
	}
}

// What Azure puts on what a recording rule scoped by its cluster records
// isn't known: it is left as it was recorded.
func TestInlineAzureClusterRecordingRulesAreNotWritten(t *testing.T) {
	var was []Recording
	alerts, err := FromDocsRecorded(context.Background(), []Doc{{Source: "az.json", Data: []byte(`{"type": "Microsoft.AlertsManagement/prometheusRuleGroups", "name": "az", "properties": {"interval": "PT1M", "clusterName": "prod", "rules": [
  {"record": "job:errors:sum", "expression": "sum(rate(errors_total[5m]))"},
  {"alert": "Errors", "expression": "job:errors:sum > 0"}]}}`)}}, &was)
	if err != nil {
		t.Fatal(err)
	}
	is := []Recording{{Record: "job:errors:sum", Expr: `sum(rate(errors_total{cluster="prod"}[10m]))`}}
	_, b, a, reads := Inlining{Every: time.Minute}.Recorded(alerts, nil, nil, was, is)
	if len(reads) != 1 || reads[0].Why != whyClusterScope || len(b) != 0 || len(a) != 0 {
		t.Errorf("%+v", reads)
	}
}

// Recording rules that each read what a pattern of names matches, which is
// every name that differs, cost the square of their number a name: the work
// is counted against a budget, not run to its end, and what it couldn't work
// out is not replayed.
func TestInlineReadsByPatternAreBoundedByABudget(t *testing.T) {
	const n = 2000
	rec := func(sel string) []Recording {
		rs := make([]Recording, n)
		for i := range rs {
			rs[i] = Recording{Record: fmt.Sprintf("r%d", i), Expr: "sum(" + sel + ")"}
		}
		return rs
	}
	was, is := rec(`{a="b"}`), rec(`{a="c"}`)
	d := Inlining{Every: time.Minute}.differing(was, is)
	same := []Rule{{Name: "A", Expr: `sum({a="b"}) > 0`}, {Name: "B", Expr: `up > 0`}}
	s, b, a, reads := Inlining{Every: time.Minute}.Recorded(same, nil, nil, was, is)
	if len(reads) != 1 || reads[0].Rule != "A" || reads[0].Why == "" {
		t.Fatalf("reads: %+v", reads)
	}
	// Count the same walk on a differing the test holds.
	for i := 0; i < n; i++ {
		d.reach([]string{fmt.Sprintf("r%d", i)})
	}
	if !d.over {
		t.Errorf("%d of work done and the budget of %d not spent", d.work, maxWork)
	}
	if d.work > maxWork+n {
		t.Errorf("%d of work done, the budget is %d", d.work, maxWork)
	}
	if len(s) != 2 || len(b) != 0 || len(a) != 0 {
		t.Errorf("rules not left as they were: %d %d %d", len(s), len(b), len(a))
	}
	// Spent, an alert rule that reads any recorded name is not replayed,
	// for what it reads is not known in full.
	d.over = true
	_, why, _, listed := d.read(Rule{Name: "C", Expr: "r5 > 1"})
	if !listed || why != whyTooMany {
		t.Errorf("a read of a recorded name once the budget is spent: %q, %v", why, listed)
	}
	if _, _, _, listed := d.read(Rule{Name: "D", Expr: "up > 1"}); listed {
		t.Errorf("a read of nothing recorded is listed")
	}
}

// A normal repository's recording rules come nowhere near the budget.
func TestInlineChainedRulesSpendLittleOfTheBudget(t *testing.T) {
	was, is := chainOf(300, "x"), chainOf(300, "y")
	d := Inlining{Every: time.Minute}.differing(was, is)
	d.reach([]string{"r299"})
	if d.over || d.work > 1000 {
		t.Errorf("work %d, over %v", d.work, d.over)
	}
}

// Alert rules that read by a selector with no name, in a repository with as
// many recording rules that differ, don't cost what each of them is
// multiplied by the other: what is allocated is bounded, and none lists
// the names it may read.
func TestInlineManyReadsByPatternAreBounded(t *testing.T) {
	const n = 4000
	var is []Recording
	same := make([]Rule, n)
	for i := 0; i < n; i++ {
		is = append(is, Recording{Record: fmt.Sprintf("r%d", i), Expr: "up"})
		same[i] = Rule{Name: fmt.Sprintf("A%d", i), Expr: `sum({a="b"}) > 0`}
	}
	var reads []RecordingRead
	bytes, _ := allocated(func() {
		_, _, _, reads = Inlining{Every: time.Minute}.Recorded(same, nil, nil, nil, is)
	})
	if len(reads) != n {
		t.Fatalf("%d reads", len(reads))
	}
	for _, r := range reads {
		if !r.ByPattern || len(r.Records) != 0 {
			t.Fatalf("%+v", r)
		}
	}
	if bytes > 200<<20 {
		t.Errorf("%d MiB allocated", bytes>>20)
	}
}
