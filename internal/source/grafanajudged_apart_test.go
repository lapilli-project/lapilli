package source

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"lapilli.dev/internal/rules"
)

// A read of every rule's changes past the reader's bounds, because a rule
// that isn't judged is noisy (one Lapilli replays, say), judges each rule
// by a read of its own changes alone: the requests carry the rule's id
// (annotations) or uid (Loki), and the rules Grafana's list gives are asked
// once. A rule whose own read is past a bound or its share of the requests
// is Over alone; the others are judged. Where every rule is, none is, and
// it is a result.
func TestGrafanaJudgedApart(t *testing.T) {
	const unsupported = "its condition reads a mysql data source: only PromQL and LogQL are replayed"
	alpha := rules.Rule{Name: "Alpha", UID: "a", Unsupported: unsupported}
	beta := rules.Rule{Name: "Beta", UID: "b", Unsupported: unsupported}
	rs := []rules.Rule{alpha, beta}
	ids := map[string]int64{"Alpha": 7, "Beta": 8, "Noisy": 9, "Gamma": 10, "Delta": 11}
	uids := map[string]string{"Alpha": "a", "Beta": "b", "Noisy": "n", "Gamma": "c", "Delta": "d"}
	// flips is how many times a rule's alert goes on and off, from minute at.
	type flips struct {
		rule string
		n    int
		at   int
	}
	build := func(where string, fl []flips) *fakeGrafana {
		g := &fakeGrafana{}
		if where == HistoryAnnotations {
			g.settings = `{"buildInfo": {"version": "12.4.14"}, "unifiedAlerting": {"alertStateHistoryBackend": "annotations"}}`
			for title, id := range ids {
				g.listed = append(g.listed, listedRule{id, uids[title], title})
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
						n.AlertID = ids[f.rule]
						g.notes = append(g.notes, n)
					} else {
						g.lines = append(g.lines, fakeLine{min_(m).UnixMilli(), uids[f.rule], map[string]any{"schemaVersion": 1, "previous": st[0], "current": st[1],
							"ruleTitle": f.rule, "ruleUID": uids[f.rule], "fingerprint": fmt.Sprint(f.rule, next),
							"labels": map[string]any{"alertname": f.rule, "service": "x"}}})
					}
					next++
				}
			}
		}
		return g
	}
	// Each of the two judged rules fires once (07:01-07:02, 07:03-07:04),
	// and a noisy rule, judged by nothing, does 30 times.
	quiet := []flips{{"Alpha", 1, 1}, {"Beta", 1, 3}, {"Noisy", 30, 10}}
	const both = "Alpha map[service:x] 07:01-07:02\nBeta map[service:x] 07:03-07:04"
	for _, where := range []string{HistoryAnnotations, HistoryLoki} {
		t.Run(where+"/noisy rule elsewhere", func(t *testing.T) {
			g := build(where, quiet)
			h, _ := g.start(t)
			was := MaxChanges
			t.Cleanup(func() { MaxChanges = was })
			MaxChanges = 20
			if _, _, err := h.Read(context.Background(), where, min_(0), min_(100)); !errors.Is(err, ErrTooManyChanges) {
				t.Fatalf("the whole read isn't past the bound: %v", err)
			}
			j, err := h.Judge(context.Background(), where, rs, nil, nil, min_(0), min_(100))
			if err != nil || firingsOf(j.Firings) != both || len(j.Over)+len(j.Unsure)+len(j.Shared) != 0 {
				t.Fatalf("%q, over %v, unsure %v, %v", firingsOf(j.Firings), j.Over, j.Unsure, err)
			}
			// Each rule was read by itself: the requests of the second read
			// carry its id or uid, and Grafana's list was asked once.
			key, want := "alertId", []string{"7", "8"}
			if where == HistoryLoki {
				key, want = "ruleUID", []string{"a", "b"}
			}
			for _, w := range want {
				if !slices.ContainsFunc(g.asked, func(a string) bool { return strings.Contains(a, key+"="+w) }) {
					t.Errorf("no request with %s=%s: %v", key, w, g.asked)
				}
			}
			if n := countAsked(g, "/api/v1/provisioning/alert-rules"); (where == HistoryAnnotations) != (n == 1) || n > 1 {
				t.Errorf("Grafana's rules listed %d times", n)
			}
		})
		t.Run(where+"/one rule past a bound", func(t *testing.T) {
			// Beta alone has more changes than a read holds.
			g := build(where, []flips{{"Alpha", 1, 1}, {"Beta", 6, 3}, {"Noisy", 3, 40}})
			h, _ := g.start(t)
			was := MaxChanges
			t.Cleanup(func() { MaxChanges = was })
			MaxChanges = 6
			j, err := h.Judge(context.Background(), where, rs, nil, nil, min_(0), min_(100))
			if err != nil || firingsOf(j.Firings) != "Alpha map[service:x] 07:01-07:02" || !slices.Equal(j.Over, []string{"Beta"}) || len(j.Unsure) != 0 {
				t.Errorf("%q, over %v, unsure %v, %v", firingsOf(j.Firings), j.Over, j.Unsure, err)
			}
		})
		t.Run(where+"/one rule past its share of requests", func(t *testing.T) {
			g := build(where, []flips{{"Alpha", 1, 1}, {"Beta", 6, 3}, {"Noisy", 3, 40}})
			h, _ := g.start(t)
			wasPage, wasReqs := historyPage, historyRequests
			t.Cleanup(func() { historyPage, historyRequests = wasPage, wasReqs })
			// The whole read takes five pages or more; each rule's share is
			// two requests: Alpha's one page, and Beta's four, are not.
			historyPage, historyRequests = 3, 4
			j, err := h.Judge(context.Background(), where, rs, nil, nil, min_(0), min_(100))
			if err != nil || firingsOf(j.Firings) != "Alpha map[service:x] 07:01-07:02" || !slices.Equal(j.Over, []string{"Beta"}) {
				t.Errorf("%q, over %v, %v", firingsOf(j.Firings), j.Over, err)
			}
		})
		t.Run(where+"/every rule over", func(t *testing.T) {
			g := build(where, []flips{{"Alpha", 3, 1}, {"Beta", 3, 20}, {"Noisy", 3, 40}})
			h, _ := g.start(t)
			was := MaxChanges
			t.Cleanup(func() { MaxChanges = was })
			MaxChanges = 4
			j, err := h.Judge(context.Background(), where, rs, nil, nil, min_(0), min_(100))
			if err != nil || len(j.Firings) != 0 || !slices.Equal(j.Over, []string{"Alpha", "Beta"}) {
				t.Errorf("%d firings, over %v, %v", len(j.Firings), j.Over, err)
			}
		})
	}
	// Rules that together take more requests than the reader's totals: the
	// reads of the fallback, the list of ids among them, stay within
	// historyRequests, and the rules reached with none left are Over, unread.
	for _, c := range []struct {
		where string
		total int
	}{{HistoryAnnotations, 4}, {HistoryLoki, 3}} {
		t.Run(c.where+"/totals", func(t *testing.T) {
			g := build(c.where, []flips{{"Alpha", 1, 1}, {"Beta", 1, 3}, {"Gamma", 1, 5}, {"Delta", 1, 7}, {"Noisy", 30, 20}})
			h, _ := g.start(t)
			wasPage, wasReqs, wasMax := historyPage, historyRequests, MaxChanges
			t.Cleanup(func() { historyPage, historyRequests, MaxChanges = wasPage, wasReqs, wasMax })
			historyPage, historyRequests, MaxChanges = 3, c.total, 20
			if _, _, err := h.Read(context.Background(), c.where, min_(0), min_(100)); !errors.Is(err, ErrTooManyChanges) {
				t.Fatalf("the whole read isn't past the bounds: %v", err)
			}
			main := len(g.asked)
			four := append(slices.Clone(rs), rules.Rule{Name: "Gamma", UID: "c", Unsupported: unsupported}, rules.Rule{Name: "Delta", UID: "d", Unsupported: unsupported})
			j, err := h.Judge(context.Background(), c.where, four, nil, nil, min_(0), min_(100))
			if err != nil || !slices.Equal(j.Over, []string{"Delta"}) || len(j.Firings) != 3 {
				t.Fatalf("%d firings, over %v, %v", len(j.Firings), j.Over, err)
			}
			// The main read ran out twice (here and in Judge); the fallback
			// took no more than the totals.
			if n := len(g.asked) - 2*main; n > c.total {
				t.Errorf("the fallback asked %d requests, of %d", n, c.total)
			}
		})
	}
	t.Run("loki/a rule with no uid", func(t *testing.T) {
		g := build(HistoryLoki, quiet)
		h, _ := g.start(t)
		was := MaxChanges
		t.Cleanup(func() { MaxChanges = was })
		MaxChanges = 20
		j, err := h.Judge(context.Background(), HistoryLoki, []rules.Rule{alpha, {Name: "Beta", Unsupported: unsupported}}, nil, nil, min_(0), min_(100))
		if err != nil || firingsOf(j.Firings) != "Alpha map[service:x] 07:01-07:02" || !slices.Equal(j.Unsure, []string{"Beta"}) || len(j.Unlisted) != 0 {
			t.Errorf("%q, unsure %v, unlisted %v, %v", firingsOf(j.Firings), j.Unsure, j.Unlisted, err)
		}
	})
	t.Run("annotations/a rule Grafana lists no more", func(t *testing.T) {
		g := build(HistoryAnnotations, quiet)
		g.listed = g.listed[:0]
		g.listed = append(g.listed, listedRule{7, "a", "Alpha"})
		h, _ := g.start(t)
		was := MaxChanges
		t.Cleanup(func() { MaxChanges = was })
		MaxChanges = 20
		j, err := h.Judge(context.Background(), HistoryAnnotations, rs, nil, nil, min_(0), min_(100))
		if err != nil || firingsOf(j.Firings) != "Alpha map[service:x] 07:01-07:02" || !slices.Equal(j.Unsure, []string{"Beta"}) || !slices.Equal(j.Unlisted, []string{"Beta"}) {
			t.Errorf("%q, unsure %v, unlisted %v, %v", firingsOf(j.Firings), j.Unsure, j.Unlisted, err)
		}
	})
}
