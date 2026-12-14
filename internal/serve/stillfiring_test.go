package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/verdict"
)

// stuckRules are the shop's rule, a batch job's alert on the whole time
// (always), and a watchdog's, whose condition reads no series.
const stuckRules = ruleFile + `  - name: batch
    rules:
      - alert: Stuck
        expr: always
        labels: {severity: ticket}
      - alert: Watchdog
        expr: vector(1)
`

// stuckHistory is history, with a watchdog's vector(1) on the whole time.
type stuckHistory struct{ *history }

func (h stuckHistory) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	if strings.Contains(expr, "vector(1)") {
		return []prom.Series{runOf(map[string]string{}, start, end, step)}, nil
	}
	return h.history.QueryRange(ctx, expr, start, end, step)
}

// runOf is a series true at every step from start to end.
func runOf(labels map[string]string, start, end time.Time, step time.Duration) prom.Series {
	s := prom.Series{Labels: labels}
	for t := start; !t.After(end); t = t.Add(step) {
		s.Samples = append(s.Samples, prom.Sample{T: t, V: 1})
	}
	return s
}

// stuckServer is a server whose backfill of six days finds Stuck's alert
// and the watchdog's on from its start to its end, with --long-firing as
// given.
func stuckServer(t *testing.T, longer time.Duration) *Server {
	t.Helper()
	s, rules := serverWith(t, stuckHistory{&history{}}, func(c *Config) {
		c.Backfill = 6 * 24 * time.Hour
		c.LongFiring = longer
	})
	os.WriteFile(filepath.Join(rules, "shop.yaml"), []byte(stuckRules), 0o644)
	ctx := context.Background()
	raw := ""
	if err := s.look(ctx, &raw); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, true)
	return s
}

// An alert on for days is shown, judged or not, but a watchdog's: on the
// rules list, marked and picked by perf=long though its rule didn't fire
// in the week shown; on its rule's page with every alert of it still on;
// in the API, the overview's What to look at and the digest's text. With
// --long-firing 0, nowhere.
func TestStillFiringShown(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s := stuckServer(t, 72*time.Hour)
	h := s.Handler()
	cursor, err := s.l.Cursor(ctx)
	if err != nil || cursor.IsZero() {
		t.Fatalf("cursor %s, %v", cursor, err)
	}

	// The list: Stuck's alert began before this week, and is listed with
	// the rest, marked.
	v := rulesFor(t, s, "weeks=1")
	i := slices.IndexFunc(v.Rows, func(r ruleRow) bool { return r.Name == "Stuck" })
	if i < 0 {
		t.Fatalf("Stuck isn't listed over a week: %v (quiet %v)", rowNames(v.Rows), rowNames(v.Quiet))
	}
	x := v.Rows[i].StillFiring
	if x == nil || x.Alerts != 1 || !x.Longest.AtStart || x.Longest.Age < 5*24*time.Hour || x.Longest.Labels["service"] != "search" {
		t.Errorf("Stuck's row: %+v", x)
	}
	for _, r := range slices.Concat(v.Rows, v.Quiet) {
		if r.Name != "Stuck" && r.StillFiring != nil {
			t.Errorf("%s is called still firing: %+v", r.Name, r.StillFiring)
		}
	}
	if got := rowNames(rulesFor(t, s, "weeks=4&perf=long").Rows); !slices.Equal(got, []string{"Stuck"}) {
		t.Errorf("perf=long lists %v", got)
	}
	_, body, _ := get(t, h, "/rules?weeks=1")
	age := verdict.Age(x.Longest.Age)
	for _, want := range []string{`href="/rules/Stuck?weeks=1#still-firing"`, "Firing " + age + " or more", `{service=&#34;search&#34;}`, "on since ", " or before",
		"Still firing", "An alert of it has stayed on past the time set"} {
		if !strings.Contains(body, want) {
			t.Errorf("the list lacks %q", want)
		}
	}
	// Its weeks' numbers say it didn't fire, its alert having begun before
	// them: its badge says it is on, not that it didn't fire.
	if _, row, ok := strings.Cut(body, `<a href="/rules/Stuck?weeks=1">`); !ok {
		t.Error("no row for Stuck")
	} else if row, _, _ = strings.Cut(row, "</th>"); strings.Contains(row, "Didn&#39;t fire") {
		t.Errorf("Stuck's row says it didn't fire: %s", row)
	}

	// Its page: the alert, since when and how long, marked.
	_, body, _ = get(t, h, "/rules/Stuck")
	for _, want := range []string{`id="still-firing"`, "Its alerts on at the last run, judged or not, the longest on first: those on 3d or longer are marked.",
		age + " or more", "search</bdi>"} {
		if !strings.Contains(body, want) {
			t.Errorf("Stuck's page lacks %q", want)
		}
	}
	if _, body, _ = get(t, h, "/rules/Watchdog"); strings.Contains(body, `id="still-firing"`) {
		t.Error("the watchdog's page says it is still firing")
	}

	// The API: the bar, every alert still on, and the rule's line.
	_, body, _ = get(t, h, "/api/v1/rules?weeks=4")
	var api struct {
		LongFiring  time.Duration
		StillFiring []verdict.LongFiring
		Lines       []struct {
			Name        string
			StillFiring *struct {
				Alerts  int
				Longest verdict.LongFiring
			}
		}
	}
	if err := json.Unmarshal([]byte(body), &api); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	if api.LongFiring != 72*time.Hour || len(api.StillFiring) != 1 || api.StillFiring[0].Rule != "Stuck" || !api.StillFiring[0].AtStart ||
		api.StillFiring[0].Age != cursor.Sub(api.StillFiring[0].Start) {
		t.Errorf("API: %s", body)
	}
	for _, l := range api.Lines {
		if (l.StillFiring != nil) != (l.Name == "Stuck") || l.StillFiring != nil && l.StillFiring.Alerts != 1 {
			t.Errorf("API line %s: %+v", l.Name, l.StillFiring)
		}
	}

	// What to look at, on the overview; the digest says it in its own
	// section, not again in its list.
	_, body, _ = get(t, h, "/")
	for _, want := range []string{`href="/rules/Stuck#still-firing"`, "on for " + age + " or more, judged or not", "see why it is still on"} {
		if !strings.Contains(body, want) {
			t.Errorf("the overview lacks %q", want)
		}
	}
	to := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC) // the Monday before now
	from := to.AddDate(0, 0, -7)
	text, err := s.digestText(ctx, &verdict.Report{From: from, To: to}, nil, from, to, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "Still firing after 3d, whether judged or not:\n  Stuck {service=\"search\"} since ") || strings.Contains(text, "Watchdog {") ||
		strings.Contains(text, "- Still firing: Stuck") {
		t.Errorf("digest:\n%s", text)
	}
	look, err := s.lookBlockOf(ctx, &verdict.Report{From: from, To: to}, from, to, nil, time.UTC, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range look.Nums.Items {
		if it.Kind == "long-firing" {
			t.Errorf("the digest's list says %+v", it)
		}
	}

	// Off: nothing of it anywhere.
	off := stuckServer(t, 0)
	v = rulesFor(t, off, "weeks=1")
	for _, r := range slices.Concat(v.Rows, v.Quiet) {
		if r.StillFiring != nil {
			t.Errorf("--long-firing 0: %s marked", r.Name)
		}
	}
	if _, body, _ := get(t, off.Handler(), "/rules/Stuck"); strings.Contains(body, `id="still-firing"`) {
		t.Error("--long-firing 0: Stuck's page lists its alerts")
	}
	if _, body, _ := get(t, off.Handler(), "/"); strings.Contains(body, "#still-firing") {
		t.Error("--long-firing 0: the overview says it")
	}
	if _, body, _ := get(t, off.Handler(), "/rules?weeks=1"); strings.Contains(body, "perf=long") || strings.Contains(body, "Still firing") {
		t.Error("--long-firing 0: the list offers Still firing, or its legend says it")
	}
	if code, _, _ := get(t, h, "/rules?perf=long"); code != http.StatusOK {
		t.Errorf("perf=long: %d", code)
	}
}

// What says an alert is still firing is said in every language, the
// digest's section too, and the pages that say it pass the accessibility
// check. Not in parallel: it reads what every page found untranslated.
func TestStillFiringInEachLanguage(t *testing.T) {
	s := stuckServer(t, 72*time.Hour)
	missing.Lock()
	clear(missing.m)
	missing.Unlock()
	paths := []string{"/rules?weeks=1", "/rules?perf=long", "/rules/Stuck", "/"}
	pageA11y(t, s.Handler(), "", paths...)
	// A flag's name is code there, as TestFlagsAsCode holds of the pages
	// served with --long-firing off.
	skip := regexp.MustCompile(`(?s)<code[^>]*>.*?</code>|<pre[^>]*>.*?</pre>|<textarea[^>]*>.*?</textarea>|<title>.*?</title>|<style[^>]*>.*?</style>|<[^>]*>`)
	flag := regexp.MustCompile(`(^|[^\w-])--[a-z][a-z0-9-]*`)
	for _, n := range names {
		for _, p := range paths {
			r := httptest.NewRequest(http.MethodGet, p, nil)
			r.Header.Set("Accept-Language", n.Code)
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, r)
			for _, part := range strings.Split(skip.ReplaceAllString(w.Body.String(), "\x00"), "\x00") {
				if flag.MatchString(part) {
					t.Errorf("%s %s: a flag not as code: %q", n.Code, p, strings.TrimSpace(part))
				}
			}
		}
	}
	to := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	from := to.AddDate(0, 0, -7)
	for _, n := range names {
		s.cfg.Lang = n.Code
		text, err := s.digestText(context.Background(), &verdict.Report{From: from, To: to}, nil, from, to, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(text, "Stuck {service=\"search\"}") {
			t.Errorf("%s: the digest doesn't say Stuck:\n%s", n.Code, text)
		}
	}
	missing.Lock()
	for k := range missing.m {
		lang, msg, _ := strings.Cut(k, "\x00")
		t.Errorf("%s has no translation for %q", lang, msg)
	}
	missing.Unlock()
}
