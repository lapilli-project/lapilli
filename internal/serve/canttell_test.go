package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
)

// A backtest in which neither version fired can't tell what the change
// does: its page says so in place of a table of zeros, and approving it is
// held. One over under a week is said so, and approved on as it is.
func TestBacktestThatCantTell(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	s, _ := changesServer(t, nil)
	s.approveUntold = false // as it is served
	h := s.Handler()
	five := 5 * time.Minute
	propose := func(rule string, span time.Duration, before, after int) int64 {
		ev, _ := json.Marshal(evidence{Semantics: semantics, Edit: &rules.Edit{Name: rule, For: &five}, For: five,
			Backtest: &backtest{From: now.Add(-span), To: now, Before: side{Firings: before}, After: side{Firings: after}}})
		id, err := s.l.Propose(ctx, ledger.Proposal{Rule: rule, Kind: ledger.KindFor, Path: ledger.PathGrafana, MadeBy: bo,
			Before: rule + " ()\nfor: 0s\n", After: rule + " ()\nfor: 5m\n", Evidence: ev})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	page := func(id int64) string {
		code, body, _ := ui(t, h, http.MethodGet, "/proposals/"+itoa(id), ana, "", nil)
		if code != 200 {
			t.Fatalf("the page: %d", code)
		}
		i := strings.Index(body, `id="backtest"`)
		j := strings.Index(body, `id="approval"`)
		return body[i:strings.Index(body, `id="history"`)] + body[j:j+strings.Index(body[j:], "</section>")]
	}
	const table = `<table class="backtest">`
	// Neither fired, over twelve weeks.
	id := propose("Errors", 84*24*time.Hour, 0, 0)
	got := page(id)
	// The ledger has firings of Errors over the span: the history read had
	// nothing for it, and the page says that, not that neither fired.
	if !strings.Contains(got, "The metrics history returned nothing for this expression from ") || !strings.Contains(got, "backtest can&#39;t tell what the change does.") ||
		!strings.Contains(got, `class="notice status-unknown"`) || strings.Contains(got, table) {
		t.Errorf("neither fired:\n%s", got)
	}
	if !strings.Contains(got, "Held: its backtest can&#39;t tell what the change does") || strings.Contains(got, `action="/proposals/`+itoa(id)+`/approve"`) {
		t.Errorf("neither fired, approval:\n%s", got)
	}
	// The way out of the hold: backtested again once the rule has fired.
	if !strings.Contains(got, `action="/proposals/`+itoa(id)+`/backtest"`) {
		t.Errorf("neither fired, no way to backtest it again:\n%s", got)
	}
	// A form shown earlier is refused.
	p := state(t, s, id)
	code, body, _ := ui(t, h, http.MethodPost, "/proposals/"+itoa(id)+"/approve", ana, "same-origin", url.Values{"key": {s.formKey(p, ana, "approve")}, "read": {"1"}})
	if code != http.StatusBadRequest || !strings.Contains(body, "can&#39;t tell what the change does") || state(t, s, id).State != ledger.StateProposed {
		t.Errorf("approving it: %d %s", code, body)
	}
	// It fired, but over three days: said, with its table, and approved
	// on it (a deployment's first week has no longer span).
	id = propose("Flapping", 3*24*time.Hour, 6, 2)
	if got := page(id); !strings.Contains(got, "covers under a week") || !strings.Contains(got, table) || !strings.Contains(got, `action="/proposals/`+itoa(id)+`/approve"`) || strings.Contains(got, "can&#39;t tell") {
		t.Errorf("a short span:\n%s", got)
	}
	// It fired, over twelve weeks: the table, and the form.
	id = propose("Limited", 84*24*time.Hour, 9, 2)
	if got := page(id); !strings.Contains(got, table) || strings.Contains(got, "can&#39;t tell") {
		t.Errorf("a backtest that can tell:\n%s", got)
	}
}

func TestCantTell(t *testing.T) {
	parallel(t)
	week := 7 * 24 * time.Hour
	at := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name string
		bt   *backtest
		want string
	}{
		{"none", nil, ""},
		{"neither", &backtest{From: at.Add(-12 * week), To: at}, cantNone},
		{"one fired", &backtest{From: at.Add(-12 * week), To: at, After: side{Firings: 1}}, ""},
		{"short", &backtest{From: at.Add(-3 * 24 * time.Hour), To: at, Before: side{Firings: 4}, After: side{Firings: 1}}, ""},
		{"a week", &backtest{From: at.Add(-week), To: at, Before: side{Firings: 4}, After: side{Firings: 1}}, ""},
		{"partial", &backtest{From: at.Add(-12 * week), To: at, Unfinished: true}, ""},
	} {
		if got := cantTell(c.bt); got != c.want {
			t.Errorf("%s: %q", c.name, got)
		}
	}
}

func TestShortSpan(t *testing.T) {
	parallel(t)
	week := 7 * 24 * time.Hour
	at := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name string
		bt   *backtest
		want bool
	}{
		{"none", nil, false},
		{"short", &backtest{From: at.Add(-3 * 24 * time.Hour), To: at, Before: side{Firings: 4}, After: side{Firings: 1}}, true},
		{"short, and neither fired", &backtest{From: at.Add(-3 * 24 * time.Hour), To: at}, false},
		{"a week", &backtest{From: at.Add(-week), To: at, Before: side{Firings: 4}}, false},
		{"partial", &backtest{From: at.Add(-3 * 24 * time.Hour), To: at, Before: side{Firings: 4}, Unfinished: true}, false},
	} {
		if got := shortSpan(c.bt); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
