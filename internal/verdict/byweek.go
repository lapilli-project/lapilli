package verdict

import (
	"fmt"
	"io"
	"strings"
	"time"
)

// weekLength is a week as the weekly cut counts it: seven days of 24
// hours, counted back from the period's end, so that every row is as long
// as the others whatever the zone's clock does.
const weekLength = 7 * 24 * time.Hour

// TooFewFirings is how few firings of the rules that differ, before and
// after together, a week must have to be set beside the others: under it
// the week is counted apart, too few to say whether black stones are
// fewer.
const TooFewFirings = 3

// WeekSide is what one side's firings of the rules that differ came to in
// one week, by when they start. Firings are White + Black + NoRecord: a
// firing with no record at its time is counted, not judged, so it is in
// neither stone. Without incidents to judge by, nothing is judged and
// each firing is black, as in the report.
type WeekSide struct {
	Firings  int `json:"firings"`
	White    int `json:"white"`
	Black    int `json:"black"`
	NoRecord int `json:"no_record"`
}

// Week is one row of the weekly cut (--by-week): the weeks are counted
// back from the end of the period, and what is left at its start, under a
// week, is a row of its own, Short, and left out of the tally.
type Week struct {
	From   time.Time `json:"from"`
	To     time.Time `json:"to"`
	Short  bool      `json:"short"`
	Before WeekSide  `json:"before"`
	After  WeekSide  `json:"after"`
	// IncidentsLost are the incidents starting in the week that a rule
	// replayed caught before the change and none catches after it, as
	// --fail-missed decides it (Comparison.Missed when HoldMissed ran, with
	// the service graph's catches counted as the run counts them),
	// IncidentsGained those caught after it and not before. An incident a
	// rule that couldn't be replayed may have caught is in neither.
	IncidentsLost   int `json:"incidents_lost"`
	IncidentsGained int `json:"incidents_gained"`
}

// WeekTally is the weekly cut added up over the whole weeks (Summary.Weeks).
// FewerBlack, AsManyBlack and MoreBlack are the weeks in which black
// stones are fewer after the change, as many, and more; TooFew are the
// weeks with under TooFewFirings firings of the rules that differ, before
// and after together (those judged, White + Black, when firings were
// judged), counted in none of those. The four add up to Weeks. LeftOut are
// the rules that differ left out of every count because they couldn't be
// replayed on one side or both.
// LostIn are the starts of the weeks, oldest first, in which an incident is
// lost, the short week among them: a loss isn't left out because its week
// is.
type WeekTally struct {
	Weeks       int         `json:"weeks"`
	FewerBlack  int         `json:"fewer_black"`
	AsManyBlack int         `json:"as_many_black"`
	MoreBlack   int         `json:"more_black"`
	TooFew      int         `json:"too_few"`
	LeftOut     int         `json:"left_out"`
	LostIn      []time.Time `json:"lost_in"`
}

// ByWeeks sets ByWeek and Summary.Weeks (--by-week): the comparison's own
// firings and incidents cut by week, nothing replayed more. Call it after
// Summarize. The firings counted are those of the rules that differ
// (Rules, the rules replayed for a recording rule that differs among
// them), whether or not the rules left alone were replayed (ChangedOnly),
// by when they start; a rule that couldn't be replayed on one side or both
// is left out, as the rule table leaves it, and counted in LeftOut.
// Incidents are those the two sets catch differently (Incidents), by their
// start, lost or gained as --fail-missed would say (call it after
// HoldMissed to have the rules left alone held to it). What starts outside
// the period is left out.
func (c *Comparison) ByWeeks() {
	c.ByWeek = nil
	if c.Before == nil || c.After == nil || !c.To.After(c.From) {
		return
	}
	span := c.To.Sub(c.From)
	whole := int(span / weekLength)
	var rows []Week
	start := c.From
	if rest := span - time.Duration(whole)*weekLength; rest > 0 {
		rows = append(rows, Week{From: c.From, To: c.From.Add(rest), Short: true})
		start = c.From.Add(rest)
	}
	for i := range whole {
		rows = append(rows, Week{From: start.Add(time.Duration(i) * weekLength), To: start.Add(time.Duration(i+1) * weekLength)})
	}
	// The row a time falls in: a week starts at its From and has none of its
	// To, but the period's last instant is in its last week.
	at := func(t time.Time) int {
		if t.Before(c.From) || t.After(c.To) {
			return -1
		}
		for i := len(rows) - 1; i >= 0; i-- {
			if !t.Before(rows[i].From) {
				return i
			}
		}
		return -1
	}
	differ := map[string]bool{}
	for _, rc := range c.Rules {
		differ[rc.Rule] = true
	}
	// A rule that couldn't be replayed on a side has no firings there to
	// count: against the other side's it would read as fewer or more.
	broken := c.parts().broken
	for _, rc := range broken {
		delete(differ, rc.Rule)
	}
	for _, side := range []struct {
		r    *Report
		into func(*Week) *WeekSide
	}{
		{c.Before, func(w *Week) *WeekSide { return &w.Before }},
		{c.After, func(w *Week) *WeekSide { return &w.After }},
	} {
		for _, f := range side.r.Firings {
			i := at(f.Start)
			if i < 0 || !differ[f.Rule] {
				continue
			}
			s := side.into(&rows[i])
			s.Firings++
			switch {
			case f.NoRecord:
				s.NoRecord++
			case f.White:
				s.White++
			default:
				s.Black++
			}
		}
	}
	dependency := c.countsDependency()
	// Not known, as HoldMissed has it: a rule after the change that
	// couldn't be replayed may catch what none replayed does, and one
	// before it may have caught what none replayed did.
	afterUnsure, beforeUnsure := anyUnreplayed(c.After), anyUnreplayed(c.Before)
	missed := map[string]bool{}
	for _, m := range c.Missed {
		missed[m.ID+"\x00"+m.Start.String()] = true
	}
	for _, ic := range c.Incidents {
		i := at(ic.Start)
		if i < 0 {
			continue
		}
		before, after := counted(ic.Before, dependency), counted(ic.After, dependency)
		switch {
		case before && !after:
			// With HoldMissed run, it has asked the rules left alone too:
			// they may catch it though the changed ones don't.
			if c.Missed != nil && !missed[ic.ID+"\x00"+ic.Start.String()] || c.Missed == nil && afterUnsure {
				continue
			}
			rows[i].IncidentsLost++
		case !before && after && !beforeUnsure:
			rows[i].IncidentsGained++
		}
	}
	t := &WeekTally{LostIn: []time.Time{}, LeftOut: len(broken)}
	judged := c.judged()
	for _, w := range rows {
		if w.IncidentsLost > 0 {
			t.LostIn = append(t.LostIn, w.From)
		}
		if w.Short {
			continue
		}
		t.Weeks++
		// Judged, black stones are compared; of firings with no record, or
		// with nothing to judge by, the firings themselves are.
		before, after, n := w.Before.Firings, w.After.Firings, w.Before.Firings+w.After.Firings
		if judged {
			before, after = w.Before.Black, w.After.Black
			n = w.Before.White + w.Before.Black + w.After.White + w.After.Black
		}
		switch {
		case n < TooFewFirings:
			t.TooFew++
		case after < before:
			t.FewerBlack++
		case after > before:
			t.MoreBlack++
		default:
			t.AsManyBlack++
		}
	}
	c.ByWeek = rows
	if c.Summary != nil {
		c.Summary.Weeks = t
	}
}

// weekTally is the tally of c's weeks: Summary.Weeks, or counted again from
// the rows when the summary has none (a summary made after the cut).
func (c *Comparison) weekTally() *WeekTally {
	if c.Summary != nil && c.Summary.Weeks != nil {
		return c.Summary.Weeks
	}
	cc := *c
	cc.Summary = &Summary{}
	cc.ByWeeks()
	return cc.Summary.Weeks
}

// byWeekOnly says the weekly cut has nothing to set side by side, and what
// it says: under two whole weeks.
func (c *Comparison) byWeekOnly() (string, bool) {
	t := c.weekTally()
	switch {
	case t == nil || t.Weeks >= 2:
		return "", false
	case t.Weeks == 1:
		return "The period is one week: there is nothing to set side by side.", true
	}
	return "The period is under a week: there is nothing to set side by side.", true
}

// weekTallyText is the tally in a sentence or two, for the text and the
// Markdown; loc says the zone of the dates.
func (c *Comparison) weekTallyText(loc *time.Location) string {
	t := c.weekTally()
	stones := "black stones"
	if !c.judged() {
		// Nothing judged: each firing is black, and the weeks are
		// compared by how many fired.
		stones = "firings"
	}
	counted := t.FewerBlack + t.AsManyBlack + t.MoreBlack
	var s string
	switch {
	case counted == 0:
		s = fmt.Sprintf("Every one of the %s has under %d firings of the rules that differ: too few to say.", plural(t.Weeks, "week", "weeks"), TooFewFirings)
	default:
		var parts []string
		for _, p := range []struct {
			n    int
			what string
		}{{t.FewerBlack, "fewer"}, {t.AsManyBlack, "as many"}, {t.MoreBlack, "more"}} {
			if p.n > 0 {
				parts = append(parts, fmt.Sprintf("%s in %s", p.what, plural(p.n, "week", "weeks")))
			}
		}
		if len(parts) == 1 {
			// All the weeks counted go one way.
			what := "fewer"
			switch {
			case t.AsManyBlack > 0:
				what = "as many"
			case t.MoreBlack > 0:
				what = "more"
			}
			in := fmt.Sprintf("each of the %d weeks counted", counted)
			if counted == 1 {
				in = "the one week counted"
			}
			s = fmt.Sprintf("The same way each week: %s %s after in %s.", stones, what, in)
		} else {
			list := strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
			s = fmt.Sprintf("Not the same each week: %s after the change are %s, of the %s counted.", stones, list, plural(counted, "whole week", "whole weeks"))
		}
		if t.TooFew > 0 {
			s += fmt.Sprintf(" %s under %d firings of the rules that differ, too few to count.", plural(t.TooFew, "week has", "weeks have"), TooFewFirings)
		}
	}
	if len(t.LostIn) > 0 {
		var weeks []string
		for _, w := range t.LostIn {
			weeks = append(weeks, w.In(loc).Format(c.weekFormat(loc)))
		}
		s += fmt.Sprintf(" An incident is lost in the %s starting %s.", noun(len(weeks), "week", "weeks"), strings.Join(weeks, ", "))
	}
	return s
}

// weekLeftOut says how many rules that differ the weekly counts leave out
// because they couldn't be replayed, or nothing.
func (c *Comparison) weekLeftOut() string {
	n := c.weekTally().LeftOut
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("Left out of the weekly counts: %s that differ couldn't be replayed on one side or both.", plural(n, "rule", "rules"))
}

// weekCells are a week's cells, before → after: fired, caught, nothing,
// no record, and the incidents lost and gained.
func (c *Comparison) weekCells(w Week) []string {
	pair := func(b, a int) string { return fmt.Sprintf("%d → %d", b, a) }
	cells := []string{pair(w.Before.Firings, w.After.Firings)}
	if c.judged() {
		cells = append(cells, pair(w.Before.White, w.After.White), pair(w.Before.Black, w.After.Black))
	}
	cells = append(cells, pair(w.Before.NoRecord, w.After.NoRecord))
	if c.judged() {
		cells = append(cells, fmt.Sprint(w.IncidentsLost), fmt.Sprint(w.IncidentsGained))
	}
	return cells
}

// weekHead is the columns weekCells fills, after the week.
func (c *Comparison) weekHead(fired, caught, nothing, noRecord, lost, gained string) []string {
	if !c.judged() {
		return []string{fired, noRecord}
	}
	return []string{fired, caught, nothing, noRecord, lost, gained}
}

// weekFormat is how the weeks' boundaries are written: dates alone when
// every one is midnight in loc, else with the time, so that a firing on
// the date a week ends isn't taken for one of the next week's.
func (c *Comparison) weekFormat(loc *time.Location) string {
	for _, w := range c.ByWeek {
		for _, t := range []time.Time{w.From, w.To} {
			if h, m, s := t.In(loc).Clock(); h+m+s != 0 || t.Nanosecond() != 0 {
				return "2006-01-02 15:04"
			}
		}
	}
	return "2006-01-02"
}

// weekName is a week as a row names it: from its start to where the next
// starts, which is not in it, in loc, written as format says.
func weekName(w Week, loc *time.Location, format string) string {
	name := w.From.In(loc).Format(format) + " → " + w.To.In(loc).Format(format)
	if w.Short {
		name += " (short)"
	}
	return name
}

// byWeekText writes the weekly cut for a person (--by-week).
func byWeekText(w io.Writer, c *Comparison, loc *time.Location) error {
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Week by week")
	if s, only := c.byWeekOnly(); only {
		_, err := fmt.Fprintln(w, s)
		return err
	}
	format := c.weekFormat(loc)
	rows := [][]string{append([]string{"WEEK"}, c.weekHead("FIRED", "○ CAUGHT", "● NOTHING", "NO RECORD", "LOST", "GAINED")...)}
	for _, wk := range c.ByWeek {
		rows = append(rows, append([]string{weekName(wk, loc, format)}, c.weekCells(wk)...))
	}
	if err := table(w, rows); err != nil {
		return err
	}
	if s := c.weekLeftOut(); s != "" {
		fmt.Fprintln(w, s)
	}
	_, err := fmt.Fprintf(w, "%s\n", c.weekTallyText(loc))
	return err
}

// byWeekMarkdown is the weekly cut folded in <details>, nothing but dates
// and counts in it, or a line saying there is nothing to set side by side.
func byWeekMarkdown(c *Comparison, loc *time.Location) mdPart {
	if s, only := c.byWeekOnly(); only {
		return mdPart{head: "#### Week by week\n\n" + s + "\n\n"}
	}
	format := c.weekFormat(loc)
	head := c.weekHead("Fired", "○ Caught", "● Nothing", "No record", "Lost", "Gained")
	align := []string{"---"}
	for range head {
		align = append(align, "--:")
	}
	left := ""
	if s := c.weekLeftOut(); s != "" {
		left = s + "\n\n"
	}
	part := mdPart{head: "<details><summary>Week by week</summary>\n\n" + mdRow(append([]string{"Week"}, head...)) + mdRow(align),
		foot: "\n" + left + c.weekTallyText(loc) + "\n\n</details>\n\n", noun: "weeks"}
	for _, wk := range c.ByWeek {
		part.rows = append(part.rows, mdRow(append([]string{weekName(wk, loc, format)}, c.weekCells(wk)...)))
	}
	return part
}
