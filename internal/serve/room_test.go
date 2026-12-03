package serve

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/verdict"
)

// roomHistory answers "errors > N" for any N as the test history does
// "errors > 5": a checkout series true from 30h to 29h ago, so that a rule
// that compares errors with a number has the values to read its room by.
type roomHistory struct{ *history }

var errorsOver = regexp.MustCompile(`^errors > [0-9.]+$`)

func (h roomHistory) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	if errorsOver.MatchString(expr) {
		expr = "errors > 5"
	}
	return h.history.QueryRange(ctx, expr, start, end, step)
}

// roomServer is incidentServer over roomHistory, with Errors changed to
// hold for 38m: INC-1 lasted 39m, so the catch has little room by its
// "for", and plenty by its number.
func roomServer(t *testing.T) (*Server, string) {
	t.Helper()
	s, dir := serverWith(t, roomHistory{&history{}}, func(c *Config) {
		c.UserHeader = "X-Forwarded-Email"
		c.Editors = []string{incEditor}
		c.MCPCompare = "editors"
	})
	ctx := context.Background()
	if err := s.look(ctx, new(string)); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, true)
	s.ready.Store(true)
	rulesNow(t, s, dir, incRules("errors > 0.5", "38m"))
	return s, dir
}

// The incident's backtest says how much room each rule that catches it had,
// by its "for" and its number, marks little room, and says when it was caught
// barely; the page shows it, in every language.
//
// Not parallel: it reads what translations went missing, which every test
// that renders a page writes to.
func TestIncidentBacktestRoom(t *testing.T) {
	ctx := context.Background()
	s, _ := roomServer(t)
	b, err := s.backtestIncident(ctx, "INC-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	v := b.View
	if len(v.CaughtBy) != 1 || len(v.Rooms) != 1 || !v.Barely {
		t.Fatalf("the view: %+v", v)
	}
	rm := v.Rooms[0]
	if rm.Rule != "Errors" || rm.ByFor == nil || rm.ByFor.Longest != 40*time.Minute || len(rm.ByNumber) != 1 || rm.ByNumber[0].Most != 0.99 || rm.ByNumber[0].Reached != 1 || !rm.Little {
		t.Errorf("the room: %+v %+v", rm, rm.ByFor)
	}
	in, err := s.l.IncidentByID(ctx, "INC-1")
	if err != nil {
		t.Fatal(err)
	}
	n := incidentNowOf("en", in, b)
	if !n.Barely || len(n.Rooms) != 2 || n.Rooms[0].Little || !n.Rooms[1].Little ||
		n.Rooms[0].Text != "its condition > 0.5 could have been > 0.99 at most and still caught it (its value reached 1)" ||
		n.Rooms[1].Text != `its "for" of 38m could have been 40m at most and still caught it` {
		t.Errorf("the lines: %+v", n.Rooms)
	}

	h := s.Handler()
	post := func(lang string) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/incidents/INC-1/backtest", strings.NewReader(url.Values{}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("X-Forwarded-Email", incEditor)
		r.Header.Set("Accept-Language", lang)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: %d", lang, w.Code)
		}
		return w.Body.String()
	}
	body := post("en")
	for _, want := range []string{"Room in the catch", "Caught barely: a small change to a rule&#39;s for or number would lose it.", "could have been &gt; 0.99 at most and still caught it",
		"could have been 40m at most and still caught it", "<strong>little room</strong>"} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in the page:\n%s", want, body)
		}
	}
	if strings.Count(body, "<strong>little room</strong>") != 1 {
		t.Errorf("little room is the \"for\"'s alone:\n%s", body)
	}
	// In every language: a missing translation is noted, and fails.
	missing.Lock()
	clear(missing.m)
	missing.Unlock()
	for _, n := range names {
		if body := post(n.Code); !strings.Contains(body, `<html lang="`+n.Code+`">`) {
			t.Errorf("%s: not in its language", n.Code)
		}
	}
	missing.Lock()
	for k := range missing.m {
		lang, msg, _ := strings.Cut(k, "\x00")
		t.Errorf("%s has no translation for %q", lang, msg)
	}
	missing.Unlock()
	if body := post("ko"); !strings.Contains(body, "탐지의 여유") || !strings.Contains(body, "아슬아슬하게 탐지") {
		t.Errorf("korean:\n%s", body)
	}
}

// An agent gets the same rooms from the incident tool.
func TestMCPIncidentRoom(t *testing.T) {
	parallel(t)
	s, _ := roomServer(t)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	var out incidentAskedOut
	if failed, text := call(t, connect(t, ts.URL, incEditor), "incident", map[string]any{"id": "INC-1"}, &out); failed || out.View == nil || len(out.View.Rooms) != 1 ||
		out.View.Rooms[0].Rule != "Errors" || out.View.Rooms[0].ByFor == nil || out.View.Rooms[0].ByFor.Longest != 40*time.Minute || !out.View.Rooms[0].Little || !out.View.Barely {
		t.Fatalf("the rooms: %s %+v", text, out.View)
	}
}

// Zero room is said so, in every language, and a cut room step is noted only
// on an incident that was caught.
func TestRoomTextsNone(t *testing.T) {
	rm := verdict.Room{Rule: "Errors", For: 5 * time.Minute, ByFor: &verdict.RoomFor{Longest: 5 * time.Minute},
		ByNumber: []verdict.RoomNumber{{Op: ">", Bound: 5, Reached: 5.1, Most: 5}}}
	got := roomTexts("en", rm)
	if len(got) != 2 || got[0].Text != "its condition > 5 could not have been stricter and still caught it (its value reached 5.1)" ||
		got[1].Text != `its "for" of 5m could not have been longer and still caught it` || !got[0].Little || !got[1].Little {
		t.Errorf("lines: %+v", got)
	}
	for _, lg := range []string{"ko", "ja", "es"} {
		for _, l := range roomTexts(lg, rm) {
			if strings.Contains(l.Text, "could not have been") {
				t.Errorf("%s: untranslated %q", lg, l.Text)
			}
		}
	}
	v := &verdict.IncidentView{RoomsCut: true}
	if n := incidentNowOf("en", ledger.Incident{}, &incidentBacktest{View: v}); n.RoomsCut {
		t.Error("cut noted for an incident nothing caught")
	}
	v.CaughtBy = []verdict.Catch{{Rule: "Errors"}}
	if n := incidentNowOf("en", ledger.Incident{}, &incidentBacktest{View: v}); !n.RoomsCut {
		t.Error("cut not noted")
	}
}

// A row where a shorter change loses what a longer one keeps says so, in
// every language.
func TestRoomTextsNextMissed(t *testing.T) {
	rm := verdict.Room{Rule: "Errors", For: 5 * time.Minute, ByFor: &verdict.RoomFor{Longest: 49 * time.Minute, Next: 10 * time.Minute},
		ByNumber: []verdict.RoomNumber{{Op: ">", Bound: 0.9, Reached: 2, Most: 1.99, Next: 1.08}}}
	got := roomTexts("en", rm)
	if len(got) != 2 || got[0].Text != "its condition > 0.9 could have been > 1.99 at most and still caught it, but 1.08 missed it (its value reached 2)" ||
		got[1].Text != `its "for" of 5m could have been 49m at most and still caught it, but 10m missed it` || !got[0].Little || !got[1].Little {
		t.Errorf("lines: %+v", got)
	}
	for _, lg := range []string{"ko", "ja", "es"} {
		for _, l := range roomTexts(lg, rm) {
			if strings.Contains(l.Text, "could have been") || strings.Contains(l.Text, "podría haber") && lg != "es" {
				t.Errorf("%s: untranslated %q", lg, l.Text)
			}
		}
	}
}
