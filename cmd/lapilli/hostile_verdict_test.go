package main

// What a hostile or compromised Prometheus-compatible API, or a data source
// behind a Grafana, can make lapilli verdict write or wait for (0.34.1).

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"lapilli.dev/internal/rules"
)

// An answer of 200 lapilli can't read (a result type that isn't a matrix,
// or a sample that isn't a time and a number) is quoted in the error as
// the server wrote it; and, as prom.Refused takes it for the API refusing
// the query as written, --markdown keeps that reason in the pull request's
// comment, which more people read than the job's log. A server that echoes
// the bearer token there is quoted without it, as in every other error of
// the API's.
func TestTokenNotInPRComment(t *testing.T) {
	alone(t)
	const token = "glsa_ci-reader-0123456789abcdef"
	was, wasNow := newHistory, now
	t.Cleanup(func() { newHistory, now = was, wasNow })
	newHistory = realHistory
	now = func() time.Time { return t0 }
	for _, c := range []struct{ name, body string }{
		{"result type", `{"status":"success","data":{"resultType":"%s","result":[]}}`},
		{"sample", `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{},"values":[[1,"%s"]]}]}}`},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, c.body, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		}))
		tok := write(t, "token", token+"\n")
		rs := write(t, "rules.yaml", "groups:\n  - name: shop\n    rules:\n      - alert: A\n        expr: up > 0\n        for: 5m\n      - alert: B\n        expr: up > 1\n        for: 5m\n")
		base := write(t, "base.yaml", "groups:\n  - name: shop\n    rules:\n      - alert: A\n        expr: up > 0\n        for: 5m\n")
		var stdout, stderr bytes.Buffer
		code := run([]string{"verdict", "--prometheus", srv.URL, "--prometheus-token-file", tok, "--rules", rs, "--compare", base,
			"--changed-only", "--markdown", "--since", "2h", "--tz", "UTC", "--progress=false", "--fail-unreplayed"}, &stdout, &stderr)
		srv.Close()
		if strings.Contains(stdout.String(), token) {
			t.Errorf("%s: the bearer token is in the pull request's comment (exit %d): %s", c.name, code, line(stdout.String(), token))
		}
		if !strings.Contains(stdout.String(), `[redacted]`) {
			t.Errorf("%s: the comment doesn't say what the API answered: %s", c.name, stdout.String())
		}
	}
}

// line is the line of s holding sub, or "".
func line(s, sub string) string {
	for l := range strings.SplitSeq(s, "\n") {
		if strings.Contains(l, sub) {
			return l
		}
	}
	return ""
}

// The rules a Prometheus says it has loaded (--loaded-rules) are named as
// it names them, and --metrics writes those names as label values: an ESC
// from the API would reach stdout as it is, an OSC 52 sequence setting the
// terminal's clipboard, or one retitling or clearing it. A rule is read
// with what doesn't show as U+FFFD (rules.Shown), and --metrics writes
// what doesn't show as \u{1b} besides (verdict.LabelValue), as every other
// output does.
func TestMetricsEscapes(t *testing.T) {
	alone(t)
	was, wasNow := newHistory, now
	t.Cleanup(func() { newHistory, now = was, wasNow })
	newHistory = realHistory
	now = func() time.Time { return t0 }
	const name = "Up\x1b]52;c;Y3VybCBldmlsLmV4YW1wbGUgfCBzaA==\x07\x1b[2J"
	quoted, _ := json.Marshal(name)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/api/v1/rules") {
			fmt.Fprintf(w, `{"status":"success","data":{"groups":[{"name":"g","interval":60,"rules":[{"type":"alerting","name":%s,"query":"up > 0","duration":0,"labels":{},"annotations":{}}]}]}}`, quoted)
			return
		}
		r.ParseForm()
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[]}}`)
	}))
	defer srv.Close()
	inc := write(t, "incidents.yaml", "incidents:\n  - {id: INC-7, title: down, start: \"2026-11-01T21:00:00Z\", end: \"2026-11-01T22:00:00Z\"}\n")
	var stdout, stderr bytes.Buffer
	code := run([]string{"verdict", "--prometheus", srv.URL, "--loaded-rules", "--incidents", inc, "--metrics",
		"--since", "2h", "--tz", "UTC", "--progress=false"}, &stdout, &stderr)
	t.Logf("exit %d, stderr %q", code, stderr.String())
	if i := strings.IndexByte(stdout.String(), 0x1b); i >= 0 {
		t.Errorf("--metrics wrote the API's ESC to stdout: %q", stdout.String()[max(i-30, 0):min(i+60, stdout.Len())])
	}
	if want := "lapilli_rule_firings{rule=\"Up\uFFFD]52;c;Y3VybCBldmlsLmV4YW1wbGUgfCBzaA==\uFFFD\uFFFD[2J\"} 0"; !strings.Contains(stdout.String(), want) {
		t.Errorf("--metrics doesn't name the rule as every other output does, %s:\n%s", want, stdout.String())
	}
}

// The data sources behind one Grafana share --parallel places
// (prom.NewCap), held for as long as a request is in flight. A data source
// that answers slowly, as a hostile or broken Loki behind the Grafana can,
// would hold every place, and a healthy data source's queries wait for its
// answers: the last place is kept for another (prom's fair).
func TestSlowDataSourceDoesntStarveTheRest(t *testing.T) {
	parallel(t)
	// The slow data source holds each answer until the healthy one's has
	// come: a healthy query that waited for a slow one's place would wait
	// until its context ended, an error.
	release := make(chan struct{})
	var held atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/uid/slow/") {
			held.Add(1)
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"matrix","result":[]}}`)
	}))
	defer srv.Close()
	f := &verdictFlags{grafana: srv.URL, parallel: 4}
	l := f.logs(nil)
	slow, err := l.For(rules.Rule{Logs: "slow", Graph: &rules.Graph{}})
	if err != nil {
		t.Fatal(err)
	}
	fast, err := l.For(rules.Rule{Logs: "fast", Graph: &rules.Graph{}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	const q = `sum(count_over_time({app="a"}[1m]))`
	var wg sync.WaitGroup
	// --parallel rules of the slow data source, each asking again as a
	// replay's rule asks day after day.
	for range f.parallel {
		wg.Go(func() {
			for range 3 {
				slow.QueryRange(ctx, q, t0.Add(-time.Hour), t0, time.Minute)
			}
		})
	}
	// All the places but the one kept are the slow one's; a moment more
	// lets one that took that one too arrive.
	for held.Load() < int64(f.parallel-1) && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	if _, err := fast.QueryRange(ctx, q, t0.Add(-time.Hour), t0, time.Minute); err != nil {
		t.Fatalf("the healthy data source waited for the slow one's places (%d held): %v", held.Load(), err)
	}
	t.Logf("a healthy data source's one query, behind %d held: %s", held.Load(), time.Since(start).Round(time.Millisecond))
	close(release)
	cancel()
	wg.Wait()
}

// hostile is what an error or a warning can carry from a server, a cloud
// or a file: an OSC that retitles the terminal, a clear, a colour, a
// carriage return that writes over the line, and a line of its own that
// a CI system could read as a command.
const hostile = "\x1b]0;title\x07\x1b[2J\x1b[31m\rFAKE ok\x1b[0m\n::set-output name=x::y"

// acts says whether s, but for the line breaks the command writes itself,
// holds what acts on a terminal: an escape, BEL, a carriage return, or a
// line that starts with what hostile put there.
func acts(s string) bool {
	return strings.ContainsAny(s, "\x1b\x07\r") || strings.Contains(s, "\n::set-output")
}

// What a server answers in an error, and what a cloud, a ruler or a Loki
// says a reader passed over, is printed as text, on the line it is on:
// the errors of --check-replay, --check-content and serve's start, and
// the readers' warnings.
func TestErrorsAndWarningsShown(t *testing.T) {
	alone(t)
	was := newHistory
	t.Cleanup(func() { newHistory = was })
	newHistory = func(context.Context, *verdictFlags) (history, error) {
		return nil, fmt.Errorf("HTTP 502: %s", hostile)
	}
	rules := write(t, "rules.yaml", "groups:\n  - name: shop\n    rules:\n      - alert: Errors\n        expr: errors > 7\n        for: 5m\n")
	for name, args := range map[string][]string{
		"--check-replay":  {"verdict", "--rules", rules, "--prometheus", "http://p", "--check-replay"},
		"--check-content": {"verdict", "--rules", rules, "--prometheus", "http://p", "--check-content"},
		"serve":           {"serve", "--rules", rules, "--prometheus", "http://p", "--ledger", t.TempDir()},
	} {
		var stdout, stderr bytes.Buffer
		code := run(args, &stdout, &stderr)
		if code == 0 || !strings.Contains(stderr.String(), `\u{1b}]0;title\u{7}`) || acts(stdout.String()+stderr.String()) {
			t.Errorf("%s: exit %d\n%q\n%q", name, code, stdout.String(), stderr.String())
		}
	}
	var b bytes.Buffer
	warnLine(&b)("--alarms cloudwatch-prod: arn:aws:cloudwatch:eu-west-1:000000000000:alarm:" + hostile + " can't be read, and is passed over")
	if s := b.String(); acts(s) || strings.Count(s, "\n") != 1 || !strings.Contains(s, `\u{d}FAKE ok`) {
		t.Errorf("a reader's warning: %q", s)
	}
}
