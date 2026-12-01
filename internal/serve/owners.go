package serve

import (
	"context"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// owners say which team owns each rule and incident: a rule's note names
// its team; or else the first team, by name, whose rule pattern matches
// the rule's name; or else the first whose labels the rule has. The name
// decides before the labels, as the ledger has it for a team's quiet
// windows (ledger.ownership).
type owners struct {
	teams  []ledger.Team
	byID   map[int64]ledger.Team
	rule   map[string]int64 // rule name to team id
	notes  map[string]ledger.Note
	labels []map[string][]string // each team's labels, in teams' order
	res    []*regexp.Regexp      // each team's pattern, in teams' order
	// verLabels are the labels of every rule in effect, by its name, as
	// its team is found by them: those that never fired too (owner).
	verLabels map[string]map[string]string
	// ruleLabels are each rule's labels, as its team was found by them.
	ruleLabels map[string]map[string]string
	// sched are the schedules worked out last, and the server's hours they
	// were worked out with.
	schedMu  sync.Mutex
	schedFor *verdict.Hours
	sched    *schedules
}

// ownersCache keeps the owners worked out until the ledger changes.
type ownersCache struct {
	sync.Mutex
	gen int64
	o   *owners
}

func (s *Server) owners(ctx context.Context) (*owners, error) {
	gen := s.l.Gen()
	s.own.Lock()
	if s.own.o != nil && s.own.gen == gen {
		o := s.own.o
		s.own.Unlock()
		return o, nil
	}
	s.own.Unlock()
	teams, err := s.l.Teams(ctx)
	if err != nil {
		return nil, err
	}
	notes, err := s.l.Notes(ctx)
	if err != nil {
		return nil, err
	}
	table, err := s.l.RuleTable(ctx)
	if err != nil {
		return nil, err
	}
	o := &owners{teams: teams, byID: map[int64]ledger.Team{}, rule: map[string]int64{}, notes: notes}
	res := make([]*regexp.Regexp, len(teams))
	for i, t := range teams {
		o.byID[t.ID] = t
		if t.Rules != "" {
			res[i], _ = regexp.Compile(t.Rules)
		}
		o.labels = append(o.labels, t.Labels)
	}
	o.res = res
	// The rules' labels, from the latest version of them, its group's
	// with its own, as its alerts carry them, its chips show them and
	// label: matches them; a recorded rule's, those all its alerts have
	// alike.
	shared, err := s.l.SharedLabels(ctx)
	if err != nil {
		return nil, err
	}
	labels := maps.Clone(shared)
	if s.replaying() {
		if vs, err := s.versions(ctx, s.now(), s.now()); err == nil && len(vs) > 0 {
			for _, r := range vs[len(vs)-1].Rules {
				labels[r.Name] = r.AlertLabels()
			}
		}
	}
	o.verLabels = labels
	o.ruleLabels = make(map[string]map[string]string, len(table))
	for _, r := range table {
		o.ruleLabels[r.Name] = labels[r.Name]
	}
	// Every rule the ledger holds, and every one in effect that never
	// fired, which the ledger has no row of yet: it has a team all the same
	// (owner), as its page and its forms say.
	names := make([]string, 0, len(table))
	have := make(map[string]bool, len(table))
	for _, r := range table {
		names, have[r.Name] = append(names, r.Name), true
	}
	for name := range labels {
		if !have[name] {
			names = append(names, name)
		}
	}
	for _, name := range names {
		if n, ok := notes[name]; ok && n.TeamID != 0 {
			o.rule[name] = n.TeamID
			continue
		}
		for i, t := range teams {
			if res[i] != nil && res[i].MatchString(name) {
				o.rule[name] = t.ID
				break
			}
		}
		if _, ok := o.rule[name]; ok {
			continue
		}
		for _, t := range teams {
			if len(t.Labels) > 0 && has(labels[name], t.Labels) {
				o.rule[name] = t.ID
				break
			}
		}
	}
	s.own.Lock()
	s.own.gen, s.own.o = gen, o
	s.own.Unlock()
	return o, nil
}

// has reports whether labels have, for each label named, one of its values.
func has(labels map[string]string, want map[string][]string) bool {
	for k, vs := range want {
		if v, ok := labels[k]; !ok || !slices.Contains(vs, v) {
			return false
		}
	}
	return true
}

// team is the team named, ok false for none or an unknown name.
func (o *owners) team(name string) (ledger.Team, bool) {
	for _, t := range o.teams {
		if t.Name == name {
			return t, true
		}
	}
	return ledger.Team{}, false
}

// rulesOf are the names of the rules a team owns, as the ledger knows
// them, in order; none for a team there isn't.
func (o *owners) rulesOf(team string) []string {
	out := []string{}
	t, ok := o.team(team)
	if !ok {
		return out
	}
	for name, id := range o.rule {
		if id == t.ID {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// teamOf is the name of the team that owns a rule, "" for none.
func (o *owners) teamOf(rule string) string {
	return o.byID[o.rule[rule]].Name
}

// labelTeam is the name of the team whose labels an alert has: the first
// by name, as a rule's are found (owners); "" for none.
func (o *owners) labelTeam(labels map[string]string) string {
	for _, t := range o.teams {
		if len(t.Labels) > 0 && has(labels, t.Labels) {
			return t.Name
		}
	}
	return ""
}

// ownsIncident reports whether a team owns an incident: one of its rules
// caught it, or it has a value of a label the team owns by.
func (o *owners) ownsIncident(t ledger.Team, in ledger.Incident) bool {
	for _, c := range in.CaughtBy {
		if o.rule[c.Rule] == t.ID {
			return true
		}
	}
	for k, vs := range t.Labels {
		if ivs, ok := in.Labels[k]; ok && slices.ContainsFunc(ivs, func(v string) bool { return slices.Contains(vs, v) }) {
			return true
		}
	}
	return false
}

// ownedByAny reports whether some team owns an incident.
func (o *owners) ownedByAny(in ledger.Incident) bool {
	return slices.ContainsFunc(o.teams, func(t ledger.Team) bool { return o.ownsIncident(t, in) })
}

// unownedNote says how many missed incidents no team owns, which a team's
// pages leave out: "" for none.
// It says over how many weeks they were counted, as the page's own
// period, which the overview's and the incidents' differ in.
func unownedNote(l string, n, weeks int) string {
	if n == 0 {
		return ""
	}
	note := trCount(l, n, 0, "1 missed incident belongs to no team, so no team's numbers have it: label it with a team's labels.", "%d missed incidents belong to no team, so no team's numbers have them: label them with a team's labels.", n)
	if weeks <= 0 {
		return note
	}
	return note + " " + trCount(l, weeks, 0, "Counted over the week shown.", "Counted over the %d weeks shown.", weeks)
}

// teamFilter is the team a page is filtered by, from ?team=.
type teamFilter struct {
	Name  string
	Teams []string
}

func (s *Server) teamFilter(o *owners, name string) (teamFilter, *ledger.Team) {
	f := teamFilter{}
	for _, t := range o.teams {
		f.Teams = append(f.Teams, t.Name)
	}
	if t, ok := o.team(name); ok {
		f.Name = name
		return f, &t
	}
	return f, nil
}

// teamRules is the team a page is looked at for, by the rules it owns:
// what a list of firings or of quiet windows is picked by, since the
// ledger keeps no team of its own for either (on says a team was picked).
type teamRules struct {
	team  ledger.Team
	rules []string
	on    bool
}

// teamRulesOf reads the team= of a query: a team no one has is all teams,
// as everywhere (teamFilter).
func (s *Server) teamRulesOf(ctx context.Context, q url.Values) (teamRules, error) {
	o, err := s.owners(ctx)
	if err != nil {
		return teamRules{}, err
	}
	t, ok := o.team(q.Get("team"))
	if !ok {
		return teamRules{}, nil
	}
	return teamRules{team: t, rules: o.rulesOf(t.Name), on: true}, nil
}

// candidatesShown is how many rules an incident nothing caught lists.
const candidatesShown = 8

// candidates are the rules that could have caught an incident nothing
// caught: those with an alert that carries its labels, on the names that
// match rules to incidents (the ledger holds them), those that set one of
// its values in the rule itself, and those whose name or query says it.
// By name, and how many more there are.
func (s *Server) candidates(ctx context.Context, o *owners, in ledger.Incident, match []string) ([]string, int, error) {
	want := map[string][]string{}
	for _, name := range match {
		if vs := in.Labels[name]; len(vs) > 0 {
			want[name] = vs
		}
	}
	names, _, err := s.l.RulesWithLabels(ctx, want, 1000)
	if err != nil {
		return nil, 0, err
	}
	for rule, labels := range o.verLabels {
		if slices.ContainsFunc(match, func(name string) bool {
			v, ok := labels[name]
			return ok && slices.Contains(in.Labels[name], v)
		}) && !slices.Contains(names, rule) {
			names = append(names, rule)
		}
	}
	// And those whose name or query is about what it is about: a rule for
	// DNS, for an incident of service dns, that sets no label of its own.
	if vs, err := s.versions(ctx, s.now(), s.now()); err == nil && len(vs) > 0 {
		for _, r := range vs[len(vs)-1].Rules {
			if slices.Contains(names, r.Name) {
				continue
			}
			text := strings.ToLower(r.Name + " " + r.Expr)
			if slices.ContainsFunc(match, func(name string) bool {
				return slices.ContainsFunc(in.Labels[name], func(v string) bool { return len(v) >= 3 && strings.Contains(text, strings.ToLower(v)) })
			}) {
				names = append(names, r.Name)
			}
		}
	}
	names = slices.DeleteFunc(names, func(rule string) bool {
		return slices.ContainsFunc(in.CaughtBy, func(c verdict.Catch) bool { return c.Rule == rule })
	})
	slices.Sort(names)
	more := 0
	if len(names) > candidatesShown {
		names, more = names[:candidatesShown], len(names)-candidatesShown
	}
	return names, more, nil
}
