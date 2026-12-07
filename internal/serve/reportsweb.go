package serve

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"lapilli.dev/internal/ledger"
)

// The reports' pages and API: everyone sees them and their previews;
// admins make, change and remove them, as a report sends the ledger's
// numbers somewhere, as the settings do; a team's editors, and editors,
// a team's report, sent to the team's own destination
// (docs/design/serveops.md). The weekly digest is an admin's.
func (s *Server) reportRoutes(mux *http.ServeMux, page func(string, func(*http.Request) (any, error)) http.HandlerFunc) {
	mux.HandleFunc("GET /reports", page("reports", s.reportsPage))
	mux.HandleFunc("GET /reports/digest", page("report", s.digestPage))
	mux.HandleFunc("GET /reports/{id}", page("report", s.reportPage))
	mux.HandleFunc("POST /reports", s.reportWrite(s.postReport))
	mux.HandleFunc("POST /reports/digest", s.admin(s.postDigestSet))
	mux.HandleFunc("POST /reports/digest/delete", s.admin(s.deleteDigestSet))
	mux.HandleFunc("POST /reports/{id}/delete", s.reportWrite(s.deleteReport))

	mux.HandleFunc("GET /api/v1/reports", s.cached(s.apiScheduleds))
	mux.HandleFunc("GET /api/v1/reports/digest", s.cached(s.apiDigest))
	mux.HandleFunc("GET /api/v1/reports/digest/preview", s.cached(s.apiDigestPreview))
	mux.HandleFunc("GET /api/v1/reports/{id}", s.cached(s.apiScheduled))
	mux.HandleFunc("GET /api/v1/reports/{id}/preview", s.cached(s.apiPreview))
	mux.HandleFunc("POST /api/v1/reports", s.reportWrite(s.apiPutScheduled))
	mux.HandleFunc("PUT /api/v1/reports/digest", s.admin(s.apiPutDigest))
	mux.HandleFunc("DELETE /api/v1/reports/digest", s.admin(s.apiDelete(func(r *http.Request, _ int64) error {
		return s.backToFlags(r.Context(), s.user(r))
	})))
	mux.HandleFunc("PUT /api/v1/reports/{id}", s.reportWrite(s.apiPutScheduled))
	mux.HandleFunc("DELETE /api/v1/reports/{id}", s.reportWrite(s.apiDelete(func(r *http.Request, id int64) error {
		return s.l.DeleteScheduled(r.Context(), id, s.user(r))
	})))
}

// reportWrite is a handler that changes the reports: an admin's, any; an
// editor's, a team's; a team's editor's, their team's. The ledger refuses
// the rest in the write itself.
func (s *Server) reportWrite(h http.HandlerFunc) http.HandlerFunc {
	return s.teamWrite(func(w http.ResponseWriter, r *http.Request) {
		if _, limited := scoped(r); !limited && s.role(r) < admin {
			own, err := s.owners(r.Context())
			if err != nil {
				s.oops(w, r, err)
				return
			}
			var all []int64
			for _, t := range own.teams {
				all = append(all, t.ID)
			}
			r = r.WithContext(ledger.WithTeams(r.Context(), all))
		}
		h(w, r)
	})
}

// reportLine is a report as the pages and the API show it.
type reportLine struct {
	ledger.Scheduled
	// SetBy is "flags" for the weekly digest, which --digest,
	// --team-digest and --slack-webhook-file define.
	SetBy string `json:"set_by,omitempty"`
	// TeamName is its team's name.
	TeamName string `json:"team,omitempty"`
	// LastSent is the end of the last span it was sent for.
	LastSent time.Time `json:"last_span_end,omitzero"`
	// Kind is "digest" for the weekly digest.
	Kind string `json:"kind,omitempty"`
	// Stopped says why it doesn't send: "off", or "team removed".
	Stopped string `json:"stopped,omitempty"`
	// Unknown are the destinations it names that nothing names now.
	Unknown []string `json:"unknown_dests,omitempty"`
	// Words is when it is sent, said in words in the reader's language:
	// the page's alone.
	Words string `json:"-"`
}

// digestSections are what the weekly digest holds.
var digestSections = []string{"look", "summary", "noise", "missed", "woken", "refired", "deploys", "marked", "notifications", "replay", "sources", "tasks", "suggestions"}

// reportLines are the reports kept, and first, when it sends anywhere, the
// weekly digest the flags define.
func (s *Server) reportLines(ctx context.Context) ([]reportLine, error) {
	rs, err := s.l.Scheduleds(ctx)
	if err != nil {
		return nil, err
	}
	own, err := s.owners(ctx)
	if err != nil {
		return nil, err
	}
	var out []reportLine
	if d := s.digestLine(ctx); d != nil {
		out = append(out, *d)
	}
	known := s.reportDests()
	for _, r := range rs {
		l := reportLine{Scheduled: r}
		if team, ok := reportTeam(r, own); !ok {
			l.Stopped = "team removed"
		} else if team != nil {
			l.TeamName = team.Name
		}
		if !r.Enabled && l.Stopped == "" {
			l.Stopped = "off"
		}
		for _, d := range r.Dests {
			if !slices.Contains(known, d) {
				l.Unknown = append(l.Unknown, d)
			}
		}
		sent, err := s.l.Told(ctx, ledger.ReportSentKey(r.ID))
		if err != nil {
			return nil, err
		}
		if n, err := strconv.ParseInt(sent, 10, 64); err == nil {
			l.LastSent = time.Unix(n, 0).UTC()
		}
		out = append(out, l)
	}
	return out, nil
}

// digestLine is the weekly digest, as a report the flags or the ledger
// define: nil when the flags define it, it goes nowhere, and nothing names
// anywhere it could go, to set it to.
func (s *Server) digestLine(ctx context.Context) *reportLine {
	d := s.digestLineAll(ctx)
	if d.SetBy == "flags" && len(d.Dests) == 0 && !s.sendsReports() {
		return nil
	}
	return d
}

// digestLineAll is the weekly digest, whether it goes anywhere or not.
func (s *Server) digestLineAll(ctx context.Context) *reportLine {
	in, err := s.digestNow(ctx)
	if err != nil {
		s.log.Warn("the weekly digest as set in the ledger can't be read: the flags' is shown", "err", err)
	}
	d := &reportLine{Scheduled: ledger.Scheduled{Name: "weekly digest", Schedule: "weekly " + in.When.String(), Zone: "ledger",
		Sections: digestSections, Dests: in.Dests, Enabled: in.On}, SetBy: "flags", Kind: "digest"}
	if d.Dests == nil {
		d.Dests = []string{}
	}
	if in.Set != nil {
		d.SetBy, d.Updated, d.UpdatedBy = "ledger", in.Set.Updated, in.Set.By
		if !in.On {
			d.Stopped = "off"
		}
		known := s.reportDests()
		for _, x := range in.Dests {
			if !slices.Contains(known, x) {
				d.Unknown = append(d.Unknown, x)
			}
		}
	}
	// Posted to Slack, or told through the outbox.
	sent, _ := s.l.Meta(ctx, "digest-sent")
	told, _ := s.l.Told(ctx, "digest-told")
	for _, v := range []string{sent, told} {
		if week, err := strconv.ParseInt(v, 10, 64); err == nil {
			if to := s.l.Midnight(week); to.After(d.LastSent) {
				d.LastSent = to
			}
		}
	}
	return d
}

type reportsView struct {
	Lines []reportLine
	// Teams are those the reader may make a report for; Everyone, whether
	// a report for everyone too (an admin).
	Teams    []ledger.Team
	Everyone bool
	// Dests are the destinations a report can go to; Sections, what it
	// can hold.
	Dests, Sections, Default []string
	Most                     int
	// Declared says some of them --config declares; MayEditDeclared, some
	// of those the reader could change were they not.
	Declared, MayEditDeclared bool
	// Form is the form to add one.
	Form reportForm
}

// reportForm is a report's form, to add one or to change one: as kept or
// as typed (Back).
type reportForm struct {
	Back formBack
	// E is the report to change; nil to add one.
	E                        *reportLine
	Teams                    []ledger.Team
	Everyone                 bool
	Dests, Sections, Default []string
	Most                     int
}

// digestForm is the weekly digest's form.
type digestForm struct {
	Back        formBack
	D           *reportLine
	DigestDests []string
}

// mayEdit reports whether the reader may change a report: an admin any; who
// isn't, one of a team they may pick, sent only to the team's own
// destination.
func (v reportsView) mayEdit(l reportLine) bool {
	if v.Everyone {
		return true
	}
	i := slices.IndexFunc(v.Teams, func(t ledger.Team) bool { return t.ID == l.TeamID })
	return l.TeamID > 0 && i >= 0 && !slices.ContainsFunc(l.Dests, func(d string) bool { return d != "team:"+v.Teams[i].Name })
}

// MayEdit is mayEdit, for the page.
func (v reportsView) MayEdit(l reportLine) bool { return v.mayEdit(l) }

// reportPicks is what the reader may pick in a report's form: who it is for
// (everyone, for an admin) and where it goes. Who isn't an admin makes a
// team's report, to the team's own destination.
func (s *Server) reportPicks(r *http.Request, own *owners) (everyone bool, teams []ledger.Team, dests []string) {
	if s.role(r) == admin {
		return true, own.teams, s.reportDests()
	}
	edits := s.editsTeams(r)
	for _, t := range own.teams {
		if s.role(r) == editor || slices.Contains(edits, t.ID) {
			teams = append(teams, t)
			if d := "team:" + t.Name; slices.Contains(s.reportDests(), d) {
				dests = append(dests, d)
			}
		}
	}
	return false, teams, dests
}

func (s *Server) reportFormOf(r *http.Request, own *owners, e *reportLine) reportForm {
	everyone, teams, dests := s.reportPicks(r, own)
	return reportForm{Back: s.backFor(r, "report"), E: e, Teams: teams, Everyone: everyone, Dests: dests, Sections: ledger.ReportSections,
		Default: ledger.DefaultSections, Most: ledger.MaxScheduled}
}

func (s *Server) reportsPage(r *http.Request) (any, error) {
	ctx := r.Context()
	// A report is changed on its own page: an old link comes there.
	if edit := r.URL.Query().Get("edit"); edit == "digest" {
		return nil, redirect{"/reports/digest?edit=1#edit"}
	} else if _, err := strconv.ParseInt(edit, 10, 64); err == nil {
		return nil, redirect{"/reports/" + edit + "?edit=1#edit"}
	}
	lines, err := s.reportLines(ctx)
	if err != nil {
		return nil, err
	}
	own, err := s.owners(ctx)
	if err != nil {
		return nil, err
	}
	for i := range lines {
		lines[i].Words = reportWords(lang(r), lines[i].Schedule, lines[i].Span)
	}
	// The team picked in the bar: its own reports, and everyone's.
	if _, team := s.teamFilter(own, r.URL.Query().Get("team")); team != nil {
		lines = slices.DeleteFunc(lines, func(l reportLine) bool { return l.TeamID != team.ID && l.TeamID != 0 })
	}
	v := reportsView{Lines: lines, Sections: ledger.ReportSections, Default: ledger.DefaultSections, Most: ledger.MaxScheduled}
	v.Everyone, v.Teams, v.Dests = s.reportPicks(r, own)
	v.Form = s.reportFormOf(r, own, nil)
	for _, l := range v.Lines {
		if l.Declared && l.SetBy == "" {
			v.Declared = true
			v.MayEditDeclared = v.MayEditDeclared || v.mayEdit(l)
		}
	}
	return v, nil
}

type reportView struct {
	reportLine
	Preview *built
	// Why is why there is no preview.
	Why string
	// Edit says the form to change it replaces the top of the page; May,
	// that the reader may change it; Form is that form, Digest the weekly
	// digest's; Danger is where it is deleted.
	Edit, May bool
	Form      reportForm
	Digest    digestForm
	Danger    dangerView
}

func (s *Server) reportPage(r *http.Request) (any, error) {
	line, err := s.reportByID(r.Context(), pathID(r))
	if err != nil {
		return nil, err
	}
	own, err := s.owners(r.Context())
	if err != nil {
		return nil, err
	}
	line.Words = reportWords(lang(r), line.Schedule, line.Span)
	v := reportView{reportLine: line, Edit: r.URL.Query().Get("edit") == "1"}
	v.Preview, err = s.preview(r.Context(), line.Scheduled)
	if err != nil {
		v.Why = message(lang(r), err)
	}
	rv := reportsView{Teams: nil}
	rv.Everyone, rv.Teams, _ = s.reportPicks(r, own)
	v.May = !line.Declared && rv.mayEdit(line)
	v.Form = s.reportFormOf(r, own, &line)
	lg := lang(r)
	v.Danger = dangerView{Title: "Delete this report", Action: s.pageContext(r).Link(fmt.Sprintf("/reports/%d/delete", line.ID)), Button: "Delete this report",
		Ack: "I want to delete this report; it is not sent again", Back: s.backFor(r, "delete"),
		Facts: []string{tr(lg, "The report is deleted and is not sent again. What was sent stays where it went.")}}
	return v, nil
}

// reportFail is the page a report's form comes back as: the list's, for
// one to add, the report's own, asked to edit, for one to change.
func (s *Server) reportFail(id int64) formPage {
	fp := formPage{name: "reports", view: s.reportsPage, path: "/reports", form: "report", anchor: "#add", labels: reportLabels, rules: reportRules}
	if id != 0 {
		fp.name, fp.view, fp.path, fp.anchor = "report", s.reportPage, fmt.Sprintf("/reports/%d?edit=1", id), "#edit"
		fp.pathID = strconv.FormatInt(id, 10)
	}
	return fp
}

var reportLabels = map[string]string{"name": "Name", "schedule": "When", "span": "Span (a cron expression only; empty for the time since the one before)",
	"team": "For whom", "zone": "Times in", "sections": "Holds", "dests": "To", "enabled": "On (sent on its schedule)", "ack": "Confirm"}

var reportRules = []fieldRule{{"a report's name", "name"}, {"there is a report called", "name"}, {"a span is", "span"}, {"a preset's span", "span"}, {"counted in its team's zone", "zone"},
	{"zone is", "zone"}, {"sections are", "sections"}, {"destination", "dests"}, {"no team", "team"}, {"team's editors make", "team"}, {"reports the ledger keeps", "name"},
	{"a schedule", "schedule"}, {"want", "schedule"}, {"cron", "schedule"}, {"fall due", "schedule"}, {"hourly", "schedule"}, {"weekly", "schedule"}}

// reportByID is one report, as the pages show it.
func (s *Server) reportByID(ctx context.Context, id int64) (reportLine, error) {
	lines, err := s.reportLines(ctx)
	if err != nil {
		return reportLine{}, err
	}
	for _, l := range lines {
		if l.SetBy == "" && l.ID == id && id != 0 {
			return l, nil
		}
	}
	return reportLine{}, ledger.ErrNotFound
}

// putReport keeps a report people made or changed, refusing destinations
// nothing names; and, from who isn't an admin, any but the report's own
// team's.
func (s *Server) putReport(r *http.Request, x ledger.Scheduled) (int64, error) {
	if err := s.knowsDests(x); err != nil {
		return 0, err
	}
	if _, limited := scoped(r); limited {
		own, err := s.owners(r.Context())
		if err != nil {
			return 0, err
		}
		for _, d := range x.Dests {
			if t, ok := own.byID[x.TeamID]; !ok || d != "team:"+t.Name {
				return 0, errTeamDest
			}
		}
	}
	return s.l.PutScheduled(r.Context(), x, s.user(r), s.now())
}

// errTeamDest is a team's report, from who isn't an admin, sent elsewhere
// than to the team's own destination.
var errTeamDest = errors.New("a team's report goes to its team's own destination (team:NAME), unless an admin sends it elsewhere")

// digestPage is the weekly digest, and how it would be sent now.
func (s *Server) digestPage(r *http.Request) (any, error) {
	v := reportView{reportLine: *s.digestLineAll(r.Context()), Edit: r.URL.Query().Get("edit") == "1" && s.role(r) == admin}
	v.Words = reportWords(lang(r), v.Schedule, v.Span)
	var err error
	if v.Preview, err = s.digestPreview(r.Context()); err != nil {
		v.Why = message(lang(r), err)
	}
	v.Digest = digestForm{Back: s.backFor(r, "digest"), D: &v.reportLine, DigestDests: s.reportDests()}
	return v, nil
}

// digestFail is the page the weekly digest's form comes back as.
func (s *Server) digestFail() formPage {
	return formPage{name: "report", view: s.digestPage, path: "/reports/digest?edit=1", form: "digest", anchor: "#edit",
		labels: map[string]string{"schedule": "When", "dests": "To"}, rules: []fieldRule{{"destination", "dests"}, {"weekly", "schedule"}, {"want", "schedule"}}}
}

func (s *Server) postDigestSet(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	d := ledger.DigestSet{Schedule: r.PostFormValue("schedule"), Dests: r.PostForm["dests"], Enabled: r.PostFormValue("enabled") == "1"}
	if err := s.putDigest(r.Context(), d, s.user(r)); err != nil {
		s.formFail(w, r, s.digestFail(), fieldErr{Err: err})
		return
	}
	s.wrote(w, r, "/reports/digest", "digest", 0)
}

func (s *Server) deleteDigestSet(w http.ResponseWriter, r *http.Request) {
	if err := s.backToFlags(r.Context(), s.user(r)); err != nil {
		s.oops(w, r, err)
		return
	}
	s.wrote(w, r, "/reports/digest", "digest-flags", 0)
}

func (s *Server) apiDigest(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.digestLineAll(r.Context()))
}

func (s *Server) apiDigestPreview(w http.ResponseWriter, r *http.Request) {
	b, err := s.digestPreview(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	writeJSON(w, b.about())
}

// apiPutDigest sets the weekly digest: when (weekly DAY@HH:MM), where to,
// and whether it is sent. The rest is the digest's own.
func (s *Server) apiPutDigest(w http.ResponseWriter, r *http.Request) {
	d := ledger.DigestSet{Enabled: true} // unless it says otherwise
	if err := readJSON(r, &d); err != nil {
		s.oops(w, r, err)
		return
	}
	if err := s.putDigest(r.Context(), d, s.user(r)); err != nil {
		s.oops(w, r, err)
		return
	}
	writeJSON(w, s.digestLineAll(r.Context()))
}

func (s *Server) postReport(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	x := ledger.Scheduled{ID: formInt(r, "id"), Name: r.PostFormValue("name"), TeamID: formInt(r, "team"),
		Schedule: r.PostFormValue("schedule"), Span: strings.TrimSpace(r.PostFormValue("span")), Zone: r.PostFormValue("zone"),
		Sections: r.PostForm["sections"], Dests: r.PostForm["dests"], Enabled: r.PostFormValue("enabled") == "1"}
	id, err := s.putReport(r, x)
	if err != nil {
		f := fieldErr{Err: err}
		s.formFail(w, r, s.reportFail(x.ID), f)
		return
	}
	saved := "report-added"
	if x.ID != 0 {
		saved = "report"
	}
	s.wrote(w, r, fmt.Sprintf("/reports/%d", id), saved, 0)
}

func (s *Server) deleteReport(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	if !acked(r) {
		s.formFail(w, r, s.reportFail(pathID(r)).deleting(), errNotAcked)
		return
	}
	if err := s.l.DeleteScheduled(r.Context(), pathID(r), s.user(r)); err != nil {
		s.oops(w, r, err)
		return
	}
	s.wrote(w, r, "/reports", "report-deleted", 0)
}

func (s *Server) apiScheduleds(w http.ResponseWriter, r *http.Request) {
	lines, err := s.reportLines(r.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	writeJSON(w, orNoneOf(lines))
}

func (s *Server) apiScheduled(w http.ResponseWriter, r *http.Request) {
	line, err := s.reportByID(r.Context(), pathID(r))
	if err != nil {
		s.oops(w, r, err)
		return
	}
	writeJSON(w, line)
}

// apiPreview is a report as it would be sent now, for its last span, sent
// nowhere: what report.ready would say.
func (s *Server) apiPreview(w http.ResponseWriter, r *http.Request) {
	line, err := s.reportByID(r.Context(), pathID(r))
	if err != nil {
		s.oops(w, r, err)
		return
	}
	b, err := s.preview(r.Context(), line.Scheduled)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	writeJSON(w, b.about())
}

func (s *Server) apiPutScheduled(w http.ResponseWriter, r *http.Request) {
	x := ledger.Scheduled{Enabled: true} // unless it says otherwise
	if err := readJSON(r, &x); err != nil {
		s.oops(w, r, err)
		return
	}
	x.ID = 0
	if r.Method == http.MethodPut {
		var err error
		if x.ID, err = putID(r); err != nil {
			s.oops(w, r, err)
			return
		}
	}
	id, err := s.putReport(r, x)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	line, err := s.reportByID(r.Context(), id)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	answer(w, r, fmt.Sprintf("/api/v1/reports/%d", id), line)
}

// stoppedReports are the names of the reports whose team was removed.
func (s *Server) stoppedReports(ctx context.Context) ([]string, error) {
	rs, err := s.l.Scheduleds(ctx)
	if err != nil || len(rs) == 0 {
		return nil, err
	}
	own, err := s.owners(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range rs {
		if _, ok := reportTeam(r, own); !ok {
			out = append(out, r.Name)
		}
	}
	return out, nil
}
