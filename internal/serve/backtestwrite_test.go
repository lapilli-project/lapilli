package serve

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

// recordedFile is a file with a recording rule over range rng and alerts
// alike in both sets that read it.
func recordedFile(rng string, alerts int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "groups:\n  - name: slo\n    rules:\n      - record: job:errors:ratio\n        expr: sum by (job) (rate(errors[%s])) / sum by (job) (rate(requests[%s]))\n", rng, rng)
	for i := 0; i < alerts; i++ {
		fmt.Fprintf(&b, "      - alert: Burn%d\n        expr: job:errors:ratio{job=\"svc%d\"} > 0.01\n", i, i)
	}
	return b.String()
}

func prepareRecorded(t *testing.T, before, after string) (*prepared, string, int) {
	t.Helper()
	calls := 0
	recordedHook = func() { calls++ }
	t.Cleanup(func() { recordedHook = nil })
	s := &Server{cfg: Config{Loc: time.UTC, Step: time.Minute}}
	p, why := s.prepare(context.Background(), backtestRequest{
		Before: []backtestFile{{Path: "a.yaml", Content: before}},
		After:  []backtestFile{{Path: "a.yaml", Content: after}}}, Trust{Days: 30}, inEffectReads{})
	return p, why, calls
}

// Rules alike in both sets, written for a recording rule that differs,
// count toward the 50 a backtest replays no more than the room left past
// the rules Split gave: those past it are left as they were, said why, the
// rest written, and the backtest goes on.
func TestPrepareRecordingPastTheCap(t *testing.T) {
	p, why, calls := prepareRecorded(t, recordedFile("5m", 51), recordedFile("10m", 51))
	if why != "" {
		t.Fatalf("refused: %s", why)
	}
	if calls != 1 && calls != 2 {
		t.Errorf("Recorded asked %d times", calls)
	}
	var past []string
	written := 0
	for _, r := range p.reads {
		switch r.Why {
		case "":
			written++
		case recordingPastCap:
			past = append(past, r.Rule)
		default:
			t.Errorf("%s: %s", r.Rule, r.Why)
		}
	}
	// By name: Burn9 sorts last.
	if written != 50 || len(past) != 1 || past[0] != "Burn9" || len(p.gone) != 50 || len(p.came) != 50 || len(p.same) != 1 {
		t.Errorf("written %d, past %v, gone %d, came %d, same %d", written, past, len(p.gone), len(p.came), len(p.same))
	}
	if recordingPastCap != "past the 50 rules a backtest through lapilli serve replays" {
		t.Errorf("the Why is %q", recordingPastCap)
	}
}

// Fifty alike rules fit: none is left out.
func TestPrepareRecordingAtTheCap(t *testing.T) {
	p, why, _ := prepareRecorded(t, recordedFile("5m", 50), recordedFile("10m", 50))
	if why != "" {
		t.Fatalf("refused: %s", why)
	}
	for _, r := range p.reads {
		if r.Why != "" {
			t.Errorf("%s left out: %s", r.Rule, r.Why)
		}
	}
}

// Rules whose written query is past the bounds are all left as they were
// in one more writing, not one at a time.
func TestPrepareRecordingRefusedAtOnce(t *testing.T) {
	p, why, calls := prepareRecorded(t, recordedFile("400d", 30), recordedFile("5m", 30))
	if why != "" {
		t.Fatalf("refused: %s", why)
	}
	if calls != 2 {
		t.Errorf("Recorded asked %d times, want 2", calls)
	}
	n := 0
	for _, r := range p.reads {
		if r.Why == recordingRefused {
			n++
		}
	}
	if n != 30 {
		t.Errorf("%d rules left as they were, want 30", n)
	}
}

// Nothing is written once the request is cancelled.
func TestPrepareRecordingCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := &Server{cfg: Config{Loc: time.UTC, Step: time.Minute}}
	p, why := s.prepare(ctx, backtestRequest{
		Before: []backtestFile{{Path: "a.yaml", Content: recordedFile("5m", 3)}},
		After:  []backtestFile{{Path: "a.yaml", Content: recordedFile("10m", 3)}}}, Trust{Days: 30}, inEffectReads{})
	if p != nil || why == "" {
		t.Errorf("prepared %v, %q", p, why)
	}
}

// The recording rules of a file sent as a Loki ruler's are LogQL: an alert
// that reads one is left as it was, with the Why for LogQL.
func TestPrepareRecordingLoki(t *testing.T) {
	lokiB := "groups:\n  - name: l\n    rules:\n      - record: app:errors:rate5m\n        expr: sum(rate({app=\"x\"} |= \"error\" [5m]))\n"
	lokiA := strings.Replace(lokiB, "5m]", "10m]", 1)
	prom := "groups:\n  - name: p\n    rules:\n      - alert: AppErrors\n        expr: app:errors:rate5m > 1\n"
	s := &Server{cfg: Config{Loc: time.UTC, Step: time.Minute, Loki: "http://loki.example:3100"}}
	p, why := s.prepare(context.Background(), backtestRequest{
		Before: []backtestFile{{Path: "loki.yaml", Content: lokiB, Loki: true}, {Path: "p.yaml", Content: prom}},
		After:  []backtestFile{{Path: "loki.yaml", Content: lokiA, Loki: true}, {Path: "p.yaml", Content: prom}},
	}, Trust{Days: 30}, inEffectReads{loki: true})
	if why != "" {
		t.Fatal(why)
	}
	if len(p.reads) != 1 || p.reads[0].Rule != "AppErrors" || !strings.Contains(p.reads[0].Why, "LogQL") || len(p.gone) != 0 || len(p.came) != 0 {
		t.Errorf("reads %+v, gone %d, came %d", p.reads, len(p.gone), len(p.came))
	}
}

// manyRecorded is a file with n recording rules, and a alert rules that
// read a selector with no name: what makes each read any of them.
func manyRecorded(n, a int, expr string) string {
	var b strings.Builder
	b.WriteString("groups:\n  - name: g\n    rules:\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "      - record: r%d\n        expr: %s\n", i, expr)
	}
	for i := 0; i < a; i++ {
		fmt.Fprintf(&b, "      - alert: A%d\n        expr: sum({a=\"b\"}) > 0\n", i)
	}
	return b.String()
}

// A request with more recording rules on a side than a repository has, or
// more alert rules reading the ones that differ than are replayed, is
// refused with what the bound is, not worked out.
func TestPrepareRecordingBounds(t *testing.T) {
	_, why, calls := prepareRecorded(t, manyRecorded(0, 50, "up"), manyRecorded(backtestRecording+1, 50, "up"))
	if !strings.Contains(why, "recording rules at most") || calls != 0 {
		t.Errorf("recording rules past the bound: %q, Recorded asked %d times", why, calls)
	}
	_, why, _ = prepareRecorded(t, manyRecorded(0, backtestReads+1, "up"), manyRecorded(5, backtestReads+1, "up"))
	if !strings.Contains(why, "read a recording rule that differs") {
		t.Errorf("reads past the bound: %q", why)
	}
	// A repository's own, a few hundred, is taken.
	p, why, _ := prepareRecorded(t, manyRecorded(0, 100, "up"), manyRecorded(400, 100, "up"))
	if why != "" || len(p.reads) != 100 {
		t.Errorf("refused %q, or %d reads", why, len(p.reads))
	}
}

// What a request's recording rules and the alert rules reading them cost
// grows with how many there are, not faster: twice as many allocate about
// twice as much, not four or eight times.
func TestPrepareRecordingCostGrowsWithIt(t *testing.T) {
	alloc := func(n int) uint64 {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		if _, why, _ := prepareRecorded(t, manyRecorded(0, n, "up"), manyRecorded(n, n, "up")); why != "" {
			t.Fatalf("%d of each refused: %s", n, why)
		}
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}
	one, two := alloc(2000), alloc(4000)
	t.Logf("2000 of each: %d MiB, 4000: %d MiB", one>>20, two>>20)
	if two > 3*one {
		t.Errorf("twice as many allocated %.1f times as much", float64(two)/float64(one))
	}
}
