package replay

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/nrql"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

var nr0 = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// madeNewRelic answers one signal whose value is 10 from breach[0] to
// breach[1] minutes past nr0 and 1 otherwise, up to until.
type madeNewRelic struct {
	breach [2]int
	kept   time.Time
	err    error
	// chunk is how many windows are given at a time, 0 for 360.
	chunk int
	mu    sync.Mutex
	asked []string
}

func (m *madeNewRelic) Windows(_ context.Context, c *nrql.Condition, since, until time.Time, each func(NRQLAnswer) error) error {
	m.mu.Lock()
	m.asked = append(m.asked, fmt.Sprintf("%g..%g", since.Sub(nr0).Minutes(), until.Sub(nr0).Minutes()))
	m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	size := m.chunk
	if size == 0 {
		size = 360
	}
	// One buffer for every chunk, spoilt once each has returned: a replay
	// that held on to a chunk's windows would read nonsense.
	buf := make([]nrql.Window, 0, size)
	give := func() error {
		err := each(NRQLAnswer{Signals: []NRQLSignal{{Key: "a", Labels: map[string]string{"host": "a"}, Windows: buf}}, Kept: m.kept})
		for i := range buf {
			buf[i] = nrql.Window{Start: -1, Value: 1e9}
		}
		buf = buf[:0]
		return err
	}
	for at := since; at.Before(until); at = at.Add(c.Window) {
		if at.Before(m.kept) {
			continue
		}
		i := int(at.Sub(nr0).Minutes())
		v := 1.0
		if i >= m.breach[0] && i < m.breach[1] {
			v = 10
		}
		if buf = append(buf, nrql.Window{Start: at.Unix(), Value: v}); len(buf) == size {
			if err := give(); err != nil {
				return err
			}
		}
	}
	return give()
}

func nrRule(t *testing.T, priority, digest string, threshold float64) rules.Rule {
	q, err := nrql.Parse("SELECT count(*) FROM Transaction FACET host")
	if err != nil {
		t.Fatal(err)
	}
	return rules.Rule{Name: "errors", Group: "900", Cloud: rules.CloudNewRelic, Digest: digest, Labels: map[string]string{"severity": priority},
		For: 5 * time.Minute, Interval: time.Minute,
		NRQL: &nrql.Condition{ID: "1", Priority: priority, Query: q, Window: time.Minute, Method: nrql.EventFlow, Fill: nrql.FillNone,
			Term: &nrql.Term{Operator: "ABOVE", Threshold: threshold, Duration: 5 * time.Minute}}}
}

func nrSpans(fs []firing.Firing) string {
	var out []string
	for _, f := range fs {
		end := ""
		if !f.End.IsZero() {
			end = fmt.Sprintf("%g", f.End.Sub(nr0).Minutes())
		}
		out = append(out, fmt.Sprintf("%s/%s:%g-%s", f.Labels["severity"], f.Labels["host"], f.Start.Sub(nr0).Minutes(), end))
	}
	return strings.Join(out, " ")
}

func TestRunNewRelic(t *testing.T) {
	m := &madeNewRelic{breach: [2]int{-10, 10}}
	ctx := WithNewRelic(context.Background(), m)
	rs := []rules.Rule{nrRule(t, "critical", "d", 5), nrRule(t, "warning", "d", 2)}
	// Open before the period: it starts with the period. The two terms
	// share one read.
	ran, fs := Run(ctx, nil, []Version{{Rules: rs}}, nr0, nr0.Add(time.Hour), time.Minute, 4)
	if got, want := nrSpans(fs), "critical/a:0-10 warning/a:0-10"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	if len(ran) != 2 || ran[0].Unsupported != "" || len(m.asked) != 1 || m.asked[0] != "-121..60" {
		t.Errorf("%+v asked %v", ran, m.asked)
	}
	// A changed definition ends what it had open at the change, and counts
	// afresh from there; an unchanged one carries over.
	m.breach, m.asked = [2]int{0, 100}, nil
	changed := nrRule(t, "critical", "e", 6)
	versions := []Version{{Rules: rs[:1]}, {From: nr0.Add(20 * time.Minute), Rules: rs[:1]}, {From: nr0.Add(30 * time.Minute), Rules: []rules.Rule{changed}}}
	_, fs = Run(ctx, nil, versions, nr0, nr0.Add(time.Hour), time.Minute, 4)
	if got, want := nrSpans(fs), "critical/a:5-30 critical/a:35-"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	// Taken away: resolved then.
	_, fs = Run(ctx, nil, []Version{{Rules: rs[:1]}, {From: nr0.Add(30 * time.Minute)}}, nr0, nr0.Add(time.Hour), time.Minute, 4)
	if got, want := nrSpans(fs), "critical/a:5-30"; got != want {
		t.Errorf("removed: %s, want %s", got, want)
	}
	// A day New Relic no longer keeps is said.
	m.breach, m.kept = [2]int{40, 50}, nr0.Add(30*time.Minute)
	ran, fs = Run(ctx, nil, []Version{{Rules: rs[:1]}}, nr0, nr0.Add(time.Hour), time.Minute, 4)
	if ran[0].KeptFrom != "2026-12-01" || !slices.Contains(ran[0].Unseen(), "retention:2026-12-01") || nrSpans(fs) != "critical/a:45-50" {
		t.Errorf("kept: %+v %v %s", ran[0].KeptFrom, ran[0].Unseen(), nrSpans(fs))
	}
}

func TestRunNewRelicFails(t *testing.T) {
	rs := []rules.Rule{nrRule(t, "critical", "d", 5)}
	for _, c := range []struct {
		ctx  context.Context
		says string
	}{
		{context.Background(), "no New Relic to ask"},
		{WithNewRelic(context.Background(), &madeNewRelic{err: &prom.APIError{Status: 400, Msg: "bad NRQL"}}), rules.QueryFailed},
		{WithNewRelic(context.Background(), &madeNewRelic{err: errors.New("unreachable")}), rules.HistoryUnread},
	} {
		ran, fs := Run(c.ctx, nil, []Version{{Rules: rs}}, nr0, nr0.Add(time.Hour), time.Minute, 4)
		if len(fs) != 0 || !strings.Contains(ran[0].Unsupported, c.says) {
			t.Errorf("%q, want %q", ran[0].Unsupported, c.says)
		}
	}
	if p := Plan(nil, []Version{{Rules: rs}}, nr0, nr0.Add(time.Hour), time.Minute); p.Requests != 0 {
		t.Errorf("planned %+v", p)
	}
}

// A condition renamed, or moved to another policy, is the same condition by
// its ID: what it had open stays open, under its name now.
func TestRunNewRelicRenamed(t *testing.T) {
	ctx := WithNewRelic(context.Background(), &madeNewRelic{breach: [2]int{0, 40}})
	before := nrRule(t, "critical", "d", 5)
	after := nrRule(t, "critical", "d", 5)
	after.Name, after.Group = "errors [policy 901]", "901"
	ran, fs := Run(ctx, nil, []Version{{Rules: []rules.Rule{before}}, {From: nr0.Add(20 * time.Minute), Rules: []rules.Rule{after}}},
		nr0, nr0.Add(time.Hour), time.Minute, 4)
	if got, want := nrSpans(fs), "critical/a:5-40"; got != want || len(ran) != 1 || ran[0].Name != after.Name || fs[0].Rule != after.Name {
		t.Errorf("%s, want %s; %+v", got, want, ran)
	}
}

// The history is taken a chunk at a time and no chunk is kept: what a
// replay holds of a signal is where its evaluation stands, whatever the
// period, and the incidents are those of the whole.
func TestRunNewRelicByChunks(t *testing.T) {
	rs := []rules.Rule{nrRule(t, "critical", "d", 5), nrRule(t, "warning", "d", 2)}
	for _, chunk := range []int{1, 3, 7, 10000} {
		m := &madeNewRelic{breach: [2]int{-10, 10}, chunk: chunk}
		_, fs := Run(WithNewRelic(context.Background(), m), nil, []Version{{Rules: rs}}, nr0, nr0.Add(48*time.Hour), time.Minute, 4)
		if got, want := nrSpans(fs), "critical/a:0-10 warning/a:0-10"; got != want || len(m.asked) != 1 {
			t.Errorf("chunks of %d: %s, want %s (asked %v)", chunk, got, want, m.asked)
		}
	}
}
