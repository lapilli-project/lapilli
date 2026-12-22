package serve

import (
	"cmp"
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// The digest's first block, and the report section look, are the overview's
// What to look at, said in lines (docs/design/digest.md, item 3).

// lookIn is what What to look at is worked out from: the four weeks'
// tallies, who owns what, the rules' lines, the incidents no alert caught
// and the impact windows waiting for a decision, and the tasks open.
type lookIn struct {
	t            *tallies
	o            *owners
	team         *ledger.Team
	lines        []ruleLine
	silent       []string
	missed       []ledger.Incident
	undecided    int
	replayedFrom time.Time
	// v is the dashboard so far: which rules couldn't be replayed.
	v    dashboard
	open []ledger.Task
}

// lookOut is What to look at, before it is cut to what a page shows or
// grouped by rule: its actions, and the goals card of the overview.
type lookOut struct {
	actions []action
	goals   *goalsCard
	// span is the week the suggestions among them were backtested over.
	span string
}

// lookActions are what to look at, the most telling first: the same for
// the overview and for the digest.
func (s *Server) lookActions(ctx context.Context, l string, in lookIn) (lookOut, error) {
	// None of the four weeks' firings judged: that says it first.
	noRecord := slices.ContainsFunc(in.lines, func(x ruleLine) bool { return x.Firings > 0 }) &&
		!slices.ContainsFunc(in.lines, func(x ruleLine) bool { return x.Firings > x.Unjudged })
	never, since := s.neverFired(in.t, in.silent, in.v, in.replayedFrom)
	suggestWindow, _ := s.resultsSpan(ctx, l, "suggestions")
	actions := s.actions(l, in.lines, never, since, in.missed, in.undecided, noRecord, suggestWindow)
	// What is already being seen to links to its task.
	for i, a := range actions {
		for _, x := range in.open {
			// A task to tune a rule doesn't see to whether to retire it.
			if (a.Rule != "" && x.Rule == a.Rule && (a.Kind != "retire" || x.Kind == "retire")) || (a.Incident != "" && x.Incident == a.Incident) {
				actions[i].Task = x.ID
				break
			}
		}
	}
	// The goals missed last week first: what the team holds its alerts to.
	card, goalActions, err := s.goalsOverview(ctx, l, in.team)
	if err != nil {
		return lookOut{}, err
	}
	// Then the expectations broken (docs/design/expectations.md): what a
	// rule was tested to do, held to after it was deployed.
	ea, err := s.expectActions(ctx, l, in.team, in.o)
	if err != nil {
		return lookOut{}, err
	}
	if n := len(ea); n > expectShownInActions {
		ea = append(ea[:expectShownInActions], action{Text: trCount(l, n-expectShownInActions, 0, "1 more expectation broken", "%d more expectations broken", n-expectShownInActions),
			Detail: tr(l, "in the week so far or the last whole week"), Href: "/rules?expect=broken"})
	}
	// Then the alerts on for days, judged or not (docs/design/
	// longfirings.md): nothing else may be saying them.
	still, _, err := s.stillOf(ctx, in.o, in.team)
	if err != nil {
		return lookOut{}, err
	}
	return lookOut{actions: slices.Concat(goalActions, ea, s.stillActions(l, still), actions), goals: card, span: suggestWindow}, nil
}

// missedUndecided are the incidents no alert caught, and how many impact
// windows wait for a decision, of the last four weeks of the tallies: of the
// incidents the team owns, when one is picked.
func (s *Server) missedUndecided(t *tallies, o *owners, team *ledger.Team, incs []ledger.Incident) ([]ledger.Incident, int) {
	recent := t.weeks[len(t.weeks)-4]
	var missed []ledger.Incident
	undecided := 0
	for _, in := range incs {
		w := ledger.Week(s.l.Day(in.Start))
		if !in.Counts || (team != nil && !o.ownsIncident(*team, in)) {
			continue
		}
		// A team's windows are those of the incidents it owns, as its missed
		// ones are: the page and the digest count the same.
		if in.Origin == "impact" && in.State == "" && w >= recent {
			undecided++
		}
		if _, ok := t.by[w]; !ok {
			continue
		}
		switch t.stateAll(in, w) {
		case "caught", "noisy", "unreplayed":
		default:
			if w >= recent {
				missed = append(missed, in)
			}
		}
	}
	return missed, undecided
}

// openTasks are the tasks open or under way, a team's or everyone's.
func (s *Server) openTasks(ctx context.Context, team *ledger.Team) ([]ledger.Task, error) {
	tq := ledger.TaskQuery{Status: []string{"open", "doing"}, Limit: 200}
	if team != nil {
		tq.TeamID = team.ID
	}
	return s.l.Tasks(ctx, tq)
}

// tasksToLookAt are the tasks the first block lists, at most lookTasksShown
// of a team's or everyone's open or under way: those overdue at to first,
// the longest overdue first, wherever they come among the tasks, then the
// rest as last changed.
func (s *Server) tasksToLookAt(ctx context.Context, team *ledger.Team, to time.Time) ([]ledger.Task, error) {
	q := ledger.TaskQuery{Status: []string{"open", "doing"}, ByDue: true, Limit: lookTasksShown}
	if team != nil {
		q.TeamID = team.ID
	}
	// Soonest due first, so that the overdue are the first of them.
	due, err := s.l.Tasks(ctx, q)
	if err != nil {
		return nil, err
	}
	out := due[:0]
	for _, t := range due {
		if !t.Due.IsZero() && t.Due.Before(to) {
			out = append(out, t)
		}
	}
	// Room for the rest, whichever of them are among the overdue already.
	q.ByDue, q.Limit = false, 2*lookTasksShown
	recent, err := s.l.Tasks(ctx, q)
	if err != nil {
		return nil, err
	}
	for _, t := range recent {
		if len(out) == lookTasksShown {
			break
		}
		if !slices.ContainsFunc(out, func(x ledger.Task) bool { return x.ID == t.ID }) {
			out = append(out, t)
		}
	}
	return out, nil
}

// replayRun is the latest run that replays the rules, which a digest or a
// review after it doesn't say anything of.
func replayRun(runs []ledger.Run) ledger.Run {
	for _, x := range runs {
		if x.Kind == "backfill" || x.Kind == "hourly" {
			return x
		}
	}
	return runs[0]
}

// backtestRun is the latest run that backtests the rules, or that waits to
// (held); nil with none among runs.
func backtestRun(runs []ledger.Run) *ledger.Run {
	for i, x := range runs {
		if x.Kind == "backfill" || x.Kind == "hourly" || x.Kind == "held" {
			return &runs[i]
		}
	}
	return nil
}

// lookItems are what the overview lists under What to look at, for the
// team (everyone with none), as it stands now, grouped by rule and cut to
// what the page shows (lookCut); and how many impact windows wait for a
// decision over the last four weeks. Nothing before the first run. apart
// leaves out first what the digest says in lines of its own (About).
func (s *Server) lookItems(ctx context.Context, l string, team *ledger.Team, apart bool) ([]lookItem, int, error) {
	cursor, err := s.l.Cursor(ctx)
	if err != nil || cursor.IsZero() {
		return nil, 0, err
	}
	t, err := s.tallies(ctx, weeks)
	if err != nil {
		return nil, 0, err
	}
	o, err := s.owners(ctx)
	if err != nil {
		return nil, 0, err
	}
	var v dashboard
	if runs, err := s.l.Runs(ctx, 12); err != nil {
		return nil, 0, err
	} else if len(runs) > 0 {
		if err := s.replayOf(ctx, &v, replayRun(runs), false, l); err != nil {
			return nil, 0, err
		}
	}
	if team != nil {
		if err := s.only(ctx, t, o, *team); err != nil {
			return nil, 0, err
		}
	}
	incs, err := s.l.Incidents(ctx, s.l.Midnight(t.weeks[0]), s.now().Add(24*time.Hour), true)
	if err != nil {
		return nil, 0, err
	}
	replayedFrom, err := s.l.ReplayedFrom(ctx)
	if err != nil {
		return nil, 0, err
	}
	missed, undecided := s.missedUndecided(t, o, team, incs)
	lines, silent, err := s.ruleLines(ctx, l, t, 4)
	if err != nil {
		return nil, 0, err
	}
	if team != nil {
		silent = slices.DeleteFunc(silent, func(name string) bool { return o.rule[name] != team.ID })
	}
	open, err := s.openTasks(ctx, team)
	if err != nil {
		return nil, 0, err
	}
	out, err := s.lookActions(ctx, l, lookIn{t: t, o: o, team: team, lines: lines, silent: silent, missed: missed, undecided: undecided,
		replayedFrom: replayedFrom, v: v, open: open})
	if err != nil {
		return nil, 0, err
	}
	return lookCut(out.actions, apart), undecided, nil
}

// lookCut are actions grouped by rule and cut to what the overview shows.
// apart leaves out first those the digest says in lines of its own (About:
// the incidents no alert caught, the impact windows, the rules still
// firing), so that they take no place of a line the digest says in its
// list: before they were left out after the cut, the rules still firing,
// put first, could leave as many of the others unsaid.
func lookCut(as []action, apart bool) []lookItem {
	if apart {
		as = slices.DeleteFunc(slices.Clone(as), func(a action) bool { return a.About != "" })
	}
	items := groupActions(as)
	return items[:min(len(items), actionsShown)]
}

// Most of each list the digest says, and the longest a line of it is.
const (
	lookMissedShown = 5
	lookTasksShown  = 5
	lookLineMax     = 300
	// lookMissedKept is how many missed incidents the numbers of a digest
	// hold, as many as a report's text names.
	lookMissedKept = 10
)

// lookNumItem is a line of What to look at, as numbers.
type lookNumItem struct {
	Kind     string `json:"kind"`
	Rule     string `json:"rule"`
	Incident string `json:"incident"`
	Text     string `json:"text"`
	Do       string `json:"do"`
	Window   string `json:"window"`
	URL      string `json:"url"`
}

// lookTask is a task as the first block says it.
type lookTask struct {
	ID      int64  `json:"id"`
	Title   string `json:"title"`
	Due     string `json:"due"`
	Overdue bool   `json:"overdue"`
	URL     string `json:"url"`
}

// lookTasks are the tasks, in numbers.
type lookTasks struct {
	Open    int        `json:"open"`
	Overdue int        `json:"overdue"`
	Done    int        `json:"done"`
	Items   []lookTask `json:"items"`
}

// lookNums are the numbers of the first block, and of the report section
// look.
type lookNums struct {
	Items                 []lookNumItem `json:"items"`
	ImpactWindowsToDecide int           `json:"impact_windows_to_decide"`
	Tasks                 lookTasks     `json:"tasks"`
}

// weekBeforeBuilt and lookBuilt count the weeks before and the first blocks
// a digest works out: for tests that a round works each out once.
var weekBeforeBuilt, lookBuilt atomic.Int64

// digestRound is what the digest of one week shares between telling it and
// posting it, in the one round: everyone's first block, worked out once.
// A nil round shares nothing.
type digestRound struct {
	mu   sync.Mutex
	look *lookBlock
}

// everyone is everyone's first block, worked out for the first report that
// asks and kept for the round.
func (r *digestRound) everyone(ctx context.Context, s *Server, rep *verdict.Report, from, to time.Time) (*lookBlock, error) {
	if r == nil {
		return s.lookBlockOf(ctx, rep, from, to, nil, s.cfg.Loc, true)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.look == nil {
		b, err := s.lookBlockOf(ctx, rep, from, to, nil, s.cfg.Loc, true)
		if err != nil {
			return nil, err
		}
		r.look = b
	}
	return r.look, nil
}

// lookBlock is the first block of a digest, or the section look: its text,
// its numbers, and the incidents missed it was told from.
type lookBlock struct {
	Text   string
	Nums   lookNums
	Missed missedData
}

// lookURL is the page of an href under --external-url ("" without): of a
// list a team is picked for, with the team.
func (s *Server) lookURL(href string, team *ledger.Team) string {
	if s.cfg.ExternalURL == "" || href == "" {
		return ""
	}
	u, err := url.Parse(href)
	if err != nil {
		return ""
	}
	// Only a page that lists, not one of a rule or an incident.
	page := strings.Trim(u.Path, "/")
	if page == "" {
		page = "overview"
	}
	if team != nil && teamPages[page] {
		q := u.Query()
		q.Set("team", team.Name)
		u.RawQuery = q.Encode()
	}
	return strings.TrimRight(s.cfg.ExternalURL, "/") + u.String()
}

// cutRunes cuts s to n characters, with an ellipsis where it was cut.
func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:max(0, n-1)]) + "…"
}

// cleanCut is s as verdict.Clean has it, cut to n characters with an
// ellipsis where it was cut: a character shown as an escape (\u{202e}) goes
// whole or not at all, so that the cut is never in the middle of one.
func cleanCut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		if c := verdict.Clean(s); utf8.RuneCountInString(c) <= n {
			return c
		}
	}
	var b strings.Builder
	size := 0
	for _, r := range s {
		c := verdict.Clean(string(r))
		k := utf8.RuneCountInString(c)
		if size+k > max(0, n-1) {
			return b.String() + "…"
		}
		b.WriteString(c)
		size += k
	}
	return b.String()
}

// lookTextMin is the least of a line's text that is kept for its page: a
// page whose address leaves less (a long rule name in another script is
// percent-encoded, nine bytes to a character) is left out of the line, not
// the text cut to a stub, and the line is never longer than lookLineMax.
const lookTextMin = 40

// lookLine is a line of the block: its text, cleaned and cut with an
// ellipsis so that the line, with its page, is no longer than a line may be.
func lookLine(text, page string) string {
	if page != "" && utf8.RuneCountInString(page)+1+lookTextMin > lookLineMax {
		page = ""
	}
	if page == "" {
		return cleanCut(text, lookLineMax)
	}
	return cleanCut(text, lookLineMax-utf8.RuneCountInString(page)-1) + " " + page
}

// lookKind is what an action is about, in a word.
func lookKind(a action) string {
	switch {
	case a.Kind != "":
		return a.Kind
	case a.Goal != "":
		return "goal"
	case a.Expect != "":
		return "expectation"
	case a.Still:
		return "long-firing"
	}
	return "note"
}

// lookBlockOf works out the first block of a digest, or the section look
// of a report, over [from, to), for a team or everyone: what the overview
// lists under What to look at, less the incidents no alert caught and the
// impact windows, which the next lines say for the span; those incidents
// with the rules that nearly caught them; the windows to decide; and the
// tasks. weekly says "the week" for a digest, "the span" for a report.
func (s *Server) lookBlockOf(ctx context.Context, rep *verdict.Report, from, to time.Time, team *ledger.Team, loc *time.Location, weekly bool) (*lookBlock, error) {
	lookBuilt.Add(1)
	l := s.cfg.Lang
	items, undecided, err := s.lookItems(ctx, l, team, true)
	if err != nil {
		return nil, err
	}
	md, err := s.missedDataOf(ctx, rep, from, to)
	if err != nil {
		return nil, err
	}
	var teamID int64
	if team != nil {
		teamID = team.ID
	}
	open, late, done, err := s.l.TeamTaskCounts(ctx, from, to, teamID)
	if err != nil {
		return nil, err
	}
	tasks, err := s.tasksToLookAt(ctx, team, to)
	if err != nil {
		return nil, err
	}
	overdue := func(t ledger.Task) bool { return !t.Due.IsZero() && t.Due.Before(to) }
	b := &lookBlock{Missed: md, Nums: lookNums{Items: []lookNumItem{}, ImpactWindowsToDecide: undecided,
		Tasks: lookTasks{Open: open, Overdue: late, Done: done, Items: []lookTask{}}}}
	var lines []string
	for _, it := range items {
		for _, a := range it.Lines {
			if a.About != "" || len(b.Nums.Items) == actionsShown {
				continue
			}
			// What the item says, and what is to be done: the page's list says
			// them in columns, a line says them in a sentence.
			do := cmp.Or(a.Detail, a.Do)
			page := s.lookURL(a.Href, team)
			b.Nums.Items = append(b.Nums.Items, lookNumItem{Kind: lookKind(a), Rule: a.Rule, Incident: a.Incident, Text: a.Text, Do: do, Window: a.Window, URL: page})
			text := a.Text
			if do != "" {
				text += ": " + do
			}
			lines = append(lines, lookLine("- "+text, page))
		}
	}
	if len(lines) > 0 {
		lines = slices.Insert(lines, 0, tr(l, "What to look at:"))
	}
	// The week's incidents no alert caught, the latest first.
	missed := slices.Clone(md.Missed)
	slices.SortStableFunc(missed, func(a, b missedIncident) int { return b.Start.Compare(a.Start) })
	for _, m := range missed[:min(len(missed), lookMissedShown)] {
		name := verdict.Clean(m.ID)
		if m.Title != "" {
			name += " " + cutRunes(verdict.Clean(shownTitle(l, m.Title)), 80)
		}
		body := name + " (" + m.Start.In(loc).Format("2006-01-02 15:04") + ")"
		if len(m.NearMisses) > 0 {
			var near []string
			for _, nm := range m.NearMisses[:min(len(m.NearMisses), 3)] {
				near = append(near, cutRunes(verdict.Clean(nm.Rule), 60)+" ("+cutRunes(verdict.Clean(nm.Change), 60)+")")
			}
			body += ", " + tr(l, "nearly caught by %s", strings.Join(near, ", "))
		}
		lines = append(lines, lookLine(tr(l, "Missed: %s", body)+".", s.lookURL("/incidents/"+url.PathEscape(m.ID), team)))
	}
	if n := len(missed) - lookMissedShown; n > 0 {
		lines = append(lines, trCount(l, n, 0, "1 more incident no alert caught", "%d more incidents no alert caught", n)+".")
	}
	if undecided > 0 {
		lines = append(lines, lookLine(tr(l, "Impact windows to decide: %d, the last four weeks.", undecided), s.lookURL("/incidents", team)))
	}
	if open+late+done > 0 {
		if weekly {
			lines = append(lines, tr(l, "Tasks: %d open, %d overdue, %d done in the week.", open, late, done))
		} else {
			lines = append(lines, tr(l, "Tasks: %d open, %d overdue, %d done in the span.", open, late, done))
		}
		for _, t := range tasks[:min(len(tasks), lookTasksShown)] {
			lt := lookTask{ID: t.ID, Title: t.Title, Overdue: overdue(t), URL: s.lookURL("/tasks/"+strconv.FormatInt(t.ID, 10), team)}
			title := cutRunes(verdict.Clean(t.Title), 100)
			text := "#" + strconv.FormatInt(t.ID, 10) + " " + title
			if !t.Due.IsZero() {
				lt.Due = t.Due.In(loc).Format("2006-01-02")
				day := t.Due.In(loc).Format("01-02")
				if lt.Overdue {
					text = tr(l, "#%d %s (due %s, overdue)", t.ID, title, day)
				} else {
					text = tr(l, "#%d %s (due %s)", t.ID, title, day)
				}
			}
			b.Nums.Tasks.Items = append(b.Nums.Tasks.Items, lt)
			lines = append(lines, lookLine("- "+text, lt.URL))
		}
	}
	if len(lines) == 0 {
		if weekly {
			lines = []string{tr(l, "Nothing to look at this week.")}
		} else {
			lines = []string{tr(l, "Nothing to look at in the span.")}
		}
	}
	b.Text = strings.Join(lines, "\n")
	return b, nil
}

// aboutNumbers puts into what is told of a digest its sections as data
// (docs/design/digest.md, item 4): look, and summary, noise and missed as
// the sections of a report have them, for the week and the week before it,
// of everyone or of the team. A receiver draws its own table, or its mail,
// from them, and cuts no text.
func (s *Server) aboutNumbers(ctx context.Context, about map[string]any, rep *verdict.Report, from, to time.Time, team *ledger.Team, look *lookBlock, o verdict.Options, own *owners) error {
	of := func(from, to time.Time) (*verdict.Report, error) {
		r, err := s.digestReportFor(ctx, from, to, o, team)
		if err != nil || team == nil {
			return r, err
		}
		return teamReport(r, own, *team, o.Hours), nil
	}
	// The week before, as the digest's own weeks go: worked out once for
	// the summary and the noise, which count its firings and say which rules
	// were noisy, not when they came, so by no hours.
	pfrom := s.l.Midnight(ledger.Week(s.l.Day(from)) - 7)
	before := sync.OnceValues(func() (*verdict.Report, error) {
		weekBeforeBuilt.Add(1)
		r, err := s.digestReportHours(ctx, pfrom, from, o, team, false)
		if err != nil || team == nil {
			return r, err
		}
		return teamReport(r, own, *team, o.Hours), nil
	})
	_, summary, err := s.summarySection(rep, before)
	if err != nil {
		return err
	}
	_, noise, err := s.noiseSection(rep, from, to, s.cfg.Loc, of, before)
	if err != nil {
		return err
	}
	about["numbers"] = map[string]any{"look": look.Nums, "summary": summary, "noise": noise, "missed": look.Missed.nums(lookMissedKept)}
	return nil
}
