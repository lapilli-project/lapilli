package source

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"lapilli.dev/internal/rules"
)

// The reads of a Judge past the reader's bounds, each rule's alone, are held
// together to what the reader reads at once: its requests and bytes, the
// full read's among them, and the changes, alerts and labels they keep.

const apartUnsupported = "its condition reads a mysql data source: only PromQL and LogQL are replayed"

// apartFlips is how many times a rule's alert goes on and off, from minute at.
type apartFlips struct {
	rule string
	n    int
	at   int
}

// apartRules are rules judged from the history, titles each, of the uid
// "u-"+title.
func apartRules(titles ...string) []rules.Rule {
	var rs []rules.Rule
	for _, t := range titles {
		rs = append(rs, rules.Rule{Name: t, UID: "u-" + t, Unsupported: apartUnsupported})
	}
	return rs
}

// apartGrafana is a Grafana holding the rules of titles (a rule's id is 100
// and its place), and the changes of fl, kept in annotations or in Loki.
func apartGrafana(where string, titles []string, fl []apartFlips) *fakeGrafana {
	g := &fakeGrafana{}
	id := map[string]int64{}
	for i, t := range titles {
		id[t] = int64(100 + i)
	}
	if where == HistoryAnnotations {
		g.settings = `{"buildInfo": {"version": "12.4.14"}, "unifiedAlerting": {"alertStateHistoryBackend": "annotations"}}`
		for _, t := range titles {
			g.listed = append(g.listed, listedRule{id[t], "u-" + t, t})
		}
	} else {
		g.settings = `{"unifiedAlerting": {"alertStateHistoryBackend": "loki"}}`
	}
	next := int64(1)
	for _, f := range fl {
		for i := range f.n {
			for j, st := range [][2]string{{"Normal", "Alerting"}, {"Alerting", "Normal"}} {
				m := f.at + 2*i + j
				if where == HistoryAnnotations {
					n := note(next, min_(m), f.rule, st[0], st[1], "service", "x")
					n.AlertID = id[f.rule]
					g.notes = append(g.notes, n)
				} else {
					g.lines = append(g.lines, fakeLine{min_(m).UnixMilli(), "u-" + f.rule, map[string]any{"schemaVersion": 1, "previous": st[0], "current": st[1],
						"ruleTitle": f.rule, "ruleUID": "u-" + f.rule, "fingerprint": fmt.Sprint(f.rule, next),
						"labels": map[string]any{"alertname": f.rule, "service": "x"}}})
				}
				next++
			}
		}
	}
	return g
}

// apartScope is the scope of the read of a rule alone, with no bound of
// requests or bytes but the reader's.
func apartScope(where string, i int, title string) historyScope {
	if where == HistoryLoki {
		return historyScope{query: url.Values{"ruleUID": {"u-" + title}}}
	}
	return historyScope{query: url.Values{"alertId": {strconv.Itoa(100 + i)}}}
}

// apartCosts are the requests and bytes of the read of every rule's changes,
// which fails, of the list of the rules' ids (none in Loki), and of the read
// alone of each of titles in turn.
type apartCosts struct {
	mainReqs, listReqs int
	mainBytes          int64
	listBytes          int64
	alone              map[string]HistoryRead
}

func apartMeasure(t *testing.T, h GrafanaHistory, where string, rs []rules.Rule, titles []string) apartCosts {
	t.Helper()
	ctx := context.Background()
	_, rd, err := h.Read(ctx, where, min_(0), min_(1000))
	if !errors.Is(err, ErrTooManyChanges) {
		t.Fatalf("the read of every rule's changes isn't past its bounds: %v", err)
	}
	c := apartCosts{mainReqs: rd.asked, mainBytes: rd.read, alone: map[string]HistoryRead{}}
	if where == HistoryAnnotations {
		m := h
		m.IDs = &RuleIDs{}
		if _, err := m.ruleIDs(ctx, rs, HistoryRead{}); err != nil {
			t.Fatal(err)
		}
		c.listReqs, c.listBytes = 1, m.IDs.bytes
	}
	for i, title := range titles {
		_, rd, err := h.readScoped(ctx, where, min_(0), min_(1000), true, apartScope(where, i, title))
		c.alone[title] = rd
		if err != nil && !errors.Is(err, ErrTooManyChanges) {
			t.Fatal(err)
		}
	}
	return c
}

// A rule whose own read takes more than its equal share of the requests or
// of the bytes is Over, though what the full read left would hold it: put
// first, it would take it all. The others are judged.
func TestGrafanaJudgedApartShare(t *testing.T) {
	titles := []string{"Beta", "R1", "R2", "R3", "R4", "R5"}
	rs := apartRules(titles...)
	fl := []apartFlips{{"Beta", 6, 3}, {"R1", 1, 100}, {"R2", 1, 110}, {"R3", 1, 120}, {"R4", 1, 130}, {"R5", 1, 140}, {"Noisy", 30, 300}}
	for _, where := range []string{HistoryAnnotations, HistoryLoki} {
		for _, what := range []string{"requests", "bytes"} {
			t.Run(where+"/"+what, func(t *testing.T) {
				g := apartGrafana(where, append(slices.Clone(titles), "Noisy"), fl)
				h, _ := g.start(t)
				wasPage, wasMax, wasReqs, wasBytes, wasBody := historyPage, MaxChanges, historyRequests, historyBytes, historyBody
				t.Cleanup(func() {
					historyPage, MaxChanges, historyRequests, historyBytes, historyBody = wasPage, wasMax, wasReqs, wasBytes, wasBody
				})
				historyPage, MaxChanges = 6, 30
				c := apartMeasure(t, h, where, rs, titles)
				beta, r1 := c.alone["Beta"], c.alone["R1"]
				// Just what every read takes, with no share: all fit.
				reqs := c.mainReqs + c.listReqs + beta.asked + 5*r1.asked
				bytes := c.mainBytes + c.listBytes + beta.read + 5*r1.read
				switch what {
				case "requests":
					historyRequests = reqs
					if share := reqs / 6; share >= beta.asked {
						t.Fatalf("a share of %d requests holds Beta's %d", share, beta.asked)
					}
				default:
					// A page of the bounds is the floor of a share, as large as the
					// largest page here.
					page, err := h.client().Get(context.Background(), apartPath(where, "Beta", min_(0), min_(1000), 6), historyBody)
					if err != nil {
						t.Fatal(err)
					}
					historyBody = int64(len(page)) * 11 / 10
					historyBytes = bytes
					if share := max(bytes/6, historyBody); share >= beta.read {
						t.Fatalf("a share of %d bytes holds Beta's %d", share, beta.read)
					}
				}
				j, err := h.Judge(context.Background(), where, rs, nil, nil, min_(0), min_(1000))
				if err != nil || !slices.Equal(j.Over, []string{"Beta"}) || len(j.Firings) != 5 {
					t.Errorf("%d firings, over %v, %v", len(j.Firings), j.Over, err)
				}
			})
		}
	}
}

// apartPath is the request for a rule's changes alone, a page of limit.
func apartPath(where, title string, from, to interface{ UnixMilli() int64 }, limit int) string {
	if where == HistoryLoki {
		return fmt.Sprintf("/api/v1/rules/history?from=%d&to=%d&limit=%d&ruleUID=u-%s", from.UnixMilli()/1000, to.UnixMilli()/1000+1, limit, title)
	}
	return fmt.Sprintf("/api/annotations?type=alert&from=%d&to=%d&limit=%d&alertId=100", from.UnixMilli(), to.UnixMilli(), limit)
}

// A read alone that fails, past a bound, has asked and read what it did, and
// they are taken from the rules after it: Busy takes two requests to fail,
// the one after it fits, and the next is Over for there are none left.
func TestGrafanaJudgedApartFailedReadCounts(t *testing.T) {
	titles := []string{"Busy", "R1", "R2"}
	rs := apartRules(titles...)
	fl := []apartFlips{{"Busy", 6, 3}, {"R1", 1, 100}, {"R2", 1, 110}, {"Noisy", 30, 300}}
	for _, where := range []string{HistoryAnnotations, HistoryLoki} {
		t.Run(where, func(t *testing.T) {
			g := apartGrafana(where, append(slices.Clone(titles), "Noisy"), fl)
			h, _ := g.start(t)
			wasPage, wasMax, wasReqs := historyPage, MaxChanges, historyRequests
			t.Cleanup(func() { historyPage, MaxChanges, historyRequests = wasPage, wasMax, wasReqs })
			historyPage, MaxChanges = 6, 10
			c := apartMeasure(t, h, where, rs, titles)
			busy, r1 := c.alone["Busy"], c.alone["R1"]
			if busy.asked < 2 {
				t.Fatalf("Busy fails after %d requests", busy.asked)
			}
			historyRequests = c.mainReqs + c.listReqs + busy.asked + r1.asked
			j, err := h.Judge(context.Background(), where, rs, nil, nil, min_(0), min_(1000))
			if err != nil || !slices.Equal(j.Over, []string{"Busy", "R2"}) || len(j.Firings) != 1 || j.Firings[0].Rule != "R1" {
				t.Errorf("%d firings, over %v, %v", len(j.Firings), j.Over, err)
			}
		})
	}
}

// The changes the reads of the rules keep are one read's at most: ten rules
// of nine firings each, past MaxChanges together, though each alone is not;
// those after the first that fits are Over.
func TestGrafanaJudgedApartKeepsOneReadsChanges(t *testing.T) {
	var titles []string
	var fl []apartFlips
	for i := range 10 {
		title := fmt.Sprint("R", i)
		titles = append(titles, title)
		fl = append(fl, apartFlips{title, 9, 20 * i})
	}
	rs := apartRules(titles...)
	for _, where := range []string{HistoryAnnotations, HistoryLoki} {
		t.Run(where, func(t *testing.T) {
			g := apartGrafana(where, titles, fl)
			h, _ := g.start(t)
			was := MaxChanges
			t.Cleanup(func() { MaxChanges = was })
			MaxChanges = 20
			j, err := h.Judge(context.Background(), where, rs, nil, nil, min_(0), min_(300))
			if err != nil || len(j.Firings) != 9 || len(j.Over) != 9 {
				t.Errorf("%d firings, over %v, %v", len(j.Firings), j.Over, err)
			}
		})
	}
}

// Grafana's list of its rules is asked once in a Judge: where the read of
// every rule's changes fits and leaves too few bytes for it, it is asked
// within all of them and the changes read are judged, not read again alone.
func TestGrafanaJudgedListOnce(t *testing.T) {
	mine := rules.Rule{Name: "Orders slow", UID: "orders", Unsupported: apartUnsupported}
	g := &fakeGrafana{settings: `{"buildInfo": {"version": "12.4.14"}, "unifiedAlerting": {"alertStateHistoryBackend": "annotations"}}`,
		listed: []listedRule{{7, "orders", "Orders slow"}, {8, "other", "A rule with a long title, so that the list is longer than ten bytes"}}}
	a, b := note(1, min_(1), "Orders slow", "Normal", "Alerting", "service", "orders"), note(2, min_(9), "Orders slow", "Alerting", "Normal", "service", "orders")
	a.AlertID, b.AlertID = 7, 7
	g.notes = []annotation{a, b}
	h, _ := g.start(t)
	page, err := h.client().Get(context.Background(), "/api/annotations?from=0&limit=1000&to="+strconv.FormatInt(min_(10).UnixMilli(), 10)+"&type=alert", historyBody)
	if err != nil {
		t.Fatal(err)
	}
	was := historyBytes
	t.Cleanup(func() { historyBytes = was })
	historyBytes = int64(len(page)) + 10
	g.asked = nil
	j, err := h.Judge(context.Background(), HistoryAnnotations, []rules.Rule{mine}, nil, nil, min_(0), min_(10))
	if err != nil || firingsOf(j.Firings) != "Orders slow map[service:orders] 07:01-07:09" || len(j.Over) != 0 {
		t.Errorf("%q, over %v, %v", firingsOf(j.Firings), j.Over, err)
	}
	if n := countAsked(g, "/api/v1/provisioning/alert-rules"); n != 1 {
		t.Errorf("the list asked %d times", n)
	}
	if n := countAsked(g, "/api/annotations"); n != 1 {
		t.Errorf("the changes read %d times: %v", n, g.asked)
	}
}

// A read alone that fails with an answer worth asking again (Grafana 13.3.1
// fails one by ruleUID with HTTP 500 for a rule it doesn't find where the
// token can't read every rule; here HTTP 401, which isn't asked again) leaves that rule Over, in Failed, and the
// others are judged; where every read failed, the error is the read's.
func TestGrafanaJudgedApartFailed(t *testing.T) {
	titles := []string{"R1", "R2", "R3"}
	rs := apartRules(titles...)
	fl := []apartFlips{{"R1", 1, 100}, {"R2", 1, 110}, {"R3", 1, 120}, {"Noisy", 30, 300}}
	for _, where := range []string{HistoryAnnotations, HistoryLoki} {
		for _, bad := range [][]string{{"R2"}, {"R1", "R2", "R3"}} {
			t.Run(where+"/"+strings.Join(bad, ","), func(t *testing.T) {
				g := apartGrafana(where, append(slices.Clone(titles), "Noisy"), fl)
				h, srv := g.start(t)
				srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					q := r.URL.Query()
					for _, b := range bad {
						i := slices.Index(titles, b)
						if q.Get("alertId") == strconv.Itoa(100+i) || q.Get("ruleUID") == "u-"+b {
							http.Error(w, "rule not found", http.StatusUnauthorized)
							return
						}
					}
					g.ServeHTTP(w, r)
				})
				was := MaxChanges
				t.Cleanup(func() { MaxChanges = was })
				MaxChanges = 20
				j, err := h.Judge(context.Background(), where, rs, nil, nil, min_(0), min_(1000))
				if len(bad) == len(titles) {
					if err == nil || errors.Is(err, ErrUnusable) {
						t.Errorf("every read failed, and the error is %v", err)
					}
					return
				}
				if err != nil || !slices.Equal(j.Over, bad) || !slices.Equal(j.Failed, bad) || j.FailedWhy == "" || len(j.Firings) != 2 {
					t.Errorf("%d firings, over %v, failed %v, %q, %v", len(j.Firings), j.Over, j.Failed, j.FailedWhy, err)
				}
			})
		}
	}
}
