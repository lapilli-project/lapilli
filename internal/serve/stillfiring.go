package serve

import (
	"context"
	"maps"
	"net/url"
	"slices"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// Firings still on after --long-firing (docs/design/longfirings.md): an
// alert on for days is shown whether or not it is judged, on the rules
// list, its rule's page, the overview and the digest. The state at the
// ledger's last run, not a count over the weeks shown.

// stillCap is the most alerts still on a page reads at once: the rules
// list, the API and What to look at say there were more.
const stillCap = 500

// stillShownInActions is how many rules still firing What to look at names
// before "n more rules still firing".
const stillShownInActions = 3

// stillOnPage is how many of a rule's alerts still on its page lists.
const stillOnPage = 20

// stillFiring is, of a rule with alerts on --long-firing or longer, how
// many of them are (Alerts), and the one on longest (Longest).
type stillFiring struct {
	Alerts  int
	Longest verdict.LongFiring
}

// More are its alerts still on besides the longest.
func (x stillFiring) More() int { return x.Alerts - 1 }

// stillRow is an alert of a rule still on, as its page lists it: Long says
// it has been on --long-firing or longer.
type stillRow struct {
	ledger.StillOn
	Long bool
}

// alwaysOn are the rules read last whose condition reads no series, as a
// watchdog's (verdict.AlwaysOn): meant to fire all the time, never called
// still firing. Worked out once each time the rules read change.
func (s *Server) alwaysOn() []string {
	s.saidRules.Lock()
	defer s.saidRules.Unlock()
	if s.saidRules.alwaysAt != s.saidRules.gen || s.saidRules.always == nil {
		s.saidRules.always = slices.Sorted(maps.Keys(verdict.AlwaysOnNames(s.saidRules.rules)))
		if s.saidRules.always == nil {
			s.saidRules.always = []string{}
		}
		s.saidRules.alwaysAt = s.saidRules.gen
	}
	return s.saidRules.always
}

// stillOf are the alerts on --long-firing or longer at the ledger's last
// run, judged or not, but a watchdog's: of the team's rules when one is
// picked, the longest on first, stillCap at most; and how many there are,
// those of other teams left out of what was read. None with --long-firing 0.
func (s *Server) stillOf(ctx context.Context, o *owners, team *ledger.Team) ([]verdict.LongFiring, int, error) {
	if s.cfg.LongFiring <= 0 {
		return nil, 0, nil
	}
	at, err := s.l.Cursor(ctx)
	if err != nil {
		return nil, 0, err
	}
	got, total, err := s.l.StillFiring(ctx, ledger.StillQuery{Skip: s.alwaysOn(), At: at, Longer: s.cfg.LongFiring, Limit: stillCap})
	if err != nil {
		return nil, 0, err
	}
	var out []verdict.LongFiring
	for _, x := range got {
		if team != nil && o.rule[x.Rule] != team.ID {
			total--
			continue
		}
		out = append(out, x.LongFiring)
	}
	return out, total, nil
}

// stillByRule are, by rule, how many alerts of each are still on and the
// one on longest, of the alerts stillOf gives, which are the longest first.
func stillByRule(ls []verdict.LongFiring) map[string]*stillFiring {
	out := map[string]*stillFiring{}
	for _, l := range ls {
		if x, ok := out[l.Rule]; ok {
			x.Alerts++
			continue
		}
		out[l.Rule] = &stillFiring{Alerts: 1, Longest: l}
	}
	return out
}

// stillOfRule are a rule's alerts on at the ledger's last run, of any age,
// the longest on first: stillOnPage of them, and how many there are. None
// for a watchdog's, or with --long-firing 0.
func (s *Server) stillOfRule(ctx context.Context, name string) ([]stillRow, int, error) {
	if s.cfg.LongFiring <= 0 || slices.Contains(s.alwaysOn(), name) {
		return nil, 0, nil
	}
	at, err := s.l.Cursor(ctx)
	if err != nil {
		return nil, 0, err
	}
	got, total, err := s.l.StillFiring(ctx, ledger.StillQuery{Rule: name, At: at, Limit: stillOnPage})
	if err != nil {
		return nil, 0, err
	}
	out := make([]stillRow, len(got))
	for i, x := range got {
		out[i] = stillRow{StillOn: x, Long: x.Age >= s.cfg.LongFiring}
	}
	return out, total, nil
}

// stillActions are What to look at's lines for the rules still firing:
// stillShownInActions rules, the longest on first, each linking to its
// page's list, and how many more, linking to the rules list picked by it.
// Said in the digest by the report's own section (About), not as lines.
func (s *Server) stillActions(l string, still []verdict.LongFiring) []action {
	if len(still) == 0 {
		return nil
	}
	by := stillByRule(still)
	var out []action
	seen := map[string]bool{}
	for _, x := range still {
		if seen[x.Rule] {
			continue
		}
		seen[x.Rule] = true
		if len(out) == stillShownInActions {
			break
		}
		r := by[x.Rule]
		age := verdict.Age(x.Age)
		since := x.Start.In(s.cfg.Loc).Format("2006-01-02 15:04")
		window := tr(l, "since %s", since)
		if x.AtStart {
			age = tr(l, "%s or more", age)
			window = tr(l, "since %s or before", since)
		}
		why := tr(l, "on for %s, judged or not", age)
		if labels := verdict.ShownLabels(x.Labels); labels != "" {
			why = labels + ": " + why
		}
		if r.Alerts > 1 {
			why = tr(l, "%s and %d more", why, r.Alerts-1)
		}
		out = append(out, action{Text: tr(l, "Still firing: %s", x.Rule), Detail: why, Href: "/rules/" + url.PathEscape(x.Rule) + "#still-firing",
			Rule: x.Rule, Reason: why, Window: window, Do: tr(l, "see why it is still on: fix what it says, or change the rule"), About: "still", Still: true})
	}
	if n := len(by) - len(out); n > 0 {
		out = append(out, action{Text: trCount(l, n, 0, "1 more rule still firing", "%d more rules still firing", n),
			Detail: tr(l, "on for %s or longer, judged or not", verdict.Age(s.cfg.LongFiring)), Href: "/rules?perf=long", About: "still", Still: true})
	}
	return out
}

// StillMore are a rule's alerts still on past those its page lists.
func (v ruleView) StillMore() int { return v.StillOf - len(v.Still) }

// stillOfOne is, of a rule, how many of its alerts are on --long-firing or
// longer and the one on longest; nil for none, a watchdog's, or with
// --long-firing 0.
func (s *Server) stillOfOne(ctx context.Context, name string) (*stillFiring, error) {
	if s.cfg.LongFiring <= 0 || slices.Contains(s.alwaysOn(), name) {
		return nil, nil
	}
	at, err := s.l.Cursor(ctx)
	if err != nil {
		return nil, err
	}
	got, total, err := s.l.StillFiring(ctx, ledger.StillQuery{Rule: name, At: at, Longer: s.cfg.LongFiring, Limit: 1})
	if err != nil || len(got) == 0 {
		return nil, err
	}
	return &stillFiring{Alerts: total, Longest: got[0].LongFiring}, nil
}
