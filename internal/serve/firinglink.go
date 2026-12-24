package serve

// A notification's link to its firing (docs/design/firinglinks.md): GET
// /firing and GET /api/v1/firing. Everything a link says is a key to look
// up in the ledger: it is bounded before anything is read, nothing of it
// is kept by a GET, and its texts are shown only where the firing it names
// isn't recorded yet.

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// The bounds on a link: the whole of it is maxQuery bytes at most, as any
// page's query is.
const (
	maxLinkRule   = 512
	maxLinkLabels = 64
	maxLinkName   = 128
	maxLinkValue  = 1024
	// linkAhead is how far past serve's clock a link's time may be.
	linkAhead = 24 * time.Hour
)

// firingLink is what a link holds. Anything else in its query is passed
// over, so that a later link may hold more.
type firingLink struct {
	Rule, Source string
	Labels       map[string]string
	Start, At    time.Time
}

// alert is the rule's name as the link gives it: its alerts' alertname,
// else rule=.
func (k firingLink) alert() string {
	if a := k.Labels["alertname"]; a != "" {
		return a
	}
	return k.Rule
}

// empty says the link holds nothing to look up.
func (k firingLink) empty() bool {
	return k.Rule == "" && k.Source == "" && len(k.Labels) == 0 && k.Start.IsZero() && k.At.IsZero()
}

// query is the link as this server writes it: what back= and the exact
// links of a list carry.
func (k firingLink) query() string {
	q := url.Values{}
	if k.Rule != "" {
		q.Set("rule", k.Rule)
	}
	if k.Source != "" {
		q.Set("source", k.Source)
	}
	if !k.Start.IsZero() {
		q.Set("start", strconv.FormatInt(k.Start.Unix(), 10))
	}
	if !k.At.IsZero() {
		q.Set("at", strconv.FormatInt(k.At.Unix(), 10))
	}
	for name, v := range k.Labels {
		q.Set("l."+name, v)
	}
	if len(q) == 0 {
		return "/firing"
	}
	return "/firing?" + q.Encode()
}

// linkText says a text of a link is within n bytes and shows as it is.
func linkText(s string, n int) bool {
	return len(s) <= n && utf8.ValidString(s) && !ledger.Hidden(s)
}

// linkOfQuery reads a link's query, or says why it is malformed. It reads
// nothing but the query.
func linkOfQuery(raw string, now time.Time) (firingLink, error) {
	var k firingLink
	if len(raw) > maxQuery {
		return k, bad("This link is malformed: it is longer than %d bytes", maxQuery)
	}
	q, err := url.ParseQuery(raw)
	if err != nil {
		return k, bad("This link is malformed: it can't be read as a query")
	}
	wrong := bad("This link is malformed: a name or a value in it is too long, or holds a character that doesn't show")
	for _, key := range slices.Sorted(maps.Keys(q)) {
		name, label := strings.CutPrefix(key, "l.")
		if !label && key != "rule" && key != "source" && key != "start" && key != "at" || label && name == "" {
			continue
		}
		if len(q[key]) > 1 {
			return k, bad("This link is malformed: it gives a parameter twice")
		}
		v := q[key][0]
		switch {
		case label:
			if !linkText(name, maxLinkName) || !linkText(v, maxLinkValue) {
				return k, wrong
			}
			if k.Labels == nil {
				k.Labels = map[string]string{}
			}
			k.Labels[name] = v
			if len(k.Labels) > maxLinkLabels {
				return k, bad("This link is malformed: it has more than %d labels", maxLinkLabels)
			}
		case key == "rule":
			if !linkText(v, maxLinkRule) {
				return k, wrong
			}
			k.Rule = v
		case key == "source":
			if v != "" && !ledger.ValidSource(v) {
				return k, wrong
			}
			k.Source = v
		case v != "":
			t, ok := linkTime(v, now)
			if !ok {
				return k, bad("This link is malformed: %s isn't a time", key)
			}
			if key == "start" {
				k.Start = t
			} else {
				k.At = t
			}
		}
	}
	if !linkText(k.alert(), maxLinkRule) {
		return k, wrong
	}
	return k, nil
}

// linkTime reads Unix seconds or an RFC 3339 time, after 1970 and at most
// linkAhead past now.
func linkTime(v string, now time.Time) (time.Time, bool) {
	var t time.Time
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		t = time.Unix(n, 0)
	} else if t, err = time.Parse(time.RFC3339, v); err != nil {
		return time.Time{}, false
	}
	if t.Unix() <= 0 || t.After(now.Add(linkAhead)) {
		return time.Time{}, false
	}
	return t.Truncate(time.Second), true
}

// findLink looks a link's firing up.
func (s *Server) findLink(ctx context.Context, k firingLink) (ledger.LinkQuery, ledger.LinkMatch, error) {
	q := ledger.LinkQuery{Alert: k.alert(), Source: k.Source, Labels: k.Labels, Start: k.Start, At: k.At}
	var err error
	if q.Within, err = s.within(ctx); err != nil {
		return q, ledger.LinkMatch{}, err
	}
	m, err := s.l.FiringsForLink(ctx, q)
	return q, m, err
}

// linkRows are firings as the link's page lists them: their stones, as the
// weeks count them, and their labels as Alert history shows them.
func (s *Server) linkRows(ctx context.Context, fs []ledger.Firing, o verdict.Options) ([]firingRow, error) {
	if len(fs) == 0 {
		return nil, nil
	}
	lines := make([]firingLine, len(fs))
	from, to := fs[0].Start, fs[0].Start
	for i, f := range fs {
		lines[i] = s.firingLine(f)
		if f.Start.Before(from) {
			from = f.Start
		}
		if f.Start.After(to) {
			to = f.Start
		}
	}
	judge, err := s.judgeOver(ctx, from, to.Add(time.Second), o, nil)
	if err != nil {
		return nil, err
	}
	judged(lines, judge, o)
	meta, err := s.ruleMeta(ctx)
	if err != nil {
		return nil, err
	}
	rows := make([]firingRow, len(lines))
	for i, l := range lines {
		row := firingRow{firingLine: l}
		ruled := meta[l.Rule].labels
		for _, name := range slices.Sorted(maps.Keys(l.Firing.Labels)) {
			val := l.Firing.Labels[name]
			c := labelChip{Text: name + "=" + val}
			switch rv, ok := ruled[name]; {
			case ok && rv == val:
				row.RuleChips = append(row.RuleChips, c)
			case len(row.Chips) < rowChips:
				row.Chips = append(row.Chips, c)
			default:
				row.More = append(row.More, c)
			}
		}
		rows[i] = row
	}
	return rows, nil
}

// exactLink is the link that opens f and no other, from the ledger's own
// rule and labels.
func exactLink(f ledger.Firing) string {
	return firingLink{Rule: f.Rule, Labels: f.Labels, Start: f.Start}.query()
}

// linkListed is a firing of a list, with its own link.
type linkListed struct {
	Row  firingRow
	Href string
}

func listed(rows []firingRow) []linkListed {
	out := make([]linkListed, len(rows))
	for i, r := range rows {
		out[i] = linkListed{r, exactLink(r.Firing)}
	}
	return out
}

// linkView is the link's page.
type linkView struct {
	// State is what the link came to; "unknown" for one that names no rule
	// the ledger has.
	State string
	// Rule is the rule's name as the ledger has it, or one its alerts carry
	// that the ledger's rules are known by: never a link's own text.
	Rule string
	// Lost says an empty link may have lost its query through the sign-in.
	Lost bool
	// Back is this link, where a form comes back to.
	Back string
	// Listed are the firings to pick among, or those nearest; More that
	// more fit than are listed.
	Listed []linkListed
	More   bool
	// Line is the firing found, F the same as the verdict's controls take
	// it; Loose that the link doesn't say which firing it is about.
	Line  *firingRow
	F     firingLine
	Loose bool
	// Cursor is how far the ledger has replayed, and Next about when the
	// run after it comes; On how long a firing still on has been.
	Cursor, Next time.Time
	On           time.Duration
	// Caught are the incidents it catches; Excused the quiet window that
	// excuses it; Previous when the firing it re-fired after started.
	Caught   []ledger.CaughtIncident
	Excused  string
	Previous time.Time
	// Action says the reader may answer whether it needed action, and
	// Unrelated or Real what else they may say; Why is why they may answer
	// nothing.
	Action, Unrelated, Real bool
	Answer                  string
	Why                     string
	// Firings and White are the rule's over four weeks.
	Firings, White int
	// Labels are the link's own, shown where its firing isn't recorded yet,
	// and NotifiedAt when a notification told of it, to Receiver.
	Labels []labelChip
	// Start is when the link says its alert started, where its firing isn't
	// recorded yet. Keep says the reader's answer to "needed action" is kept
	// until it is: Answer and Note are the one they gave, if any.
	Start      time.Time
	Keep       bool
	Note       string
	NotifiedAt time.Time
	Receiver   string
}

// linkRuleName is what the page calls the rules a link names.
func linkRuleName(q ledger.LinkQuery, m ledger.LinkMatch) string {
	switch {
	case len(m.Rules) == 0:
		return ""
	case len(m.Rules) == 1 || q.Source != "":
		return m.Rules[0]
	}
	// Told apart: the name they share, which the ledger's rules gave.
	return q.Alert
}

func (s *Server) firingPage(r *http.Request) (any, error) {
	ctx := r.Context()
	// Read again from the request: what the page wrapper read of it was
	// checked before it (firingRoutes).
	k, err := linkOfQuery(r.URL.RawQuery, s.now())
	if err != nil {
		return nil, err
	}
	v := &linkView{State: "unknown", Back: k.query()}
	if k.empty() {
		v.Lost = s.in != nil
		return v, nil
	}
	q, m, err := s.findLink(ctx, k)
	if err != nil || len(m.Rules) == 0 {
		return v, err
	}
	v.State, v.Rule, v.More, v.Cursor = string(m.State), linkRuleName(q, m), m.More, m.Cursor
	o, err := s.options(ctx)
	if err != nil {
		return nil, err
	}
	switch m.State {
	case ledger.LinkFound:
		v.Loose = !m.Exact && q.Start.IsZero()
		return v, s.foundLink(r, v, m.Firings[0], o)
	case ledger.LinkSeveral:
		rows, err := s.linkRows(ctx, m.Firings, o)
		v.Listed = listed(rows)
		return v, err
	case ledger.LinkNone:
		rows, err := s.linkRows(ctx, m.Near, o)
		v.Listed = listed(rows)
		return v, err
	case ledger.LinkNotRecorded:
		v.Start = q.Start
		for _, name := range slices.Sorted(maps.Keys(k.Labels)) {
			v.Labels = append(v.Labels, labelChip{Text: name + "=" + k.Labels[name]})
		}
		if !m.Cursor.IsZero() {
			if next := m.Cursor.Add(s.cfg.Settle + s.cfg.Every); next.After(s.now()) {
				v.Next = next
			}
		}
		// Kept only from a link that can tie one firing (ledger.LinkKeepable):
		// for the rest, the page says why, and above when the next run comes.
		switch cant := ledger.LinkKeepable(q, s.verdictBy(r)); {
		case cant != nil && s.why(r) == "":
			v.Why = cant.Error()
			if errors.Is(cant, ledger.ErrTooOld) {
				v.Why = "Answered only within 14 days of the firing."
			}
		default:
			if v.Keep, err = s.mayKeep(r, m.Rules, k.Labels); err != nil {
				return nil, err
			}
			switch {
			case v.Keep:
				if v.Answer, v.Note, err = s.l.KeptLinkAnswer(ctx, q, s.user(r)); err != nil {
					return nil, err
				}
			case s.why(r) != "":
				v.Why = s.why(r)
			case s.role(r) < editor && len(s.editsTeams(r)) == 0:
				v.Why = "Your role reads; an editor answers here."
			default:
				v.Why = "Another team's rule: an editor of that team, or of every team, answers here."
			}
		}
		if s.notifies() {
			v.NotifiedAt, v.Receiver, _, err = s.l.NotifiedAlert(ctx, q, q.Within(m.Rules[0]))
		}
	}
	return v, err
}

// foundLink fills the page of the one firing found.
func (s *Server) foundLink(r *http.Request, v *linkView, f ledger.Firing, o verdict.Options) error {
	ctx := r.Context()
	rows, err := s.linkRows(ctx, []ledger.Firing{f}, o)
	if err != nil {
		return err
	}
	lines := []firingLine{rows[0].firingLine}
	if err := s.saidOn(r, lines); err != nil {
		return err
	}
	if err := s.notifiedFirings(ctx, lines); err != nil {
		return err
	}
	rows[0].firingLine = lines[0]
	l := &rows[0]
	v.Line, v.F, v.Rule = l, l.firingLine, f.Rule
	if f.End.IsZero() && v.Cursor.After(f.Start) {
		v.On = v.Cursor.Sub(f.Start)
	}
	if f.White {
		if v.Caught, err = s.l.CaughtByFiring(ctx, f, o); err != nil {
			return err
		}
	}
	if f.Excused {
		if v.Excused, err = s.l.ExcusedBy(ctx, f); err != nil {
			return err
		}
	}
	if f.Refired {
		if v.Previous, err = s.l.PreviousStart(ctx, f); err != nil {
			return err
		}
	}
	role := s.role(r)
	v.Action = l.MayAction
	v.Unrelated = l.MayUnrelated && f.White && !l.HasUnrelated()
	v.Real = !s.cfg.ReadOnly && role >= editor && !f.White && !f.Excused && !f.SaidUnrelated()
	if l.Said != nil {
		v.Answer = l.Said.Action
	}
	switch {
	case v.Action:
	case s.why(r) != "":
		v.Why = s.why(r)
	case f.Excused:
		v.Why = "A quiet window excused this firing: there is nothing to answer."
	case l.Old && role != admin:
		v.Why = "Answered only within 14 days of the firing."
	case role < editor && len(s.editsTeams(r)) == 0:
		v.Why = "Your role reads; an editor answers here."
	default:
		v.Why = "Another team's rule: an editor of that team, or of every team, answers here."
	}
	t, err := s.tallies(ctx, 4)
	if err != nil {
		return err
	}
	id := t.id(f.Rule)
	for _, w := range t.weeks {
		v.Firings += t.by[w][id].Firings
		v.White += t.by[w][id].White
	}
	return nil
}

// refusedLink says r is a link its routes refuse from its query alone
// (firingRoutes): nothing of the ledger is read for it, what other
// replicas wrote neither.
func (s *Server) refusedLink(r *http.Request) bool {
	if p := r.URL.Path; p != "/firing" && p != "/api/v1/firing" {
		return false
	}
	_, err := linkOfQuery(r.URL.RawQuery, s.now())
	return err != nil
}

// firingRoutes are a link's page and its API. A malformed link is refused
// before anything of the ledger is read for it.
func (s *Server) firingRoutes(mux *http.ServeMux, page func(string, func(*http.Request) (any, error)) http.HandlerFunc) {
	checked := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if _, err := linkOfQuery(r.URL.RawQuery, s.now()); err != nil {
				s.oops(w, r, err)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /firing", checked(page("firing", s.firingPage)))
	mux.HandleFunc("GET /api/v1/firing", checked(s.cached(s.apiFiringLink)))
	mux.HandleFunc("POST /firing/answer", s.teamWrite(s.postFiringAnswer))
}

// postFiringAnswer is the form of a page whose firing wasn't recorded yet:
// "needed action" is kept until it is (docs/design/firinglinks.md), or,
// recorded since the page was read, said of it at once. What the link holds
// is bounded and looked up again, as on the page.
func (s *Server) postFiringAnswer(w http.ResponseWriter, r *http.Request) {
	if err := form(r); err != nil {
		s.oops(w, r, err)
		return
	}
	path, raw, _ := strings.Cut(r.PostFormValue("link"), "?")
	if path != "/firing" {
		s.oops(w, r, bad("link is the page's own"))
		return
	}
	k, err := linkOfQuery(raw, s.now())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	answer, note := r.PostFormValue("action"), strings.TrimSpace(r.PostFormValue("action_note"))
	if answer != verdict.ActionYes && answer != verdict.ActionNo {
		s.oops(w, r, bad("needed action is yes or no"))
		return
	}
	q, m, err := s.findLink(r.Context(), k)
	switch {
	case err != nil:
	case len(m.Rules) == 0:
		err = ledger.ErrNoFiring
	case m.State == ledger.LinkFound && m.Exact:
		f := m.Firings[0]
		c := ledger.VerdictChange{Action: &answer, FromLink: true}
		if note != "" {
			c.ActionNote = &note
		}
		var o verdict.Options
		if o, err = s.options(r.Context()); err == nil {
			_, err = s.l.SetVerdict(r.Context(), ledger.FiringKey{Rule: f.Rule, Labels: f.Labels, Start: f.Start}, c, s.verdictBy(r), o)
		}
		if err == nil {
			s.wroteAbout(w, r, k.query(), "verdict", "", f.ID)
			return
		}
	case m.State == ledger.LinkNotRecorded:
		if _, err = s.l.KeepLinkAnswer(r.Context(), q, answer, note, s.verdictBy(r), s.linkWait()); err == nil {
			s.wrote(w, r, k.query(), "link-kept", 0)
			return
		}
	default:
		err = ledger.ErrLinkRecorded
	}
	s.oops(w, r, err)
}

// linkWait is how long past its time and two evaluations a kept answer
// waits: the run that should record its firing, and the one after it.
func (s *Server) linkWait() time.Duration { return s.cfg.Settle + s.cfg.Every }

// mayKeep reports whether the reader may have an answer kept about the
// rules a link names.
func (s *Server) mayKeep(r *http.Request, rules []string, labels map[string]string) (bool, error) {
	switch {
	case s.cfg.ReadOnly:
		return false, nil
	case s.role(r) >= editor:
		return true, nil
	}
	teams := s.editsTeams(r)
	if len(teams) == 0 {
		return false, nil
	}
	return s.l.MayKeepFor(r.Context(), rules, labels, teams)
}

// apiLinkFiring is the firing a link named, as GET /api/v1/firing gives it.
type apiLinkFiring struct {
	apiFiring
	End       *time.Time      `json:"end"`
	Stone     string          `json:"stone"`
	Incidents []apiLinkCaught `json:"incidents"`
	Verdict   *apiVerdict     `json:"verdict"`
}

type apiLinkCaught struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// DelaySeconds is from the incident's start to the firing's.
	DelaySeconds int64 `json:"delay_seconds"`
	Linked       bool  `json:"linked"`
}

type apiLinkCandidate struct {
	apiFiring
	Stone string `json:"stone"`
	URL   string `json:"url"`
}

type apiLink struct {
	State         string             `json:"state"`
	Firing        *apiLinkFiring     `json:"firing"`
	Candidates    []apiLinkCandidate `json:"candidates"`
	More          bool               `json:"more"`
	RecordedUntil *time.Time         `json:"recorded_until"`
}

// stoneName is a firing's stone as the API says it.
func stoneName(l firingLine) string {
	switch {
	case l.White:
		return "caught"
	case l.Excused:
		return "excused"
	case l.Unjudged:
		return "not_judged"
	}
	return "caught_nothing"
}

// apiLabels are labels as the API gives them: an object, never null.
func apiLabels(l map[string]string) map[string]string {
	if l == nil {
		return map[string]string{}
	}
	return l
}

func (s *Server) apiFiringLink(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	fail := func(err error) { s.oops(w, r, err) }
	k, err := linkOfQuery(r.URL.RawQuery, s.now())
	if err != nil {
		fail(err)
		return
	}
	out := apiLink{State: string(ledger.LinkNone), Candidates: []apiLinkCandidate{}}
	var m ledger.LinkMatch
	if !k.empty() {
		if _, m, err = s.findLink(ctx, k); err != nil {
			fail(err)
			return
		}
	}
	if len(m.Rules) > 0 {
		out.State, out.More = string(m.State), m.More
		if !m.Cursor.IsZero() {
			c := m.Cursor.UTC()
			out.RecordedUntil = &c
		}
		o, err := s.options(ctx)
		if err != nil {
			fail(err)
			return
		}
		fs := m.Near
		if m.State != ledger.LinkNone {
			fs = m.Firings
		}
		rows, err := s.linkRows(ctx, fs, o)
		if err != nil {
			fail(err)
			return
		}
		if m.State == ledger.LinkFound {
			f := m.Firings[0]
			x := &apiLinkFiring{apiFiring: apiFiring{Rule: f.Rule, Labels: apiLabels(f.Labels), Start: f.Start.UTC()},
				Stone: stoneName(rows[0].firingLine), Incidents: []apiLinkCaught{}}
			if !f.End.IsZero() {
				end := f.End.UTC()
				x.End = &end
			}
			if f.White {
				caught, err := s.l.CaughtByFiring(ctx, f, o)
				if err != nil {
					fail(err)
					return
				}
				for _, c := range caught {
					x.Incidents = append(x.Incidents, apiLinkCaught{c.ID, c.Title, int64(c.Delay / time.Second), c.Linked})
				}
			}
			vs, err := s.l.VerdictsOf(ctx, []ledger.Firing{f})
			if err != nil {
				fail(err)
				return
			}
			if v, ok := vs[f.ID]; ok {
				said := verdictOut(v)
				x.Verdict = &said
			}
			out.Firing = x
		} else {
			base := strings.TrimRight(s.cfg.ExternalURL, "/")
			for _, row := range rows {
				out.Candidates = append(out.Candidates, apiLinkCandidate{
					apiFiring: apiFiring{Rule: row.Rule, Labels: apiLabels(row.Firing.Labels), Start: row.Start.UTC()},
					Stone:     stoneName(row.firingLine), URL: base + exactLink(row.Firing)})
			}
		}
	}
	writeJSON(w, out)
}
