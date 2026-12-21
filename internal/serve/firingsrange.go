package serve

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/verdict"
)

// A range of time on the firings page (docs/design/ui.md, "Alert history"):
// the page shows one day, or, asked with range= or from= and to=, a stretch
// of time: the last 24 hours, last night (the hours people slept that ended
// most recently, the team's when one is picked), since the last digest's
// week ended, or the two times asked for. A page asked for a day (day=) is
// as it always was.

// The presets of a range, as range= names them.
const (
	rangeDay    = "24h"
	rangeNight  = "night"
	rangeDigest = "digest"
)

// maxRange is the longest stretch the page shows, hour by hour.
const maxRange = 14 * 24 * time.Hour

// localTime is the format a time is asked for in: a datetime-local input's.
const localTime = "2006-01-02T15:04"

// askTime is t as a link asks for it: the clock's time, and with its offset
// where that alone is read as another time, in an hour the clocks repeat.
func askTime(t time.Time, loc *time.Location) string {
	lt := t.In(loc)
	v := lt.Format(localTime)
	if back, err := time.ParseInLocation(localTime, v, loc); err != nil || back.Unix() != t.Truncate(time.Minute).Unix() {
		return lt.Format(localTime + "Z07:00")
	}
	return v
}

// rangeOf reads the range a query asks for: ok is false for none (a day is
// shown); err for one that can't be read. Presets are worked out as of now.
func (s *Server) rangeOf(q url.Values, o verdict.Options, team *ledger.Team, digest time.Time) (a firingsAsk, ok bool, err error) {
	now := s.now()
	switch p := q.Get("range"); p {
	case "":
	case rangeDay:
		return firingsAsk{rng: p, ranged: true, from: now.Add(-24 * time.Hour), to: now}, true, nil
	case rangeNight:
		from, to, found := lastNight(s.hoursOf(o, team), now)
		if !found {
			return a, false, bad("range night: no hours of sleep are set to take it by: pick from and to")
		}
		return firingsAsk{rng: p, ranged: true, from: from, to: to}, true, nil
	case rangeDigest:
		if digest.IsZero() || !digest.Before(now) {
			return a, false, bad("range digest: no weekly digest has been sent yet")
		}
		return firingsAsk{rng: p, ranged: true, from: digest, to: now}, true, nil
	default:
		return a, false, bad("range %q: want 24h, night or digest, or from and to", p)
	}
	fv, tv := q.Get("from"), q.Get("to")
	if fv == "" && tv == "" {
		return a, false, nil
	}
	parse := func(name, v string) (time.Time, error) {
		t, err := time.ParseInLocation(localTime, v, s.cfg.Loc)
		if err != nil {
			t, err = time.Parse(localTime+"Z07:00", v) // as askTime has one the clocks repeat
		}
		if err != nil {
			return t, bad("%s %q: want a date and time like 2026-11-02T23:00", name, v)
		}
		return t, nil
	}
	a.ranged, a.to = true, now
	if tv != "" {
		if a.to, err = parse("to", tv); err != nil {
			return a, false, err
		}
	}
	a.from = a.to.Add(-24 * time.Hour)
	if fv != "" {
		if a.from, err = parse("from", fv); err != nil {
			return a, false, err
		}
		if tv == "" {
			a.to = a.from.Add(24 * time.Hour)
		}
	}
	if !a.from.Before(a.to) {
		return a, false, bad("from %s is not before to %s", a.from.In(s.cfg.Loc).Format(localTime), a.to.In(s.cfg.Loc).Format(localTime))
	}
	if a.to.Sub(a.from) > maxRange {
		return a, false, bad("a range is 14 days at most")
	}
	return a, true, nil
}

// hoursOf are the hours a reader's firings are counted by: the team's
// when one is picked, else the server's.
func (s *Server) hoursOf(o verdict.Options, team *ledger.Team) *verdict.Hours {
	if team != nil {
		if h, err := team.Hours(o.Hours); err == nil && h != nil {
			return h
		}
	}
	return o.Hours
}

// lastNight is the hours people were asleep that ended most recently, as
// of now: those in progress run up to now. found is false where nobody
// sleeps by the hours.
func lastNight(h *verdict.Hours, now time.Time) (from, to time.Time, found bool) {
	if h == nil || !h.Sleeps() {
		return
	}
	spans := h.Spans(now.Add(-8*24*time.Hour), now)
	for i := len(spans) - 1; i >= 0; i-- {
		if spans[i].Of != verdict.Asleep {
			continue
		}
		to, from = spans[i].To, spans[i].From
		// Spans are cut at midnights: join those that meet.
		for j := i - 1; j >= 0 && spans[j].Of == verdict.Asleep && spans[j].To.Equal(from); j-- {
			from = spans[j].From
		}
		return from, to, true
	}
	return
}

// rangeStrip is a stretch of time's firings an hour at a time: each cell an
// hour, counted from the first whole one by the hours that have passed, so
// that the two 01:00 hours of a night the clocks go back are two cells.
// The strip is exactly as wide as its hours; its labels sit at its ends and
// middle (docs/design/ui.md, "Alert history"). Hours that were over before
// began, when the ledger began to hold firings, are not known, as a day's
// are.
func (s *Server) rangeStrip(from, to time.Time, starts []startCount, capped bool, began time.Time) dayStrip {
	loc := s.cfg.Loc
	first := from.In(loc)
	first = first.Add(-time.Duration(first.Minute())*time.Minute - time.Duration(first.Second())*time.Second - time.Duration(first.Nanosecond()))
	st := dayStrip{Left: hourLeft, Capped: capped}
	label := map[string]int{}
	for t := first; t.Before(to); t = t.Add(time.Hour) {
		i := len(st.Hours)
		l := t.In(loc).Format("01-02 15:00")
		label[l]++
		c := hourCell{Hour: l, X: hourLeft + i*hourStep, Clock: 1}
		if t.After(s.now()) {
			c.toCome = 1
		}
		if !began.IsZero() && !t.Add(time.Hour).After(began) {
			c.over = 1
		}
		st.Hours = append(st.Hours, c)
	}
	// Two hours of one name (the clocks went back) say which by the zone.
	for i := range st.Hours {
		if t := first.Add(time.Duration(i) * time.Hour); label[st.Hours[i].Hour] > 1 {
			st.Hours[i].Hour += " " + t.In(loc).Format("MST")
		}
	}
	st.Width = len(st.Hours) * hourStep
	for _, x := range starts {
		if x.Start.Before(first) {
			continue
		}
		i := int(x.Start.Sub(first) / time.Hour)
		if i >= len(st.Hours) {
			continue
		}
		c := &st.Hours[i]
		c.Firings += x.Firings
		c.White += x.White
		c.Excused += x.Excused
		c.Unjudged += x.Unjudged
		st.Excused = st.Excused || x.Excused > 0
		st.Unjudged = st.Unjudged || x.Unjudged > 0
	}
	st.shape()
	if n := len(st.Hours); n > 0 {
		st.StartLabel = st.Hours[0].Hour
		if n > 1 {
			st.EndLabel = st.Hours[n-1].Hour
		}
		if n > 2 {
			st.MidLabel = st.Hours[n/2].Hour
		}
	}
	return st
}

// rangeText is a range as a person reads it: its two ends, with their days.
func (s *Server) rangeText(a firingsAsk) string {
	f := "2006-01-02 15:04"
	return fmt.Sprintf("%s – %s", a.from.In(s.cfg.Loc).Format(f), a.to.In(s.cfg.Loc).Format(f))
}

// digestLinks is the line of a digest that holds the pages it is of, under
// --external-url: the rules of its week, the alert history of its week, and
// the overview. "" without an external URL.
func (s *Server) digestLinks(l string, from, to time.Time, team *ledger.Team) string {
	if s.cfg.ExternalURL == "" {
		return ""
	}
	base := strings.TrimRight(s.cfg.ExternalURL, "/")
	loc := s.cfg.Loc
	day := from.In(loc).Format("2006-01-02")
	withTeam := func(q url.Values) string {
		if team != nil {
			q.Set("team", team.Name)
		}
		if len(q) == 0 {
			return ""
		}
		return "?" + q.Encode()
	}
	rulesURL := base + "/rules" + withTeam(url.Values{"week": {day}})
	firingsURL := base + "/firings" + withTeam(url.Values{"from": {askTime(from, loc)}, "to": {askTime(to, loc)}})
	overviewURL := base + "/" + withTeam(url.Values{})
	return tr(l, "Links: the rules of the week %s, the alert history of the week %s, the overview %s.", rulesURL, firingsURL, overviewURL)
}
