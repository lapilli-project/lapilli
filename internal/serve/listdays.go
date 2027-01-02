package serve

import (
	"context"
	"slices"
	"sync"
	"time"

	"lapilli.dev/internal/ledger"
)

// Two weeks of days on the rules list (docs/design/one-scale.md, "Rules"): a
// column a day, a stone a firing, what caught something at the foot, counted
// from the day tallies and judged as the list's numbers are, so that a row's
// stones of a week add up to that week's count.

const (
	// daysDrawn are the days of the two weeks.
	daysDrawn = 14
	// dayStack is the most firings of a day drawn a stone each: with more in
	// a day, the rule's row is drawn by kind.
	dayStack = 3
	// daySpans are the pairs of weeks whose day tallies are kept.
	daySpans = 4
)

// dayRowsY are the rows of a day's stones from the floor up, in a drawing
// dayHigh high.
var dayRowsY = [dayStack]string{"33", "22", "11"}

// dayCount is a rule's tally of one day, of the firings tied to one set of
// signals.
type dayCount struct {
	day, signals   int64
	firings, white int
}

// dayCache keeps the day tallies of the two weeks last asked for, by rule,
// until firings change: a page reads them once, not once a rule.
type dayCache struct {
	sync.Mutex
	kept []dayRows
}

type dayRows struct {
	from, gen int64
	by        map[int64][]dayCount
}

// daysOf are every rule's day tallies of the two weeks from the day number
// from. What it gives is shared: it isn't written to.
func (s *Server) daysOf(ctx context.Context, from int64) (map[int64][]dayCount, error) {
	s.dayRows.Lock()
	defer s.dayRows.Unlock()
	c := &s.dayRows
	i := slices.IndexFunc(c.kept, func(k dayRows) bool { return k.from == from })
	if i >= 0 && c.kept[i].gen >= s.l.ChangedAny() {
		return c.kept[i].by, nil
	}
	gen := s.l.Gen()
	by := map[int64][]dayCount{}
	err := s.l.EachDayBy(ctx, from, from+daysDrawn-1, func(x ledger.Tally) error {
		by[x.Rule] = append(by[x.Rule], dayCount{x.At, x.Signals, x.Firings, x.White})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if i >= 0 {
		c.kept = slices.Delete(c.kept, i, i+1)
	}
	c.kept = append(c.kept, dayRows{from, gen, by})
	if len(c.kept) > daySpans {
		c.kept = slices.Delete(c.kept, 0, 1)
	}
	return by, nil
}

// daysHead is what the column's head says: the two weeks, over their halves,
// and the lines between the days, which every row draws.
type daysHead struct {
	Weeks []dayWeek
	// Lines are the edges of the days but the middle one, which parts the
	// weeks and is drawn apart.
	Lines []string
}

// dayWeek is a week's name over its seven columns.
type dayWeek struct {
	Mid, Date string
}

// rowDays is what a row draws of the two weeks.
type rowDays struct {
	// Name says the numbers of each week, as the drawing's name.
	Name string
	// Grouped says the row is drawn by kind, a day of it having more than
	// dayStack firings.
	Grouped bool
	Days    []dayCell
	// N is how many firings each week's stones are.
	N [2]int
}

// dayCell is a day of a row: its place, its stones and what it says of them.
// Unread, the ledger doesn't hold that day's firings.
type dayCell struct {
	X, W   string
	Unread bool
	Title  string
	Stones []sheetStone
}

// heldFrom is what the ledger holds firings of: from the first time
// backtested, or, of firings only copied in, the first of them, to where the
// last run read; none, when backtesting was tried and read nothing.
type heldFrom struct {
	from, to time.Time
	none     bool
}

func (h heldFrom) unread(a time.Time) bool {
	return h.none || a.Before(h.from) || !h.to.IsZero() && !a.Before(h.to)
}

func (s *Server) heldFirings(ctx context.Context) (heldFrom, error) {
	var h heldFrom
	var err error
	if h.from, err = s.l.ReplayedFrom(ctx); err != nil {
		return h, err
	}
	if h.to, err = s.l.Cursor(ctx); err != nil || !h.from.IsZero() {
		return h, err
	}
	if h.none, err = s.l.ReplayTried(ctx); err != nil || h.none {
		return h, err
	}
	h.from, _, err = s.l.Bounds(ctx)
	return h, err
}

// twoWeeks draws the two weeks of weeks, their Mondays, on each of rows.
func (s *Server) twoWeeks(ctx context.Context, l string, t *tallies, weeks [2]int64, rows []ruleRow) (*daysHead, error) {
	// The two are next to each other: read as one span.
	counts, err := s.daysOf(ctx, weeks[0])
	if err != nil {
		return nil, err
	}
	held, err := s.heldFirings(ctx)
	if err != nil {
		return nil, err
	}
	head := &daysHead{}
	for i, w := range weeks {
		head.Weeks = append(head.Weeks, dayWeek{Mid: pct100((float64(i) + .5) / 2), Date: s.l.Midnight(w).In(s.cfg.Loc).Format("01-02")})
	}
	for i := 0; i <= daysDrawn; i++ {
		if i != 7 {
			head.Lines = append(head.Lines, pct100(float64(i)/daysDrawn))
		}
	}
	var dates [daysDrawn]string
	var unheld [daysDrawn]bool
	// How many days of each week have begun.
	var begun [2]int
	for i := range daysDrawn {
		a := s.l.Midnight(weeks[0] + int64(i))
		lt := a.In(s.cfg.Loc)
		dates[i] = weekdayShort(l, lt.Weekday()) + " " + lt.Format("01-02")
		// A day yet to come is empty, not one that isn't known.
		if !a.After(s.now()) {
			unheld[i] = held.unread(a)
			begun[i/7]++
		}
	}
	for r := range rows {
		id := t.id(rows[r].Name)
		var n [daysDrawn][3]int // caught, nothing, not judged
		for _, x := range counts[id] {
			c := &n[x.day-weeks[0]]
			c[0] += x.white
			if t.judgedDay(x.day, id, x.signals) {
				c[1] += x.firings - x.white
			} else {
				c[2] += x.firings - x.white
			}
		}
		rows[r].Days = drawDays(l, n, dates, unheld, begun, head.Weeks)
	}
	return head, nil
}

// drawDays is a row's two weeks, of its firings by day and kind.
func drawDays(l string, n [daysDrawn][3]int, dates [daysDrawn]string, unheld [daysDrawn]bool, begun [2]int, weeks []dayWeek) *rowDays {
	d := &rowDays{}
	for _, c := range n {
		d.Grouped = d.Grouped || c[0]+c[1]+c[2] > dayStack
	}
	var week [2][3]int
	var unread [2]int
	for i, c := range n {
		cell := dayCell{X: pct100(float64(i) / daysDrawn), W: pct100(1.0 / daysDrawn)}
		mid := pct100((float64(i) + .5) / daysDrawn)
		total := c[0] + c[1] + c[2]
		for k := range c {
			week[i/7][k] += c[k]
		}
		switch {
		case total > 0:
			_, words := countWords(l, []quarterStones{{n: c}})
			cell.Title = dates[i] + ": " + words
		case unheld[i]:
			cell.Unread, cell.Title = true, dates[i]+": "+tr(l, "not known")
			unread[i/7]++
		}
		row := 0
		for k, x := range c {
			if x == 0 {
				continue
			}
			if d.Grouped {
				st := sheetStone{X: mid, Y: dayRowsY[row], Class: stoneKinds[k], Size: "s1", N: x, Title: trCount(l, x, 0, "1 firing", "%d firings", x)}
				switch {
				case x >= 10:
					st.Size = "s3"
				case x >= 2:
					st.Size = "s2"
				}
				cell.Stones = append(cell.Stones, st)
				row++
				continue
			}
			for range x {
				cell.Stones = append(cell.Stones, sheetStone{X: mid, Y: dayRowsY[row], Class: stoneKinds[k]})
				row++
			}
		}
		d.Days = append(d.Days, cell)
	}
	d.Name = tr(l, "Firings by day")
	for w, c := range week {
		total, words := countWords(l, []quarterStones{{n: c}})
		d.N[w] = total
		switch {
		case total == 0 && unread[w] > 0 && unread[w] == begun[w]:
			words = tr(l, "not known")
		case unread[w] > 0:
			words += ", " + tr(l, "part not known")
		}
		d.Name += "; " + tr(l, "week of %s", weeks[w].Date) + ": " + words
	}
	return d
}

// dayKey is the legend under the list: the kinds its rows draw, and no
// others.
func dayKey(l string, rows []ruleRow) []boardKey {
	seen := map[string]bool{}
	unread := false
	for _, r := range rows {
		if r.Days == nil {
			continue
		}
		for _, c := range r.Days.Days {
			unread = unread || c.Unread
			for _, st := range c.Stones {
				seen[st.Class] = true
			}
		}
	}
	var out []boardKey
	for _, k := range []struct{ kind, label string }{{"w", "caught something"}, {"b", "caught nothing"}, {"u", "not judged"}} {
		if seen[k.kind] {
			out = append(out, boardKey{"k-" + k.kind, tr(l, k.label)})
		}
	}
	if unread {
		out = append(out, boardKey{"k-h", tr(l, "not known")})
	}
	return out
}

// incidentWeek is the incidents of one week, under its row on the list.
type incidentWeek struct {
	Date      string
	N, Missed int
	Rows      []incidentRow
}

// incidentWeeks are rows, newest first as they are, by the week each started
// in.
func (s *Server) incidentWeeks(rows []incidentRow) []incidentWeek {
	var out []incidentWeek
	for i := range rows {
		rows[i].I = i
		date := s.l.Midnight(ledger.Week(s.l.Day(rows[i].Start))).In(s.cfg.Loc).Format("2006-01-02")
		if n := len(out); n == 0 || out[n-1].Date != date {
			out = append(out, incidentWeek{Date: date})
		}
		w := &out[len(out)-1]
		w.N++
		if rows[i].Status == "missed" {
			w.Missed++
		}
		w.Rows = append(w.Rows, rows[i])
	}
	return out
}

// incidentKey is the legend of the list's timelines: what they draw, and no
// more.
func incidentKey(l string, rows []incidentRow) []boardKey {
	var caught, noisy, held bool
	for _, r := range rows {
		if r.Alert != nil {
			caught = caught || r.Status != "noisy"
			noisy = noisy || r.Status == "noisy"
		}
		held = held || r.Held != nil
	}
	if len(rows) == 0 {
		return nil
	}
	out := []boardKey{{"span", tr(l, "the incident")}}
	if caught {
		out = append(out, boardKey{"run caught", tr(l, "the first alert")})
	}
	if noisy {
		out = append(out, boardKey{"run noisy", tr(l, "the first alert, of noisy rules only")})
	}
	if held {
		out = append(out, boardKey{"ghost", tr(l, "its condition held")})
	}
	return out
}

// daysColumns is how many columns the rules list's table has.
func daysColumns(v *rulesList) int {
	n := 6 // rule, the trend, fired, precision, next, the chevron
	if v.Bulk.May {
		n++
	}
	if v.AllCols {
		n += 5 // caught, nothing, episodes, refired, incidents
		for _, on := range []bool{v.Sum.Unjudged > 0, v.Responding, v.Deploys} {
			if on {
				n++
			}
		}
	}
	return n
}

// ruleLinks are the states the rules list's filters offer over it: all,
// noisy, OK and didn't fire, and another only where it counts some or is
// picked. The rest are in "More filters", as every one is.
func ruleLinks(links []facetLink, picked []string, options []facetOption) []facetLink {
	out := links[:0:0]
	for i, x := range links {
		if i == 0 { // "all"
			out = append(out, x)
			continue
		}
		v := options[i-1].Value
		if v == "noisy" || v == "ok" || v == "silent" || x.Count > 0 || x.Current || slices.Contains(picked, v) {
			out = append(out, x)
		}
	}
	return out
}
