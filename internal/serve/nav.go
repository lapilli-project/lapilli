package serve

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"sync"

	"lapilli.dev/internal/ledger"
)

// The frame every page is drawn in (docs/design/ui.md): the pages in three
// groups, where the reader is, the team and period looked at, and what a
// page's main purpose lets the reader do.

// navItem is a page in the sidebar; Count, when it has one, is how many
// wait there: open tasks, proposals to approve. Bad is how many data
// sources are failing, on the Data sources item, drawn as a count is.
// Noisy, on Rules, and Missed, on Incidents, are the last whole week's, said
// in words; they aren't part of what More counts.
type navItem struct {
	Page, Href, Name string
	Count, Bad       int
	CountText        string
	Noisy, Missed    int
}

// topPages are those always in view in the sidebar, under no heading; the
// rest are behind More, in their groups (docs/design/fix-first.md, "The
// menu").
var topPages = []string{"overview", "rules", "incidents"}

// navView is the pages as a menu draws them.
type navView struct {
	P    page
	Kind string
}

// navEntry is an item with the page it is drawn on.
type navEntry struct {
	P page
	I navItem
}

// Top are the pages always in view, in their order.
func (n navView) Top() []navItem {
	var out []navItem
	for _, name := range topPages {
		for _, g := range n.P.Nav {
			for _, it := range g.Items {
				if it.Page == name {
					out = append(out, it)
				}
			}
		}
	}
	return out
}

// Rest are the groups of the pages that aren't.
func (n navView) Rest() []navGroup {
	var out []navGroup
	for _, g := range n.P.Nav {
		g.Items = slices.DeleteFunc(slices.Clone(g.Items), func(it navItem) bool { return slices.Contains(topPages, it.Page) })
		out = append(out, g)
	}
	return out
}

// Open says the page shown is one behind More; Waiting, what waits there;
// Bad, how many data sources are failing.
func (n navView) Open() bool {
	for _, g := range n.Rest() {
		if slices.ContainsFunc(g.Items, func(it navItem) bool { return it.Page == n.P.Here }) {
			return true
		}
	}
	return false
}

func (n navView) Waiting() int {
	w := 0
	for _, g := range n.Rest() {
		for _, it := range g.Items {
			w += it.Count
		}
	}
	return w
}

func (n navView) Bad() int {
	b := 0
	for _, g := range n.Rest() {
		for _, it := range g.Items {
			b += it.Bad
		}
	}
	return b
}

// crumbFor is where a page is, as its breadcrumb says it: the pages always
// in view, and their items, are under no group.
func crumbFor(name string) crumbOf {
	c := crumbsOf[name]
	if c.Href == "/rules" || c.Href == "/incidents" || name == "overview" {
		c.Group = ""
	}
	return c
}

// navGroup is a group of pages, named; never a link.
type navGroup struct {
	ID, Name string
	Items    []navItem
}

// crumbOf is where a page is: its group, and the page it is one of, and
// whether it is an item of that page (a rule of the rules).
type crumbOf struct {
	Group, Name, Href string
	Item              bool
}

var crumbsOf = map[string]crumbOf{
	"overview": {"Monitoring", "Overview", "/", false}, "rules": {"Monitoring", "Rules", "/rules", false}, "rule": {"Monitoring", "Rules", "/rules", true},
	"incidents": {"Monitoring", "Incidents", "/incidents", false}, "incident": {"Monitoring", "Incidents", "/incidents", true},
	"firings": {"Monitoring", "Alert history", "/firings", false}, "notifications": {"Monitoring", "Alert history", "/firings", true},
	"firing": {"Monitoring", "Alert history", "/firings", true},
	"goals":  {"Monitoring", "Goals", "/goals", false}, "goalone": {"Monitoring", "Goals", "/goals", true},
	"tasks": {"Improve", "Tasks", "/tasks", false}, "task": {"Improve", "Tasks", "/tasks", true},
	"proposals": {"Improve", "Proposals", "/proposals", false}, "proposal": {"Improve", "Proposals", "/proposals", true},
	"outcomes": {"Improve", "Outcomes", "/outcomes", false},
	"windows":  {"Improve", "Quiet windows", "/windows", false}, "window": {"Improve", "Quiet windows", "/windows", true},
	"marked": {"Improve", "Marked windows", "/marked", false}, "markedone": {"Improve", "Marked windows", "/marked", true},
	"manage": {"Administration", "Summary", "/manage", false},
	"teams":  {"Administration", "Teams", "/teams", false}, "roles": {"Administration", "Roles", "/roles", false},
	"sourcelist": {"Administration", "Data sources", "/sources", false}, "runs": {"Administration", "Run history", "/runs", false},
	"reports": {"Administration", "Scheduled reports", "/reports", false}, "report": {"Administration", "Scheduled reports", "/reports", true},
	"activity": {"Administration", "Activity log", "/activity", false},
	"settings": {"Administration", "Settings", "/settings", false}, "orphans": {"Administration", "Cleanup", "/orphans", false},
	"search": {"", "Search", "/search", false},
	"error":  {"", "Overview", "/", true}, "signedout": {"", "", "", true},
}

// navPage is the page of the sidebar a page is under, and its name: a
// rule's, Rules. The search page is under none, but the menu names it.
func navPage(name string) (string, string) {
	if name == "search" {
		return "", "Search"
	}
	c, ok := crumbsOf[name]
	if !ok || c.Group == "" {
		return "", ""
	}
	for _, g := range navLayout {
		for _, it := range g.items {
			if it.href == c.Href {
				return it.page, it.name
			}
		}
	}
	return "", ""
}

// navLayout is the sidebar: Monitoring, Improve, Administration. Each
// group and page is named by a noun, what it holds, as a console's sidebar
// is, not by what a reader does there; a page's title and breadcrumb are
// its name here. The URLs are as they were.
var navLayout = []struct {
	id, name string
	items    []struct{ page, href, name string }
}{
	{"see", "Monitoring", []struct{ page, href, name string }{{"overview", "/", "Overview"}, {"goals", "/goals", "Goals"}, {"rules", "/rules", "Rules"}, {"incidents", "/incidents", "Incidents"}, {"firings", "/firings", "Alert history"}}},
	{"fix", "Improve", []struct{ page, href, name string }{{"tasks", "/tasks", "Tasks"}, {"proposals", "/proposals", "Proposals"}, {"outcomes", "/outcomes", "Outcomes"}, {"windows", "/windows", "Quiet windows"}, {"marked", "/marked", "Marked windows"}}},
	{"manage", "Administration", []struct{ page, href, name string }{{"manage", "/manage", "Summary"}, {"teams", "/teams", "Teams"}, {"roles", "/roles", "Roles"}, {"sourcelist", "/sources", "Data sources"}, {"runs", "/runs", "Run history"}, {"reports", "/reports", "Scheduled reports"}, {"activity", "/activity", "Activity log"}, {"settings", "/settings", "Settings"}, {"orphans", "/orphans", "Cleanup"}}},
}

// bare reports whether a page is shown in the frame alone: an error, or
// the page after signing out, which anyone may be shown. It has no count
// of what waits, and none of the page context: a stranger refused reads
// nothing of the ledger from it, nor whether the team the URL names is
// there.
func bare(name string) bool { return name == "error" || name == "signedout" }

// nav is the sidebar for a page: Roles only for those who may open it, an
// admin, and the counts for the team in effect, but on a bare page.
func (s *Server) nav(r *http.Request, p page) []navGroup {
	ctx := r.Context()
	var open map[int64]int
	var week menuCounts
	// The counts are of the team the menu's links open: the one in the URL,
	// else the reader's own, which a search, looking at every team's, doesn't
	// take up though the pages its menu leads to do.
	team := p.Ctx.Team
	if !bare(p.Page) {
		if !p.Ctx.TeamSet {
			if o, err := s.owners(ctx); err == nil {
				team = s.myTeam(r, o)
			}
		}
		open, _ = s.waiting(ctx)
		week = s.menu(ctx, team)
	}
	var out []navGroup
	for _, g := range navLayout {
		ng := navGroup{ID: g.id, Name: g.name}
		for _, it := range g.items {
			if it.page == "roles" && !p.Status.Admin {
				continue
			}
			ni := navItem{Page: it.page, Href: p.Ctx.Link(it.href), Name: it.name}
			switch it.page {
			case "rules":
				ni.Noisy = week.noisy
			case "incidents":
				ni.Missed = week.missed
			case "sourcelist":
				ni.Bad = len(p.Status.Health)
			case "tasks":
				if team == "" {
					for _, n := range open {
						ni.Count += n
					}
				} else if o, err := s.owners(ctx); err == nil {
					if t, ok := o.team(team); ok {
						ni.Count = open[t.ID]
					}
				}
				ni.CountText = "%d open"
			case "proposals":
				// Those the reader may approve, of the team in effect, as
				// the list shows them: not their own, nor what they
				// approved. Nothing to a reader who approves none.
				ni.Count = s.toApprove(r, p.Ctx.Team)
				ni.CountText = "%d to approve"
			}
			ng.Items = append(ng.Items, ni)
		}
		out = append(out, ng)
	}
	return out
}

// waitingCache keeps the open tasks, by team, and the proposals waiting for
// an approval, by rule, until the ledger changes: every page's sidebar
// shows them.
type waitingCache struct {
	sync.Mutex
	gen     int64
	ok      bool
	open    map[int64]int
	approve map[string]int
	// list are the proposals waiting for approval, as of listGen.
	listGen int64
	listOK  bool
	list    []ledger.Proposal
	// byRule is each rule's proposal not yet finished with, as of byRuleGen.
	byRuleGen int64
	byRule    map[string]int64
}

// waiting are the open tasks, by team (0 for none), and the proposals
// waiting for an approval, by rule; none when they can't be read.
func (s *Server) waiting(ctx context.Context) (map[int64]int, map[string]int) {
	gen := s.l.Gen()
	s.wait.Lock()
	if s.wait.ok && s.wait.gen == gen {
		open, approve := s.wait.open, s.wait.approve
		s.wait.Unlock()
		return open, approve
	}
	s.wait.Unlock()
	open, err := s.l.OpenTasks(ctx)
	if err != nil {
		return nil, nil
	}
	approve, err := s.l.ProposedByRule(ctx)
	if err != nil {
		return nil, nil
	}
	s.wait.Lock()
	s.wait.gen, s.wait.ok, s.wait.open, s.wait.approve = gen, true, open, approve
	s.wait.Unlock()
	return open, approve
}

// barView is the bar at the top of a page: the team and period it is shown
// for, where the page honours them, and the search.
type barView struct {
	// Action is the page the team and period are chosen for; "" where the
	// page shows neither. Label names the form: what it chooses.
	Action, Label string
	Team, Weeks   bool
	// TeamAll says the page shows every team's, and has no team to pick:
	// the bar says so, in text, where the team's picker would be.
	TeamAll bool
	// WeeksIn is the period in effect.
	WeeksIn int
	// Week is the one week the page is drilled to (week=), as the bar's
	// selected period: the weeks' choices are none of them current, and
	// WeekHref leaves it. WeekIgnored says week= named a week the page
	// doesn't keep, and the page shows the period instead.
	Week, WeekHref string
	WeekIgnored    bool
	// Days says the page is over the last 7 days, which are none of the
	// periods, and which WeekHref leaves too.
	Days bool
	// Keep are the page's other parameters, sent again with a choice.
	Keep []field
	// Search is the search's context, as hidden fields, and Q what was
	// searched for, on the search page.
	Search []field
	Q      string
	// Teams and Periods are the bar's choices, each a link: picked, the page
	// is shown for it at once, with no script and no button to press after
	// (bundle 69).
	Teams, Periods []barLink
	// TeamsMore are the teams a long list leaves behind "n more teams": the
	// list shows All teams, the team in effect and the reader's own first.
	TeamsMore []barLink
}

// barTeamsShown is how many teams the bar lists in full: with more, those
// the reader edits and the one in effect are listed, and the rest are
// behind a line that opens them (a list of fifty is two screens tall).
const barTeamsShown = 12

// barKeepBudget is the most of a page's other parameters, encoded, that
// each of the bar's choices carries: past it, a choice carries the team,
// the weeks and, on a rule's page, its tab alone, so that a query of junk isn't written
// out again for every team (bundle 69's review).
const barKeepBudget = 1 << 10

// barLink is one of the bar's choices: Text a message to translate, or,
// Raw, a team's name; Mine marks the reader's own team.
type barLink struct {
	Href, Text         string
	Raw, Mine, Current bool
}

// barHref is the page the bar chooses for, with what it carries and the
// team and weeks given: set says team= is sent, empty for all teams;
// weeks 0 sends none.
func (b barView) barHref(team string, set bool, weeks int) string {
	q := url.Values{}
	for _, f := range b.Keep {
		q.Add(f.Name, f.Value)
	}
	if set {
		q.Set("team", team)
	}
	if weeks != 0 {
		q.Set("weeks", strconv.Itoa(weeks))
	}
	if len(q) == 0 {
		return b.Action
	}
	return b.Action + "?" + q.Encode()
}

// barOf is a page's bar.
func barOf(name string, r *http.Request, c pageCtx) barView {
	// The search, from a page of a period of its own, has its weeks: a rule
	// it opens is over them.
	b := barView{Search: c.ofPage(name).hidden(), WeeksIn: 4}
	if name == "rule" {
		b.WeeksIn = weeks // a rule's page shows twelve weeks, as it always has
	}
	if c.Weeks != 0 {
		b.WeeksIn = c.Weeks
	}
	if name == "search" {
		b.Q = searchOf(r.URL.Query()["q"]).Q
	}
	b.Team = teamPages[name] && len(c.Teams) > 0
	b.Weeks = weeksPages[name]
	b.TeamAll = allTeamsPages[name] && len(c.Teams) > 0 && !b.Weeks
	if b.Team || b.Weeks || b.TeamAll {
		b.Action = crumbsOf[name].Href
		if name == "activity" {
			b.Action = "/activity" // its breadcrumb is Run history's
		}
		switch {
		case b.Team && b.Weeks:
			b.Label = "Team and period"
		case b.Team, b.TeamAll:
			b.Label = "Team"
		default:
			b.Label = "Period"
		}
		// What a bulk write did is said once, not carried on.
		// Nor is a form asked open (add=), nor, on the incidents page, the
		// one week shown: a period is chosen to leave it.
		but := append([]string{"team", "weeks", "add", "edit", "take", "page"}, bulkParams...)
		if name == "incidents" || name == "rules" {
			but = append(but, "week", "days")
		}
		// Nor the page of a list another team's has no place in.
		if name == "firings" || name == "activity" {
			but = append(but, "before")
		}
		b.Keep = keepParams(r.URL.Query(), but...)
		if name == "rule" {
			// A rule's own page, in the tab it shows: nothing else it was
			// asked is sent again.
			b.Action, b.Keep = r.URL.EscapedPath(), nil
			if tab := ruleTabOf(r.URL.Query()); tab != "overview" {
				b.Keep = []field{{"tab", tab}}
			}
		}
		// What the bar doesn't offer, it carries as it came.
		for _, f := range c.hidden() {
			if f.Name == "team" && !b.Team || f.Name == "weeks" && !b.Weeks {
				b.Keep = append(b.Keep, f)
			}
		}
		keep := url.Values{}
		for _, f := range b.Keep {
			keep.Add(f.Name, f.Value)
		}
		if len(keep.Encode()) > barKeepBudget {
			var small []field
			for _, f := range b.Keep {
				// The team and weeks carried are known values; a rule's tab
				// is the one its page names (ruleTabOf), not the reader's.
				if f.Name == "team" || f.Name == "weeks" || f.Name == "tab" && name == "rule" {
					small = append(small, f)
				}
			}
			b.Keep = small
		}
		// A choice of one keeps the other as the reader chose it: the weeks
		// asked for, or none, so the page's own period stands; the team
		// asked for, or none, so the reader's own stands.
		keepWeeks, keepTeam, teamSet := 0, "", false
		if b.Weeks {
			keepWeeks = c.Weeks
		}
		if b.Team && c.TeamSet {
			keepTeam, teamSet = c.Team, true
		}
		if b.Team {
			b.Teams = append(b.Teams, barLink{Href: b.barHref("", true, keepWeeks), Text: "All teams", Current: c.Team == ""})
			for _, name := range c.Teams {
				l := barLink{Href: b.barHref(name, true, keepWeeks), Text: name, Raw: true,
					Mine: c.Mine && name == c.Team, Current: name == c.Team}
				if len(c.Teams) > barTeamsShown && !l.Current && !slices.Contains(c.Edits, name) {
					b.TeamsMore = append(b.TeamsMore, l)
					continue
				}
				b.Teams = append(b.Teams, l)
			}
		}
		if b.Weeks {
			for _, w := range []struct {
				n    int
				text string
			}{{1, "This week"}, {4, "4 weeks"}, {12, "12 weeks"}} {
				b.Periods = append(b.Periods, barLink{Href: b.barHref(keepTeam, teamSet, w.n), Text: w.text, Current: w.n == b.WeeksIn})
			}
		}
	}
	return b
}

// pageAction is a page's main action, in its header: a link to the form
// on the page, or, when the reader may not use it, the button disabled
// with why beside it, never hidden. Where a page has several (a rule's),
// ID is the id of the why; Quiet, one drawn less loudly than the first.
// Again says, of one the off template draws, that another by the same id
// says why (in a list, the bar before it; in a rule's header, the last
// disabled for the same reason, after it): it is the button alone, tied
// to that sentence.
type pageAction struct {
	Label, Href, Why, ID string
	// WhyOf is the name Why says, a team's, when it says one.
	WhyOf        string
	Quiet, Again bool
	// Aria draws the button as one that can be reached and read, not
	// disabled (aria-disabled), where its reason is beside it and it is the
	// page's main action: a disabled one takes no focus, and no one who
	// uses a keyboard finds it, nor why.
	Aria bool
}

// mainAction is a page's main action. need is who may: "editor", "admin", a
// team's editor too ("team"); may, whether the reader may, as the page
// shows its form; none, a reason the form isn't there for anyone.
func mainAction(p page, label string, may bool, need, none string) pageAction {
	// The form is on the page only when asked for, so the page has one
	// add button: a link to the page with it open (add=1), at the form, in
	// the team and weeks it is looked at for (docs/design/serve-fewer-words.md).
	a := pageAction{Label: label, Href: p.Link(p.Path+"#add", "add", 1)}
	switch {
	case may && none == "":
		return a
	case may:
		a.Why = none
	case p.Status.Why != "":
		a.Why = p.Status.Why
	case need == "admin":
		a.Why = "Admins only"
	default:
		a.Why = "Editors only"
	}
	a.Href = ""
	return a
}

// why is why the reader may change nothing here, when it isn't their role:
// the server is read-only, gives no one a role, or no one signed in.
func (s *Server) why(r *http.Request) string {
	switch {
	case s.cfg.ReadOnly:
		return "Read-only: lapilli serve was started with --read-only"
	case len(s.cfg.Editors)+len(s.cfg.Admins) == 0 && !s.open.Load():
		return "Read-only: no one is given a role here"
	case len(s.cfg.Editors)+len(s.cfg.Admins) > 0 && s.user(r) == "anonymous":
		return "Read-only: no one is signed in"
	}
	return ""
}

// emptyView is a page, or a part of one, with nothing to show, and why: in
// three kinds, first (nothing judged yet), notfound (nothing matches what
// was asked, with the ways out) and done (nothing left to do). Title and
// Text are texts to translate.
type emptyView struct {
	Kind, Title, Text string
	// Icon is a page's icon (icons.go), drawn large on a soft disc.
	Icon  string
	Links []emptyLink
	// Clear says all is well, as nothing to look at on the overview: its
	// title ok, with its sign. Nothing else left to do (no proposals yet)
	// is said in no colour.
	Clear bool
}

// emptyLink is a way out of an empty state; Name is a text to translate.
type emptyLink struct{ Name, Href string }

// toApprove is how many proposals waiting for approval the reader may
// approve, of a team's rules when team is not "": none for a reader who
// approves nothing, and not their own proposals, or those they approved
// already, which wait for another.
func (s *Server) toApprove(r *http.Request, team string) int {
	if !s.approver(r) && !s.anyTeamApprover(r) {
		return 0
	}
	ps := s.proposedList(r.Context())
	var o *owners
	if team != "" {
		var err error
		if o, err = s.owners(r.Context()); err != nil {
			return 0
		}
	}
	me, n := ledger.FoldName(s.user(r)), 0
	for _, p := range ps {
		switch {
		case p.Path == ledger.PathNone || p.Kind == ledger.KindUndo, ledger.FoldName(p.MadeBy) == me,
			slices.ContainsFunc(p.Approvals, func(a ledger.Approval) bool { return ledger.FoldName(a.By) == me }):
			continue
		case team != "" && o.teamOf(p.Rule) != team:
			continue
		case !s.approverOf(r, p):
			continue
		}
		n++
	}
	return n
}

// proposedList are the proposals waiting for approval, until the ledger
// changes: none when they can't be read.
func (s *Server) proposedList(ctx context.Context) []ledger.Proposal {
	gen := s.l.Gen()
	s.wait.Lock()
	if s.wait.listOK && s.wait.listGen == gen {
		ps := s.wait.list
		s.wait.Unlock()
		return ps
	}
	s.wait.Unlock()
	ps, err := s.l.Proposals(ctx, ledger.ProposalQuery{States: []string{ledger.StateProposed}, Limit: 1000})
	if err != nil {
		return nil
	}
	s.wait.Lock()
	s.wait.listGen, s.wait.listOK, s.wait.list = gen, true, ps
	s.wait.Unlock()
	return ps
}
