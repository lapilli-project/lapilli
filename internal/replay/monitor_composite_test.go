package replay

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/rules"
)

// readMonitors reads monitors as the API lists them.
func readMonitors(t *testing.T, list []map[string]any) []rules.Rule {
	t.Helper()
	doc, _ := json.Marshal(list)
	path := filepath.Join(t.TempDir(), "m.json")
	if err := os.WriteFile(path, doc, 0o600); err != nil {
		t.Fatal(err)
	}
	rs, _, _, err := rules.ReadPicked(path, rules.Picking{Monitors: true})
	if err != nil || len(rs) != len(list) {
		t.Fatalf("%v, %d rules", err, len(rs))
	}
	return rs
}

// withIDs writes a composite's query with the IDs of the monitors named in it.
func withIDs(query string, ids map[string]int) string {
	for _, k := range slices.Backward(slices.SortedFunc(maps.Keys(ids), func(a, b string) int { return len(a) - len(b) })) {
		query = strings.ReplaceAll(" "+query+" ", k, strconv.Itoa(ids[k]))
	}
	return strings.TrimSpace(query)
}

func tagsOf(key string) map[string]string {
	out := map[string]string{}
	for _, kv := range strings.Split(key, ",") {
		if k, v, ok := strings.Cut(kv, ":"); ok {
			out[k] = v
		}
	}
	return out
}

// What a real account's composites did on 2026-12-24, from the states its own
// events say the monitors they are built of went through, to the second: a
// composite goes by each as it was 60 seconds before (docs/design/datadog.md,
// "Composites").
func TestCompositeAsRecorded(t *testing.T) {
	b, err := os.ReadFile("testdata/datadog-composite.json")
	if err != nil {
		t.Fatal(err)
	}
	var recorded []struct {
		End      float64
		Monitors map[string]struct {
			By     []string
			States map[string][][2]float64
		}
		Composites []struct {
			Query string
			Fired map[string][]any
		}
	}
	if err := json.Unmarshal(b, &recorded); err != nil {
		t.Fatal(err)
	}
	at := func(s float64) time.Time { return ddT0.Add(time.Duration(s * float64(time.Second))) }
	replayed, evaluated := 0, 0
	refused := map[string]int{}
	for _, rec := range recorded {
		ids := map[string]int{}
		var list []map[string]any
		for i, k := range slices.Sorted(maps.Keys(rec.Monitors)) {
			ids[k] = 1000 + i
			by := ""
			if m := rec.Monitors[k]; len(m.By) > 0 {
				by = " by {" + strings.Join(m.By, ",") + "}"
			}
			list = append(list, map[string]any{"id": ids[k], "name": k, "type": "query alert", "query": "avg(last_1m):avg:a.b{*}" + by + " > 50",
				"options": map[string]any{"thresholds": th(50)}})
		}
		for i, c := range rec.Composites {
			list = append(list, map[string]any{"id": 2000 + i, "name": c.Query, "type": "composite", "query": withIDs(c.Query, ids)})
		}
		rs := readMonitors(t, list)[len(ids):]
		for i, c := range rec.Composites {
			r := rs[i]
			if r.Unsupported != "" {
				switch {
				case strings.Contains(r.Unsupported, "it never alerts"):
					refused["never"]++
					if len(c.Fired) > 0 {
						t.Errorf("%s: refused as never alerting, and it did", c.Query)
					}
				case strings.Contains(r.Unsupported, "more keys"):
					refused["more keys"]++
				default:
					t.Errorf("%s: %s", c.Query, r.Unsupported)
				}
				continue
			}
			// It was evaluated each minute at one second, its events'. What it
			// sees at an evaluation, a replay sees at that minute.
			second, known := 0., false
			for _, f := range c.Fired {
				for _, x := range f {
					if v, ok := x.(float64); ok {
						second, known = math.Mod(v+3600, 60), true
					}
				}
			}
			if !known {
				continue
			}
			var near []float64 // changes about the second it looks back to
			var runs []map[string]*trail
			for _, of := range r.Monitor.Composite.Of {
				run := map[string]*trail{}
				for key, states := range rec.Monitors[of.Name].States {
					tr := &trail{labels: tagsOf(key), at: []stateAt{{at(-3600), stateOK}}}
					for _, s := range states {
						n := math.Ceil((s[0] + 60 - second) / 60)
						tr.at = append(tr.at, stateAt{at(n * 60).Add(-rules.CompositeLag), monitorState(s[1])})
						if off := n*60 - (s[0] + 60 - second); off < 1.5 || off > 58.5 {
							near = append(near, math.Round((s[0]+60-second)/60))
						}
					}
					run[key] = tr
				}
				runs = append(runs, run)
			}
			groups, err := broughtTogether(context.Background(), r.Monitor.Composite, runs)
			if err != nil {
				refused["many"]++
				continue
			}
			replayed++
			if len(groups) != len(c.Fired) {
				t.Errorf("%s: %d groups, the account had %d", c.Query, len(groups), len(c.Fired))
			}
			for _, g := range groups {
				var kv []string
				for _, k := range slices.Sorted(maps.Keys(g.labels)) {
					kv = append(kv, k+":"+g.labels[k])
				}
				did, ok := c.Fired[strings.Join(kv, ",")]
				if !ok {
					t.Errorf("%s: the account had no group %v", c.Query, kv)
				}
				out := g.fire(r, at(-600), at(rec.End), true, false)
				for n := 1.; n*60+second <= rec.End; n++ {
					if slices.Contains(near, n) {
						continue // which came first isn't said
					}
					want, got := false, false
					for _, x := range did {
						if v, ok := x.(float64); !ok || v < n*60+second+2 {
							want = !want
						}
					}
					for i, x := range out {
						got = got || x.T.Equal(at(n*60)) || x.V == heldSince && !at(n*60).Before(out[i-1].T) && at(n*60).Before(x.T)
					}
					if evaluated++; got != want {
						t.Errorf("%s %v at %v: replayed %v, the account %v", c.Query, kv, n*60+second, got, want)
					}
				}
			}
		}
	}
	t.Logf("%d composites, %d evaluations, refused %v", replayed, evaluated, refused)
	if replayed < 70 || evaluated < 5000 || refused["never"] < 15 || refused["more keys"] < 10 {
		t.Errorf("%d composites, %d evaluations, refused %v", replayed, evaluated, refused)
	}
}

// What each state comes to, as the account's did: No Data fires neither way and
// ends no firing, but ! of it is OK, where Datadog's documentation says No Data.
func TestCompositeStates(t *testing.T) {
	of, not, and, or := rules.StateStep{Op: "of"}, rules.StateStep{Op: "not"}, rules.StateStep{Op: "and"}, rules.StateStep{Op: "or"}
	for _, c := range []struct {
		steps  []rules.StateStep
		states []monitorState
		want   monitorState
	}{
		{[]rules.StateStep{of}, []monitorState{stateWarn}, stateAlert},
		{[]rules.StateStep{of, not}, []monitorState{stateOK}, stateAlert},
		{[]rules.StateStep{of, not}, []monitorState{stateWarn}, stateOK},
		{[]rules.StateStep{of, not}, []monitorState{stateNoData}, stateOK},
		{[]rules.StateStep{of, of, and}, []monitorState{stateAlert, stateWarn}, stateAlert},
		{[]rules.StateStep{of, of, and}, []monitorState{stateAlert, stateOK}, stateOK},
		{[]rules.StateStep{of, of, and}, []monitorState{stateNoData, stateAlert}, stateNoData},
		{[]rules.StateStep{of, of, and}, []monitorState{stateNoData, stateOK}, stateOK},
		{[]rules.StateStep{of, of, or}, []monitorState{stateAlert, stateOK}, stateAlert},
		{[]rules.StateStep{of, of, or}, []monitorState{stateNoData, stateWarn}, stateAlert},
		{[]rules.StateStep{of, of, or}, []monitorState{stateNoData, stateOK}, stateNoData},
		{[]rules.StateStep{of, of, or}, []monitorState{stateOK, stateOK}, stateOK},
	} {
		if got := compose(c.steps, func(i int) monitorState { return c.states[i] }); got != c.want {
			t.Errorf("%v of %v: %d, not %d", c.steps, c.states, got, c.want)
		}
	}
}

// a and b by node, and s of them all, each firing above 50.
func compositeOf(t *testing.T, query string, options map[string]any) []rules.Rule {
	t.Helper()
	o := map[string]any{"thresholds": th(50)}
	maps.Copy(o, options)
	return readMonitors(t, []map[string]any{
		{"id": 1, "name": "a", "type": "query alert", "query": "avg(last_1m):avg:a.gauge{k:a} by {node}.fill(null) > 50", "options": o},
		{"id": 2, "name": "b", "type": "query alert", "query": "avg(last_1m):avg:a.gauge{k:b} by {node}.fill(null) > 50", "options": o},
		{"id": 9, "name": "c", "type": "composite", "query": query, "tags": []string{"team:x"}},
	})
}

func stretch(parts ...[]float64) map[int]float64 { // from, to (minutes), value
	out := map[int]float64{}
	for _, p := range parts {
		for o := int(p[0] * 60); o < int(p[1]*60); o += 10 {
			out[o] = p[2]
		}
	}
	return out
}

func firedOf(fs []firing.Firing, rule string) string {
	var out []string
	for _, f := range fs {
		if f.Rule != rule {
			continue
		}
		x := fmt.Sprintf("%s %v-", f.Labels["node"], f.Start.Sub(ddT0).Minutes())
		if !f.End.IsZero() {
			x += fmt.Sprint(f.End.Sub(ddT0).Minutes())
		}
		out = append(out, x)
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

// A composite fires on the states of its monitors two minutes on, on the groups
// both have, and asks Datadog for nothing they don't.
func TestCompositeRun(t *testing.T) {
	sent := map[string]map[string]map[int]float64{
		"a": {"x": stretch([]float64{-60, 10, 10}, []float64{10, 30, 90}, []float64{30, 90, 10}), "y": stretch([]float64{-60, 90, 90}), "only a": stretch([]float64{-60, 90, 90})},
		"b": {"x": stretch([]float64{-60, 20, 90}, []float64{20, 90, 10}), "y": stretch([]float64{-60, 40, 10}, []float64{40, 50, 90}, []float64{50, 90, 10}), "only b": stretch([]float64{-60, 90, 90})},
	}
	for query, want := range map[string]string{
		"1 && 2":      "x 13-23, y 43-53",
		"1 && !2":     "x 23-33, y 0-43, y 53-",
		"1 || 2":      "x 0-33, y 0-",
		"!(1 || 2)":   "x 33-",
		"!1 && !(2)":  "x 33-",
		"!!1 && 2||2": "x 0-23, y 43-53",
	} {
		rs := compositeOf(t, query, nil)
		alone, together := &several{sent: sent}, &several{sent: sent}
		from, to := ddT0, ddT0.Add(80*time.Minute)
		Run(context.Background(), WithDatadog(noHistory{}, alone), []Version{{Rules: rs[:2]}}, from, to, time.Minute, 1)
		known, fs := Run(context.Background(), WithDatadog(noHistory{}, together), []Version{{Rules: rs}}, from, to, time.Minute, 4)
		for _, r := range known {
			if r.Unsupported != "" {
				t.Fatal(r.Unsupported)
			}
		}
		if got := firedOf(fs, "c"); got != want {
			t.Errorf("%s: %s, not %s", query, got, want)
		}
		if len(alone.asked) == 0 || len(alone.asked) != len(together.asked) {
			t.Errorf("%s: %d requests, and %d without it", query, len(together.asked), len(alone.asked))
		}
		if n := Plan(WithDatadog(noHistory{}, together), []Version{{Rules: rs[2:]}}, from, to, time.Minute).By["datadog"]; n != len(together.asked) {
			t.Errorf("%s: %d requests planned for it, %d made", query, n, len(together.asked))
		}
		for _, f := range fs {
			if f.Rule == "c" && f.Labels["team"] != "x" {
				t.Errorf("a firing without the composite's tags: %v", f.Labels)
			}
		}
	}
}

// At No Data a composite that fired goes on, and one that didn't doesn't begin;
// a new one doesn't have what the last one's groups went through.
func TestCompositeNoData(t *testing.T) {
	sent := map[string]map[string]map[int]float64{
		"a": {"x": stretch([]float64{-60, 10, 90}, []float64{20, 90, 10}), "z": stretch([]float64{-60, 200, 10})},
		"b": {"x": stretch([]float64{-60, 90, 90}), "z": stretch([]float64{-60, 200, 10})},
	}
	rs := compositeOf(t, "1 && 2", map[string]any{"on_missing_data": "show_no_data"})
	run := func(vs ...Version) string {
		known, fs := Run(context.Background(), WithDatadog(noHistory{}, &several{sent: sent}), vs, ddT0, ddT0.Add(80*time.Minute), time.Minute, 1)
		for _, r := range known {
			if r.Unsupported != "" {
				t.Fatal(r.Unsupported)
			}
		}
		return firedOf(fs, "c")
	}
	if got := run(Version{Rules: rs}); got != "x 0-23" {
		t.Errorf("fired %s", got)
	}
	// Its query changed while it had no data: Datadog keeps a monitor's state,
	// and so does the replay.
	other := compositeOf(t, "2 && 1", map[string]any{"on_missing_data": "show_no_data"})
	if got := run(Version{Rules: rs}, Version{From: ddT0.Add(15 * time.Minute), Rules: other}); !strings.HasPrefix(got, "x 0-") {
		t.Errorf("fired %s", got)
	}
}

// What the runs before found firing goes on until a state says otherwise.
func TestCompositeHeld(t *testing.T) {
	// No data for days: a is at No Data, b fires.
	sent := map[string]map[string]map[int]float64{
		"a": {"x": stretch([]float64{-3000, -2990, 10}, []float64{30, 80, 10})},
		"b": {"x": stretch([]float64{-3000, 80, 90})},
	}
	rs := compositeOf(t, "1 && 2", map[string]any{"on_missing_data": "show_no_data"})
	c := rs[2]
	on := map[string][]firing.Firing{
		"a": {{Rule: "a", Labels: rs[0].FiringLabels(map[string]string{"node": "x"}), Start: ddT0.Add(-72 * time.Hour)}},
		"c": {{Rule: "c", Labels: c.FiringLabels(map[string]string{"node": "x"}), Start: ddT0.Add(-72 * time.Hour)}},
	}
	for name, want := range map[string]string{"held": "x 0-33", "not held": ""} {
		ctx := context.Background()
		if name == "held" {
			ctx = WithFiring(ctx, on)
		}
		_, fs := Run(ctx, WithDatadog(noHistory{}, &several{sent: sent}), []Version{{Rules: rs}}, ddT0, ddT0.Add(time.Hour), time.Minute, 1)
		if got := firedOf(fs, "c"); got != want {
			t.Errorf("%s: %q, not %q", name, got, want)
		}
	}
}

// Groups are matched by their tags' values, whatever the keys.
func TestCompositeMatching(t *testing.T) {
	g := func(kv ...string) composed {
		m := map[string]string{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return composed{labels: m}
	}
	groups := []composed{g("host", "a", "env", "prod"), g("host", "b", "env", "prod"), g("host", "c", "env", "dev")}
	for _, c := range []struct {
		labels map[string]string
		same   bool
		want   map[string]string
	}{
		{map[string]string{"service": "a", "stage": "prod"}, true, groups[0].labels},
		{map[string]string{"service": "a", "stage": "dev"}, true, nil},
		{map[string]string{"host": "b", "env": "prod", "disk": "1"}, false, groups[1].labels},
		{map[string]string{"host": "d", "env": "prod", "disk": "1"}, false, nil},
	} {
		m, err := matching(groups, c.same)(c.labels)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]string
		if m != nil {
			got = m.labels
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%v: %v, not %v", c.labels, got, c.want)
		}
	}
	if _, err := matching([]composed{g("node", "a", "dev", "b"), g("node", "b", "dev", "a")}, false)(map[string]string{"x": "a", "y": "b", "z": "c"}); err != errManyGroups {
		t.Errorf("two groups matched: %v", err)
	}
	if m, err := matching([]composed{g()}, false)(map[string]string{"x": "a"}); err != nil || m == nil {
		t.Errorf("a monitor without groups: %v %v", m, err)
	}
}

func TestCompositeWithin(t *testing.T) {
	sent := map[string]map[string]map[int]float64{"a": {}, "b": {}}
	for i := range 40 {
		pts := map[int]float64{}
		for o := -3600; o < 3600; o += 10 {
			pts[o] = float64(o / 120 % 2 * 90)
		}
		sent["a"][fmt.Sprint(i)], sent["b"][fmt.Sprint(i)] = pts, pts
	}
	rs := compositeOf(t, "1 && 2", nil)
	for most, want := range map[int]bool{0: true, 60000: true, 100: false} {
		known, _ := Run(context.Background(), WithDatadog(noHistory{}, &several{sent: sent, max: most}), []Version{{Rules: rs[2:]}}, ddT0, ddT0.Add(time.Hour), time.Minute, 1)
		if (known[0].Unsupported == "") != want {
			t.Errorf("--max-samples %d: %q", most, known[0].Unsupported)
		}
	}
}

// A composite never alerts while Datadog has no group of one of its monitors, be
// it an || and that monitor without groups, as an account had it; and one let go
// of doesn't keep a composite firing for good.
func TestCompositeWithoutData(t *testing.T) {
	on := stretch([]float64{-60, 10, 10}, []float64{10, 30, 90}, []float64{30, 200, 10})
	point := func(m float64) map[int]float64 { return stretch([]float64{m, m + 1, 10}) }
	for _, by := range []string{"", " by {node}"} {
		for name, b := range map[string]map[int]float64{"never": nil, "20 hours before": point(-20 * 60), "25 hours before": point(-25 * 60),
			"later": point(40), "let go of meanwhile": point(-24*60 + 20)} {
			for query, want := range map[string]string{"1 || 2": " 13-33", "1 && !2": " 13-33", "1 && 2": ""} {
				if name == "never" || name == "25 hours before" || name == "later" {
					want = "" // Datadog has no group of it to match, with groups or without
				} else if by != "" && want != "" {
					want = "x" + want
				}
				list := []map[string]any{{"id": 9, "name": "c", "type": "composite", "query": query}}
				for i, k := range []string{"a", "b"} {
					list = append(list, map[string]any{"id": i + 1, "name": k, "type": "query alert", "query": "avg(last_1m):avg:a.gauge{k:" + k + "}" + by + ".fill(null) > 50",
						"options": map[string]any{"thresholds": th(50)}})
				}
				sent := map[string]map[string]map[int]float64{"a": {"x": on}, "b": {}}
				if b != nil {
					sent["b"]["x"] = b
				}
				known, fs := Run(context.Background(), WithDatadog(noHistory{}, &several{sent: sent}), []Version{{Rules: readMonitors(t, list)[:1]}}, ddT0, ddT0.Add(3*time.Hour), time.Minute, 1)
				if got := firedOf(fs, "c"); got != want || known[0].Unsupported != "" {
					t.Errorf("%s%s, b %s: %q, not %q (%s)", query, by, name, got, want, known[0].Unsupported)
				}
			}
		}
	}
}
