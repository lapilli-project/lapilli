package parsediff

import "testing"

// FuzzLogQLPortGate: whatever the backtest port's checks of a rule's LogQL
// take, Loki's parser reads a metric query whose every stream selector has
// a label matched with = to a value, and no range and offset reaching further
// back than most. A query Loki refuses is no disagreement: the history would
// answer an error.
func FuzzLogQLPortGate(f *testing.F) {
	all, _ := logqlSeeds(f)
	for _, s := range all {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, expr string) {
		for _, p := range LogQLPortGate(expr) {
			t.Errorf("%q: %s", expr, p)
		}
	})
}

// FuzzLogQLParsedSame: two expressions that Lapilli's comparison of Loki
// ruler rules (rules.ParsedLogQL) reads as one are one AST to Loki, by the
// reflecting printer of canonlogql.go, or it refuses both. What Loki reads
// apart that Lapilli reads as one could change what a rule fires, with no
// backtest to say so.
func FuzzLogQLParsedSame(f *testing.F) {
	all, pairs := logqlSeeds(f)
	for _, p := range pairs {
		f.Add(p[0], p[1])
	}
	for _, s := range all {
		f.Add(s, s)
	}
	f.Fuzz(func(t *testing.T, a, b string) {
		if a == b {
			return
		}
		for _, p := range SameParsedLogQL(a, b) {
			t.Errorf("%q and %q: %s", a, b, p)
		}
	})
}

// Every seed through both checks, and some of them taken and read, so that
// a check that stopped reading would not pass them all for nothing.
func TestLogQLSeeds(t *testing.T) {
	all, pairs := logqlSeeds(t)
	taken, read, parsed := 0, 0, 0
	for _, s := range all {
		if TakenLogQL(s, Reaches[0]) {
			taken++
		}
		if _, ok := ParseLoki(s); ok {
			parsed++
		}
		if _, ok := rulesParsed(s); ok {
			read++
		}
		for _, p := range LogQLPortGate(s) {
			t.Errorf("%q: %s", s, p)
		}
		for _, p := range SameParsedLogQL(s, s) {
			t.Errorf("%q: %s", s, p)
		}
	}
	same := 0
	for _, p := range pairs {
		x, ok1 := rulesParsed(p[0])
		y, ok2 := rulesParsed(p[1])
		if ok1 && ok2 && x == y {
			same++
		}
		for _, m := range SameParsedLogQL(p[0], p[1]) {
			t.Errorf("%q and %q: %s", p[0], p[1], m)
		}
	}
	t.Logf("%d seeds: %d taken, %d read by Lapilli, %d by Loki; %d pairs, %d read as one", len(all), taken, read, parsed, len(pairs), same)
	if taken == 0 || read == 0 || parsed == 0 || same == 0 {
		t.Error("a check that reads nothing of the seeds")
	}
}
