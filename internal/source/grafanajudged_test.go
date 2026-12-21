package source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/rules"
)

// The rules Lapilli can't replay, judged from what real Grafanas kept in
// their alert state history (docs/design/grafanajudged.md): every rule the
// recordings ran taken to read a data source the replay doesn't take, and
// judged under a name of its own, its alert name the title Grafana fired
// it under. Each firing is one GRAFANA_ALERTS has, under the rule's name,
// starting and ending at the same evaluation, and none other; a rule the
// history doesn't tell apart is judged by none of it. One whose title
// another of Grafana's rules has too, in another folder, is judged all the
// same, by its uid or its id as the history has them; and that other rule,
// judged too, has none of its firings.
func TestRealGrafanaJudged(t *testing.T) {
	ctx := context.Background()
	for _, c := range realHistories {
		t.Run(c.dir, func(t *testing.T) {
			alerts := c.alerts(t)
			alerts = slices.DeleteFunc(alerts, func(f firing.Firing) bool {
				return !f.Start.After(c.read) && (f.End.IsZero() || f.End.After(c.to)) // on all through what was read
			})
			var titles []string
			for _, f := range alerts {
				if !slices.Contains(titles, f.Rule) {
					titles = append(titles, f.Rule)
				}
			}
			slices.Sort(titles)
			uids := map[string]string{}
			for _, f := range alerts {
				uids[f.Rule] = f.Labels["grafana_rule_uid"]
			}
			named := func(title string) string { return title + " [judged]" }
			const unsupported = "its condition reads a mysql data source: only PromQL and LogQL are replayed"
			var rs []rules.Rule
			for _, title := range titles {
				rs = append(rs, rules.Rule{Name: named(title), Alert: title, UID: uids[title], Unsupported: unsupported})
			}
			// One title another of Grafana's rules has too, in another
			// folder, judged as well: it fired nothing.
			twin := titles[len(titles)-1]
			rs = append(rs, rules.Rule{Name: twin + " [other]", Alert: twin, UID: "other", Unsupported: unsupported})
			h := c.recorded(t, listedRule{ID: 1 << 40, UID: "other", Title: twin})
			where, err := h.Where(ctx)
			if err != nil || where.Serves != c.where {
				t.Fatalf("where: %+v %v", where, err)
			}
			j, err := h.Judge(ctx, where.Serves, rs, nil, nil, c.read, c.to)
			if err != nil || j.Passed != 0 {
				t.Fatalf("%+v %v", j.Passed, err)
			}
			var wantUnsure []string
			for _, u := range c.unsure {
				wantUnsure = append(wantUnsure, named(u))
			}
			if !slices.Equal(j.Unsure, wantUnsure) || len(j.Shared) != 0 {
				t.Errorf("unsure: %v, want %v; shared %v", j.Unsure, wantUnsure, j.Shared)
			}
			// GRAFANA_ALERTS as the history keeps an alert's labels: in
			// annotations, as their tags write them, tags_length too.
			var want []firing.Firing
			for _, f := range alerts {
				if slices.Contains(c.unsure, f.Rule) {
					continue
				}
				l := maps.Clone(f.Labels)
				delete(l, "grafana_rule_uid")
				if c.where == HistoryAnnotations {
					// Its alertname among them, as tags_length counts it.
					l["alertname"] = f.Rule
					l, _ = tagLabels(grafanaTags(l, 500))
					delete(l, "alertname")
				}
				f.Rule, f.Labels = named(f.Rule), l
				want = append(want, f)
			}
			got := within(j.Firings, c.from, c.to)
			wanted := within(want, c.from, c.to)
			var differ []string
			for _, l := range got {
				if !slices.Contains(wanted, l) {
					differ = append(differ, "only judged: "+l)
				}
			}
			for _, l := range wanted {
				if !slices.Contains(got, l) {
					differ = append(differ, "only in GRAFANA_ALERTS: "+l)
				}
			}
			if len(differ) > 0 || len(got) == 0 {
				t.Errorf("%d judged, %d in GRAFANA_ALERTS; %d differ:\n%s", len(got), len(wanted), len(differ), strings.Join(differ, "\n"))
			} else {
				t.Logf("%d firings of %d rules judged, every one as GRAFANA_ALERTS has it", len(got), len(titles)-len(wantUnsure))
			}
			for _, f := range j.Firings {
				if !strings.HasSuffix(f.Rule, " [judged]") {
					t.Fatalf("judged under %q", f.Rule)
				}
			}
		})
	}
}

// A read past the history's bounds judges nothing of what it can't hold:
// the changes of every rule are past MaxChanges, and so are the rule's own,
// read alone, which leaves it Over, with no firing, and no error.
func TestGrafanaJudgedBounds(t *testing.T) {
	c := realHistories[0]
	h := c.recorded(t)
	// A rule the recording has firings of, by the uid and the title its alerts
	// carry, which the recording's list of rules gives an id.
	alert := c.alerts(t)[0]
	rs := []rules.Rule{{Name: alert.Rule, UID: alert.Labels["grafana_rule_uid"], Unsupported: "its condition reads a mysql data source: only PromQL and LogQL are replayed"}}
	was := MaxChanges
	t.Cleanup(func() { MaxChanges = was })
	// Within the bound, the rule is judged: it has firings.
	if j, err := h.Judge(context.Background(), HistoryAnnotations, rs, nil, nil, c.read, c.to); err != nil || len(j.Firings) == 0 || len(j.Over) != 0 {
		t.Fatalf("within the bound: %d firings, over %v, %v", len(j.Firings), j.Over, err)
	}
	// Its changes alone are past a bound of one.
	MaxChanges = 1
	j, err := h.Judge(context.Background(), HistoryAnnotations, rs, nil, nil, c.read, c.to)
	if err != nil || len(j.Firings) != 0 || !slices.Equal(j.Over, []string{alert.Rule}) || len(j.Unsure) != 0 {
		t.Fatalf("%d firings, over %v, unsure %v, %v", len(j.Firings), j.Over, j.Unsure, err)
	}
}

// Kept in Loki, each change carries its rule's uid: a rule of a judged
// rule's title in another folder, read with it or not, has none of its
// changes, and the judged rule isn't shared, even where the other's alert
// has the labels of its own. Where the changes carry no uid, as the
// history then says nothing of which rule fired, a title two rules of
// every version given (ever) have is neither's; one only the judged rule
// has is judged by its name; and one the read holds no change of is the
// judged rule's, which fired nothing.
func TestGrafanaJudgedByUID(t *testing.T) {
	line := func(m int, uid, from, to string) fakeLine {
		l := map[string]any{"schemaVersion": 1, "previous": from, "current": to, "ruleTitle": "Orders slow", "fingerprint": uid + "-orders",
			"labels": map[string]any{"alertname": "Orders slow", "service": "orders"}}
		if uid != "" {
			l["ruleUID"] = uid
		}
		return fakeLine{min_(m).UnixMilli(), uid, l}
	}
	const unsupported = "its condition reads a mysql data source: only PromQL and LogQL are replayed"
	mine := rules.Rule{Name: "Orders slow", UID: "orders", Unsupported: unsupported}
	theirs := rules.Rule{Name: "Orders slow [Elsewhere]", Alert: "Orders slow", UID: "elsewhere"}
	for _, c := range []struct {
		what      string
		uid       string
		all, ever []rules.Rule
		want      string
		shared    bool
		quiet     bool // the read holds no change of the title, but another's
	}{
		{what: "told, the other rule read", uid: "elsewhere", all: []rules.Rule{mine, theirs}, want: "Orders slow map[service:orders] 07:01-07:09"},
		{what: "told, the other rule never read", uid: "elsewhere", all: []rules.Rule{mine}, want: "Orders slow map[service:orders] 07:01-07:09"},
		{what: "untold, the other rule of a version across the read", all: []rules.Rule{mine}, ever: []rules.Rule{theirs}, shared: true},
		{what: "untold, no other rule", all: []rules.Rule{mine}, want: "Orders slow map[service:orders] 07:01-07:09"},
		{what: "untold, no change of it", all: []rules.Rule{mine}, ever: []rules.Rule{theirs}, quiet: true},
	} {
		g := &fakeGrafana{settings: `{"unifiedAlerting": {"alertStateHistoryBackend": "loki"}}`}
		mineUID := ""
		if c.uid != "" {
			mineUID = "orders"
		}
		g.lines = []fakeLine{
			line(1, mineUID, "Normal", "Alerting"),
			line(9, mineUID, "Alerting", "Normal"),
		}
		if c.uid != "" {
			// The other rule's alert, of the same labels, on and off while
			// the judged rule's is on.
			g.lines = append(g.lines, line(3, c.uid, "Normal", "Alerting"), line(4, c.uid, "Alerting", "Normal"))
		}
		if c.quiet {
			for i := range g.lines {
				g.lines[i].line["labels"] = map[string]any{"alertname": "Stock low", "service": "orders"}
				g.lines[i].line["ruleTitle"] = "Stock low"
			}
		}
		h, _ := g.start(t)
		j, err := h.Judge(context.Background(), HistoryLoki, []rules.Rule{mine}, c.all, c.ever, min_(0), min_(10))
		if err != nil {
			t.Fatalf("%s: %v", c.what, err)
		}
		if got := firingsOf(j.Firings); got != c.want || len(j.Unsure) != 0 || (len(j.Shared) == 1) != c.shared {
			t.Errorf("%s: firings %q, unsure %v, shared %v", c.what, got, j.Unsure, j.Shared)
		}
	}
}

// In annotations, each change carries its rule's id, and its title now:
// the judged rule's id is the one Grafana lists its uid with now, asked
// once a read. A change of another id, of a rule since deleted, renamed,
// read with it or in a folder the token doesn't read, is none of the
// judged rule's, whether the judged rule changes state in the read or not.
// A rule Grafana lists no more, lists under another title (renamed since
// the rules were read), lists twice, or lists with an id it lists another
// rule with too, is unsure.
func TestGrafanaJudgedByID(t *testing.T) {
	note := func(id int64, m int, alertID int64, title, from, to string) annotation {
		return annotation{ID: id, AlertID: alertID, AlertName: title, PrevState: from, NewState: to, Time: min_(m).UnixMilli(),
			Tags: []string{"alertname:Orders slow", "service:orders"}}
	}
	const unsupported = "its condition reads a mysql data source: only PromQL and LogQL are replayed"
	mine := rules.Rule{Name: "Orders slow", UID: "orders", Unsupported: unsupported}
	theirs := rules.Rule{Name: "Orders slow [Elsewhere]", Alert: "Orders slow", UID: "elsewhere"}
	listed := []listedRule{{7, "orders", "Orders slow"}, {9, "elsewhere", "Orders slow"}}
	const judged = "Orders slow map[service:orders] 07:01-07:09"
	for _, c := range []struct {
		what   string
		quiet  bool   // the judged rule changes state in none of the read
		other  bool   // the other rule's changes are read
		title  string // the other rule's title now
		all    []rules.Rule
		listed []listedRule
		want   string
		unsure bool
	}{
		{what: "its changes alone", all: []rules.Rule{mine}, listed: listed[:1], want: judged},
		{what: "the other rule deleted", other: true, title: "", all: []rules.Rule{mine}, listed: listed[:1], want: judged},
		{what: "the other rule renamed", other: true, title: "Orders slower", all: []rules.Rule{mine}, listed: []listedRule{listed[0], {9, "elsewhere", "Orders slower"}}, want: judged},
		{what: "two rules of the title now", other: true, title: "Orders slow", all: []rules.Rule{mine, theirs}, listed: listed, want: judged},
		{what: "the other rule in a folder the token doesn't read", other: true, title: "Orders slow", all: []rules.Rule{mine}, listed: listed[:1], want: judged},
		{what: "the other rule in a folder the token doesn't read, the judged rule quiet", quiet: true, other: true, title: "Orders slow", all: []rules.Rule{mine}, listed: listed[:1]},
		{what: "the judged rule renamed since the rules were read", all: []rules.Rule{mine}, listed: []listedRule{{7, "orders", "Orders slower"}}, unsure: true},
		{what: "the judged rule listed no more", all: []rules.Rule{mine}, listed: listed[1:], unsure: true},
		{what: "the judged rule listed twice", all: []rules.Rule{mine}, listed: []listedRule{listed[0], {8, "orders", "Orders slow"}}, unsure: true},
		{what: "the judged rule's id listed with another rule too", all: []rules.Rule{mine}, listed: []listedRule{listed[0], {7, "elsewhere", "Orders slower"}}, unsure: true},
		{what: "the judged rule's id listed with another rule too, before it", all: []rules.Rule{mine}, listed: []listedRule{{7, "elsewhere", "Stock low"}, listed[0]}, unsure: true},
	} {
		g := &fakeGrafana{settings: `{"buildInfo": {"version": "12.4.14"}, "unifiedAlerting": {"alertStateHistoryBackend": "annotations"}}`, listed: c.listed}
		if !c.quiet {
			g.notes = []annotation{note(1, 1, 7, "Orders slow", "Normal", "Alerting"), note(4, 9, 7, "Orders slow", "Alerting", "Normal")}
		}
		if c.other {
			g.notes = append(g.notes, note(2, 3, 9, c.title, "Normal", "Alerting"), note(3, 4, 9, c.title, "Alerting", "Normal"))
		}
		h, _ := g.start(t)
		j, err := h.Judge(context.Background(), HistoryAnnotations, []rules.Rule{mine}, c.all, nil, min_(0), min_(10))
		if err != nil {
			t.Fatalf("%s: %v", c.what, err)
		}
		if got := firingsOf(j.Firings); got != c.want || (len(j.Unsure) == 1) != c.unsure || !slices.Equal(j.Unlisted, j.Unsure) || len(j.Shared) != 0 {
			t.Errorf("%s: firings %q, unsure %v, unlisted %v, shared %v", c.what, got, j.Unsure, j.Unlisted, j.Shared)
		}
		if n := countAsked(g, "/api/v1/provisioning/alert-rules"); n != 1 {
			t.Errorf("%s: its rules listed %d times", c.what, n)
		}
	}
}

// A change the read passes over leaves unsure the rule it says it is of,
// not its name: one of another rule of the judged rule's title, in a
// folder the token doesn't read, takes nothing from the judged rule,
// whether the judged rule changes state in the read or not. One of the
// judged rule's own, or one that says no rule, leaves it unsure. Here a
// change is passed over for two labels Grafana's tags keep under one name
// (team:a and team_a), or, in Loki, a state Grafana has no name for.
func TestGrafanaJudgedPassedOverByRule(t *testing.T) {
	const unsupported = "its condition reads a mysql data source: only PromQL and LogQL are replayed"
	mine := rules.Rule{Name: "Orders slow", UID: "orders", Unsupported: unsupported}
	const judged = "Orders slow map[service:orders] 07:01-07:09"
	for _, c := range []struct {
		what   string
		of     int64 // the rule the change passed over says, by id; in Loki, its uid
		quiet  bool  // the judged rule changes state in none of the read
		want   string
		unsure bool
	}{
		{what: "another rule's", of: 9, want: judged},
		{what: "another rule's, the judged rule quiet", of: 9, quiet: true},
		{what: "the judged rule's own", of: 7, unsure: true},
		{what: "the judged rule's own, the judged rule quiet", of: 7, quiet: true, unsure: true},
		{what: "of no rule", of: 0, unsure: true},
	} {
		t.Run("annotations, "+c.what, func(t *testing.T) {
			g := &fakeGrafana{settings: `{"buildInfo": {"version": "12.4.14"}, "unifiedAlerting": {"alertStateHistoryBackend": "annotations"}}`,
				listed: []listedRule{{7, "orders", "Orders slow"}}} // the other rule, id 9, isn't listed
			if !c.quiet {
				a, b := note(1, min_(1), "Orders slow", "Normal", "Alerting", "service", "orders"), note(2, min_(9), "Orders slow", "Alerting", "Normal", "service", "orders")
				a.AlertID, b.AlertID = 7, 7
				g.notes = []annotation{a, b}
			}
			x, y := note(3, min_(3), "Orders slow", "Normal", "Alerting", "team:a", "1", "team_a", "2"), note(4, min_(4), "Orders slow", "Alerting", "Normal", "team:a", "1", "team_a", "2")
			if !slices.Equal(x.Tags, []string{"alertname:Orders slow", "team_a:1", "team_a:2"}) {
				t.Fatalf("tags %q", x.Tags)
			}
			x.AlertID, y.AlertID = c.of, c.of
			g.notes = append(g.notes, x, y)
			h, _ := g.start(t)
			j, err := h.Judge(context.Background(), HistoryAnnotations, []rules.Rule{mine}, []rules.Rule{mine}, nil, min_(0), min_(10))
			if err != nil {
				t.Fatal(err)
			}
			if got := firingsOf(j.Firings); got != c.want || (len(j.Unsure) == 1) != c.unsure || len(j.Unlisted) != 0 || j.Passed != 2 {
				t.Errorf("firings %q, unsure %v, unlisted %v, passed %d", got, j.Unsure, j.Unlisted, j.Passed)
			}
		})
		t.Run("loki, "+c.what, func(t *testing.T) {
			line := func(m int, uid, from, to, service string) fakeLine {
				l := map[string]any{"schemaVersion": 1, "previous": from, "current": to, "ruleTitle": "Orders slow", "fingerprint": uid + "-" + service,
					"labels": map[string]any{"alertname": "Orders slow", "service": service}}
				if uid != "" {
					l["ruleUID"] = uid
				}
				return fakeLine{min_(m).UnixMilli(), uid, l}
			}
			uid := map[int64]string{9: "elsewhere", 7: "orders"}[c.of]
			g := &fakeGrafana{settings: `{"unifiedAlerting": {"alertStateHistoryBackend": "loki"}}`}
			if !c.quiet {
				g.lines = []fakeLine{line(1, "orders", "Normal", "Alerting", "orders"), line(9, "orders", "Alerting", "Normal", "orders")}
			}
			g.lines = append(g.lines, line(3, uid, "Normal", "Exploding", "payments"))
			h, _ := g.start(t)
			j, err := h.Judge(context.Background(), HistoryLoki, []rules.Rule{mine}, []rules.Rule{mine}, nil, min_(0), min_(10))
			if err != nil {
				t.Fatal(err)
			}
			if got := firingsOf(j.Firings); got != c.want || (len(j.Unsure) == 1) != c.unsure || j.Passed != 1 {
				t.Errorf("firings %q, unsure %v, passed %d", got, j.Unsure, j.Passed)
			}
		})
	}
}

// countAsked is how many requests g was asked of path.
func countAsked(g *fakeGrafana, path string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, a := range g.asked {
		if p, _, _ := strings.Cut(a, "?"); p == path {
			n++
		}
	}
	return n
}

// However many rules of a title shared are judged, each is judged by its
// id, Grafana's rules listed once: none is left out, as none is asked of
// alone.
func TestGrafanaJudgedManyShared(t *testing.T) {
	const n = 250
	const unsupported = "its condition reads a mysql data source: only PromQL and LogQL are replayed"
	g := &fakeGrafana{settings: `{"buildInfo": {"version": "12.4.14"}, "unifiedAlerting": {"alertStateHistoryBackend": "annotations"}}`}
	var rs, all []rules.Rule
	for i := range n {
		title := fmt.Sprintf("Rule %03d", i)
		uid, id := fmt.Sprintf("j%03d", i), int64(1000+i)
		r := rules.Rule{Name: title, UID: uid, Unsupported: unsupported}
		rs = append(rs, r)
		// Another rule of the title in another folder, paused.
		other := rules.Rule{Name: title + " [Elsewhere]", Alert: title, UID: fmt.Sprintf("o%03d", i)}
		all = append(all, r, other)
		g.listed = append(g.listed, listedRule{id, uid, title}, listedRule{id + 5000, other.UID, title})
		a := note(int64(2*i+1), min_(1), title, "Normal", "Alerting", "service", "x")
		b := note(int64(2*i+2), min_(2), title, "Alerting", "Normal", "service", "x")
		a.AlertID, b.AlertID = id, id
		g.notes = append(g.notes, a, b)
	}
	h, _ := g.start(t)
	j, err := h.Judge(context.Background(), HistoryAnnotations, rs, all, nil, min_(0), min_(10))
	if err != nil {
		t.Fatal(err)
	}
	if len(j.Firings) != n || len(j.Shared)+len(j.Unsure) != 0 {
		t.Errorf("%d firings of %d rules, shared %v, unsure %v", len(j.Firings), n, j.Shared, j.Unsure)
	}
	if got := countAsked(g, "/api/v1/provisioning/alert-rules"); got != 1 {
		t.Errorf("its rules listed %d times", got)
	}
}

// Grafana's list of its rules is asked within the reader's bounds, beside
// the history: past what the read of the history leaves of its requests or
// its bytes of answers, it fails as too many, and no rule is judged. Given
// a RuleIDs, the reads that share it list the rules once.
func TestGrafanaJudgedListWithinBounds(t *testing.T) {
	const unsupported = "its condition reads a mysql data source: only PromQL and LogQL are replayed"
	mine := rules.Rule{Name: "Orders slow", UID: "orders", Unsupported: unsupported}
	start := func(t *testing.T) (*fakeGrafana, GrafanaHistory) {
		g := &fakeGrafana{settings: `{"buildInfo": {"version": "12.4.14"}, "unifiedAlerting": {"alertStateHistoryBackend": "annotations"}}`,
			listed: []listedRule{{7, "orders", "Orders slow"}}}
		a, b := note(1, min_(1), "Orders slow", "Normal", "Alerting", "service", "orders"), note(2, min_(9), "Orders slow", "Alerting", "Normal", "service", "orders")
		a.AlertID, b.AlertID = 7, 7
		g.notes = []annotation{a, b}
		h, _ := g.start(t)
		return g, h
	}
	judge := func(h GrafanaHistory) (FromHistory, error) {
		return h.Judge(context.Background(), HistoryAnnotations, []rules.Rule{mine}, nil, nil, min_(0), min_(10))
	}
	t.Run("requests", func(t *testing.T) {
		_, h := start(t)
		was := historyRequests
		t.Cleanup(func() { historyRequests = was })
		historyRequests = 1 // the history's one page
		// Grafana's list of its rules is asked within the whole of the
		// bounds, once, whatever the read of the history left of them: the
		// changes read are judged.
		if j, err := judge(h); err != nil || len(j.Firings) != 1 || len(j.Over) != 0 {
			t.Errorf("%d firings, over %v, %v", len(j.Firings), j.Over, err)
		}
	})
	t.Run("bytes", func(t *testing.T) {
		_, h := start(t)
		page, err := h.client().Get(context.Background(), "/api/annotations?from=0&limit=1000&to="+strconv.FormatInt(min_(10).UnixMilli(), 10)+"&type=alert", historyBody)
		if err != nil {
			t.Fatal(err)
		}
		was := historyBytes
		t.Cleanup(func() { historyBytes = was })
		historyBytes = int64(len(page)) + 10 // the history's page, and not the list
		// Grafana's list of its rules is asked within the whole of the
		// bounds, once, whatever the read of the history left of them: the
		// changes read are judged.
		if j, err := judge(h); err != nil || len(j.Firings) != 1 || len(j.Over) != 0 {
			t.Errorf("%d firings, over %v, %v", len(j.Firings), j.Over, err)
		}
		historyBytes = was
		if j, err := judge(h); err != nil || firingsOf(j.Firings) != "Orders slow map[service:orders] 07:01-07:09" {
			t.Errorf("within the bounds: %q, %v", firingsOf(j.Firings), err)
		}
	})
	t.Run("once", func(t *testing.T) {
		g, h := start(t)
		h.IDs = &RuleIDs{}
		for range 3 {
			if j, err := judge(h); err != nil || len(j.Firings) != 1 {
				t.Fatalf("%d firings, %v", len(j.Firings), err)
			}
		}
		if n := countAsked(g, "/api/v1/provisioning/alert-rules"); n != 1 {
			t.Errorf("its rules listed %d times", n)
		}
	})
}

// A list of Grafana's rules that isn't one, or holds more than MaxRules,
// can't be used: no rule is judged.
func TestGrafanaJudgedListBounds(t *testing.T) {
	const unsupported = "its condition reads a mysql data source: only PromQL and LogQL are replayed"
	mine := rules.Rule{Name: "Orders slow", UID: "orders", Unsupported: unsupported}
	for what, body := range map[string]string{
		"not a list":     `{"id": 7, "uid": "orders", "title": "Orders slow"}`,
		"too many rules": "[" + strings.Repeat(`{},`, MaxRules) + `{"id": 7, "uid": "orders", "title": "Orders slow"}]`,
	} {
		g := &fakeGrafana{settings: `{"buildInfo": {"version": "12.4.14"}, "unifiedAlerting": {"alertStateHistoryBackend": "annotations"}}`}
		a, b := note(1, min_(1), "Orders slow", "Normal", "Alerting"), note(2, min_(2), "Orders slow", "Alerting", "Normal")
		a.AlertID, b.AlertID = 7, 7
		g.notes = []annotation{a, b}
		h, srv := g.start(t)
		srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/provisioning/alert-rules" {
				io.WriteString(w, body)
				return
			}
			g.ServeHTTP(w, r)
		})
		j, err := h.Judge(context.Background(), HistoryAnnotations, []rules.Rule{mine}, nil, nil, min_(0), min_(10))
		if !errors.Is(err, ErrUnusable) || len(j.Firings) != 0 {
			t.Errorf("%s: %d firings, %v", what, len(j.Firings), err)
		}
	}
}

// Grafana 13.4 writes an annotation with its rule's uid beside its id, and
// filters by alertUID alone: two rules of one title are told apart by
// their uids, in the whole read and, where that is past the bounds, in each
// rule's read alone, whose request carries alertUID (and alertId too, for a
// Grafana before 13.4). The uid alone is enough: the ids are left out here,
// but where a case says it has them.
func TestGrafanaJudgedByAnnotationUID(t *testing.T) {
	note := func(id int64, m int, uid, from, to string) annotation {
		return annotation{ID: id, AlertUID: uid, AlertName: "Orders slow", PrevState: from, NewState: to, Time: min_(m).UnixMilli(),
			Tags: []string{"alertname:Orders slow", "service:orders"}}
	}
	const unsupported = "its condition reads a mysql data source: only PromQL and LogQL are replayed"
	mine := rules.Rule{Name: "Orders slow", UID: "orders", Unsupported: unsupported}
	theirs := rules.Rule{Name: "Orders slow [Elsewhere]", Alert: "Orders slow", UID: "elsewhere", Unsupported: unsupported}
	newGrafana := func() *fakeGrafana {
		return &fakeGrafana{from134: true, settings: `{"buildInfo": {"version": "13.4.0"}, "unifiedAlerting": {"alertStateHistoryBackend": "annotations"}}`,
			listed: []listedRule{{7, "orders", "Orders slow"}, {9, "elsewhere", "Orders slow"}},
			notes: []annotation{note(1, 1, "orders", "Normal", "Alerting"), note(2, 3, "elsewhere", "Normal", "Alerting"),
				note(3, 5, "elsewhere", "Alerting", "Normal"), note(4, 9, "orders", "Alerting", "Normal")}}
	}
	const mineFired, theirsFired = "Orders slow map[service:orders] 07:01-07:09", "Orders slow [Elsewhere] map[service:orders] 07:03-07:05"
	t.Run("whole read", func(t *testing.T) {
		g := newGrafana()
		h, _ := g.start(t)
		j, err := h.Judge(context.Background(), HistoryAnnotations, []rules.Rule{mine, theirs}, nil, nil, min_(0), min_(10))
		if err != nil || firingsOf(j.Firings) != mineFired+"\n"+theirsFired || len(j.Unsure)+len(j.Shared) != 0 {
			t.Fatalf("%q, unsure %v, shared %v, %v", firingsOf(j.Firings), j.Unsure, j.Shared, err)
		}
		if n := countAsked(g, "/api/v1/provisioning/alert-rules"); n != 1 {
			t.Errorf("its rules listed %d times", n)
		}
	})
	t.Run("the id beside the uid, as 13.4.0 writes them", func(t *testing.T) {
		g := newGrafana()
		for i := range g.notes {
			g.notes[i].AlertID = map[string]int64{"orders": 7, "elsewhere": 9}[g.notes[i].AlertUID]
		}
		// The first from before the upgrade, not yet given its uid: one
		// alert with the change that ends it.
		g.notes[0].AlertUID = ""
		h, _ := g.start(t)
		j, err := h.Judge(context.Background(), HistoryAnnotations, []rules.Rule{mine, theirs}, nil, nil, min_(0), min_(10))
		if err != nil || firingsOf(j.Firings) != mineFired+"\n"+theirsFired || len(j.Unsure)+len(j.Shared) != 0 {
			t.Fatalf("%q, unsure %v, shared %v, %v", firingsOf(j.Firings), j.Unsure, j.Shared, err)
		}
	})
	t.Run("a change with an id alone still needs the list", func(t *testing.T) {
		g := newGrafana()
		g.notes[0] = annotation{ID: 1, AlertID: 7, AlertName: "Orders slow", PrevState: "Normal", NewState: "Alerting", Time: min_(1).UnixMilli(), Tags: g.notes[0].Tags}
		h, _ := g.start(t)
		j, err := h.Judge(context.Background(), HistoryAnnotations, []rules.Rule{mine, theirs}, nil, nil, min_(0), min_(10))
		if err != nil || firingsOf(j.Firings) != mineFired+"\n"+theirsFired || countAsked(g, "/api/v1/provisioning/alert-rules") != 1 {
			t.Fatalf("%q, unsure %v, %v", firingsOf(j.Firings), j.Unsure, err)
		}
	})
	t.Run("each read alone", func(t *testing.T) {
		g := newGrafana()
		// A noisy rule of another title, judged by nothing, puts the whole
		// read past the bound.
		for i := range 4 {
			n := note(int64(10+i), 2+i, "noisy", "Normal", "Alerting")
			n.AlertName, n.Tags = "Noisy", []string{"alertname:Noisy", "service:orders"}
			g.notes = append(g.notes, n)
		}
		h, _ := g.start(t)
		was := MaxChanges
		t.Cleanup(func() { MaxChanges = was })
		MaxChanges = 6
		j, err := h.Judge(context.Background(), HistoryAnnotations, []rules.Rule{mine, theirs}, nil, nil, min_(0), min_(10))
		if err != nil || firingsOf(j.Firings) != mineFired+"\n"+theirsFired || len(j.Over)+len(j.Unsure) != 0 {
			t.Fatalf("%q, over %v, unsure %v, %v", firingsOf(j.Firings), j.Over, j.Unsure, err)
		}
		for _, want := range []string{"alertUID=orders", "alertUID=elsewhere"} {
			if !slices.ContainsFunc(g.asked, func(a string) bool { return strings.Contains(a, want) }) {
				t.Errorf("no request with %s: %v", want, g.asked)
			}
		}
		if !slices.ContainsFunc(g.asked, func(a string) bool { return strings.Contains(a, "alertId=7") }) {
			t.Errorf("no request with the rule's id, for a Grafana before 13.4: %v", g.asked)
		}
	})
}

// A rule renamed in Grafana since its rules were read is unsure, on
// Grafana 13.4's changes (which say its uid) as on the older, whose id it
// is the list that gives: its later firings are under a title that isn't
// the one it is judged by.
func TestGrafanaJudgedRenamedByUID(t *testing.T) {
	mine := rules.Rule{Name: "Orders slow", UID: "orders", Unsupported: "its condition reads a mysql data source: only PromQL and LogQL are replayed"}
	for _, c := range []struct {
		what   string
		listed []listedRule
		unsure bool
	}{
		{"listed as it is", []listedRule{{7, "orders", "Orders slow"}}, false},
		{"renamed", []listedRule{{7, "orders", "Orders slower"}}, true},
		{"deleted", nil, true},
	} {
		g := &fakeGrafana{from134: true, listed: c.listed, settings: `{"buildInfo": {"version": "13.4.0"}, "unifiedAlerting": {"alertStateHistoryBackend": "annotations"}}`}
		for _, n := range []annotation{note(1, min_(1), "Orders slow", "Normal", "Alerting", "service", "orders"), note(2, min_(9), "Orders slow", "Alerting", "Normal", "service", "orders")} {
			n.AlertUID = "orders"
			g.notes = append(g.notes, n)
		}
		h, _ := g.start(t)
		j, err := h.Judge(context.Background(), HistoryAnnotations, []rules.Rule{mine}, nil, nil, min_(0), min_(10))
		if err != nil || (len(j.Unsure) == 1) != c.unsure || (len(j.Firings) == 1) == c.unsure {
			t.Errorf("%s: %q, unsure %v, unlisted %v, %v", c.what, firingsOf(j.Firings), j.Unsure, j.Unlisted, err)
		}
	}
}

// Where one rule's read alone is answered HTTP 400 (Grafana 13.4 does for an
// alertUID that fails its check of a name), that rule is Failed and the
// others are judged.
func TestGrafanaJudgedApartBadUID(t *testing.T) {
	const unsupported = "its condition reads a mysql data source: only PromQL and LogQL are replayed"
	good := rules.Rule{Name: "Orders slow", UID: "orders", Unsupported: unsupported}
	bad := rules.Rule{Name: "Stock low", UID: "bad uid!", Unsupported: unsupported}
	g := &fakeGrafana{from134: true, badUID: "bad uid!", settings: `{"buildInfo": {"version": "13.4.0"}, "unifiedAlerting": {"alertStateHistoryBackend": "annotations"}}`,
		listed: []listedRule{{7, "orders", "Orders slow"}, {8, "bad uid!", "Stock low"}}}
	next := int64(1)
	for _, r := range []struct{ title, uid string }{{"Orders slow", "orders"}, {"Stock low", "bad uid!"}, {"Noisy", "noisy"}} {
		for i := range 4 {
			from, to := "Normal", "Alerting"
			if i%2 == 1 {
				from, to = to, from
			}
			n := note(next, min_(1+i), r.title, from, to, "service", "x")
			n.AlertUID = r.uid
			g.notes = append(g.notes, n)
			next++
		}
	}
	h, _ := g.start(t)
	was := MaxChanges
	t.Cleanup(func() { MaxChanges = was })
	MaxChanges = 10
	j, err := h.Judge(context.Background(), HistoryAnnotations, []rules.Rule{good, bad}, nil, nil, min_(0), min_(10))
	if err != nil || !slices.Equal(j.Failed, []string{"Stock low"}) || len(j.Firings) != 2 || j.Firings[0].Rule != "Orders slow" {
		t.Errorf("%q, failed %v, over %v, %v", firingsOf(j.Firings), j.Failed, j.Over, err)
	}
}

// Two alerts of one rule whose labels, written as name=value, are the
// same string ({a: "b=c"} and {"a=b": "c"}) are two, whichever way the
// changes say their rule.
func TestGrafanaJudgedKeysDontCollide(t *testing.T) {
	mine := rules.Rule{Name: "Orders slow", UID: "orders", Unsupported: "its condition reads a mysql data source: only PromQL and LogQL are replayed"}
	g := &fakeGrafana{from134: true, listed: []listedRule{{7, "orders", "Orders slow"}}, settings: `{"buildInfo": {"version": "13.4.0"}, "unifiedAlerting": {"alertStateHistoryBackend": "annotations"}}`}
	add := func(id int64, m int, to string, labels ...string) {
		from := "Normal"
		if to == "Normal" {
			from = "Alerting"
		}
		n := note(id, min_(m), "Orders slow", from, to, labels...)
		n.AlertUID = "orders"
		g.notes = append(g.notes, n)
	}
	// One alert is on from 1 to 3, the other from 2 to 4.
	add(1, 1, "Alerting", "a", "b=c")
	add(2, 2, "Alerting", "a=b", "c")
	add(3, 3, "Normal", "a", "b=c")
	add(4, 4, "Normal", "a=b", "c")
	h, _ := g.start(t)
	j, err := h.Judge(context.Background(), HistoryAnnotations, []rules.Rule{mine}, nil, nil, min_(0), min_(10))
	if err != nil || len(j.Firings) != 2 || len(j.Unsure) != 0 {
		t.Fatalf("%q, unsure %v, %v", firingsOf(j.Firings), j.Unsure, err)
	}
}

// A rule judged under a name past what a reader keeps an alert by (names
// are lengthened to tell rules of one title apart) still has one alert
// across rows that say its rule by an id (before Grafana 13.4) and rows
// that say its uid.
func TestGrafanaJudgedLongNameOneAlert(t *testing.T) {
	mine := rules.Rule{Name: "Orders slow [" + strings.Repeat("x", 2000) + "]", Alert: "Orders slow", UID: "orders",
		Unsupported: "its condition reads a mysql data source: only PromQL and LogQL are replayed"}
	g := &fakeGrafana{from134: true, listed: []listedRule{{7, "orders", "Orders slow"}}, settings: `{"buildInfo": {"version": "13.4.0"}, "unifiedAlerting": {"alertStateHistoryBackend": "annotations"}}`}
	on := note(1, min_(1), "Orders slow", "Normal", "Alerting", "service", "orders")
	on.AlertID = 7
	off := note(2, min_(9), "Orders slow", "Alerting", "Normal", "service", "orders")
	off.AlertUID = "orders"
	g.notes = []annotation{on, off}
	h, _ := g.start(t)
	j, err := h.Judge(context.Background(), HistoryAnnotations, []rules.Rule{mine}, nil, nil, min_(0), min_(10))
	if err != nil || len(j.Firings) != 1 || j.Firings[0].End.IsZero() || len(j.Unsure) != 0 {
		t.Errorf("%q, unsure %v, %v", firingsOf(j.Firings), j.Unsure, err)
	}
}
