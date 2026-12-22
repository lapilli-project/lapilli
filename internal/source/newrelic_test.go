package source

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/alarmtest"
	"lapilli.dev/internal/nrql"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
)

const nrTestKey = "NRAK-TESTKEY0123456789"

var nrSince = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// nrClient is a client of a stand-in NerdGraph, its clock at the end of
// 2026-12-02, its waits recorded rather than waited.
func nrClient(t *testing.T, s *alarmtest.NewRelic) (*NerdGraph, *alarmtest.Transport, *[]time.Duration) {
	t.Helper()
	s.Key, s.Account = nrTestKey, 42
	file := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(file, []byte(nrTestKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := NewNerdGraph("https://api.newrelic.com/graphql?account=42", file, "lapilli-test")
	if err != nil {
		t.Fatal(err)
	}
	tr := &alarmtest.Transport{H: s}
	var waits []time.Duration
	n.Transport, n.PerMinute = tr, 1<<30
	n.Now = func() time.Time { return nrSince.Add(48 * time.Hour) }
	n.Sleep = func(_ context.Context, d time.Duration) error {
		if d >= time.Second {
			waits = append(waits, d)
		}
		return nil
	}
	return n, tr, &waits
}

func nrCond(t *testing.T, query string) *nrql.Condition {
	t.Helper()
	q, err := nrql.Parse(query)
	if err != nil {
		t.Fatal(err)
	}
	return &nrql.Condition{ID: "1", Query: q, Window: time.Minute}
}

// madeHosts are two hosts, "a" at 10 from 01:00 to 01:10 and 1 otherwise,
// "b" with no events at all but at 00:00.
func madeHosts() map[string][]alarmtest.NewRelicSignal {
	return map[string][]alarmtest.NewRelicSignal{"Transaction": {
		{Facet: "a", At: func(at time.Time) (any, int) {
			if !at.Before(nrSince.Add(time.Hour)) && at.Before(nrSince.Add(70*time.Minute)) {
				return 10, 3
			}
			return 1, 3
		}},
		{Facet: "b", At: func(at time.Time) (any, int) {
			if at.Equal(nrSince) {
				return 2, 1
			}
			return 0, 0
		}},
	}}
}

func TestNerdGraphWindows(t *testing.T) {
	for _, raw := range []bool{false, true} {
		s := &alarmtest.NewRelic{Data: madeHosts(), Raw: raw}
		n, _, _ := nrClient(t, s)
		a, err := nrWindows(n, nrCond(t, "SELECT average(duration) FROM Transaction FACET host"), nrSince.Add(30*time.Second), nrSince.Add(25*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if len(a.Signals) != 2 || a.Signals[0].Labels["host"] != "a" || len(a.Signals[0].Windows) != 1500 || len(a.Signals[1].Windows) != 1 ||
			a.Signals[0].Windows[60] != (nrql.Window{Start: nrSince.Add(time.Hour).Unix(), Value: 10}) || !a.Kept.IsZero() || a.FacetsCut {
			t.Fatalf("raw %t: %d signals, %+v", raw, len(a.Signals), a.Signals[0].Windows[:1])
		}
		asked, _ := s.Asked()
		// One for where the data begins, five chunks of 360 windows (the
		// first again for its raw response).
		want := 6
		if raw {
			want = 11
		}
		if len(asked) != want {
			t.Errorf("raw %t: %d asked, want %d: %q", raw, len(asked), want, asked)
		}
		if !strings.HasPrefix(asked[1], "SELECT average(duration) AS 'lapilli_value', count(*) AS 'lapilli_points' FROM Transaction FACET host SINCE 1796083200000 UNTIL 1796104800000 TIMESERIES 1 minute LIMIT MAX") {
			t.Errorf("asked %s", asked[1])
		}
	}
}

func TestNerdGraphBounds(t *testing.T) {
	c := nrCond(t, "SELECT average(duration) FROM Transaction FACET host")
	ask := func(s *alarmtest.NewRelic, change func(*NerdGraph)) (replay.NRQLAnswer, []time.Duration, error) {
		n, _, waits := nrClient(t, s)
		if change != nil {
			change(n)
		}
		a, err := nrWindows(n, c, nrSince, nrSince.Add(6*time.Hour))
		return a, *waits, err
	}
	// 429 is waited out, as Retry-After says, else doubling.
	a, waits, err := ask(&alarmtest.NewRelic{Data: madeHosts(), Refuse429: 2}, nil)
	if err != nil || len(a.Signals) != 2 || !slices.Equal(waits, []time.Duration{5 * time.Second, 10 * time.Second}) {
		t.Errorf("429: %v %v", err, waits)
	}
	_, waits, err = ask(&alarmtest.NewRelic{Data: madeHosts(), Refuse429: 1, RetryAfter: "600"}, nil)
	if err != nil || !slices.Equal(waits, []time.Duration{120 * time.Second}) {
		t.Errorf("Retry-After: %v %v", err, waits)
	}
	if _, waits, err = ask(&alarmtest.NewRelic{Data: madeHosts(), Refuse429: 100}, nil); err == nil || len(waits) != 5 || !strings.Contains(err.Error(), "429") {
		t.Errorf("429 for ever: %v %v", err, waits)
	}
	// An answer too large is asked in halves; still too large, refused.
	s := &alarmtest.NewRelic{Data: madeHosts(), TooLarge: 100}
	if a, _, err = ask(s, nil); err != nil || len(a.Signals[0].Windows) != 360 {
		t.Errorf("halves: %v", err)
	}
	var refused *replay.QueryRefused
	if _, _, err = ask(&alarmtest.NewRelic{Data: madeHosts(), TooLarge: 10}, nil); !errors.As(err, &refused) || !strings.Contains(err.Error(), "over 16 MiB") {
		t.Errorf("too large: %v", err)
	}
	if _, _, err = ask(&alarmtest.NewRelic{Data: madeHosts()}, func(n *NerdGraph) { n.MaxSamples = 100 }); !errors.As(err, &refused) {
		t.Errorf("max samples: %v", err)
	}
	if _, _, err = ask(&alarmtest.NewRelic{Data: madeHosts(), Error: "NRQL says\x1b[2J no"}, nil); err == nil || !strings.Contains(err.Error(), "New Relic says: NRQL says[2J no") {
		t.Errorf("errors: %q", err)
	}
	if _, _, err = ask(&alarmtest.NewRelic{Data: map[string][]alarmtest.NewRelicSignal{"Transaction": {{Facet: []any{"a", "b"}, At: madeHosts()["Transaction"][0].At}}}}, nil); err == nil {
		t.Error("a facet of another shape")
	}
	if _, _, err = ask(&alarmtest.NewRelic{Data: map[string][]alarmtest.NewRelicSignal{"Transaction": {{Facet: "a", At: func(time.Time) (any, int) { return "high", 1 }}}}}, nil); err == nil {
		t.Error("a value that isn't a number")
	}
}

// The key is sent to New Relic's hosts alone, and is never said.
func TestNerdGraphKey(t *testing.T) {
	for _, u := range []string{
		"http://api.newrelic.com/graphql?account=42",
		"https://api.newrelic.com.example.com/graphql?account=42",
		"https://example.com/graphql?account=42",
		"https://api.newrelic.com:443/graphql?account=42",
		"https://user@api.newrelic.com/graphql?account=42",
		"https://api.newrelic.com/graphql",
		"https://api.newrelic.com/graphql?account=042",
		"https://api.newrelic.com/graphql?account=42&x=1",
		"https://api.newrelic.com/graphql?account=42#x",
		"https://api.newrelic.com/graphql/x?account=42",
		"https://api.newrelic.com/graphql?account=99999999999999999999",
	} {
		if _, err := NewRelicAccount(u); err == nil {
			t.Errorf("%s taken", u)
		}
	}
	for _, h := range NewRelicHosts {
		if a, err := NewRelicAccount("https://" + h + "/graphql?account=42"); err != nil || a != 42 {
			t.Errorf("%s: %v", h, err)
		}
	}
	dir := t.TempDir()
	for _, content := range []string{"", "two\nlines", "with space", "secret\"quote"} {
		file := filepath.Join(dir, "k")
		os.WriteFile(file, []byte(content), 0o600)
		_, err := NewNerdGraph("https://api.newrelic.com/graphql?account=42", file, "x")
		if err == nil || content != "" && strings.Contains(err.Error(), content) {
			t.Errorf("%q: %v", content, err)
		}
	}
	// A key the server refuses, and echoes, isn't said.
	s := &alarmtest.NewRelic{}
	n, tr, _ := nrClient(t, s)
	s.Key = "other"
	_, err := n.Conditions(context.Background())
	if err == nil || strings.Contains(err.Error(), nrTestKey) || !strings.Contains(err.Error(), "401") {
		t.Errorf("%v", err)
	}
	// A redirect isn't followed.
	s.Key, s.Redirect = nrTestKey, "https://example.com/graphql?account=42"
	if _, err := n.Conditions(context.Background()); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Errorf("%v", err)
	}
	if tr.Hosts["example.com"] != 0 {
		t.Errorf("hosts %v", tr.Hosts)
	}
	// Only queries are sent.
	for _, d := range NerdGraphDocuments {
		if strings.Contains(d, "mutation") || !strings.HasPrefix(d, "query(") {
			t.Errorf("not a query: %.40s", d)
		}
	}
}

// Every condition of every page is read, two of one name told apart, and
// their documents read again as the same rules.
func TestAlarmsNewRelic(t *testing.T) {
	cond := func(id, policy string) map[string]any {
		return map[string]any{"id": id, "name": "errors", "type": "STATIC", "enabled": true, "policyId": policy,
			"nrql":   map[string]any{"query": "SELECT count(*) FROM Transaction"},
			"signal": map[string]any{"aggregationWindow": 60},
			"terms":  []any{map[string]any{"priority": "CRITICAL", "operator": "ABOVE", "threshold": 1, "thresholdDuration": 60, "thresholdOccurrences": "ALL"}}}
	}
	s := &alarmtest.NewRelic{Conditions: []map[string]any{cond("1", "9"), cond("2", "8"), cond("x y", "7")}, PageSize: 1}
	n, _, _ := nrClient(t, s)
	a, err := NewAlarms("nr", n.URL, "x")
	if err != nil || a.Kind != AlarmsNewRelic || a.URL != n.URL {
		t.Fatalf("%v %+v", err, a)
	}
	var warned []string
	a.NerdGraph, a.Warn = n, func(m string) { warned = append(warned, m) }
	rs, docs, err := a.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range rs {
		names = append(names, r.Name+" "+r.Source+" "+r.Namespace+" "+r.Unsupported)
	}
	if want := []string{"errors [policy 9] 1 nr ", "errors [policy 8] 2 nr "}; !slices.Equal(names, want) || len(docs) != 2 || len(warned) != 1 {
		t.Errorf("%q %d %q", names, len(docs), warned)
	}
	again, err := rules.FromDocsContext(rules.WithNewRelic(context.Background(), 42), docs)
	if err != nil || len(again) != 2 || again[0].Digest != rs[0].Digest {
		t.Errorf("%v %+v", err, again)
	}
}

// A type's first event is taken for the edge of what New Relic keeps only
// on the day a documented retention predicts: a type first written later (a
// custom event a release added) has lost nothing.
func TestNerdGraphRetention(t *testing.T) {
	first := nrSince.Add(48*time.Hour + time.Hour)
	for name, c := range map[string]struct {
		typ  string
		now  time.Duration // after first's day
		kept bool
	}{
		"a new custom type":           {"ReleaseEvent", 5 * 24 * time.Hour, false},
		"a custom type at 30 days":    {"ReleaseEvent", 30 * 24 * time.Hour, true},
		"and a day short of them":     {"ReleaseEvent", 29 * 24 * time.Hour, true},
		"a custom type at 120":        {"ReleaseEvent", 120 * 24 * time.Hour, true},
		"Transaction at 8":            {"Transaction", 8 * 24 * time.Hour, true},
		"Transaction, new in the app": {"Transaction", 4 * 24 * time.Hour, false},
		"Transaction at 30":           {"Transaction", 30 * 24 * time.Hour, false},
		"Log at 30":                   {"Log", 30 * 24 * time.Hour, true},
		"synthetics at 395":           {"SyntheticCheck", 395 * 24 * time.Hour, true},
		"an integration at 30":        {"K8sPodSample", 30 * 24 * time.Hour, false},
	} {
		s := &alarmtest.NewRelic{Data: map[string][]alarmtest.NewRelicSignal{c.typ: {{At: func(at time.Time) (any, int) {
			if at.Before(first) {
				return 0, 0
			}
			return 1, 1
		}}}}, First: map[string]time.Time{c.typ: first}}
		n, _, _ := nrClient(t, s)
		day := first.Truncate(24 * time.Hour)
		n.Now = func() time.Time { return day.Add(c.now + 12*time.Hour) }
		a, err := nrWindows(n, nrCond(t, "SELECT count(*) FROM "+c.typ), nrSince, nrSince.Add(72*time.Hour))
		want := time.Time{}
		if c.kept {
			want = day
		}
		if err != nil || !a.Kept.Equal(want) {
			t.Errorf("%s: kept %s (%v), want %s", name, a.Kept, err, want)
		}
	}
}

// Facet values of different JSON types are different signals, and a signal
// with a window twice isn't read.
func TestNerdGraphFacetValues(t *testing.T) {
	at := madeHosts()["Transaction"][0].At
	ask := func(facets ...any) (replay.NRQLAnswer, error) {
		var sigs []alarmtest.NewRelicSignal
		for _, f := range facets {
			sigs = append(sigs, alarmtest.NewRelicSignal{Facet: f, At: at})
		}
		n, _, _ := nrClient(t, &alarmtest.NewRelic{Data: map[string][]alarmtest.NewRelicSignal{"Transaction": sigs}})
		return nrWindows(n, nrCond(t, "SELECT average(duration) FROM Transaction FACET host"), nrSince, nrSince.Add(time.Hour))
	}
	for _, pair := range [][]any{{nil, ""}, {1, "1"}, {true, "true"}} {
		a, err := ask(pair...)
		if err != nil || len(a.Signals) != 2 || len(a.Signals[0].Windows) != 60 || len(a.Signals[1].Windows) != 60 {
			t.Errorf("%v: %d signals, %v", pair, len(a.Signals), err)
		} else if maps.Equal(a.Signals[0].Labels, a.Signals[1].Labels) {
			t.Errorf("%v: one set of labels for both, %v", pair, a.Signals[0].Labels)
		}
	}
	// A value that isn't a string keeps the value it matches incidents by,
	// and says its type beside it; a string says nothing more.
	for _, c := range []struct {
		facet any
		want  map[string]string
	}{
		{500, map[string]string{"host": "500", "host.nrql_type": "number"}},
		{false, map[string]string{"host": "false", "host.nrql_type": "boolean"}},
		{nil, map[string]string{"host.nrql_type": "null"}},
		{"500", map[string]string{"host": "500"}},
		{"", map[string]string{}},
	} {
		if a, err := ask(c.facet); err != nil || len(a.Signals) != 1 || !maps.Equal(a.Signals[0].Labels, c.want) {
			t.Errorf("%v: %v %v", c.facet, a.Signals, err)
		}
	}
	// A signal is told by a hash, whatever its values' length: they are
	// held once, in its labels.
	if a, err := ask(strings.Repeat("u", 100_000)); err != nil || len(a.Signals) != 1 || len(a.Signals[0].Key) != 32 {
		t.Errorf("a long value: %v", err)
	}
	if _, err := ask("a", "a"); err == nil || !strings.Contains(err.Error(), "twice") {
		t.Errorf("a window twice: %v", err)
	}
}

// nrWindows gathers the chunks Windows gives into one answer.
func nrWindows(n *NerdGraph, c *nrql.Condition, since, until time.Time) (replay.NRQLAnswer, error) {
	var out replay.NRQLAnswer
	at := map[string]int{}
	err := n.Windows(context.Background(), c, since, until, func(a replay.NRQLAnswer) error {
		out.Kept, out.FacetsCut = a.Kept, out.FacetsCut || a.FacetsCut
		for _, s := range a.Signals {
			i, ok := at[s.Key]
			if !ok {
				i, at[s.Key] = len(out.Signals), len(out.Signals)
				out.Signals = append(out.Signals, replay.NRQLSignal{Key: s.Key, Labels: s.Labels})
			}
			out.Signals[i].Windows = append(out.Signals[i].Windows, s.Windows...)
		}
		return nil
	})
	if err != nil {
		return replay.NRQLAnswer{}, err
	}
	slices.SortFunc(out.Signals, func(a, b replay.NRQLSignal) int { return strings.Compare(fmt.Sprint(a.Labels), fmt.Sprint(b.Labels)) })
	return out, nil
}

// Three days are given a chunk of 360 windows at a time, so no more than
// that a signal is held, whatever the period.
func TestNerdGraphGivesChunks(t *testing.T) {
	at := madeHosts()["Transaction"][0].At
	n, _, _ := nrClient(t, &alarmtest.NewRelic{Data: map[string][]alarmtest.NewRelicSignal{"Transaction": {{Facet: "a", At: at}, {Facet: "b", At: at}}}})
	var chunks, most, all int
	err := n.Windows(context.Background(), nrCond(t, "SELECT average(duration) FROM Transaction FACET host"), nrSince, nrSince.Add(72*time.Hour),
		func(a replay.NRQLAnswer) error {
			held := 0
			for _, s := range a.Signals {
				held += len(s.Windows)
			}
			chunks, most, all = chunks+1, max(most, held), all+held
			return nil
		})
	if err != nil || chunks != 12 || most != 2*360 || all != 2*3*1440 {
		t.Errorf("%d chunks, %d windows at most, %d in all: %v", chunks, most, all, err)
	}
}

// An apdex is answered as an object, of its score and of the counts it is
// of, under the alias in results and on its own in NRDB's shape: a
// condition holds the score to its threshold, and so does the replay. Any
// other object of more than one number still fails it.
func TestNerdGraphApdex(t *testing.T) {
	apdex := func(time.Time) (any, int) {
		return map[string]any{"score": 0.5, "s": 1, "t": 2, "f": 1, "count": 4}, 4
	}
	for _, c := range []struct{ typ, query string }{
		{"Transaction", "SELECT apdex(duration, t: 0.5) FROM Transaction FACET host"},
		{"Metric", "SELECT apdex(lapilli.live, t: 0.5) FROM Metric FACET host"},
	} {
		srv := &alarmtest.NewRelic{Data: map[string][]alarmtest.NewRelicSignal{c.typ: {{Facet: "a", At: apdex}}}}
		n, _, _ := nrClient(t, srv)
		a, err := nrWindows(n, nrCond(t, c.query), nrSince, nrSince.Add(time.Hour))
		if err != nil || len(a.Signals) != 1 || len(a.Signals[0].Windows) != 60 {
			t.Fatalf("%s: %v %v", c.typ, a.Signals, err)
		}
		if asked, _ := srv.Asked(); c.typ == "Metric" && !slices.ContainsFunc(asked, func(q string) bool { return strings.HasSuffix(q, " RAW") }) {
			t.Fatalf("the metric's apdex wasn't asked in NRDB's shape: %q", asked)
		}
		for _, w := range a.Signals[0].Windows {
			if w.Value != 0.5 {
				t.Fatalf("%s: a window of %v, not the score", c.typ, w.Value)
			}
		}
	}
	two := func(time.Time) (any, int) { return map[string]any{"score": 0.5, "other": 1}, 4 }
	n, _, _ := nrClient(t, &alarmtest.NewRelic{Data: map[string][]alarmtest.NewRelicSignal{"Transaction": {{Facet: "a", At: two}}}})
	if _, err := nrWindows(n, nrCond(t, "SELECT apdex(duration, t: 0.5) FROM Transaction FACET host"), nrSince, nrSince.Add(time.Hour)); err == nil || !strings.Contains(err.Error(), "more than one number") {
		t.Errorf("an object that isn't an apdex: %v", err)
	}
}
