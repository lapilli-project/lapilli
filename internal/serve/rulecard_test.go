package serve

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// A rule's page leads with one card: the last whole week drawn as the
// overview's sheet draws it, the change suggested or what there is to do,
// and the action (docs/design/one-scale.md, "A rule"). Its other actions are
// one closed line under it, and its figures a list beside what it caught.
func TestRulePageCard(t *testing.T) {
	s := demoServer(t)
	d := dashOf(t, s)
	longer, plain := 0, 0
	for _, r := range []string{"CheckoutLatencyP99", "PodCrashLooping", "HighCPU", "CheckoutErrors", "PaymentsDown"} {
		code, body, _ := get(t, s.Handler(), "/rules/"+r)
		if code != 200 {
			t.Fatalf("%s: %d", r, code)
		}
		card := firstStep(body)
		if !strings.Contains(body, `id="first"`) || !strings.Contains(card, `<p class="rc-say">`) && !strings.Contains(card, "Its firings, to mark the real ones") {
			t.Fatalf("%s: no card:\n%s", r, card)
		}
		for _, x := range []string{`<details class="acts-more"><summary>Other actions</summary>`, `<div class="rc-figures">`, `<dl class="panel">`, `id="caught"`} {
			if !strings.Contains(body, x) {
				t.Errorf("%s: no %s", r, x)
			}
		}
		// In order: the card, the other actions, the tabs, the figures,
		// what it caught, the days, the condition, the note.
		last := -1
		for _, x := range []string{`id="first"`, `class="acts-more"`, `class="ruletabs"`, `<dl class="panel">`, `id="caught"`, `<figure class="strip">`, `id="what"`, `id="note"`} {
			i := strings.Index(body, x)
			if i < 0 {
				continue
			}
			if i < last {
				t.Errorf("%s: %s is out of order", r, x)
			}
			last = i
		}
		if strings.Contains(body, "noisy at 0 firings") {
			t.Errorf("%s: a line for a rule with no numbers", r)
		}
		// The week is the overview's, and the track is a way to its firings.
		if !strings.Contains(card, `class="days days-full"`) || !strings.Contains(card, `class="track-link"`) && !strings.Contains(card, `class="track`) {
			t.Errorf("%s: no week drawn:\n%s", r, card)
		}
		if i := slices.IndexFunc(d.Fixes, func(c fixCard) bool { return c.Rule == r && c.Week != nil && len(c.Week.Tracks) > 0 }); i >= 0 {
			if n := d.Fixes[i].Week.Tracks[0].N; !strings.Contains(card, ">"+n+"<") {
				t.Errorf("%s: the overview counts %s:\n%s", r, n, card)
			}
		}
		if strings.Contains(card, `<span class="now">`) {
			longer++
		} else {
			plain++
			if strings.Contains(card, "Make it a task") && !strings.Contains(card, "Its firings, to mark") {
				t.Errorf("%s: a task offered with no change suggested:\n%s", r, card)
			}
		}
	}
	if longer == 0 || plain == 0 {
		t.Errorf("%d with a change, %d without", longer, plain)
	}
	// The other tabs keep their actions in the header, and have no card.
	if _, body, _ := get(t, s.Handler(), "/rules/HighCPU?tab=firings"); strings.Contains(body, `id="first"`) || strings.Contains(body, "acts-more") || !strings.Contains(body, `class="rule-actions"`) {
		t.Error("the Firings tab has the card, or lost its actions")
	}
}

// Of a rule copied in or a cloud's alarm, a week drawn holds nothing outside
// what its source's copies cover, and of one not backtested nothing at all;
// each is said in words, not as none.
func TestRuleWeekHeld(t *testing.T) {
	week := weekScale{now.AddDate(0, 0, -7), now}
	for _, c := range []struct {
		name     string
		from, to time.Time
		n        int
	}{
		{"nothing", time.Time{}, time.Time{}, 1},
		{"ended before", now.AddDate(0, 0, -20), now.AddDate(0, 0, -10), 1},
		{"all of it", now.AddDate(0, 0, -20), now, 0},
		{"from inside", now.AddDate(0, 0, -3), now, 1},
		{"both ends", now.AddDate(0, 0, -5), now.AddDate(0, 0, -2), 2},
	} {
		h := &ruleHeld{}
		if !c.from.IsZero() {
			h.spans = [][2]time.Time{{c.from, c.to}}
		}
		if got := h.unread(week); len(got) != c.n {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	s := demoServer(t)
	h, err := s.heldOf(context.Background(), &ruleView{ruleLine: ruleLine{Unsupported: "no rule history"}})
	if err != nil || h == nil || h.why != "not backtested" || len(h.spans) != 0 {
		t.Errorf("not backtested: %+v, %v", h, err)
	}
	if h, err = s.heldOf(context.Background(), &ruleView{}); err != nil || h != nil {
		t.Errorf("the runs': %+v, %v", h, err)
	}
}

// The sentence and the line under it say what the week holds and what there
// is to do about a rule with no change suggested, one firing as one.
func TestRuleCardWords(t *testing.T) {
	for _, c := range []struct {
		t    sheetTrack
		want string
	}{
		{sheetTrack{N: "–", Ground: &sheetGround{}}, "What it fired in the week of"},
		{sheetTrack{N: "0", Ground: &sheetGround{}}, "It didn&#39;t fire in the week of"},
		{sheetTrack{N: "0", Ground: &sheetGround{Unread: []sheetSpan{{}}}}, "No firing is known"},
		{sheetTrack{N: "1", Firings: 1, Ground: &sheetGround{}}, "It fired once"},
		{sheetTrack{N: "7", Firings: 7, Ground: &sheetGround{}}, "It fired <bdi>7</bdi> times"},
	} {
		if got := string(weekSays("en", c.t, "2026-11-09")); !strings.Contains(strings.ReplaceAll(got, "<bdi>7</bdi>", "7"), strings.ReplaceAll(c.want, "<bdi>7</bdi>", "7")) {
			t.Errorf("%+v: %s", c.t, got)
		}
	}
	for _, c := range []struct {
		v    ruleView
		held *ruleHeld
		want string
	}{
		{ruleView{ruleLine: ruleLine{Status: "retire"}}, nil, "marked to be retired"},
		{ruleView{ruleLine: ruleLine{Noisy: true}}, nil, "Look at what fires it"},
		{ruleView{ruleLine: ruleLine{NoRecord: true}}, nil, "Write incidents down"},
		{ruleView{ruleLine: ruleLine{Unsupported: "x"}}, &ruleHeld{why: "not backtested"}, "Not backtested"},
		{ruleView{ruleLine: ruleLine{Firings: 3}}, nil, "called noisy"},
		{ruleView{ruleLine: ruleLine{NotJudged: true, Firings: 3}}, nil, ""},
		{ruleView{}, nil, ""},
	} {
		if got := thenOf("en", &c.v, c.held); c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%+v: %q, want %q", c.v, got, c.want)
		}
	}
	for _, c := range []struct {
		b    fixBacktest
		want string
	}{
		{fixBacktest{From: "1m", To: "5m"}, "A longer &#34;for&#34;"},
		{fixBacktest{To: "5m"}, "Adding a &#34;for&#34;"},
		{fixBacktest{Keep: true, From: "1m", To: "5m"}, "A longer keep_firing_for"},
		{fixBacktest{Keep: true, To: "5m"}, "Setting keep_firing_for"},
	} {
		if got := string(changeSays("en", c.b)); !strings.HasPrefix(got, c.want) {
			t.Errorf("%+v: %s", c.b, got)
		}
	}
}

// An incident's one card says what happened as a sentence, and holds the
// timeline, with the action between them in the page (docs/design/
// one-scale.md, "An incident").
func TestIncidentSays(t *testing.T) {
	p := page{Lang: "en"}
	at := func(status string, f func(*incidentView)) string {
		v := incidentView{incidentLine: incidentLine{Status: status, FirstRule: "Errors", lead: -3 * time.Minute}}
		if f != nil {
			f(&v)
		}
		return regexp.MustCompile(`<[^>]*>`).ReplaceAllString(string(incidentSays(p, v)), "")
	}
	near := func(byValue bool) func(*incidentView) {
		return func(v *incidentView) {
			v.Nearly = []nearLine{{nearCard: nearCard{To: "8m", At: "10m after it started", ByValue: byValue}, Rule: "Backlog"}}
		}
	}
	for _, c := range []struct{ got, want string }{
		{at("missed", nil), "Nothing fired in time."},
		{at("missed", func(v *incidentView) { v.Retro, v.Looked = true, true }), "No alert came. None of the rules looked at came near it."},
		{at("missed", near(false)), "No alert came. With &#34;for&#34; at 8m, Backlog would have fired 10m after it started."},
		{at("missed", near(true)), "No alert came. With the condition at 8m, Backlog would have fired 10m after it started."},
		{at("caught", nil), "Errors caught it first, 3m after it started."},
		{at("caught", func(v *incidentView) { v.Barely = true }), "Errors caught it first, 3m after it started, with little room to spare."},
		{at("noisy", nil), "Only noisy rules caught it: Errors first, 3m after it started."},
		{at("covered", nil), "Not judged"},
	} {
		if c.got != c.want {
			t.Errorf("%q, want %q", c.got, c.want)
		}
	}
	s := demoServer(t)
	for _, id := range []string{"INC-110", "INC-101"} {
		_, body, _ := get(t, s.Handler(), "/incidents/"+id)
		_, card, ok := strings.Cut(body, `<section class="card verdict `)
		card, _, _ = strings.Cut(card, `<h2 class="layer">`)
		i, j := strings.Index(card, `class="v-say"`), strings.Index(card, `id="timeline"`)
		if !ok || i < 0 || j < i || strings.Count(card, "<section") != 1 {
			t.Errorf("%s: the card:\n%s", id, card)
		}
		if a := strings.Index(card, `class="v-do"`); a < j {
			t.Errorf("%s: the action comes before the timeline", id)
		}
	}
}
