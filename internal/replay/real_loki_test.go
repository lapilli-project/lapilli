package replay

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// What a real Loki 3.7.9's ruler, and a real Grafana 13.3.1 on that Loki,
// fired, beside the replay of the same rules against the same logs, kept
// as testdata (docs/design/loki.md). Logs were written every second, each
// stamped at .95 of its second and sent before it, so no line was late,
// and none fell in the fraction of a second a Loki group runs past its
// second. To record again, with Loki, Prometheus (where Loki's ruler and
// Grafana write what they fired) and Grafana running as the design says:
//
//	LAPILLI_RECORD=http://127.0.0.1:9090 LAPILLI_RECORD_LOKI=http://127.0.0.1:3100 \
//	LAPILLI_RECORD_GRAFANA=http://127.0.0.1:3000 LAPILLI_RECORD_GRAFANA_TOKEN=FILE \
//	go test ./internal/replay -run TestRealLoki
//
// which asks Loki, and Grafana's data source proxy, for every answer the
// replay needs, Prometheus for what really fired, and writes them here.

// logsCase is a recording of rules written in LogQL: realCase's, and the
// Loki's answers apart.
type logsCase struct {
	realCase
}

// logs is the recording of what Loki answered, or, when recording, a
// history that keeps what it asks of live, a Loki's client.
func (c logsCase) logs(t *testing.T, live *prom.Client) *recorded {
	t.Helper()
	rec := &recorded{Asks: map[string][]prom.Series{}}
	if os.Getenv("LAPILLI_RECORD") != "" {
		rec.h = live
		return rec
	}
	f, err := os.Open(c.path("logs.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewDecoder(z).Decode(&rec.Asks); err != nil {
		t.Fatal(err)
	}
	return rec
}

// saveLogs writes what was asked of Loki, when recording.
func (c logsCase) saveLogs(t *testing.T, rec *recorded) {
	if rec.h == nil {
		return
	}
	f, err := os.Create(c.path("logs.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	z := gzip.NewWriter(f)
	if err := json.NewEncoder(z).Encode(rec.Asks); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// kept is a file of the recording, or, when recording, what url answers,
// written there first.
func (c logsCase) kept(t *testing.T, name, url string, header map[string]string) []byte {
	t.Helper()
	if os.Getenv("LAPILLI_RECORD") != "" && url != "" {
		req, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range header {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %v", url, resp.StatusCode, err)
		}
		if err := os.WriteFile(c.path(name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(c.path(name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// keepFolder is a Grafana's export of its rules, as it wrote it, with only
// the groups in the folder.
func keepFolder(t *testing.T, export []byte, folder string) []byte {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal(export, &doc); err != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		t.Fatalf("not an export: %v", err)
	}
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != "groups" {
			continue
		}
		groups := root.Content[i+1]
		groups.Content = slices.DeleteFunc(groups.Content, func(g *yaml.Node) bool {
			for j := 0; j+1 < len(g.Content); j += 2 {
				if g.Content[j].Value == "folder" {
					return g.Content[j+1].Value != folder
				}
			}
			return true
		})
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(4)
	if err := enc.Encode(&doc); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// lokiRules reads a Loki ruler's configuration API's answer, a namespace
// to its groups, as source.LokiLoaded reads it: a document a namespace.
func lokiRules(t *testing.T, b []byte) []rules.Rule {
	t.Helper()
	var all map[string][]any
	if err := yaml.Unmarshal(b, &all); err != nil {
		t.Fatal(err)
	}
	var docs []rules.Doc
	for _, ns := range slices.Sorted(func(yield func(string) bool) {
		for k := range all {
			if !yield(k) {
				return
			}
		}
	}) {
		data, err := yaml.Marshal(map[string]any{"groups": all[ns]})
		if err != nil {
			t.Fatal(err)
		}
		docs = append(docs, rules.Doc{Source: "loki/" + ns, Namespace: ns, Logs: rules.LokiRuler, Data: data})
	}
	rs, err := rules.FromDocs(docs)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// TestRealLoki: a Loki 3.7.9 ruler's rules, read as written from its
// configuration API, each group placed where Loki runs it as its rules
// API says: count_over_time, rate, bytes_over_time, max_over_time and
// quantile_over_time over an unwrap, absent_over_time, sum by, a for, and
// a keep_firing_for and a query_offset, which Loki 3.7.9 drops from what
// it holds, and doesn't honour. Each firing the replay has, Loki's ruler
// had, within the 10s ALERTS is read every; and none other.
func TestRealLoki(t *testing.T) {
	recordings(t, "loki", "", promFired, func(t *testing.T, rc realCase) {
		c := logsCase{rc}
		base := os.Getenv("LAPILLI_RECORD_LOKI")
		ruled := c.kept(t, "rules.yaml", base+"/loki/api/v1/rules", nil)
		rs := lokiRules(t, ruled)
		places, err := rules.Places(c.kept(t, "api.json", base+"/prometheus/api/v1/rules", nil))
		if err != nil || len(places) == 0 {
			t.Fatalf("places %v: %v", places, err)
		}
		rules.Replaying{Places: places}.Apply(rs)
		rec, real := c.recorded(t)
		real = onlyRules(real, rs)
		logs := c.logs(t, prom.New(base, "lapilli-test", prom.Loki()))
		h := WithLogs(rec, func(r rules.Rule) (History, error) { return logs, nil })
		ran, fs := Run(context.Background(), h, []Version{{Rules: rs}}, c.from, c.to, c.step, 4)
		for _, r := range ran {
			if _, placed := places[rules.Place{Namespace: r.Namespace, Group: r.Group}]; r.Unsupported != "" || r.Logs != rules.LokiRuler || !placed {
				t.Errorf("%s: %q, logs %q, placed %v", r.Name, r.Unsupported, r.Logs, placed)
			}
			if r.KeepFiringFor != 0 || r.QueryOffset != 0 {
				t.Errorf("%s: keep_firing_for %s, query_offset %s, which Loki doesn't hold", r.Name, r.KeepFiringFor, r.QueryOffset)
			}
		}
		// ALERTS is read every 10s from the epoch; a group placed past it
		// fires up to a step before what is read says.
		if diff := sameFirings(fs, real, c.from, c.step); len(diff) > 0 {
			t.Errorf("%d differ:\n%s", len(diff), strings.Join(diff, "\n"))
		}
		if len(fs) < 40 {
			t.Errorf("only %d firings: the recording is too short to say much", len(fs))
		}
		check := verdict.CheckReplay(context.Background(), ran, fs, real, c.from, c.to, c.step)
		if check.Alike != check.Replayed || check.Alike != check.Real {
			t.Errorf("check: %d replayed, %d real, %d alike", check.Replayed, check.Real, check.Alike)
		}
		// On the steps' grid, not where Loki runs each group, they don't.
		plain := slices.Clone(rs)
		for i := range plain {
			plain[i].Phase = 0
		}
		gridRan, unplaced := Run(context.Background(), h, []Version{{Rules: plain}}, c.from, c.to, c.step, 4)
		// At the second each group is placed in, not its millisecond, the edge
		// group's rules don't fire as Loki's ruler fired them: a line of the
		// edge stream is half the group's fraction of a second past its
		// second (test/e2e/measure-feed), so the ruler's window, ending past
		// it, holds that second's line, and a window ending on the second
		// holds the line of the second before, of the other parity.
		secs := map[rules.Place]time.Duration{}
		for k, v := range places {
			secs[k] = v.Truncate(time.Second)
		}
		atSecond := lokiRules(t, ruled)
		rules.Replaying{Places: secs}.Apply(atSecond)
		secRan, bySecond := Run(context.Background(), h, []Version{{Rules: atSecond}}, c.from, c.to, c.step, 4)
		// What these two asked is recorded too, so that neither passes on
		// queries that failed for want of an answer.
		c.save(t, rec)
		c.saveLogs(t, logs)
		for _, r := range slices.Concat(gridRan, secRan) {
			if r.Unsupported != "" {
				t.Errorf("%s, placed %v: %s", r.Name, r.Phase, r.Unsupported)
			}
		}
		if diff := sameFirings(unplaced, real, c.from, c.step); len(diff) == 0 {
			t.Error("on the steps' grid, the firings of a group placed 11s into its minute should start later than Loki started them")
		}
		edge := func(fs []firing.Firing) []firing.Firing {
			return slices.DeleteFunc(slices.Clone(fs), func(f firing.Firing) bool { return f.Rule != "EdgeOdd" && f.Rule != "EdgeEven" })
		}
		if p := places[rules.Place{Namespace: "edge.yaml", Group: "edge"}]; p%time.Second < 2*time.Millisecond {
			t.Errorf("the edge group is placed %v into its interval: under 2ms past its second, its stream can't tell a millisecond place from the second", p)
		} else if len(edge(real)) == 0 {
			t.Error("Loki's ruler fired neither of the edge group's rules")
		} else if diff := sameFirings(edge(bySecond), edge(real), c.from, c.step); len(diff) == 0 {
			t.Error("at the second its group is placed in, the edge group's rules should fire otherwise than Loki's ruler fired them")
		}
	})
}

// TestRealLokiGrafana: Grafana 13.3.1's rules on a Loki 3.7.9 data source,
// asked through Grafana's data source proxy as --grafana asks them: an
// instant query, with NoData, OK and KeepLast; range queries reduced by
// last, max, mean, sum, count and min, at Grafana's step for each (1s,
// 3s, a query's own 10s with $__auto); a math expression over two
// queries; a for; series by level that come and go; classic conditions over
// Loki, each reducer of them, a range and no_value, and conditions joined by
// and, or and logic-or; a condition on Prometheus with a Loki query beside
// it, instant and range, asked through the proxy too. A condition reading
// Prometheus and Loki together and one reading a MySQL data source are
// listed, not replayed. Each firing alike,
// starting and ending at the same evaluation.
func TestRealLokiGrafana(t *testing.T) {
	recordings(t, "grafana", "loki", grafanaFired, func(t *testing.T, rc realCase) {
		c := logsCase{rc}
		gf := os.Getenv("LAPILLI_RECORD_GRAFANA")
		auth := map[string]string{}
		var token string
		if f := os.Getenv("LAPILLI_RECORD_GRAFANA_TOKEN"); f != "" {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			token = strings.TrimSpace(string(b))
			auth["Authorization"] = "Bearer " + token
		}
		exported := c.kept(t, "rules.yaml", gf+"/api/v1/provisioning/alert-rules/export?format=yaml", auth)
		if os.Getenv("LAPILLI_RECORD") != "" {
			// Grafana holds the rules of every recording: these are the ones in
			// the folder Logs.
			exported = keepFolder(t, exported, "Logs")
			if err := os.WriteFile(c.path("rules.yaml"), exported, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		rs, err := rules.Parse(exported)
		if err != nil {
			t.Fatal(err)
		}
		// The types of the data sources, as Grafana said them.
		kinds := map[string]string{}
		if os.Getenv("LAPILLI_RECORD") != "" {
			for _, uid := range []string{"loki", "prom", "orders"} {
				var d struct{ Type string }
				if err := json.Unmarshal(c.kept(t, "ds-"+uid+".json", gf+"/api/datasources/uid/"+uid, auth), &d); err != nil {
					t.Fatal(err)
				}
				kinds[uid] = d.Type
			}
			b, _ := json.Marshal(kinds)
			if err := os.WriteFile(c.path("datasources.json"), b, 0o644); err != nil {
				t.Fatal(err)
			}
			for _, uid := range []string{"loki", "prom", "orders"} {
				os.Remove(c.path("ds-" + uid + ".json"))
			}
		} else if err := json.Unmarshal(c.kept(t, "datasources.json", "", nil), &kinds); err != nil {
			t.Fatal(err)
		}
		rules.Replaying{Kinds: kinds}.Apply(rs)
		rec, real := c.recorded(t)
		real = onlyRules(real, rs)
		var opts []prom.Option
		if token != "" {
			opts = append(opts, prom.WithToken(func(context.Context) (string, error) { return token, nil }))
		}
		logs := c.logs(t, prom.New(gf+"/api/datasources/proxy/uid/loki", "lapilli-test", append(opts, prom.Loki())...))
		h := WithLogs(rec, func(r rules.Rule) (History, error) {
			if r.Logs != "loki" {
				t.Errorf("%s asks %q", r.Name, r.Logs)
			}
			return logs, nil
		})
		ran, fs := Run(context.Background(), h, []Version{{Rules: rs}}, c.from, c.to, c.step, 4)
		c.save(t, rec)
		c.saveLogs(t, logs)
		// LkMixed, as recorded, reads a Prometheus query that is a range query
		// (no instant: true), whose time series Grafana's evaluation errored
		// on: listed, with that reason. The rules test/e2e/loki.sh writes now
		// read it as an instant query, and are replayed (docs/design/loki.md,
		// "A condition reading Prometheus and Loki together"); they take the
		// place of this one when the measurement is recorded again.
		listed := map[string]string{
			"LkMixed": "which Grafana can't alert on", "LkSQL": "a mysql data source",
		}
		for _, r := range ran {
			want := listed[r.Name]
			// A condition on Prometheus with a Loki query beside it reads
			// the history, its Loki query asked aside.
			logs := r.Logs
			if logs == "" && r.Graph != nil && slices.Contains(slices.Collect(maps.Values(r.Graph.Aside)), "loki") {
				logs = "loki"
			}
			if want == "" && (r.Unsupported != "" || logs != "loki") || want != "" && !strings.Contains(r.Unsupported, want) {
				t.Errorf("%s: %q, logs %q", r.Name, r.Unsupported, logs)
			}
		}
		real = slices.DeleteFunc(real, func(f firing.Firing) bool { return listed[f.Rule] != "" })
		if diff := sameFirings(fs, real, c.from, 0); len(diff) > 0 {
			t.Errorf("%d differ:\n%s", len(diff), strings.Join(diff, "\n"))
		}
		if len(fs) < 80 {
			t.Errorf("only %d firings: the recording is too short to say much", len(fs))
		}
		check := verdict.CheckReplay(context.Background(), ran, fs, real, c.from, c.to, c.step)
		if check.Alike != check.Replayed || check.Alike != check.Real {
			t.Errorf("check: %d replayed, %d real, %d alike", check.Replayed, check.Real, check.Alike)
		}
	})
}

// TestKeepFolder: what keepFolder leaves of an export is written as
// Grafana wrote it, and the groups of other folders are gone.
func TestKeepFolder(t *testing.T) {
	b, err := os.ReadFile("testdata/grafana-13.3.1-loki/rules.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if got := keepFolder(t, b, "Logs"); !bytes.Equal(got, b) {
		t.Errorf("an export of one folder, kept, is not as it was written: %d bytes, then %d", len(b), len(got))
	}
	other, err := os.ReadFile("testdata/grafana-13.3.1-export/rules.yaml")
	if err != nil {
		t.Fatal(err)
	}
	both := append(slices.Clone(b), bytes.TrimPrefix(other, []byte("apiVersion: 1\ngroups:\n"))...)
	if got := keepFolder(t, both, "Logs"); !bytes.Equal(got, b) {
		t.Errorf("with another folder's group beside, %d bytes, then %d", len(b), len(got))
	}
}
