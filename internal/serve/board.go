package serve

import (
	"cmp"
	"context"
	"fmt"
	"html/template"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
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
	if c.First || c.Open {
		s += " crossed" // where the missed's ✕ is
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
	// Unread says no run backtested it, whatever is in it.
	Todo, Unknown, Unread bool
	// Href is the link of an hour with something in it, "" for none: the
	// incident that was on, the worse of several, or the hour's firings.
	Href string
	// Name is the hour's accessible name, and Title, Counts and Kinds what
	// its bubble says, which is no more.
	Name, Title, Counts string
	Kinds               []string
	Stones              []string
	Caps                []boardCap
	// ID is its pop-up's, which says the rules that fired, the most firings
	// first, RulesMore of them left out, and the incidents that were on,
	// each a link; FiringsHref is the hour's firings, "" for none.
	ID          string
	Rules       []boardRule
	RulesMore   int
	On          []boardOn
	OnMore      int
	FiringsHref string
	// Reads are the numbers of the patterns that have firings in the hour,
	// and Pin the number of the one whose first hour it is (0 for none).
	Reads []int
	Pin   int
	// Table is what the table under the board says of the hour.
	Firings, White, Nothing, Unjudged, Excused int

	// from and to are the hour's span, as the clocks have it that day.
	from, to time.Time
	best     string
	bestRank int
	bestAt   time.Time
	bestID   string
	kinds    map[string]int // how many incidents of each kind
	count    ledger.QuarterCount
}

// Class is the hour's classes.
func (c boardCell) Class() string {
	s := "cell t" + strconv.Itoa(c.H)
	if c.Todo {
		s += " todo"
	}
	for _, k := range c.Reads {
		s += " in-r" + strconv.Itoa(k)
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

// boardRule is a rule that fired in an hour, and how many times.
type boardRule struct {
	Name string
	N    int
}

// boardOn is an incident that was on in an hour.
type boardOn struct{ ID, Title, Kind, Word string }

// The most rules, and the most incidents, an hour's pop-up names.
const (
	hourRules = 5
	hourOn    = 3
)

// boardCounts are the incidents on in the seven days.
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
	// Said says the page's heading counts the same incidents missed, and
	// names them: the sentence isn't said again over the board.
	Said    bool
	Line    template.HTML
	Key     []boardKey
	Hours   []boardSky
	Days    []boardDay
	Rows    []boardRow
	Unknown bool // some hour is drawn as not known
	// Behind says the server's last run ended long enough ago that some of
	// the hours since are not read yet: what happened in them isn't known.
	Behind bool
	// Excused are the firings a quiet window excused, which no other count
	// has, and which the table then has a column for.
	Excused int
	// Totals, as GET /api/v1/report gives them for the same span.
	Firings, White, Nothing, Unjudged int
	Incidents                         int
	// N are the incidents counted, by how they were caught.
	N boardCounts
	// MissedAt are when the missed ones of them began.
	MissedAt []time.Time `json:"-"`
	// missed are those missed, as they are.
	missed   []ledger.Incident
	From, To time.Time
	// Reads are the first patterns the firings make, ReadsRest the rest,
	// ReadsLead says how many firings they hold (Explained), and
	// ReadsMore labels the disclosure of the rest.
	Reads, ReadsRest []boardPattern
	ReadsLead        string
	ReadsMore        string
	Explained        int

	only map[string]string // by kind of incident, the id of one: the one, where there is one
}

// mark, and what stands for it until it is a number in its own span.
const (
	markOpen  = "\ue000"
	markClose = "\ue001"
)

func numMark(i int) string { return markOpen + strconv.Itoa(i) + markClose }

// spanNums turns each mark in a translation, escaped, into its number's
// span, which the stylesheet makes stand out.
func spanNums(escaped string, nums ...int) template.HTML {
	for i, n := range nums {
		v := strconv.Itoa(n)
		escaped = strings.ReplaceAll(escaped, numMark(i), `<span class="num">`+v+`</span>`)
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

// boardFrom is where the board begins: the midnight six days before today's.
func (s *Server) boardFrom() time.Time { return s.l.Midnight(s.l.Day(s.now()) - boardDays + 1) }

// onBoard says whether an incident was on at any time from the board's
// first hour to now, and so is drawn, and counted.
func onBoard(x ledger.Incident, from, now time.Time, o verdict.Options) bool {
	return !x.Start.After(now) && boardEnd(x, o).After(from)
}

// boardEnd is when an incident ended as the board draws it: one with no end
// lasts as the verdict takes it, and none is without a moment.
func boardEnd(x ledger.Incident, o verdict.Options) time.Time {
	if end := x.EndOr(o.UnknownLen); end.After(x.Start) {
		return end
	}
	return x.Start.Add(time.Second)
}

// quarterCache keeps firings by the quarter of an hour, as read at a
// generation of the ledger, of the two spans the overview draws, the board's
// and the week's: every reader's page is judged from them, until the ledger
// says firings changed.
type quarterCache struct {
	sync.Mutex
	// kept are the spans read, the latest used last; quarterSpans at most.
	kept []quarterRows
}

const quarterSpans = 2

type quarterRows struct {
	from, to time.Time
	gen      int64
	rows     []ledger.QuarterFirings
}

// quarters are the firings of the board that begins at from, by the quarter
// of an hour, to the end of today: what is still to come is left out where
// they are judged.
func (s *Server) quarters(ctx context.Context, from time.Time) ([]ledger.QuarterFirings, error) {
	return s.quartersOf(ctx, from, s.l.Midnight(s.l.Day(s.now())+1))
}

// quartersOf are the firings of [from, to) by the quarter of an hour.
func (s *Server) quartersOf(ctx context.Context, from, to time.Time) ([]ledger.QuarterFirings, error) {
	s.boardRows.Lock()
	defer s.boardRows.Unlock()
	c := &s.boardRows
	i := slices.IndexFunc(c.kept, func(k quarterRows) bool { return k.from.Equal(from) && k.to.Equal(to) })
	if i >= 0 && c.kept[i].gen >= s.l.ChangedAny() {
		k := c.kept[i]
		c.kept = append(slices.Delete(c.kept, i, i+1), k)
		return k.rows, nil
	}
	gen := s.l.Gen()
	rows, err := s.l.ReadQuarters(ctx, from, to)
	if err != nil {
		return nil, err
	}
	if i >= 0 {
		c.kept = slices.Delete(c.kept, i, i+1)
	}
	c.kept = append(c.kept, quarterRows{from, to, gen, rows})
	if len(c.kept) > quarterSpans {
		c.kept = slices.Delete(c.kept, 0, 1)
	}
	return rows, nil
}

// board works out the board for the last seven days: of every team's, or of
// the team picked, which is then all it shows. read is how far the last run
// read when the server is behind, zero when it isn't: an empty hour past it
// is not known, as one before the first backtest is.
func (s *Server) board(ctx context.Context, l string, t *tallies, o *owners, team *ledger.Team, incs []ledger.Incident,
	replayedFrom, read time.Time, tried bool) (*boardView, error) {
	loc := s.cfg.Loc
	now := s.now()
	today := s.l.Day(now)
	v := &boardView{Title: tr(l, "Alerts and incidents, hour by hour")}
	v.From, v.To, v.Behind = s.boardFrom(), now, !read.IsZero()
	d0 := today - boardDays + 1

	// The days, and each day's hours as the clocks had them: a day may
	// have 23 or 25, and an hour of the clock the clocks repeat is one
	// cell that holds both. Gone through by the quarter, as the clocks of
	// some places change by half an hour, or at a quarter to.
	for i := range boardDays {
		day := d0 + int64(i)
		d := boardDay{Today: day == today, index: i, midnight: s.l.Midnight(day), to: s.l.Midnight(day + 1)}
		lt := d.midnight.In(loc)
		d.Short, d.Date = weekdayShort(l, lt.Weekday()), fmt.Sprintf("%d.%d", int(lt.Month()), lt.Day())
		d.Name = weekdayText(l, lt.Weekday()) + " " + d.Date
		d.Cells = make([]boardCell, 24)
		for h := range d.Cells {
			d.Cells[h] = boardCell{H: h, kinds: map[string]int{}}
		}
		for a := d.midnight; a.Before(d.to); a = a.Add(ledger.Quarter) {
			c := &d.Cells[a.In(loc).Hour()]
			if c.from.IsZero() {
				c.from = a
			}
			c.to = a.Add(ledger.Quarter)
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

	// The firings, by the quarter of an hour, in one read kept until they
	// change, and judged for this reader's team.
	opt := t.o
	var in func(string) bool
	if team != nil {
		in = func(rule string) bool { return o.rule[rule] == team.ID }
	}
	rows, err := s.quarters(ctx, v.From)
	if err != nil {
		return nil, err
	}
	counts, err := s.l.JudgeQuarters(ctx, rows, v.From, v.To, opt, teamKeeps(o, team), in)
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
	// those in an hour picking its link. What is drawn is what is counted:
	// each on in the seven days, one begun before them too, so that the
	// sentence never says less than the board shows.
	type run struct {
		cells map[[2]int]bool
		open  map[[2]int]bool
	}
	runs := map[string]*run{}
	for _, k := range capOrder {
		runs[k] = &run{cells: map[[2]int]bool{}, open: map[[2]int]bool{}}
	}
	var missed, noisy, caught, unknown, total int
	// Those on in the seven days, every team's: what a pattern of the
	// firings was during (boardReads), whoever owns it.
	var near []ledger.Incident
	only := map[string]string{} // by kind, the last one's id: the one, where there is one
	for _, x := range incs {
		if x.Counts && onBoard(x, v.From, now, opt) {
			near = append(near, x)
		}
		if !x.Counts || (team != nil && !o.ownsIncident(*team, x)) || !onBoard(x, v.From, now, opt) {
			continue
		}
		end := boardEnd(x, opt)
		kind := capCaught
		switch t.stateAll(x, ledger.Week(s.l.Day(x.Start))) {
		case "missed":
			kind = capMissed
		case "noisy":
			kind = capNoisy
		case "unreplayed":
			kind = capUnknown
		}
		total++
		only[kind] = x.ID
		switch kind {
		case capMissed:
			missed++
			v.MissedAt = append(v.MissedAt, x.Start)
			v.missed = append(v.missed, x)
		case capNoisy:
			noisy++
		case capUnknown:
			unknown++
		default:
			caught++
		}
		first, began := x.Start, true
		if x.Start.Before(v.From) {
			first, began = v.From, false
		}
		at := [2]int{-1, -1}
		for c := first.Truncate(ledger.Quarter); c.Before(end) && (c.Before(now) || at[0] < 0); c = c.Add(ledger.Quarter) {
			i := int(s.l.Day(c) - d0)
			if i < 0 || i >= boardDays {
				continue
			}
			h := c.In(loc).Hour()
			key := [2]int{i, h}
			if key == at {
				continue // the same hour's next quarter
			}
			at = key
			runs[kind].cells[key] = true
			if !began {
				runs[kind].open[key] = true
				began = true
			}
			cell := &v.Days[i].Cells[h]
			if slices.ContainsFunc(cell.On, func(o boardOn) bool { return o.ID == x.ID }) {
				continue // the hour again, where the clocks go back at a quarter to it
			}
			cell.kinds[kind]++
			cell.On = append(cell.On, boardOn{ID: x.ID, Title: shownTitle(l, x.Title), Kind: kind, Word: capLabel(l, kind)})
			// The worse of the incidents picks the link; of two as bad,
			// the one that began first.
			if r := capRank[kind]; r > cell.bestRank || r == cell.bestRank && x.Start.Before(cell.bestAt) {
				cell.bestRank, cell.best, cell.bestAt, cell.bestID = r, kind, x.Start, x.ID
			}
		}
	}

	// An hour the clocks skip is no gap in what went on through it.
	for i, d := range v.Days {
		for h := 1; h < 23; h++ {
			if d.Cells[h].from.IsZero() {
				for _, r := range runs {
					if r.cells[[2]int{i, h - 1}] && r.cells[[2]int{i, h + 1}] {
						r.cells[[2]int{i, h}] = true
					}
				}
			}
		}
	}

	if err := s.hourRulesOf(ctx, v, rows, in, cellAt); err != nil {
		return nil, err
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
			v.Excused += c.Excused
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
			if fired == 0 && c.Excused > 0 {
				// Nothing but firings a quiet window excused: a pebble's
				// outline, so that the hour's link is something to see.
				c.Stones = append(c.Stones, "e"+size(c.Excused))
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
			c.Unread = !c.Todo && !c.from.IsZero() &&
				(replayedFrom.IsZero() && tried || !replayedFrom.IsZero() && !c.to.After(replayedFrom) || v.Behind && c.to.After(read))
			c.Unknown = c.Unread && fired == 0 && c.Excused == 0 && len(c.kinds) == 0
			v.Unknown = v.Unknown || c.Unknown
			if c.from.IsZero() {
				// An hour the clocks skipped that day: nothing is in it.
				continue
			}
			if fired == 0 && c.Excused == 0 && len(c.kinds) == 0 {
				continue
			}
			c.words(l, d, s)
			c.ID = fmt.Sprintf("hour-%d-%d", i, h)
			if fired+c.Excused > 0 {
				q := url.Values{"from": {askTime(c.from, loc)}, "to": {askTime(c.to, loc)}}
				c.FiringsHref = "/firings?" + q.Encode()
			}
			c.Href = c.FiringsHref
			if c.bestID != "" {
				c.Href = "/incidents/" + url.PathEscape(c.bestID)
			}
			slices.SortStableFunc(c.On, func(a, b boardOn) int { return capRank[b.Kind] - capRank[a.Kind] })
			if n := len(c.On); n > hourOn {
				c.On, c.OnMore = c.On[:hourOn], n-hourOn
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
	v.only = only
	v.sentence(l, missed, noisy, caught, unknown, total)
	v.legend(l, missed, noisy, caught, unknown)
	if err := s.boardReads(ctx, l, v, rows, in, near, t); err != nil {
		return nil, err
	}
	return v, nil
}

// hourRulesOf counts each hour's firings by rule, for its pop-up: those a
// quiet window excused too, as the hour's firings list them.
func (s *Server) hourRulesOf(ctx context.Context, v *boardView, rows []ledger.QuarterFirings, in func(string) bool, cellAt func(time.Time) *boardCell) error {
	table, err := s.l.RuleTable(ctx)
	if err != nil {
		return err
	}
	by := map[*boardCell]map[string]int{}
	for _, r := range rows {
		name := table[r.Rule].Name
		if r.At.Before(v.From) || !r.At.Before(v.To) || in != nil && !in(name) {
			continue
		}
		c := cellAt(r.At)
		if c == nil {
			continue
		}
		if by[c] == nil {
			by[c] = map[string]int{}
		}
		by[c][name] += r.N
	}
	for c, rules := range by {
		for name, n := range rules {
			c.Rules = append(c.Rules, boardRule{Name: name, N: n})
		}
		slices.SortFunc(c.Rules, func(a, b boardRule) int { return cmp.Or(b.N-a.N, strings.Compare(a.Name, b.Name)) })
		if n := len(c.Rules); n > hourRules {
			c.Rules, c.RulesMore = c.Rules[:hourRules], n-hourRules
		}
	}
	return nil
}

// words says what an hour has, in its accessible name and its bubble.
func (c *boardCell) words(l string, d *boardDay, s *Server) {
	lt := c.from.In(s.cfg.Loc)
	c.Title = tr(l, "%[1]s %[2]d:00", weekdayText(l, lt.Weekday()), c.H)
	var parts []string
	if c.Firings > 0 {
		c.Title += " · " + trCount(l, c.Firings, 0, "1 firing", "%d firings", c.Firings)
		if c.White > 0 {
			parts = append(parts, trCount(l, c.White, 0, "1 caught something", "%d caught something", c.White))
		}
		if c.Nothing > 0 {
			parts = append(parts, trCount(l, c.Nothing, 0, "1 caught nothing", "%d caught nothing", c.Nothing))
		}
		if c.Unjudged > 0 {
			parts = append(parts, tr(l, "%d not judged", c.Unjudged))
		}
	}
	if c.Excused > 0 {
		parts = append(parts, trCount(l, c.Excused, 0, "1 excused by a quiet window", "%d excused by a quiet window", c.Excused))
	}
	c.Counts = strings.Join(parts, ", ")
	for _, k := range capOrder {
		switch n := c.kinds[k]; {
		case n == 1:
			c.Kinds = append(c.Kinds, capLabel(l, k))
		case n > 1:
			c.Kinds = append(c.Kinds, capLabels(l, k, n))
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

// capLabels says how many incidents of a kind were on in an hour: drawn as
// one capsule, they are counted in words.
func capLabels(l, kind string, n int) string {
	switch kind {
	case capMissed:
		return tr(l, "%d incidents missed", n)
	case capNoisy:
		return tr(l, "%d incidents caught only by noisy rules", n)
	case capUnknown:
		return tr(l, "%d incidents not known", n)
	}
	return tr(l, "%d incidents caught", n)
}

// sentence says the page's largest words, and a line under them.
func (v *boardView) sentence(l string, missed, noisy, caught, unknown, total int) {
	one := func(n int, singular, many string) template.HTML {
		if n == 1 {
			return template.HTML(template.HTMLEscapeString(tr(l, singular)))
		}
		return sayNums(l, many, n)
	}
	// One is its own page; more are the list of them, over the same days.
	list := func(n int, kind string) string {
		if n == 1 {
			return "/incidents/" + url.PathEscape(v.only[kind])
		}
		return "/incidents?days=" + strconv.Itoa(boardDays) + "&state=" + kind
	}
	var say template.HTML
	switch {
	case missed > 0:
		v.Href, v.Missed = list(missed, capMissed), true
		say = one(missed, "‹1 incident missed›", "‹%s incidents missed›")
	case noisy > 0:
		v.Href = list(noisy, capNoisy)
		say = one(noisy, "‹1 incident caught only by noisy rules›", "‹%s incidents caught only by noisy rules›")
	case total == 0 && v.Behind:
		say = template.HTML(template.HTMLEscapeString(tr(l, "No incident in the hours read so far")))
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
		add(sayNums(l, "%[1]s of %[2]s caught.", caught+noisy, total))
		if unknown > 0 {
			add(sayNums(l, "%s not known.", unknown))
		}
	}
	fired := v.Firings
	switch {
	case fired == 0 && v.Excused > 0:
		add(template.HTML(template.HTMLEscapeString(tr(l, "No alert fired outside quiet windows."))))
	case fired == 0 && v.Unknown:
		add(template.HTML(template.HTMLEscapeString(tr(l, "No alert fired in the hours backtested."))))
	case fired == 0:
		add(template.HTML(template.HTMLEscapeString(tr(l, "No alert fired."))))
	case fired == 1 && v.White == 1:
		add(template.HTML(template.HTMLEscapeString(tr(l, "An alert fired once, and it caught something."))))
	case fired == 1 && v.Nothing == 1:
		add(template.HTML(template.HTMLEscapeString(tr(l, "An alert fired once, and it caught nothing."))))
	case fired == 1:
		add(template.HTML(template.HTMLEscapeString(tr(l, "An alert fired once, and it was not judged."))))
	case v.Unjudged > 0:
		add(sayNums(l, "Alerts fired %[1]s times: %[2]s caught something, %[3]s not judged.", fired, v.White, v.Unjudged))
	default:
		add(sayNums(l, "Alerts fired %[1]s times: %[2]s caught something.", fired, v.White))
	}
	v.Line = template.HTML(strings.Join(line, " "))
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
			seen["excused"] = seen["excused"] || c.Firings == 0 && c.Excused > 0
			for _, k := range c.Caps {
				seen[k.Kind] = true
			}
		}
	}
	if seen["excused"] {
		v.Key = append(v.Key, boardKey{"k-e", tr(l, "excused by a quiet window")})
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
