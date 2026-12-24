package serve

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"lapilli.dev/internal/ledger"
)

// undoReady asks for an applied change to be undone, and takes it to ready.
func undoReady(t *testing.T, s *Server, id int64) ledger.Proposal {
	t.Helper()
	h := s.Handler()
	code, body, hd := ui(t, h, http.MethodPost, "/proposals/"+itoa(id)+"/undo", ana, "same-origin",
		url.Values{"key": {keyFor(t, h, id, ana, "undo")}, "read": {"1"}})
	if code != http.StatusSeeOther {
		t.Fatalf("undo: %d %s", code, body)
	}
	uid, _ := strconv.ParseInt(strings.TrimPrefix(hd.Get("Location"), "/proposals/"), 10, 64)
	s.jobs(t.Context(), false)
	return state(t, s, uid)
}

// reads has serve read its rules file again, as data.
func reads(t *testing.T, s *Server, file, data string) {
	t.Helper()
	if err := os.WriteFile(file, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	raw := ""
	if err := s.look(t.Context(), &raw); err != nil {
		t.Fatal(err)
	}
}

// A for and a threshold written into a chart's values are undone there, by
// the recipe, though the chart renders another rule otherwise since.
func TestRenderedChangeUndone(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		name, key, was, is string
		form               url.Values
	}{
		{"for", "alerts.shop.for", "    for: 2m", "    for: 15m", forForm("15m")},
		{"threshold", "alerts.shop.errors", "    errors: 5   # per second", "    errors: 8   # per second", url.Values{"rule": {"Errors"}, "kind": {"threshold"}, "bound": {"0"}, "value": {"8"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			parallel(t)
			files := chartFiles(t)
			rc := newRendered(t, files, "values/team-a.yaml")
			id := rc.propose(c.form)
			rc.run(renderTeamA, "RENDER_VALUES=values/team-a.yaml")
			branch := func(id int64) string { return "lapilli/" + rc.s.ledgerID + "/proposal-" + itoa(id) }
			merge := func(id int64) {
				t.Helper()
				gitIn(t, rc.env, rc.bare, "update-ref", "refs/heads/main", "refs/heads/"+branch(id))
				if code, body := recipe(t, rc.s.IncidentsHandler(), http.MethodPatch, "/api/v1/changes/"+itoa(id), changesToken, map[string]string{"state": "merged"}); code != 200 {
					t.Fatalf("merged: %d %s", code, body)
				}
				files["values/team-a.yaml"] = gitIn(t, rc.env, rc.bare, "show", "main:values/team-a.yaml")
			}
			merge(id)
			if !strings.Contains(files["values/team-a.yaml"], c.is) {
				t.Fatalf("the values:\n%s", files["values/team-a.yaml"])
			}
			// What it renders has another line since.
			reads(t, rc.s, rc.file, helmTemplate(t, files, "values/team-a.yaml")+"\n# since\n")
			if p := state(t, rc.s, id); p.State != ledger.StateApplied {
				t.Fatalf("read back: %s %s", p.State, p.Reason)
			}
			u := undoReady(t, rc.s, id)
			if u.State != ledger.StateReady {
				t.Fatalf("the undo: %s %s", u.State, u.Reason)
			}
			rc.run(renderTeamA, "RENDER_VALUES=values/team-a.yaml")
			if u = state(t, rc.s, u.ID); u.State != ledger.StateOpened {
				t.Fatalf("the undo: %s %s", u.State, u.Reason)
			}
			if got, want := rc.diffOf(u.ID), "values/team-a.yaml\n-"+c.is+"\n+"+c.was; got != want {
				t.Errorf("the undo changes:\n%s\nwant:\n%s", got, want)
			}
			if _, page, _ := ui(t, rc.h, http.MethodGet, "/proposals/"+itoa(u.ID), ana, "", nil); !strings.Contains(page, "Written to <bdi>values/team-a.yaml</bdi>, at <bdi>"+c.key+"</bdi>.") {
				t.Error("the undo's page doesn't say where it was written")
			}
			merge(u.ID)
			reads(t, rc.s, rc.file, helmTemplate(t, files, "values/team-a.yaml"))
			if u, p := state(t, rc.s, u.ID), state(t, rc.s, id); u.State != ledger.StateApplied || p.State != ledger.StateUndone {
				t.Errorf("the undo %s, the change %s", u.State, p.State)
			}
		})
	}
}

// Undone in a file whose other lines changed since, a for or a threshold
// is put back alone; the rule itself changed since, or a change that isn't
// one value, is for a person.
func TestUndoneInAFileChangedSince(t *testing.T) {
	parallel(t)
	more := "\n# since\n"
	for _, c := range []struct {
		name string
		form url.Values
		then func(string) string
		want string // the state
	}{
		{"for", forForm("15m"), func(d string) string { return d + more }, ledger.StateReady},
		{"threshold", url.Values{"rule": {"Errors"}, "kind": {"threshold"}, "bound": {"0"}, "value": {"8"}}, func(d string) string { return d + more }, ledger.StateReady},
		{"the rule changed", forForm("15m"), func(d string) string { return strings.Replace(d, "for: 15m", "for: 20m", 1) + more }, ledger.StateRefused},
	} {
		t.Run(c.name, func(t *testing.T) {
			parallel(t)
			s, dir := changesServer(t, nil)
			h := s.Handler()
			code, body, hd := ui(t, h, http.MethodPost, "/proposals", ana, "same-origin", c.form)
			if code != http.StatusSeeOther {
				t.Fatalf("proposing: %d %s", code, body)
			}
			id, _ := strconv.ParseInt(strings.TrimPrefix(hd.Get("Location"), "/proposals/"), 10, 64)
			approve(t, h, id, cy)
			s.jobs(t.Context(), false)
			p := state(t, s, id)
			if p.State != ledger.StateReady {
				t.Fatalf("ready: %s %s", p.State, p.Reason)
			}
			file := filepath.Join(dir, "shop.yaml")
			reads(t, s, file, p.Document)
			reads(t, s, file, c.then(p.Document))
			u := undoReady(t, s, id)
			if u.State != c.want {
				t.Fatalf("the undo: %s %s", u.State, u.Reason)
			}
			if c.want == ledger.StateReady && u.Document != ruleFile+more {
				t.Errorf("the undo writes:\n%s", u.Document)
			}
		})
	}
}
