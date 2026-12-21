package serve

import (
	"context"
	"fmt"
	"html/template"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// The board (docs/design/board.md): the last seven days, a row a day and a
// column an hour of the ledger's zone, a pebble for each verdict an hour has
// and a capsule for each incident, under one sentence.

// boardDays is how many days the board shows: today and the six before it.
const boardDays = 7

// The kinds an incident is drawn as, worst first.
const (
	capMissed  = "missed"
	capNoisy   = "noisy"
	capCaught  = "caught"
	capUnknown = "unknown"
)

// capRank is how bad each kind is: the worse of the incidents in an hour
// picks the hour's link, and the missed is drawn over the rest.
var capRank = map[string]int{capMissed: 4, capNoisy: 3, capCaught: 2, capUnknown: 1}

// capOrder is the order capsules are written in, so that what is written
// last is drawn over the rest.
var capOrder = []string{capCaught, capNoisy, capUnknown, capMissed}

// boardCap is an incident's capsule in an hour: its kind, and whether it
// begins or ends here, its outline closed there, or goes on from before the
// seven days (Open).
type boardCap struct {
	Kind              string
	First, Last, Open bool
}

// Class is the capsule's classes.
func (c boardCap) Class() string {
	s := "cap " + c.Kind
	if c.First {
		s += " first"
	}
	if c.Last {
		s += " last"
	}
	return s
}

// boardCell is an hour of a day.
type boardCell struct {
	H int
	// Todo says the hour is still to come, Unknown that no run backtested
	// it and nothing fired in it: not known, not a quiet hour.
	Todo, Unknown bool
	// Href is the link of an hour with something in it, "" for none: the
	// incident that was on, the worse of several, or the hour's firings.
	Href string
	// Name is the hour's accessible name, and Title, Counts and Kinds what
	// its bubble says, which is no more.
	Name, Title, Counts string
	Kinds               []string
	Stones              []string
	Caps                []boardCap
	// Table is what the table under the board says of the hour.
	Firings, White, Nothing, Unjudged, Excused int

	// from and to are the hour's span, as the clocks have it that day.
	from, to time.Time
	best     string
	bestRank int
	bestAt   time.Time
	bestID   string
	kinds    map[string]bool
	count    ledger.QuarterCount
}

// Class is the hour's classes.
func (c boardCell) Class() string {
	s := "cell t" + strconv.Itoa(c.H)
	if c.Todo {
		s += " todo"
	}
	return s
}

// boardDay is a row of the board.
type boardDay struct {
	Today        bool
	Short, Date  string
	Name         string
	Cells        []boardCell
	Sum          int
	index        int
	midnight, to time.Time
}

// boardSky is an hour of the ground: night, day, or the hour it turns.
type boardSky struct {
	H      int
	Kind   string // "night", "dawn", "dusk" or ""
	Icon   string // "moon", "sun" or ""
	Label  string
	Hidden bool
}

// boardKey is an entry of the legend.
type boardKey struct{ Class, Label string }

// boardRow is a line of the table under the board: an hour with something
// in it.
type boardRow struct {
	Day, Hour string
	Href      string
	boardCell
}

// boardCounts are the incidents begun in the seven days.
type boardCounts struct{ Total, Caught, Noisy, Missed, Unknown int }

// boardView is the board and what it says.
type boardView struct {
	Title string
	// Pre, Link and Post are the sentence: Link, with its numbers counted
	// up, is what links to Href ("" for no link, and Link is then empty).
	Pre, Post template.HTML
	Link      template.HTML
	Href      string
	Missed    bool
	Line      template.HTML
	Key       []boardKey
	Hours     []boardSky
	Days      []boardDay
	Rows      []boardRow
	Unknown   bool // some hour is drawn as not known
	// AnyExcused says some hour has firings a quiet window excused.
	AnyExcused bool
	// Totals, as GET /api/v1/report gives them for the same span.
	Firings, White, Nothing, Unjudged int
	Incidents                         int
	// N are the incidents counted, by how they were caught.
	N        boardCounts
	From, To time.Time
}

// mark, and what stands for it until it is a number counted up.
const (
	markOpen  = "\ue000"
	markClose = "\ue001"
)

func numMark(i int) string { return markOpen + strconv.Itoa(i) + markClose }

// spanNums turns each mark in a translation, escaped, into its number's
// span: a number the page counts up where it can.
func spanNums(escaped string, nums ...int) template.HTML {
	for i, n := range nums {
		v := strconv.Itoa(n)
		escaped = strings.ReplaceAll(escaped, numMark(i), `<span class="num" data-n="`+v+`">`+v+`</span>`)
	}
	return template.HTML(escaped)
}

// sayNums is a text said with each of nums in place of a mark, as a
// template.HTML: the text is escaped, its numbers are not.
func sayNums(l, msg string, nums ...int) template.HTML {
	args := make([]any, len(nums))
	for i := range nums {
		args[i] = numMark(i)
	}
	return spanNums(template.HTMLEscapeString(tr(l, msg, args...)), nums...)
}

// board works out the board for the last seven days: of every team's, or of
// the team picked, which is then all it shows.
func (s *Server) board(ctx context.Context, l string, t *tallies, o *owners, team *ledger.Team, incs []ledger.Incident,
	replayedFrom time.Time, tried bool) (*boardView, error) {
	loc := s.cfg.Loc
	now := s.now()
	today := s.l.Day(now)
	v := &boardView{Title: tr(l, "Alerts and incidents, hour by hour")}
	v.From, v.To = s.l.Midnight(today-boardDays+1), now
	d0 := today - boardDays + 1

	// The days, and each day's hours as the clocks had them: a day may
	// have 23 or 25, and an hour of the clock the clocks repeat is one
	// cell that holds both.
	for i := range boardDays {
		day := d0 + int64(i)
		d := boardDay{Today: day == today, index: i, midnight: s.l.Midnight(day), to: s.l.Midnight(day + 1)}
		lt := d.midnight.In(loc)
		d.Short, d.Date = weekdayShort(l, lt.Weekday()), fmt.Sprintf("%d.%d", int(lt.Month()), lt.Day())
		d.Name = weekdayText(l, lt.Weekday()) + " " + d.Date
		d.Cells = make([]boardCell, 24)
		for h := range d.Cells {
			d.Cells[h] = boardCell{H: h, kinds: map[string]bool{}}
		}
		for a := d.midnight; a.Before(d.to); a = a.Add(time.Hour) {
			c := &d.Cells[a.In(loc).Hour()]
			if c.from.IsZero() {
				c.from, c.to = a, a.Add(time.Hour)
			}
			if a.Before(c.from) {
				c.from = a
			}
			if e := a.Add(time.Hour); e.After(c.to) {
				c.to = e
			}
		}
		v.Days = append(v.Days, d)
	}
	cellAt := func(at time.Time) *boardCell {
		i := int(s.l.Day(at) - d0)
		if i < 0 || i >= boardDays {
			return nil
		}
		return &v.Days[i].Cells[at.In(loc).Hour()]
	}

	// The firings, counted by the quarter of an hour in one read.
	opt := t.o
	var in func(string) bool
	if team != nil {
		in = func(rule string) bool { return o.rule[rule] == team.ID }
	}
	counts, err := s.l.FiringsByQuarter(ctx, v.From, v.To, opt, teamKeeps(o, team), in)
	if err != nil {
		return nil, err
	}
	for at, n := range counts {
		c := cellAt(at)
		if c == nil {
			continue
		}
		c.count.White += n.White
		c.count.Black += n.Black
		c.count.Unjudged += n.Unjudged
		c.count.Excused += n.Excused
	}

	// The incidents: one capsule through the hours of each, the worse of
	// those in an hour picking its link. Counted where one started, drawn
	// wherever it was on in the seven days.
	type run struct {
		cells map[[2]int]bool
		open  map[[2]int]bool
	}
	runs := map[string]*run{}
	for _, k := range capOrder {
		runs[k] = &run{cells: map[[2]int]bool{}, open: map[[2]int]bool{}}
	}
	var missed, noisy, caught, unknown, total int
	for _, x := range incs {
		if !x.Counts || (team != nil && !o.ownsIncident(*team, x)) || x.Start.After(now) {
			continue
		}
		end := x.EndOr(opt.UnknownLen)
		if !end.After(x.Start) {
			end = x.Start.Add(time.Second)
		}
		if !end.After(v.From) {
			continue
		}
		kind := capCaught
		switch t.stateAll(x, ledger.Week(s.l.Day(x.Start))) {
		case "missed":
			kind = capMissed
		case "noisy":
			kind = capNoisy
		case "unreplayed":
			kind = capUnknown
		}
		if !x.Start.Before(v.From) {
			total++
			switch kind {
			case capMissed:
				missed++
			case capNoisy:
				noisy++
			case capUnknown:
				unknown++
			default:
				caught++
			}
		}
		first, began := x.Start, true
		if x.Start.Before(v.From) {
			first, began = v.From, false
		}
		lt := first.In(loc)
		for c := lt.Add(-time.Duration(lt.Minute())*time.Minute - time.Duration(lt.Second())*time.Second - time.Duration(lt.Nanosecond())); c.Before(end) && c.Before(now); c = c.Add(time.Hour) {
			i := int(s.l.Day(c) - d0)
			if i < 0 || i >= boardDays {
				continue
			}
			h := c.In(loc).Hour()
			key := [2]int{i, h}
			runs[kind].cells[key] = true
			if !began {
				runs[kind].open[key] = true
				began = true
			}
			cell := &v.Days[i].Cells[h]
			cell.kinds[kind] = true
			// The worse of the incidents picks the link; of two as bad,
			// the one that began first.
			if r := capRank[kind]; r > cell.bestRank || r == cell.bestRank && x.Start.Before(cell.bestAt) {
				cell.bestRank, cell.best, cell.bestAt, cell.bestID = r, kind, x.Start, x.ID
			}
		}
	}

	// Each hour: its pebbles, capsules, link, and words.
	size := func(n int) string {
		switch {
		case n >= 4:
			return " s3"
		case n >= 2:
			return " s2"
		}
		return ""
	}
	for i := range v.Days {
		d := &v.Days[i]
		for h := range d.Cells {
			c := &d.Cells[h]
			c.Todo = c.from.After(now)
			fired := c.count.White + c.count.Black + c.count.Unjudged
			c.Firings, c.White, c.Nothing, c.Unjudged, c.Excused = fired, c.count.White, c.count.Black, c.count.Unjudged, c.count.Excused
			d.Sum += fired
			v.AnyExcused = v.AnyExcused || c.Excused > 0
			v.Firings += fired
			v.White += c.count.White
			v.Nothing += c.count.Black
			v.Unjudged += c.count.Unjudged
			for _, p := range []struct {
				k string
				n int
			}{{"w", c.count.White}, {"b", c.count.Black}, {"u", c.count.Unjudged}} {
				if p.n > 0 {
					c.Stones = append(c.Stones, p.k+size(p.n))
				}
			}
			for _, k := range capOrder {
				r := runs[k]
				key := [2]int{i, h}
				if !r.cells[key] {
					continue
				}
				prev, next := [2]int{i, h - 1}, [2]int{i, h + 1}
				cp := boardCap{Kind: k, First: h == 0 || !r.cells[prev], Last: h == 23 || !r.cells[next], Open: r.open[key]}
				if cp.Open {
					cp.First = false
				}
				c.Caps = append(c.Caps, cp)
			}
			c.Unknown = !c.Todo && fired == 0 && c.Excused == 0 && len(c.kinds) == 0 && c.from.Before(c.to) && !c.to.IsZero() &&
				(replayedFrom.IsZero() && tried || !replayedFrom.IsZero() && !c.to.After(replayedFrom))
			v.Unknown = v.Unknown || c.Unknown
			if c.from.IsZero() {
				// An hour the clocks skipped that day: nothing is in it.
				continue
			}
			if fired == 0 && c.Excused == 0 && len(c.kinds) == 0 {
				continue
			}
			c.words(l, d, s)
			switch {
			case c.bestID != "":
				c.Href = "/incidents/" + url.PathEscape(c.bestID)
			default:
				q := url.Values{"from": {c.from.In(loc).Format(localTime)}, "to": {c.to.In(loc).Format(localTime)}}
				c.Href = "/firings?" + q.Encode()
			}
			v.Rows = append(v.Rows, boardRow{Day: d.Date, Hour: fmt.Sprintf("%02d:00", h), Href: c.Href, boardCell: *c})
		}
	}
	v.Incidents = total

	// The ground: the hours asleep are night, by the team's hours or the
	// settings', taken over today's clock; none set, no night.
	v.Hours = s.boardSky(t, o, team, today)

	// The sentence, and the line under it.
	v.N = boardCounts{Total: total, Caught: caught, Noisy: noisy, Missed: missed, Unknown: unknown}
	v.sentence(l, missed, noisy, caught, unknown, total)
	v.legend(l, missed, noisy, caught, unknown)
	return v, nil
}

// words says what an hour has, in its accessible name and its bubble.
func (c *boardCell) words(l string, d *boardDay, s *Server) {
	lt := c.from.In(s.cfg.Loc)
	c.Title = tr(l, "%[1]s %[2]d:00", weekdayText(l, lt.Weekday()), c.H)
	var parts []string
	if c.Firings > 0 {
		c.Title += " · " + trCount(l, c.Firings, 0, "1 firing", "%d firings", c.Firings)
		if c.White > 0 {
			parts = append(parts, tr(l, "%d caught something", c.White))
		}
		if c.Nothing > 0 {
			parts = append(parts, tr(l, "%d caught nothing", c.Nothing))
		}
		if c.Unjudged > 0 {
			parts = append(parts, tr(l, "%d not judged", c.Unjudged))
		}
	}
	if c.Excused > 0 {
		parts = append(parts, tr(l, "%d excused by a quiet window", c.Excused))
	}
	c.Counts = strings.Join(parts, ", ")
	for _, k := range capOrder {
		if c.kinds[k] {
			c.Kinds = append(c.Kinds, capLabel(l, k))
		}
	}
	c.Name = c.Title + ", " + d.Date + ": " + strings.Join(append(nonEmpty(c.Counts), c.Kinds...), ", ")
}

func nonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}

// capLabel names a kind of capsule, in the legend and the bubbles.
func capLabel(l, kind string) string {
	switch kind {
	case capMissed:
		return tr(l, "Incident missed")
	case capNoisy:
		return tr(l, "Caught only by noisy rules")
	case capUnknown:
		return tr(l, "Incident not known")
	}
	return tr(l, "Incident caught")
}

// sentence says the page's largest words, and a line under them.
func (v *boardView) sentence(l string, missed, noisy, caught, unknown, total int) {
	one := func(n int, singular, many string) template.HTML {
		if n == 1 {
			return template.HTML(template.HTMLEscapeString(tr(l, singular)))
		}
		return sayNums(l, many, n)
	}
	var say template.HTML
	switch {
	case missed > 0:
		say, v.Href, v.Missed = one(missed, "‹1 incident missed›", "‹%s incidents missed›"), "/incidents?state=missed", true
	case noisy > 0:
		say, v.Href = one(noisy, "‹1 incident caught only by noisy rules›", "‹%s incidents caught only by noisy rules›"), "/incidents?state=noisy"
	case total == 0:
		say = template.HTML(template.HTMLEscapeString(tr(l, "No incident in these 7 days")))
	case unknown == total:
		say = template.HTML(template.HTMLEscapeString(tr(l, "No incident of these 7 days was backtested")))
	case unknown > 0:
		say = template.HTML(template.HTMLEscapeString(tr(l, "No incident missed")))
	default:
		say = template.HTML(template.HTMLEscapeString(tr(l, "Every incident caught")))
	}
	// The part that links is between the marks, ‹ and ›: the sentence is
	// one text in each language, its words in that language's order.
	str := string(say)
	if a, rest, ok := strings.Cut(str, "‹"); ok {
		mid, post, _ := strings.Cut(rest, "›")
		v.Pre, v.Link, v.Post = template.HTML(a), template.HTML(mid), template.HTML(post)
	} else {
		v.Pre = template.HTML(str)
	}
	// The line, each part a whole text; what is nought is left out.
	var line []string
	add := func(h template.HTML) { line = append(line, string(h)) }
	if total > 0 {
		c := caught + noisy
		if total == 1 {
			add(sayNums(l, "%s of 1 was caught.", c))
		} else {
			add(sayNums2(l, "%[1]s of %[2]s were caught.", c, total))
		}
		if unknown > 0 {
			add(sayNums(l, "%s not known.", unknown))
		}
	}
	fired := v.Firings
	switch {
	case fired == 0:
		add(template.HTML(template.HTMLEscapeString(tr(l, "No alert fired."))))
	case fired == 1 && v.White == 1:
		add(template.HTML(template.HTMLEscapeString(tr(l, "An alert fired once, and it caught something."))))
	case fired == 1 && v.Nothing == 1:
		add(template.HTML(template.HTMLEscapeString(tr(l, "An alert fired once, and it caught nothing."))))
	case fired == 1:
		add(template.HTML(template.HTMLEscapeString(tr(l, "An alert fired once, and it was not judged."))))
	case v.Unjudged > 0:
		add(sayNums3(l, "Alerts fired %[1]s times: %[2]s caught something, %[3]s not judged.", fired, v.White, v.Unjudged))
	default:
		add(sayNums2(l, "Alerts fired %[1]s times: %[2]s caught something.", fired, v.White))
	}
	v.Line = template.HTML(strings.Join(line, " "))
}

func sayNums2(l, msg string, a, b int) template.HTML {
	return spanNums(template.HTMLEscapeString(tr(l, msg, numMark(0), numMark(1))), a, b)
}

func sayNums3(l, msg string, a, b, c int) template.HTML {
	return spanNums(template.HTMLEscapeString(tr(l, msg, numMark(0), numMark(1), numMark(2))), a, b, c)
}

// legend is the kinds the board has, and no others.
func (v *boardView) legend(l string, missed, noisy, caught, unknown int) {
	v.Key = append(v.Key, boardKey{"k-w", tr(l, "caught something")}, boardKey{"k-b", tr(l, "caught nothing")})
	if v.Unjudged > 0 {
		v.Key = append(v.Key, boardKey{"k-u", tr(l, "not judged")})
	}
	seen := map[string]bool{}
	for _, d := range v.Days {
		for _, c := range d.Cells {
			for _, k := range c.Caps {
				seen[k.Kind] = true
			}
		}
	}
	for _, e := range []struct{ kind, class string }{{capCaught, "k-c"}, {capNoisy, "k-n"}, {capUnknown, "k-x"}, {capMissed, "k-m"}} {
		if seen[e.kind] {
			v.Key = append(v.Key, boardKey{e.class, capLabel(l, e.kind)})
		}
	}
}

// boardSky is the ground: for each hour of the clock, night or day, the
// hour night turns to day in and back, and where a moon and a sun stand.
func (s *Server) boardSky(t *tallies, o *owners, team *ledger.Team, today int64) []boardSky {
	var h *verdict.Hours
	sc := o.schedules(t.o.Hours)
	if team != nil {
		h = sc.forTeam(team)
	} else {
		h = sc.server
	}
	night := make([]bool, 24)
	if h != nil && h.Sleeps() {
		y, m, d := s.l.Midnight(today).In(s.cfg.Loc).Date()
		for i := range night {
			// An hour is night when its middle is asleep, taken on today.
			night[i] = h.Of(time.Date(y, m, d, i, 30, 0, 0, s.cfg.Loc)) == verdict.Asleep
		}
	}
	out := make([]boardSky, 24)
	anyNight := slices.Contains(night, true) && slices.Contains(night, false)
	for i := range out {
		out[i] = boardSky{H: i}
		prev, next := night[(i+23)%24], night[(i+1)%24]
		if night[i] {
			out[i].Kind = "night"
			switch {
			case !prev:
				out[i].Kind, out[i].Icon = "dusk", "moon"
			case !next:
				out[i].Kind = "dawn"
			}
		} else if prev && anyNight {
			out[i].Icon = "sun"
		}
	}
	for i := range out {
		if out[i].Icon == "" && i%3 == 0 && out[(i+1)%24].Icon == "" && out[(i+23)%24].Icon == "" {
			out[i].Label = strconv.Itoa(i)
		}
	}
	return out
}
