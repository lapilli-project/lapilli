package serve

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/prom"
)

// sparse is a history of an hourly series the signal reads through a 26 hour
// window: count() never sees it (its sample is further back than the
// lookback), the window's asking does from the time its data begins; fail
// of its askings fail with err first.
type sparse struct {
	*history
	begin time.Time
	mu    sync.Mutex
	fail  int
	err   error
	asked []string
}

func (h *sparse) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	if strings.HasPrefix(expr, "count(") {
		h.mu.Lock()
		h.asked = append(h.asked, expr)
		h.mu.Unlock()
	}
	switch expr {
	case "count(impact)":
		return nil, nil
	case "count(last_over_time(impact[26h]))":
		h.mu.Lock()
		failing := h.fail > 0
		if failing {
			h.fail--
		}
		h.mu.Unlock()
		if failing {
			return nil, h.err
		}
		var s prom.Series
		for t := start; !t.After(end); t = t.Add(step) {
			if !t.Before(h.begin) {
				s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
			}
		}
		if len(s.Samples) == 0 {
			return nil, nil
		}
		return []prom.Series{s}, nil
	}
	return h.history.QueryRange(ctx, expr, start, end, step)
}

func (h *sparse) windowAskings() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, a := range h.asked {
		if strings.HasPrefix(a, "count(last_over_time(") {
			n++
		}
	}
	return n
}

func sparseServer(t *testing.T, h *sparse) *Server {
	t.Helper()
	s, _ := serverWith(t, h, func(c *Config) { c.Impact = "max_over_time(impact[26h]) > 0" })
	return s
}

func sparseSelector(t *testing.T, s *Server) ledger.SelectorData {
	t.Helper()
	k, err := s.l.SignalKept(context.Background(), "")
	if err != nil || k.Data == nil || len(k.Data.Selectors) == 0 {
		t.Fatalf("%v %+v", err, k)
	}
	return k.Data.Selectors[0]
}

// A sparse series read through a window has its data found where it begins,
// and a failure of the asking that isn't the server's refusal of so much
// (a 503 after the retries) is a failed look, asked again in the next round
// from where it was, not the selector having no data for good.
func TestImpactSparseTransientFailure(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	for name, c := range map[string]struct {
		fail int
		err  error
	}{"no failure": {0, nil}, "one 503": {1, &prom.APIError{Status: 503, Msg: "upstream connect error"}}} {
		h := &sparse{history: &history{}, begin: now.Add(-60 * time.Hour), fail: c.fail, err: c.err}
		s := sparseServer(t, h)
		raw := ""
		if err := s.look(ctx, &raw); err != nil {
			t.Fatal(err)
		}
		s.jobs(ctx, true)
		for k := 1; k <= 2; k++ {
			runDue(s, k)
			s.jobs(ctx, true)
		}
		x := sparseSelector(t, s)
		if x.First.IsZero() || x.First.Before(h.begin) || x.First.Sub(h.begin) > time.Hour {
			t.Errorf("%s: data begins %s, found at %s (asked %q)", name, h.begin, x.First, h.asked)
		}
	}
}

// A selector the signal reads at an instant is asked once: no second
// request each round for what it can't see.
func TestImpactInstantReadNotAskedTwice(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	h := &sparse{history: &history{}, begin: now.Add(-60 * time.Hour)}
	s, _ := serverWith(t, h, nil) // Impact: "impact"
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, true)
	runDue(s, 1)
	s.jobs(ctx, true)
	if n := h.windowAskings(); n != 0 {
		t.Errorf("%d window askings of an instant read: %q", n, h.asked)
	}
}

// A ledger that kept a selector with none found, by a lapilli that didn't
// ask a sparse series by its last sample in a window, looks for it once more
// from where the data begins, and finds it: without the signal being read
// again.
func TestImpactSparseKeptBeforeIsLookedForAgain(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	h := &sparse{history: &history{}, begin: now.Add(-60 * time.Hour)}
	s := sparseServer(t, h)
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, true)
	runDue(s, 1)
	s.jobs(ctx, true)
	k, err := s.l.SignalKept(ctx, "")
	if err != nil || k.Data == nil {
		t.Fatalf("%v %+v", err, k)
	}
	// As the earlier lapilli left it: none found, looked for to the
	// cursor, not windowed.
	d := *k.Data
	d.Selectors = []ledger.SelectorData{{Sel: "impact", To: d.CheckedTo}}
	if err := s.l.SetSignalData(ctx, "", d); err != nil {
		t.Fatal(err)
	}
	runDue(s, 2)
	s.jobs(ctx, true)
	x := sparseSelector(t, s)
	if x.First.IsZero() || x.First.Before(h.begin) || x.First.Sub(h.begin) > time.Hour || !x.Windowed {
		t.Errorf("data begins %s, found at %s, windowed %v", h.begin, x.First, x.Windowed)
	}
	// Asked from where it was kept to, not from the start, from then on.
	before := h.windowAskings()
	runDue(s, 3)
	s.jobs(ctx, true)
	if n := h.windowAskings(); n != before {
		t.Errorf("a selector found was asked again: %d, was %d", n, before)
	}
}

// A sparse series that begins after serve's first look, between two rounds
// (each looks at the hour since the last), is found in its first hour.
func TestImpactSparseBeginsBetweenRounds(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	h := &sparse{history: &history{}, begin: now.Add(3*time.Hour + 12*time.Minute)}
	s := sparseServer(t, h)
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, true)
	if x := sparseSelector(t, s); !x.First.IsZero() {
		t.Fatalf("found before it begins: %+v", x)
	}
	for k := 1; k <= 8; k++ {
		runDue(s, k)
		s.jobs(ctx, true)
	}
	x := sparseSelector(t, s)
	if x.First.IsZero() || x.First.Before(h.begin) || x.First.Sub(h.begin) > time.Hour {
		t.Errorf("data begins %s, found at %s (asked %d windows)", h.begin, x.First, h.windowAskings())
	}
}

// The ledger's mark of how a selector was looked for isn't in the API.
func TestSettingsAPIHasNoWindowedMark(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	h := &sparse{history: &history{}, begin: now.Add(-60 * time.Hour)}
	s := sparseServer(t, h)
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, true)
	runDue(s, 1)
	s.jobs(ctx, true)
	if x := sparseSelector(t, s); !x.Windowed {
		t.Fatalf("the ledger doesn't have the mark: %+v", x)
	}
	code, body, _ := get(t, s.Handler(), "/api/v1/settings")
	if code != 200 || !strings.Contains(body, `"selectors"`) || strings.Contains(body, "windowed") {
		t.Errorf("%d: %s", code, body)
	}
}
