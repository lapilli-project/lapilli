package serve

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// How a form answers (docs/design/ui.md, "One action first"): one sent with
// a mistake comes back as the page it was on, with what was typed in its
// fields and the mistake said at its field, status 400; one that worked
// lands on its page with a notice that says what was kept; a delete asks
// for a box ticked, which the server checks as well.

// formBackKey keeps a form's answer in a request's context, for the view
// of the page it comes back on to read.
type formBackKey struct{}

// shownErr is a mistake in a form: the field it is at ("" for none), the
// field's label and the message, both in the reader's language.
// shownErr is a mistake as a form says it: at its Field, with Msg; Href,
// where it has one, is the page that says more (the proposal that is open).
type shownErr struct{ Field, Label, Msg, Href string }

// formBack is what a form that wasn't kept comes back with.
type formBack struct {
	// Form is which form of the page it is, as its view asks for it.
	Form string
	On   bool
	Vals url.Values
	Errs []shownErr
	// Anchor is where the form is on its page, "#edit".
	Anchor string
}

// Failed says the form was sent and not kept.
func (f formBack) Failed() bool { return f.On && len(f.Errs) > 0 }

// Val is a field as typed when the form comes back, else as it is kept.
func (f formBack) Val(name, kept string) string {
	if f.On {
		return f.Vals.Get(name)
	}
	return kept
}

// Is says whether an option, or a radio, is the one typed, or the one
// kept.
func (f formBack) Is(name, value, kept string) bool {
	if f.On {
		return f.Vals.Get(name) == value
	}
	return kept == value
}

// Checked says whether a box of a group is ticked as typed, or as kept.
func (f formBack) Checked(name, value string, kept bool) bool {
	if f.On {
		return slices.Contains(f.Vals[name], value)
	}
	return kept
}

// msgOf is the mistake at a field.
func (f formBack) msgOf(name string) string {
	if !f.On {
		return ""
	}
	for _, e := range f.Errs {
		if e.Field == name {
			return e.Msg
		}
	}
	return ""
}

// Attr is what a field says of its mistake and its hint to the ones who
// can't see them: aria-invalid, and aria-describedby naming each.
func (f formBack) Attr(name string, hint bool) template.HTMLAttr {
	if hint {
		return f.AttrWith(name, "hint-"+name)
	}
	return f.AttrWith(name, "")
}

// AttrWith is Attr for a field that is described by others too, extra
// their ids.
func (f formBack) AttrWith(name, extra string) template.HTMLAttr {
	var ids []string
	if extra != "" {
		ids = append(ids, extra)
	}
	bad := f.msgOf(name) != ""
	if bad {
		ids = append(ids, "err-"+name)
	}
	var b strings.Builder
	if bad {
		b.WriteString(`aria-invalid="true"`)
	}
	if len(ids) > 0 {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, `aria-describedby="%s"`, strings.Join(ids, " "))
	}
	return template.HTMLAttr(b.String())
}

// fieldNote is what is said under a field: its hint, an example of what it
// takes, and the mistake in it.
type fieldNote struct{ Name, Hint, Msg string }

// Note is what is said under a field.
func (f formBack) Note(name, hint string) fieldNote {
	return fieldNote{Name: name, Hint: hint, Msg: f.msgOf(name)}
}

// formBackOf is the form's answer the request carries, for form: the zero
// one, which changes nothing, when it is for another.
func formBackOf(ctx context.Context, form string) formBack {
	if f, ok := ctx.Value(formBackKey{}).(formBack); ok && f.Form == form {
		return f
	}
	return formBack{}
}

// backFor is the answer of form a page is shown with.
func (s *Server) backFor(r *http.Request, form string) formBack { return formBackOf(r.Context(), form) }

// formBackIn is the answer a page is shown with, whichever form, for the
// notice at its top.
func formBackIn(ctx context.Context) formBack {
	f, _ := ctx.Value(formBackKey{}).(formBack)
	return f
}

// fieldErr is a mistake at a field of a form.
type fieldErr struct {
	Field string
	Err   error
}

// fieldBad is a request that can't be done as it is, at a field.
func fieldBad(field, format string, args ...any) fieldErr {
	return fieldErr{field, bad(format, args...)}
}

// fieldRule says a mistake whose text has contains is at a field, which
// label names.
type fieldRule struct{ contains, field string }

// formPage is the page a form comes back as: the template, the view that
// works it out, where it is, which form it is of the page, the fields'
// labels, and the rules that say which field a ledger's refusal is at.
type formPage struct {
	name   string
	view   func(*http.Request) (any, error)
	path   string // "/tasks/3?edit=1"
	pathID string // the {id} of the path, when it has one
	// pathKey is that wildcard's name, "id" when left out: a goal's is its
	// name.
	pathKey string
	form    string
	anchor  string
	labels  map[string]string
	rules   []fieldRule
	// order is the fields as the form has them: the mistakes are told in it.
	order []string
}

// deleting is the page as it is asked to delete: its own, without the form
// to change it, at its danger zone.
func (fp formPage) deleting() formPage {
	fp.path, _, _ = strings.Cut(fp.path, "?")
	fp.form, fp.anchor = "delete", "#danger"
	return fp
}

// formError reports whether err is the reader's to put right in the form:
// a mistake in what was typed, a name taken, a limit reached. A refusal of
// the reader, a page that isn't there and a failure are answered as before.
func formError(err error) bool {
	var b badRequest
	var inv ledger.ErrInvalid
	var no forbidden
	if errors.As(err, &no) || errors.Is(err, ledger.ErrNotYourTeam) || errors.Is(err, ledger.ErrNotYours) {
		return false
	}
	if c, ok := errCode(err); ok && c != http.StatusBadRequest {
		return false
	}
	return errors.As(err, &b) || errors.As(err, &inv) || errors.Is(err, ledger.ErrTaken) || errors.Is(err, ledger.ErrTooMany)
}

// formatOf is the text of an error apart from its values, as a rule can
// match it.
func formatOf(err error) string {
	var b badRequest
	var inv ledger.ErrInvalid
	switch {
	case errors.As(err, &b) && b.format != "":
		return b.format
	case errors.As(err, &inv):
		return inv.Format
	}
	return err.Error()
}

// fieldOf is the field a mistake is at, by the first rule it matches.
func (fp formPage) fieldOf(err error) string {
	f := formatOf(err)
	for _, ru := range fp.rules {
		if strings.Contains(f, ru.contains) {
			return ru.field
		}
	}
	return ""
}

// formFail answers a form sent with mistakes: the page it was on, with
// what was typed and each mistake at its field, status 400. A mistake
// that isn't the reader's to put right is answered as before (oops). Each
// of errs without a field is found one by fp's rules.
func (s *Server) formFail(w http.ResponseWriter, r *http.Request, fp formPage, errs ...fieldErr) {
	if len(errs) == 0 {
		return
	}
	for _, e := range errs {
		if !formError(e.Err) {
			s.oops(w, r, e.Err)
			return
		}
	}
	lg := lang(r)
	fb := formBack{Form: fp.form, On: true, Vals: r.PostForm, Anchor: fp.anchor}
	for _, e := range errs {
		if e.Field == "" {
			e.Field = fp.fieldOf(e.Err)
		}
		fb.Errs = append(fb.Errs, shownErr{Field: e.Field, Label: tr(lg, fp.labels[e.Field]), Msg: sentence(message(lg, e.Err)), Href: s.proposalOpenFor(r, e.Err)})
	}
	if len(fp.order) > 0 {
		rank := func(f string) int {
			if i := slices.Index(fp.order, f); i >= 0 {
				return i
			}
			return len(fp.order)
		}
		slices.SortStableFunc(fb.Errs, func(a, b shownErr) int { return rank(a.Field) - rank(b.Field) })
	}
	// The page as asked for with a GET, as a preview of a window answers.
	u, err := url.Parse(fp.path)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	// The page context the form was sent from, which its action carried.
	q := u.Query()
	for _, k := range []string{"team", "weeks"} {
		if v := r.URL.Query().Get(k); v != "" && !q.Has(k) {
			q.Set(k, v)
		}
	}
	u.RawQuery = q.Encode()
	gr := r.Clone(context.WithValue(r.Context(), formBackKey{}, fb))
	gr.Method, gr.URL, gr.RequestURI = http.MethodGet, u, u.RequestURI()
	gr.Form, gr.PostForm, gr.Body = nil, nil, http.NoBody
	if fp.pathID != "" {
		key := "id"
		if fp.pathKey != "" {
			key = fp.pathKey
		}
		gr.SetPathValue(key, fp.pathID)
	}
	tn, err := s.renderTurn(gr.Context())
	if err != nil {
		s.oops(w, r, err)
		return
	}
	defer tn.give()
	gr = gr.WithContext(context.WithValue(gr.Context(), turnKey{}, tn))
	gr, vr := s.withContext(gr, fp.name)
	v, err := fp.view(vr)
	if err != nil {
		s.oops(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.renderStatus(w, gr, fp.name, v, http.StatusBadRequest)
}

// sentence is a refusal's text as a sentence in a form: its first letter
// a capital, a full stop at its end. The ledger words its refusals in
// lower case, as the clause of a longer sentence, which a field's note and
// the notice at the top of a form aren't.
func sentence(msg string) string {
	r, n := utf8.DecodeRuneInString(msg)
	if n == 0 {
		return msg
	}
	msg = string(unicode.ToUpper(r)) + msg[n:]
	if last, _ := utf8.DecodeLastRuneInString(msg); !strings.ContainsRune(".!?。！？)」…", last) {
		msg += "."
	}
	return msg
}

// ackErr is the mistake of a delete sent with its box not ticked.
var errNotAcked = fieldBad("ack", "tick the box to say you have read what goes with it")

// acked says the box that confirms a delete was ticked.
func acked(r *http.Request) bool { return r.PostFormValue("ack") == "1" }

// Saved: what a write that worked says on the page it lands on. The query
// carries which, as a word and, where it names one, the number of what
// was kept: saved=task-added:4. A word that isn't one of these says
// nothing.

// savedTexts are what each says.
var savedTexts = map[string]string{
	"task-added":       "Task #%d added.",
	"task":             "Task #%d saved.",
	"task-deleted":     "Task #%d deleted.",
	"task-exists":      "Task #%d is open for it already: no second one was made.",
	"window-added":     "Quiet window added; its firings are judged again.",
	"window":           "Quiet window saved; its firings are judged again.",
	"window-deleted":   "Quiet window deleted; its firings are judged again.",
	"team-added":       "Team added.",
	"team":             "Team saved; its windows are judged again.",
	"team-deleted":     "Team deleted; its windows are judged again.",
	"report-added":     "Report added.",
	"report":           "Report saved.",
	"report-deleted":   "Report deleted.",
	"role-given":       "Role given.",
	"role-taken":       "Role taken away.",
	"service-made":     "Service account made.",
	"service-removed":  "Service account removed.",
	"token-taken-back": "Token taken back.",
	"digest":           "The weekly digest is saved.",
	"digest-flags":     "The weekly digest goes by the flags again.",
	"settings":         "Settings saved.",
	"settings-kept":    "Kept as the UI's.",
	"marked-deleted":   "Marked window deleted.",
	"marked":           "Marked window saved.",
	"marked-added":     "Marked window added.",
	"goal-added":       "Goal added.",
	"goal":             "Goal saved.",
	"goal-deleted":     "Goal deleted.",
	// Of one firing, named by sref: "NodeNotReady 11:00".
	"verdict":        "Saved for %s.",
	"verdict-undone": "Undone for %s.",
	"real":           "Incident %s written from it.",
	"real-already":   "%s had caught something, or had an incident, already.",
	"link-kept":      "Lapilli keeps your answer until it records the firing, then attaches it.",
}

// savedViews are the pages what was kept can be seen on, by what is said
// of it: the number n, or the sref, in the path.
var savedViews = map[string]string{
	"task-added":  "/tasks/%d",
	"task":        "/tasks/%d",
	"task-exists": "/tasks/%d",
	"real":        "/incidents/%s",
}

// commentTexts are what a comment written says, on the comments it is
// among, not at the top of the page: saved=comment.
var commentTexts = map[string]string{
	"comment":         "Comment added.",
	"comment-saved":   "Comment saved.",
	"comment-deleted": "Comment deleted.",
}

// savedComment is what a comment written says, in lang; "" for none.
func savedComment(lang string, q url.Values) string {
	if f, ok := commentTexts[q.Get("saved")]; ok {
		return tr(lang, f)
	}
	return ""
}

var savedRe = regexp.MustCompile(`^([a-z-]{1,24})(?::([0-9]{1,18}))?$`)

// savedNote is what a write that worked says, and where to see what it
// kept, "" for nowhere. What names the thing, the query's sref, is read
// within bounds: some text, short, with no control character.
func savedNote(lang string, q url.Values) (text, href string) {
	m := savedRe.FindStringSubmatch(q.Get("saved"))
	if m == nil {
		return "", ""
	}
	format, ok := savedTexts[m[1]]
	if !ok || rowKinds[m[1]] {
		return "", ""
	}
	view := savedViews[m[1]]
	switch {
	case strings.Contains(format, "%d"):
		n, _ := strconv.ParseInt(m[2], 10, 64)
		if view != "" {
			href = fmt.Sprintf(view, n)
		}
		return tr(lang, format, n), href
	case strings.Contains(format, "%s"):
		ref := q.Get("sref")
		if ref == "" || len(ref) > 300 || !utf8.ValidString(ref) || strings.ContainsFunc(ref, unicode.IsControl) {
			return "", ""
		}
		if view != "" {
			href = fmt.Sprintf(view, url.PathEscape(ref))
		}
		return tr(lang, format, ref), href
	}
	return tr(lang, format), ""
}

// rowKinds are the writes that were about one firing's row, whose notice
// is drawn in that row, and says what the ledger knows of the firing:
// never text from the query (sfiring is its id; sref, for "real", the
// incident written).
var rowKinds = map[string]bool{"verdict": true, "verdict-undone": true, "real": true, "real-already": true}

// savedAbout is what a write about one firing's row says, the row it says
// it in (the firing's id) and where to see what it kept. It is worked out
// from the ledger, from the firing's id and, for an incident written, its
// id, and says nothing for one that isn't there: the query's own words
// are never shown. "" for a write that isn't about a row.
func (s *Server) savedAbout(ctx context.Context, lang string, q url.Values) (text, href string, row int64) {
	m := savedRe.FindStringSubmatch(q.Get("saved"))
	if m == nil || !rowKinds[m[1]] {
		return
	}
	row, err := strconv.ParseInt(q.Get("sfiring"), 10, 64)
	if err != nil || row <= 0 {
		return "", "", 0
	}
	f, err := s.l.FiringByID(ctx, row)
	if err != nil {
		return "", "", 0
	}
	format := savedTexts[m[1]]
	if m[1] != "real" {
		return tr(lang, format, s.firingName(f)), "", row
	}
	id := q.Get("sref")
	if in, err := s.l.IncidentByID(ctx, id); err != nil || in.ID != id {
		return "", "", 0
	}
	return tr(lang, format, id), fmt.Sprintf(savedViews["real"], url.PathEscape(id)), row
}

// wroteAbout answers a form that worked and was about one firing's row:
// back to to, a page of this server with a fragment, perhaps, saying so
// (saved) and which firing it was (row), and for "real", the incident ref.
func (s *Server) wroteAbout(w http.ResponseWriter, r *http.Request, to, saved, ref string, row int64) {
	to, frag, _ := strings.Cut(to, "#")
	to = safeBack(to, "/")
	u, err := url.Parse(to)
	if err != nil {
		u = &url.URL{Path: "/"}
	}
	q := u.Query()
	q.Set("saved", saved)
	if ref != "" {
		q.Set("sref", ref)
	}
	q.Set("sfiring", strconv.FormatInt(row, 10))
	u.RawQuery = q.Encode()
	to = u.String()
	if frag != "" {
		to += "#" + url.PathEscape(frag)
	}
	back(w, r, to)
}

// savedLink is where a write that worked lands: to, with what it says.
func savedLink(to, saved string, n int64) string {
	if n != 0 {
		saved += ":" + strconv.FormatInt(n, 10)
	}
	u, err := url.Parse(to)
	if err != nil {
		return to
	}
	q := u.Query()
	q.Set("saved", saved)
	u.RawQuery = q.Encode()
	return u.String()
}

// wrote answers a form that worked: back to to, saying so.
func (s *Server) wrote(w http.ResponseWriter, r *http.Request, to, saved string, n int64) {
	to, frag, _ := strings.Cut(to, "#")
	to = safeBack(savedLink(to, saved, n), "/")
	if frag != "" {
		to += "#" + url.PathEscape(frag)
	}
	back(w, r, to)
}

// dangerView is a page's danger zone: the title, where its form goes with
// its hidden fields, what goes with the deleted, in the reader's language,
// the sentence the box confirms and the button's label. Reason asks why,
// as dropping a proposal does.
type dangerView struct {
	Title, Action string
	Hidden        []field
	Facts         []string
	Ack, Button   string
	Reason        bool
	// ReasonMax is how long the reason may be; 0 for 2,000 characters.
	ReasonMax int
	// Hint is a text to translate said before the box; BoxName and
	// BoxLabel a box more that must be ticked, its label a text to
	// translate.
	Hint, BoxName, BoxLabel string
	Back                    formBack
}

// plural is one of two texts: of one, or of many with n put in.
func plural(lg string, n int, one, many string) string {
	if n == 1 {
		return tr(lg, one)
	}
	return tr(lg, many, n)
}

// trCount is a text said of one thing or of many by n, the number it counts,
// which is args[at] in the text of many: of one, singular is said with args
// but that one, as it has the 1 in its words; of many, many with args all.
func trCount(lg string, n, at int, singular, many string, args ...any) string {
	if n == 1 {
		return tr(lg, singular, slices.Delete(slices.Clone(args), at, at+1)...)
	}
	return tr(lg, many, args...)
}

// flowFuncs are the templates' ways to show what a form needs.
var flowFuncs = template.FuncMap{
	// listChange is what a proposal changes, as the list says it: the
	// values, from what to what, each set apart.
	"listChange": func(lg string, l proposalLine) template.HTML { return listChange(lg, l) },
	// reportField is a field of the report a form changes, as the form
	// takes it; "" when it adds one.
	"reportField": func(e *reportLine, field string) string {
		if e == nil {
			return ""
		}
		switch field {
		case "name":
			return e.Name
		case "schedule":
			return e.Schedule
		case "span":
			return e.Span
		case "zone":
			return e.Zone
		case "team":
			return strconv.FormatInt(e.TeamID, 10)
		}
		return ""
	},
	// reportHas says whether a box of a report's form is ticked as kept:
	// as the report has it, or, for one to add, as the default has it.
	"reportHas": func(e *reportLine, value, field string, def []string) bool {
		if e == nil {
			return slices.Contains(def, value)
		}
		if field == "sections" {
			return slices.Contains(e.Sections, value)
		}
		return slices.Contains(e.Dests, value)
	},
	// taskKind is the kind of a task as it is said: a task to write
	// something is a runbook for the rule it is about, or a new rule.
	"taskKind": func(kind, rule string) string {
		if kind == "write" {
			if rule != "" {
				return "write a runbook"
			}
			return "write a rule"
		}
		return kind
	},
}

// settingsFail is the page a form of the Settings page comes back as:
// form is which, tab the part of the page (settingsTabs) and anchor where
// it is in that. The settings' fields are labelled by their flags.
func (s *Server) settingsFail(form, tab, anchor string) formPage {
	labels := map[string]string{"impact": "Impact signal (PromQL)", "impact-for": "How long it must last", "depends": "Calls between services (PromQL)",
		"depends-labels": "Labels that name the caller and the callee", "depends-depth": "How many calls away", "depends-direction": "Which way"}
	for _, st := range settable {
		labels[st.key] = st.flag
	}
	return formPage{name: "settings", view: s.settingsPage, path: "/settings?tab=" + tab, form: form, anchor: anchor, labels: labels,
		rules: []fieldRule{{"--depends-labels", "depends-labels"}, {"--depends-depth", "depends-depth"}, {"--depends-direction", "depends-direction"}}}
}

// listChange is what a proposal changes, in a line for the list: a for or
// a threshold, from what to what; the rest as its kind is said.
func listChange(lg string, l proposalLine) template.HTML {
	ev := proposalEvidence(l.Proposal)
	v := func(x string) string { return rules.Shown(strings.Join(strings.Fields(x), " ")) }
	switch l.Kind {
	case ledger.KindFor:
		to := ev.For
		if ev.Edit != nil && ev.Edit.For != nil {
			to = *ev.Edit.For
		}
		switch {
		case to <= 0:
		case l.WasKnown:
			return trBDI(lg, "\"for\" %s → %s", verdict.Duration(l.Was), verdict.Duration(to))
		default:
			return trBDI(lg, "\"for\" → %s", verdict.Duration(to))
		}
	case ledger.KindThreshold:
		if ev.Edit != nil && ev.Edit.From != "" {
			return trBDI(lg, "threshold %s → %s", v(ev.Edit.From), v(ev.Edit.To))
		}
	case ledger.KindSays:
		if ev.Edit != nil && ev.Edit.Unset {
			return trBDI(lg, "%s, taken out", v(ev.Edit.Annotation))
		}
		if ev.Edit != nil && ev.Edit.Annotation != "" {
			return trBDI(lg, "%s, written anew", v(ev.Edit.Annotation))
		}
	case ledger.KindUndo:
		return trBDI(lg, "undoing #%d", l.Follows)
	}
	return template.HTML(template.HTMLEscapeString(tr(lg, kindText(l.Kind))))
}

// proposalOpenFor is, for the refusal of a proposal for a rule that has
// one not yet finished with (one at a time), that proposal's page: so the
// refusal says which, not only that there is one. "" for any other.
func (s *Server) proposalOpenFor(r *http.Request, err error) string {
	if !errors.Is(err, ledger.ErrProposed) && !strings.Contains(err.Error(), "has a proposal not yet finished with") {
		return ""
	}
	rule := strings.TrimSpace(r.PostFormValue("rule"))
	if rule == "" {
		return ""
	}
	ps, e := s.l.Proposals(r.Context(), ledger.ProposalQuery{Rule: rule, Limit: 20})
	if e != nil {
		return ""
	}
	for _, p := range ps {
		if p.Open() {
			return s.pageContext(r).Link(fmt.Sprintf("/proposals/%d", p.ID))
		}
	}
	return ""
}
