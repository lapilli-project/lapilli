package serve

import (
	"encoding/json"
	"regexp"
	"strings"

	"lapilli.dev/internal/ledger"
)

// What the activity log says of a change, as a sentence (docs/design/ui.md,
// "Activity"): the log keeps a change as what it noted ("verdict on X
// {"pod":"a"} at 2026-11-02T23:08:00Z") and the data before and after; the
// page says it in words, with names: which rule, which firing, which team.
// One function builds them, changeSaid, and what isn't one of its shapes
// keeps what the ledger noted, as before.

// zeroUpdated is the time a change's data has for "not set", which says
// nothing to a reader and is left out of what the page shows of it.
var zeroUpdated = regexp.MustCompile(`,\s*"updated":\s*"0001-01-01T00:00:00Z"|"updated":\s*"0001-01-01T00:00:00Z"\s*,?\s*`)

// readable is a change's data as the page shows it: the same, but for the
// "updated" of no time left out.
func readable(data string) string { return zeroUpdated.ReplaceAllString(data, "") }

// changeSaid is a change as a sentence, in lang l, or what the ledger
// noted of it where it has none: that, in l where the catalog has its
// phrase (whatIn), and else in English, which the second result says. o
// names the teams.
func (s *Server) changeSaid(l string, o *owners, c ledger.LogEntry) (string, bool) {
	if said := s.changeSentence(l, o, c); said != "" {
		return said, false
	}
	return whatIn(l, c.What)
}

// changeSentence is changeSaid's sentences, "" for a change that is not
// one of their shapes.
func (s *Server) changeSentence(l string, o *owners, c ledger.LogEntry) string {
	what := ""
	after := func(v any) bool { return json.Unmarshal([]byte(c.After), v) == nil }
	before := func(v any) bool { return json.Unmarshal([]byte(c.Before), v) == nil }
	teamOf := func(id int64) string {
		if t, ok := o.byID[id]; ok {
			return t.Name
		}
		return ""
	}
	switch {
	case strings.HasPrefix(c.What, "verdict on "):
		rule, start, how, ok := ledger.VerdictOn(c.What)
		if !ok {
			return what
		}
		at := start.In(s.cfg.Loc).Format("01-02 15:04")
		switch how {
		case "undone":
			return tr(l, "Undid a verdict on a %s firing from %s", rule, at)
		case "taken away":
			return tr(l, "Took away a verdict on a %s firing from %s, as it moved to another firing", rule, at)
		}
		var v struct {
			Unrelated []string `json:"unrelated"`
			Action    string   `json:"action"`
		}
		var was struct {
			Unrelated []string `json:"unrelated"`
			Action    string   `json:"action"`
		}
		after(&v)
		before(&was)
		var parts []string
		if len(v.Unrelated) > 0 && len(was.Unrelated) == 0 {
			parts = append(parts, tr(l, "Said a %s firing from %s was unrelated to what it caught", rule, at))
		}
		if v.Action != was.Action {
			switch v.Action {
			case "yes":
				parts = append(parts, tr(l, "Marked a %s firing from %s as needing action", rule, at))
			case "no":
				parts = append(parts, tr(l, "Marked a %s firing from %s as needing no action", rule, at))
			default:
				parts = append(parts, tr(l, "Cleared whether a %s firing from %s needed action", rule, at))
			}
		}
		if len(parts) == 0 {
			parts = append(parts, tr(l, "Changed the verdict on a %s firing from %s", rule, at))
		}
		return strings.Join(parts, "; ")
	case strings.HasPrefix(c.What, "verdicts: needed action "):
		var v struct {
			Action  string            `json:"action"`
			Firings []json.RawMessage `json:"firings"`
		}
		if !after(&v) {
			return what
		}
		rules := map[string]bool{}
		for _, raw := range v.Firings {
			var f struct {
				Rule string `json:"rule"`
			}
			if json.Unmarshal(raw, &f) == nil {
				rules[f.Rule] = true
			}
		}
		of := tr(l, "%s (%s)", plural(l, len(v.Firings), "1 firing", "%d firings"), plural(l, len(rules), "1 rule", "%d rules"))
		switch v.Action {
		case "yes":
			return tr(l, "Marked %s as needing action", of)
		case "no":
			return tr(l, "Marked %s as needing no action", of)
		}
		return tr(l, "Cleared whether %s needed action", of)
	case strings.HasPrefix(c.What, ledger.ServiceNote):
		// "service account sa:NAME made", "... removed", "... token made",
		// "... token taken back": never what a token held.
		name, how, _ := strings.Cut(strings.TrimPrefix(c.What, ledger.ServiceNote), " ")
		var k struct {
			Hint string `json:"hint"`
		}
		switch how {
		case "made":
			return tr(l, "Made the service account %s", name)
		case "removed":
			return tr(l, "Removed the service account %s", name)
		case "token made":
			if after(&k) && k.Hint != "" {
				return tr(l, "Made a token for %s, ending …%s", name, k.Hint)
			}
		case "token taken back":
			if before(&k) && k.Hint != "" {
				return tr(l, "Took back the token of %s ending …%s", name, k.Hint)
			}
		}
		return what
	case strings.HasPrefix(c.What, ledger.RoleGiven) || strings.HasPrefix(c.What, ledger.RoleTaken):
		given := strings.HasPrefix(c.What, ledger.RoleGiven)
		var g struct {
			Who    string `json:"who"`
			TeamID int64  `json:"team_id"`
		}
		ok := after(&g)
		if !given {
			ok = before(&g)
		}
		if !ok || g.Who == "" {
			return what
		}
		who := strings.TrimPrefix(strings.TrimPrefix(g.Who, "user:"), "group:")
		if strings.HasPrefix(g.Who, "group:") {
			who = tr(l, "the group %s", who)
		}
		team := teamOf(g.TeamID)
		switch {
		case given && team != "":
			return tr(l, "Gave %s the editor role of %s", who, team)
		case given:
			return tr(l, "Gave %s the editor role of every team", who)
		case team != "":
			return tr(l, "Took the editor role of %s from %s", team, who)
		}
		return tr(l, "Took the editor role of every team from %s", who)
	case strings.HasPrefix(c.What, "task ") && (strings.HasSuffix(c.What, " made") || strings.HasSuffix(c.What, " changed")):
		var t ledger.Task
		if !after(&t) || t.ID == 0 {
			return what
		}
		if strings.HasSuffix(c.What, " made") {
			return tr(l, "Made task #%d: %s", t.ID, t.Title)
		}
		return tr(l, "Changed task #%d: %s", t.ID, t.Title)
	case strings.HasPrefix(c.What, "proposal #") && strings.HasSuffix(c.What, " made"):
		var p struct {
			ID   int64  `json:"id"`
			Kind string `json:"kind"`
			Rule string `json:"rule"`
		}
		if !after(&p) || p.ID == 0 {
			return what
		}
		return tr(l, "Made proposal #%d to change %s (%s)", p.ID, p.Rule, p.Kind)
	case strings.HasPrefix(c.What, "note on "):
		rule, _, _ := ledger.ChangeSubject(c.What, c.After)
		if len(rule) == 0 {
			return what
		}
		if strings.HasSuffix(c.What, " taken away") {
			return tr(l, "Took away the note on %s", rule[0])
		}
		var n struct {
			Status string `json:"status"`
		}
		if after(&n) && n.Status != "" {
			return tr(l, "Wrote the note on %s: %s", rule[0], tr(l, n.Status))
		}
		return tr(l, "Wrote the note on %s", rule[0])
	case strings.HasPrefix(c.What, "quiet window "), strings.HasPrefix(c.What, "team "), strings.HasPrefix(c.What, "report "), strings.HasPrefix(c.What, "marked window "),
		strings.HasPrefix(c.What, "goal "):
		a := aboutOf(c)
		if a.Name == "" {
			return what
		}
		saved, deleted := strings.HasSuffix(c.What, " kept"), strings.HasSuffix(c.What, " deleted")
		switch a.Kind {
		case "window":
			if saved {
				return tr(l, "Saved the quiet window %s", a.Name)
			} else if deleted {
				return tr(l, "Deleted the quiet window %s", a.Name)
			}
		case "team":
			if saved {
				return tr(l, "Saved the team %s", a.Name)
			} else if deleted {
				return tr(l, "Deleted the team %s", a.Name)
			}
		case "report":
			if saved {
				return tr(l, "Saved the report %s", a.Name)
			} else if deleted {
				return tr(l, "Deleted the report %s", a.Name)
			}
		case "marked":
			if saved {
				return tr(l, "Saved the marked window %s", a.Name)
			} else if deleted {
				return tr(l, "Deleted the marked window %s", a.Name)
			}
		case "goal":
			// What the file does of a goal has its own sentences, in whatPhrases.
			if saved {
				return tr(l, "Saved the goal %s", a.Name)
			} else if c.What == "goal "+a.Name+" deleted" {
				return tr(l, "Deleted the goal %s", a.Name)
			}
		}
		return what
	case strings.HasPrefix(c.What, "comment on "):
		rest := strings.TrimPrefix(c.What, "comment on ")
		if r, ok := strings.CutPrefix(rest, "rule "); ok && !strings.Contains(r, " copied in") {
			return tr(l, "Commented on the rule %s", r)
		}
		if t, ok := strings.CutPrefix(rest, "task "); ok && !strings.Contains(t, " copied in") {
			return tr(l, "Commented on task #%s", t)
		}
	case strings.HasPrefix(c.What, "setting "):
		if k := strings.TrimPrefix(c.What, "setting "); k != "" && !strings.ContainsAny(k, " \n") {
			return tr(l, "Changed the setting %s", k)
		}
	}
	return what
}
