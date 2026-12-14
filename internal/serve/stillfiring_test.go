package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/verdict"
)

// stuckRules are the shop's rule, a batch job's alert on the whole time
// (always), a watchdog's, whose condition reads no series, and one that
// reads a series and is on the whole time too, labelled severity="none",
// as kube-prometheus's InfoInhibitor.
const stuckRules = ruleFile + `  - name: batch
    rules:
      - alert: Stuck
        expr: always
        labels: {severity: ticket}
      - alert: Watchdog
        expr: vector(1)
      - alert: Inhibitor
        expr: always
        labels: {severity: none}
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
	// "Didn't fire" counts and picks the rules its badge is on, which
	// Stuck's isn't.
	badged := 0
	for _, r := range slices.Concat(v.Rows, v.Quiet) {
		if r.Perf == "silent" && r.StillFiring == nil {
			badged++
		}
	}
	if got := facetCount(v, "perf", "silent"); got != badged || badged == 0 {
		t.Errorf(`"Didn't fire" counts %d, its badge is on %d`, got, badged)
	}
	if got := rowNames(rulesFor(t, s, "weeks=1&perf=silent").Rows); slices.Contains(got, "Stuck") {
		t.Errorf("perf=silent lists Stuck: %v", got)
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
	for _, name := range []string{"Watchdog", "Inhibitor"} {
		if _, body, _ = get(t, h, "/rules/"+name); strings.Contains(body, `id="still-firing"`) || !strings.Contains(body, name) {
			t.Errorf("%s's page says it is still firing", name)
		}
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
	// The MCP rules tool over the week, which Stuck's alert began before:
	// still_firing beside the rules says it, as the API's does.
	for _, weeks := range []int{1, 4} {
		_, mo, err := s.toolRules(ctx, nil, rulesIn{Weeks: weeks})
		if err != nil {
			t.Fatal(err)
		}
		if mo.LongFiring != 72*time.Hour || mo.StillTotal != 1 || len(mo.StillFiring) != 1 || mo.StillFiring[0].Rule != "Stuck" || !mo.StillFiring[0].AtStart {
			t.Errorf("MCP rules, %d weeks: %+v of %d", weeks, mo.StillFiring, mo.StillTotal)
		}
		for _, r := range mo.Rules {
			if (r.StillFiring != nil) != (r.Name == "Stuck") {
				t.Errorf("MCP rules, %d weeks: %s %+v", weeks, r.Name, r.StillFiring)
			}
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
	// perf=long is then a value the filter doesn't know: left out, every
	// rule listed, no chip, as for any other.
	if v, all := rulesFor(t, off, "weeks=4&perf=long"), rulesFor(t, off, "weeks=4"); v.Shown != all.Shown || v.Shown == 0 || len(v.Chips) != 0 {
		t.Errorf("--long-firing 0, perf=long: %d rows of %d, chips %+v", v.Shown, all.Shown, v.Chips)
	}
	if _, mo, err := off.toolRules(ctx, nil, rulesIn{Weeks: 4}); err != nil || mo.StillFiring != nil || mo.LongFiring != 0 {
		t.Errorf("--long-firing 0: MCP rules %+v, %v", mo.StillFiring, err)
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

// facetCount is how many rules an option of a facet of the list says
// picking it would show.
func facetCount(v rulesList, param, value string) int {
	for _, f := range v.Facets {
		for _, o := range f.Options {
			if f.Param == param && o.Value == value {
				return o.Count
			}
		}
	}
	return -1
}

// A team's alerts still on are read of its rules before the cap, not
// picked from what the cap left: with another team's 600 on longer, the
// team's own five are on its rules list, the API, its What to look at and
// its digest, counted alone; everyone's are the cap's 500 of 605, a
// watchdog copied in with severity="none" left out.
func TestStillFiringOfATeam(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := server(t, func(c *Config) { c.LongFiring = 72 * time.Hour })
	day := 24 * time.Hour
	from, to := now.Add(-10*day), now.Add(-time.Hour)
	var fs []firing.Firing
	for i := range 600 {
		fs = append(fs, firing.Firing{Rule: "PodDown", Labels: map[string]string{"service": "app", "pod": fmt.Sprintf("app-%03d", i)}, Start: from.Add(time.Hour)})
	}
	for i := range 5 {
		fs = append(fs, firing.Firing{Rule: "QueueStuck", Labels: map[string]string{"service": "queue", "queue": fmt.Sprintf("q%d", i)}, Start: from.Add(2 * day)})
	}
	if err := s.l.Record(ctx, ledger.Found{From: from, To: to, Firings: fs, Run: ledger.Run{Kind: "backfill", Started: to, Finished: to, From: from, To: to}}, s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	// A watchdog copied in from where it fired, no rule read for it: meant
	// to be on, as every alert of it is labelled severity="none".
	if _, err := s.l.PutFirings(ctx, "alerts", from, from.Add(day), []firing.Firing{{Rule: "Watchdog", Labels: map[string]string{"severity": "none"}, Start: from}},
		ledger.FiringsCopier, s.cfg.Options); err != nil {
		t.Fatal(err)
	}
	for _, team := range []ledger.Team{{Name: "apps", Rules: "^PodDown$"}, {Name: "queues", Rules: "^QueueStuck$"}} {
		if _, err := s.l.PutTeam(ctx, team, "ana"); err != nil {
			t.Fatal(err)
		}
	}
	queues := teamOf(t, s, "queues")

	v := rulesFor(t, s, "team=queues")
	if v.StillFiringOf != 5 || len(v.StillFiring) != 5 || slices.ContainsFunc(v.StillFiring, func(l verdict.LongFiring) bool { return l.Rule != "QueueStuck" }) {
		t.Errorf("queues' list: %d of %d", len(v.StillFiring), v.StillFiringOf)
	}
	if i := slices.IndexFunc(v.Rows, func(r ruleRow) bool { return r.Name == "QueueStuck" }); i < 0 || v.Rows[i].StillFiring == nil || v.Rows[i].StillFiring.Alerts != 5 {
		t.Errorf("queues' row: %v", rowNames(v.Rows))
	}
	_, body, _ := get(t, s.Handler(), "/api/v1/rules?team=queues")
	var api struct {
		StillFiring   []verdict.LongFiring
		StillFiringOf int
	}
	if err := json.Unmarshal([]byte(body), &api); err != nil {
		t.Fatal(err)
	}
	if api.StillFiringOf != 5 || len(api.StillFiring) != 5 || api.StillFiring[0].Rule != "QueueStuck" {
		t.Errorf("queues' API: %d of %d", len(api.StillFiring), api.StillFiringOf)
	}
	items, _, err := s.lookItems(ctx, "en", &queues, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(items, func(it lookItem) bool {
		return slices.ContainsFunc(it.Lines, func(a action) bool { return a.Still && a.Rule == "QueueStuck" })
	}) {
		t.Errorf("queues' What to look at: %+v", items)
	}
	text, err := s.digestText(ctx, &verdict.Report{From: from, To: to}, nil, from, to, &queues)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, `QueueStuck {queue="q0", service="queue"} since `) || strings.Contains(text, "PodDown") {
		t.Errorf("queues' digest:\n%s", text)
	}

	// Everyone's: the cap's, and how many there are.
	if v := rulesFor(t, s, ""); v.StillFiringOf != 605 || len(v.StillFiring) != stillCap || v.StillFiring[0].Rule != "PodDown" ||
		slices.ContainsFunc(v.Rows, func(r ruleRow) bool { return r.Name == "Watchdog" && r.StillFiring != nil }) {
		t.Errorf("everyone's: %d of %d", len(v.StillFiring), v.StillFiringOf)
	}
}
