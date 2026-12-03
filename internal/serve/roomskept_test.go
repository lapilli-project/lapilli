package serve

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/verdict"
)

// keptRoomServer is roomServer with Errors holding for 38m from the start, so
// that the week under way's rooms are worked out by the round after the
// digest, and INC-1, which lasted 39m, is caught with little room by its
// "for".
func keptRoomServer(t *testing.T, change func(*Config)) (*Server, string) {
	t.Helper()
	s, dir := serverWith(t, roomHistory{&history{}}, func(c *Config) {
		c.UserHeader = "X-Forwarded-Email"
		c.Editors = []string{incEditor}
		c.MCPCompare = "editors"
		if change != nil {
			change(c)
		}
	})
	if err := os.WriteFile(filepath.Join(dir, "shop.yaml"), []byte(incRules("errors > 0.5", "38m")), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := s.look(ctx, new(string)); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, true)
	s.jobs(ctx, false)
	s.ready.Store(true)
	return s, dir
}

// thisWeek is the Monday of the week the tests' clock is in.
var thisWeek = time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)

func TestRoomsKeptWithTheWeek(t *testing.T) {
	ctx := context.Background()
	s, _ := keptRoomServer(t, nil)
	r, ok, err := s.l.ForPeriod(ctx, "rooms", thisWeek)
	if err != nil || !ok {
		t.Fatalf("no rooms kept for the week: %v %v", ok, err)
	}
	rooms := s.keptRooms(r)
	if len(rooms) != 1 || rooms[0].Incident != "INC-1" || rooms[0].Rule != "Errors" || !rooms[0].Little || rooms[0].ByFor == nil || rooms[0].ByFor.Longest != 40*time.Minute {
		t.Fatalf("rooms: %+v", rooms)
	}
	// The digest's own week, which no incident was in, is kept with none.
	if r, ok, err := s.l.ForPeriod(ctx, "rooms", thisWeek.AddDate(0, 0, -7)); err != nil || !ok || len(s.keptRooms(r)) != 0 {
		t.Errorf("the digest's week: %v %v %+v", ok, err, r)
	}
	kept, err := s.roomsKept(ctx)
	if err != nil || len(kept["INC-1"]) != 1 {
		t.Fatalf("kept: %v %+v", err, kept)
	}
	in, err := s.l.IncidentByID(ctx, "INC-1")
	if err != nil {
		t.Fatal(err)
	}
	if b := caughtBarely(in.CaughtBy, kept["INC-1"]); b == nil || !*b {
		t.Errorf("caught barely: %v", b)
	}
	if b := caughtBarely(in.CaughtBy, nil); b != nil {
		t.Errorf("none looked at: %v", *b)
	}
	// A rule with room is not barely.
	roomy := []verdict.Room{{Incident: "INC-1", Rule: "Errors", ByFor: &verdict.RoomFor{Longest: time.Hour, Next: 10 * time.Minute, NextCaught: true}}}
	if b := caughtBarely(in.CaughtBy, roomy); b == nil || *b {
		t.Errorf("with room: %v", b)
	}
	// Nothing is worked out again with nothing new.
	hist := s.h.(roomHistory).history
	asked := func() int {
		hist.Lock()
		defer hist.Unlock()
		return hist.asked
	}
	n := asked()
	s.jobs(ctx, false)
	if asked() != n {
		t.Error("worked out again with nothing new")
	}
}

// A week whose near misses were worked out with --rooms=false has its rooms
// worked out once it is on again; an incident written down after has its
// rooms worked out, and the others' stay.
func TestRoomsKeptWorkedOutAgain(t *testing.T) {
	ctx := context.Background()
	s, _ := keptRoomServer(t, func(c *Config) { c.NoRooms = true })
	if _, ok, _ := s.l.ForPeriod(ctx, "rooms", thisWeek); ok {
		t.Fatal("rooms kept with them off")
	}
	s.cfg.NoRooms = false
	s.jobs(ctx, false)
	r, ok, err := s.l.ForPeriod(ctx, "rooms", thisWeek)
	if err != nil || !ok || len(s.keptRooms(r)) != 1 {
		t.Fatalf("not worked out for a week that had none: %v %v %+v", ok, err, r)
	}
	// An incident written down after works its rooms out; those of INC-1 stay.
	if err := os.WriteFile(s.cfg.Incidents, []byte("incidents:\n  - {id: INC-1, title: Checkout down, start: 2026-11-02T06:01:00Z, end: 2026-11-02T06:40:00Z, labels: {service: checkout}}\n"+
		"  - {id: INC-3, title: Checkout slow, start: 2026-11-02T06:02:00Z, end: 2026-11-02T06:41:00Z, labels: {service: checkout}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hist := s.h.(roomHistory).history
	asked := func() int {
		hist.Lock()
		defer hist.Unlock()
		return hist.asked
	}
	n := asked()
	s.jobs(ctx, false)
	r, _, _ = s.l.ForPeriod(ctx, "rooms", thisWeek)
	got := s.keptRooms(r)
	if asked() == n || len(got) != 2 || got[0].Incident != "INC-1" || got[1].Incident != "INC-3" {
		t.Errorf("not worked out again: %d questions, %+v", asked()-n, got)
	}
}

// With --rooms=false the history is asked nothing for rooms, and nothing is
// kept or shown.
func TestRoomsOff(t *testing.T) {
	ctx := context.Background()
	s, _ := keptRoomServer(t, func(c *Config) { c.NoRooms = true })
	if _, ok, err := s.l.ForPeriod(ctx, "rooms", thisWeek); err != nil || ok {
		t.Fatalf("rooms kept with them off: %v %v", ok, err)
	}
	if _, ok, err := s.l.ForPeriod(ctx, "rooms", thisWeek.AddDate(0, 0, -7)); err != nil || ok {
		t.Fatalf("the digest kept rooms with them off: %v %v", ok, err)
	}
	kept, err := s.roomsKept(ctx)
	if err != nil || len(kept) != 0 {
		t.Errorf("shown with them off: %v %+v", err, kept)
	}
	_, body, _ := get(t, s.Handler(), "/incidents/INC-1")
	if strings.Contains(body, "Room in the catch") || strings.Contains(body, "caught barely") {
		t.Errorf("the page shows room:\n%s", body)
	}
}

// getIn asks for a page, in a language, as the editor.
func getIn(t *testing.T, h http.Handler, path, lang string) string {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Header.Set("X-Forwarded-Email", incEditor)
	r.Header.Set("Accept-Language", lang)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("%s: %d", path, w.Code)
	}
	return w.Body.String()
}

// What was kept is shown: on the incident's page beside the catches, the
// room of each rule and Caught barely; under the catch in the list; and on
// the rule's page, the incident caught with little room, counted. In every
// language.
//
// Not parallel: it reads what translations went missing, which every test
// that renders a page writes to.
func TestRoomsKeptShown(t *testing.T) {
	s, _ := keptRoomServer(t, nil)
	h := s.Handler()
	incident := getIn(t, h, "/incidents/INC-1", "en")
	for _, want := range []string{"Room in the catch", "Caught barely: a small change to a rule&#39;s for or number would lose it.", "as the rules stood",
		"could have been 40m at most and still caught it", "<strong>little room</strong>", `class="status-warn"><span aria-hidden="true">◐</span>`} {
		if !strings.Contains(incident, want) {
			t.Errorf("incident: no %q:\n%s", want, incident)
		}
	}
	if list := getIn(t, h, "/incidents", "en"); !strings.Contains(list, "caught barely") {
		t.Errorf("the list:\n%s", list)
	}
	rule := html.UnescapeString(htmlTags.ReplaceAllString(getIn(t, h, "/rules/Errors", "en"), ""))
	if !strings.Contains(rule, "Caught with little room: 1 of the 1 incidents it caught that were looked at") || !strings.Contains(rule, "INC-1") ||
		!strings.Contains(rule, "could have been 40m at most and still caught it") {
		t.Errorf("the rule's page:\n%s", rule)
	}

	missing.Lock()
	clear(missing.m)
	missing.Unlock()
	for _, n := range names {
		for _, p := range []string{"/incidents/INC-1", "/incidents", "/rules/Errors"} {
			if body := getIn(t, h, p, n.Code); !strings.Contains(body, `<html lang="`+n.Code+`">`) {
				t.Errorf("%s %s: not in its language", n.Code, p)
			}
		}
	}
	missing.Lock()
	for k := range missing.m {
		lang, msg, _ := strings.Cut(k, "\x00")
		t.Errorf("%s has no translation for %q", lang, msg)
	}
	missing.Unlock()
	if body := getIn(t, h, "/incidents/INC-1", "ko"); !strings.Contains(body, "탐지의 여유") || !strings.Contains(body, "아슬아슬하게 탐지") {
		t.Errorf("korean:\n%s", body)
	}
	if body := getIn(t, h, "/rules/Errors", "ko"); !strings.Contains(body, "여유 적게 탐지: 탐지한 인시던트 중 살펴본 1건 가운데 1건") {
		t.Errorf("korean rule page:\n%s", body)
	}
}

// The API and the agent's tools say it: caught_barely on an incident, and the
// rule's rooms.
func TestRoomsKeptAPIAndMCP(t *testing.T) {
	s, _ := keptRoomServer(t, nil)
	h := s.Handler()
	var v []struct {
		ID           string `json:"id"`
		CaughtBarely *bool  `json:"caught_barely"`
	}
	r := httptest.NewRequest(http.MethodGet, "/api/v1/incidents", nil)
	r.Header.Set("X-Forwarded-Email", incEditor)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("%d", w.Code)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	var barely *bool
	seen := false
	for _, l := range v {
		if l.ID == "INC-1" {
			barely, seen = l.CaughtBarely, true
		}
	}
	if !seen || barely == nil || !*barely {
		t.Errorf("the API: %s", w.Body.String())
	}

	ts := httptest.NewServer(h)
	defer ts.Close()
	cs := connect(t, ts.URL, incEditor)
	var inc incidentsOut
	if failed, text := call(t, cs, "incidents", map[string]any{}, &inc); failed {
		t.Fatal(text)
	}
	got := false
	for _, x := range inc.Incidents {
		if x.ID == "INC-1" {
			got = x.CaughtBarely != nil && *x.CaughtBarely
		}
	}
	if !got {
		t.Errorf("MCP incidents: %+v", inc.Incidents)
	}
	var rule ruleDetailOut
	if failed, text := call(t, cs, "rule", map[string]any{"name": "Errors"}, &rule); failed {
		t.Fatal(text)
	}
	if len(rule.Rooms) != 1 || rule.Rooms[0].Incident != "INC-1" || !rule.Rooms[0].Little || rule.Rooms[0].ByFor == nil || rule.Rooms[0].ByFor.Longest != 40*time.Minute {
		t.Errorf("MCP rule: %+v", rule.Rooms)
	}
}

// With --rooms=false, the API leaves caught_barely out and the rule has no rooms.
func TestRoomsOffAPIAndMCP(t *testing.T) {
	s, _ := keptRoomServer(t, func(c *Config) { c.NoRooms = true })
	_, body, _ := getAsWithHeaders(t, s.Handler(), "/api/v1/incidents", incEditor)
	if strings.Contains(body, "caught_barely") {
		t.Errorf("the API: %s", body)
	}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	var rule ruleDetailOut
	if failed, text := call(t, connect(t, ts.URL, incEditor), "rule", map[string]any{"name": "Errors"}, &rule); failed || len(rule.Rooms) != 0 {
		t.Errorf("MCP rule: %s %+v", text, rule.Rooms)
	}
}

// The digest keeps what it found while the history fails, and the week is worked out
// again with the near misses, as they are.
func TestRoomsKeptFailingHistory(t *testing.T) {
	ctx := context.Background()
	s, _ := keptRoomServer(t, nil)
	hist := s.h
	s.h = &refusing{}
	// An incident written down while the history fails: nothing is lost,
	// and what was kept stays.
	if err := os.WriteFile(s.cfg.Incidents, []byte("incidents:\n  - {id: INC-1, title: Checkout down, start: 2026-11-02T06:01:00Z, end: 2026-11-02T06:40:00Z, labels: {service: checkout}}\n"+
		"  - {id: INC-3, title: Checkout slow, start: 2026-11-02T06:02:00Z, end: 2026-11-02T06:41:00Z, labels: {service: checkout}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.jobs(ctx, false)
	kept, err := s.roomsKept(ctx)
	if err != nil || len(kept["INC-1"]) != 1 {
		t.Errorf("a failing history lost INC-1's room: %v %+v", err, kept)
	}
	s.h = hist
	s.jobs(ctx, false)
	// Tried again after a backoff, which the test's clock doesn't pass: the
	// round after is worked out when the real clock has.
	if kept, err = s.roomsKept(ctx); err != nil || len(kept["INC-1"]) != 1 {
		t.Errorf("INC-1: %v %+v", err, kept)
	}
}

// What a round that failed found is added for the incidents that had none; the
// rooms kept stay, in the report's order of incidents.
func TestAddNewRooms(t *testing.T) {
	rep := &verdict.Report{Incidents: []verdict.IncidentResult{{Incident: incident.Incident{ID: "A"}}, {Incident: incident.Incident{ID: "B"}}, {Incident: incident.Incident{ID: "C"}}}}
	kept := []verdict.Room{{Incident: "A", Rule: "R1", Little: true}, {Incident: "C", Rule: "R1"}}
	found := []verdict.Room{{Incident: "A", Rule: "R1"}, {Incident: "B", Rule: "R1"}, {Incident: "B", Rule: "R2"}}
	got, added := addNewRooms(kept, found, rep)
	if !added || len(got) != 4 || got[0].Incident != "A" || !got[0].Little || got[1].Incident != "B" || got[2].Rule != "R2" || got[3].Incident != "C" {
		t.Errorf("%+v %v", got, added)
	}
	if got, added := addNewRooms(kept, found[:1], rep); added || len(got) != 2 {
		t.Errorf("nothing new: %+v %v", got, added)
	}
}
