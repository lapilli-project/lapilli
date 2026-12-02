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
	// replayed caught before the change and none replayed catches after it
	// (Comparison.Lost), IncidentsGained those caught after it and not
	// before.
	IncidentsLost   int `json:"incidents_lost"`
	IncidentsGained int `json:"incidents_gained"`
}

// WeekTally is the weekly cut added up over the whole weeks (Summary.Weeks).
// FewerBlack, AsManyBlack and MoreBlack are the weeks in which black
// stones are fewer after the change, as many, and more; TooFew are the
// weeks with under TooFewFirings firings of the rules that differ, before
// and after together, counted in none of those. The four add up to Weeks.
// LostIn are the starts of the weeks, oldest first, in which an incident is
// lost, the short week among them: a loss isn't left out because its week
// is.
type WeekTally struct {
	Weeks       int         `json:"weeks"`
	FewerBlack  int         `json:"fewer_black"`
	AsManyBlack int         `json:"as_many_black"`
	MoreBlack   int         `json:"more_black"`
	TooFew      int         `json:"too_few"`
	LostIn      []time.Time `json:"lost_in"`
}

// ByWeeks sets ByWeek and Summary.Weeks (--by-week): the comparison's own
// firings and incidents cut by week, nothing replayed more. Call it after
// Summarize. The firings counted are those of the rules that differ
// (Rules, the rules replayed for a recording rule that differs among
// them), whether or not the rules left alone were replayed (ChangedOnly),
// by when they start; incidents are those the two sets catch differently
// (Incidents), by their start. What starts outside the period is left
// out.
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
	for _, ic := range c.Incidents {
		i := at(ic.Start)
		switch {
		case i < 0:
		case len(ic.Before) > 0 && len(ic.After) == 0:
			rows[i].IncidentsLost++
		case len(ic.Before) == 0 && len(ic.After) > 0:
			rows[i].IncidentsGained++
		}
	}
	t := &WeekTally{LostIn: []time.Time{}}
	for _, w := range rows {
		if w.IncidentsLost > 0 {
			t.LostIn = append(t.LostIn, w.From)
		}
		if w.Short {
			continue
		}
		t.Weeks++
		switch {
		case w.Before.Firings+w.After.Firings < TooFewFirings:
			t.TooFew++
		case w.After.Black < w.Before.Black:
			t.FewerBlack++
		case w.After.Black > w.Before.Black:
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
			weeks = append(weeks, w.In(loc).Format("2006-01-02"))
		}
		s += fmt.Sprintf(" An incident is lost in the %s starting %s.", noun(len(weeks), "week", "weeks"), strings.Join(weeks, ", "))
	}
	return s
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

// weekName is a week as a row names it: its first day to its last, in loc.
func weekName(w Week, loc *time.Location) string {
	name := w.From.In(loc).Format("2006-01-02") + " → " + w.To.In(loc).Format("2006-01-02")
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
	rows := [][]string{append([]string{"WEEK"}, c.weekHead("FIRED", "○ CAUGHT", "● NOTHING", "NO RECORD", "LOST", "GAINED")...)}
	for _, wk := range c.ByWeek {
		rows = append(rows, append([]string{weekName(wk, loc)}, c.weekCells(wk)...))
	}
	if err := table(w, rows); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "%s\n", c.weekTallyText(loc))
	return err
}

// byWeekMarkdown is the weekly cut folded in <details>, nothing but dates
// and counts in it, or a line saying there is nothing to set side by side.
func byWeekMarkdown(c *Comparison, loc *time.Location) mdPart {
	if s, only := c.byWeekOnly(); only {
		return mdPart{head: s + "\n\n"}
	}
	head := c.weekHead("Fired", "○ Caught", "● Nothing", "No record", "Lost", "Gained")
	align := []string{"---"}
	for range head {
		align = append(align, "--:")
	}
	part := mdPart{head: "<details><summary>Week by week</summary>\n\n" + mdRow(append([]string{"Week"}, head...)) + mdRow(align),
		foot: "\n" + c.weekTallyText(loc) + "\n\n</details>\n\n", noun: "weeks"}
	for _, wk := range c.ByWeek {
		part.rows = append(part.rows, mdRow(append([]string{weekName(wk, loc)}, c.weekCells(wk)...)))
	}
	return part
}
