package serve

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"lapilli.dev/internal/ledger"
)

// The administration pages say when a report is sent and when a quiet
// window is quiet in words ("Tuesdays at 10:00, the week before"), the
// syntax small beside them. The words are worked out here, in the reader's
// language, from the same text the ledger keeps.

var weekdayNames = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

func weekdayOfName(s string) (time.Weekday, bool) {
	for i, n := range weekdayNames {
		if s == n {
			return time.Weekday(i), true
		}
	}
	return 0, false
}

// weekdayText is a weekday as a name, "Saturday"; weekdayEvery, as the
// day a thing repeats on, "Saturdays"; weekdayShort, "Sat".
func weekdayText(lang string, d time.Weekday) string { return trIn(lang, "weekday", d.String()) }
func weekdayEvery(lang string, d time.Weekday) string {
	return trIn(lang, "weekday plural", d.String()+"s")
}
func weekdayShort(lang string, d time.Weekday) string {
	return trIn(lang, "weekday short", d.String()[:3])
}

// reportWords is when a report is sent and over what, in words: from the
// schedule as kept ("weekly tue@10:00") and the span a cron expression
// gives ("7d").
func reportWords(lang, sched, span string) string {
	low := strings.ToLower(strings.TrimSpace(sched))
	var when, over string
	clock := func(v string) string {
		_, at, _ := strings.Cut(v, "@")
		return at
	}
	switch {
	case strings.HasPrefix(low, "daily@"):
		when, over = tr(lang, "Every day at %s", clock(low)), tr(lang, "the day before")
	case strings.HasPrefix(low, "weekly "):
		day, _, _ := strings.Cut(strings.TrimSpace(strings.TrimPrefix(low, "weekly ")), "@")
		d, ok := weekdayOfName(day)
		if !ok {
			return sched
		}
		when, over = tr(lang, "%s at %s", weekdayEvery(lang, d), clock(low)), tr(lang, "the week before")
	case strings.HasPrefix(low, "monthly "):
		rest := strings.TrimSpace(strings.TrimPrefix(low, "monthly "))
		day, at, _ := strings.Cut(rest, "@")
		switch f := strings.Fields(day); {
		case len(f) == 2:
			d, ok := weekdayOfName(f[1])
			if !ok {
				return sched
			}
			when = tr(lang, "On the %s %s of each month at %s", trIn(lang, "ordinal", f[0]), weekdayText(lang, d), at)
		case day == "last":
			when = tr(lang, "On the last day of each month at %s", at)
		default:
			when = tr(lang, "On day %s of each month at %s", day, at)
		}
		over = tr(lang, "the month before")
	default:
		when, over = cronWords(lang, low), spanWords(lang, span)
	}
	return tr(lang, "%s, %s", when, over)
}

// cronWords is a cron expression, when it is a time of day every day, on
// weekdays or on one weekday; else, that it is one.
func cronWords(lang, expr string) string {
	f := strings.Fields(expr)
	if len(f) == 5 && f[2] == "*" && f[3] == "*" {
		m, e1 := strconv.Atoi(f[0])
		h, e2 := strconv.Atoi(f[1])
		if e1 == nil && e2 == nil && m >= 0 && m < 60 && h >= 0 && h < 24 {
			at := fmt.Sprintf("%02d:%02d", h, m)
			if f[4] == "*" {
				return tr(lang, "Every day at %s", at)
			}
			if f[4] == "1-5" {
				return tr(lang, "Weekdays at %s", at)
			}
			if n, err := strconv.Atoi(f[4]); err == nil && n >= 0 && n <= 7 {
				return tr(lang, "%s at %s", weekdayEvery(lang, time.Weekday(n%7)), at)
			}
		}
	}
	return tr(lang, "On its cron schedule")
}

// spanWords is the span a cron expression's report covers.
func spanWords(lang, span string) string {
	if span == "" {
		return tr(lang, "the time since the one before")
	}
	if len(span) > 1 {
		if n, err := strconv.Atoi(span[:len(span)-1]); err == nil && n > 0 {
			switch span[len(span)-1] {
			case 'd':
				if n == 1 {
					return tr(lang, "the day before")
				}
				return tr(lang, "the %d days before", n)
			case 'h':
				if n == 1 {
					return tr(lang, "the hour before")
				}
				return tr(lang, "the %d hours before", n)
			case 'm':
				return tr(lang, "the %d minutes before", n)
			}
		}
	}
	return tr(lang, "the %s before", span)
}

// reportSectionNames are what a report's sections are called.
var reportSectionNames = map[string]string{
	"look": "What to look at", "summary": "Summary", "goals": "Goals met", "noise": "Noisiest rules", "missed": "Missed incidents",
	"woken": "Firings while asleep, caught nothing", "refired": "Refired alerts", "deploys": "Rules around deploys",
	"marked": "Marked windows", "notifications": "Notifications sent", "replay": "Backtest against what fired",
	"sources": "Incident sources", "tasks": "Tasks", "content": "What notifications said",
	"suggestions": "Suggested changes", "firings": "Every firing",
}

// reportSectionHints say what each section of a report holds, in a line.
var reportSectionHints = map[string]string{
	"look":          "What to look at first: the overview's list, the incidents no alert caught, the windows to decide and the tasks.",
	"summary":       "The week's headline numbers: firings, incidents caught and missed.",
	"goals":         "Each goal, met or not, for the span.",
	"noise":         "The rules that fired most and caught least.",
	"missed":        "Incidents no alert caught.",
	"woken":         "Firings that caught nothing while a team slept.",
	"refired":       "Alerts that resolved and fired again soon after.",
	"deploys":       "Rules that fired around deploys.",
	"marked":        "Firings and incidents in marked windows.",
	"notifications": "Notifications the alert manager sent, and to whom.",
	"replay":        "The backtest set beside what really fired.",
	"sources":       "Whether each incident source is alive.",
	"tasks":         "Tasks opened, done and overdue.",
	"content":       "What notifications said, and the ones that said nothing useful.",
	"suggestions":   "Changes Lapilli suggests to the rules.",
	"firings":       "Every firing in the span, one line each.",
}

// reportState is a report's state as a pill says it: kind and text.
func reportState(l reportLine) (kind, text, why string) {
	switch {
	case l.Stopped == "team removed":
		return "warn", "Not sent", "Its team was removed"
	case l.Stopped == "off":
		return "unknown", "Off", ""
	case len(l.Unknown) > 0:
		return "warn", "Not sent", "A destination is gone"
	case len(l.Dests) == 0:
		return "warn", "Not sent", "It names no destination"
	}
	return "ok", "On", ""
}

// StateKind, StateText and StateWhy are reportState, for the page.
func (l reportLine) StateKind() string { k, _, _ := reportState(l); return k }
func (l reportLine) StateText() string { _, t, _ := reportState(l); return t }
func (l reportLine) StateWhy() string  { _, _, w := reportState(l); return w }

// windowWhen is when a quiet window is quiet, in words, and where it is
// now: Words says the schedule; Line, that it is active now and until
// when, when it is next, or that it has ended.
type windowWhen struct {
	Words string
	// Kind is active, next, ended or none, the Line's status.
	Kind string
	Line string
}

// clockRange is a window's hours, "01:00–03:00"; with the end's day when
// it isn't the start's.
func clockRange(start, end time.Time) string {
	if sy, sm, sd := start.Date(); func() bool { y, m, d := end.Date(); return y != sy || m != sm || d != sd }() {
		return start.Format("15:04") + " → " + end.Format("01-02 15:04")
	}
	return start.Format("15:04") + "–" + end.Format("15:04")
}

// dayClock is a time as "Sat 12-05 01:00", the year when it isn't this one.
func dayClock(lang string, t, now time.Time) string {
	day := t.Format("01-02 15:04")
	if t.Year() != now.Year() {
		day = t.Format("2006-01-02 15:04")
	}
	return weekdayShort(lang, t.Weekday()) + " " + day
}

// windowWhenOf says a quiet window in words, in loc, as of now.
func windowWhenOf(lang string, w ledger.Window, loc *time.Location, now time.Time) windowWhen {
	s, e := w.Start.In(loc), w.End.In(loc)
	r := clockRange(s, e)
	var out windowWhen
	switch w.Every {
	case "":
		if s.Format("2006-01-02") == e.Format("2006-01-02") {
			out.Words = tr(lang, "On %s, %s", s.Format("2006-01-02"), r)
		} else {
			out.Words = tr(lang, "%s → %s", s.Format("2006-01-02 15:04"), e.Format("2006-01-02 15:04"))
		}
	case "day":
		out.Words = tr(lang, "Every day %s", r)
	case "week":
		out.Words = tr(lang, "Every %s %s", weekdayText(lang, s.Weekday()), r)
	case "month":
		on := strings.ToLower(strings.TrimSpace(w.On))
		switch f := strings.Fields(on); {
		case len(f) == 2:
			if d, ok := weekdayOfName(f[1]); ok {
				out.Words = tr(lang, "Every month on the %s %s, %s", trIn(lang, "ordinal", f[0]), weekdayText(lang, d), r)
			}
		case on == "last":
			out.Words = tr(lang, "Every month on the last day, %s", r)
		case on != "":
			out.Words = tr(lang, "Every month on day %s, %s", on, r)
		default:
			out.Words = tr(lang, "Every month on day %d, %s", s.Day(), r)
		}
		if out.Words == "" {
			out.Words = tr(lang, "Every month, %s", r)
		}
	default:
		out.Words = tr(lang, "On the schedule %s, %s", w.On, r)
	}
	if w.Every != "" && !w.Until.IsZero() {
		out.Words += tr(lang, ", until %s", w.Until.In(loc).Format("2006-01-02"))
	}
	long := w.End.Sub(w.Start)
	falls := w.Falls(now.Add(-long-time.Hour), now.Add(366*24*time.Hour), 4)
	for _, f := range falls {
		if !now.Before(f.Start) && !now.After(f.End) && w.Covers(now) {
			end := f.End.In(loc)
			until := end.Format("15:04")
			if end.Format("2006-01-02") != now.In(loc).Format("2006-01-02") {
				until = dayClock(lang, end, now.In(loc))
			}
			out.Kind, out.Line = "active", tr(lang, "Active now, until %s", until)
			return out
		}
	}
	for _, f := range falls {
		if f.Start.After(now) {
			out.Kind, out.Line = "next", tr(lang, "Next: %s", dayClock(lang, f.Start.In(loc), now.In(loc)))
			return out
		}
	}
	last := w.End
	if w.Every != "" {
		last = w.Through(now)
	}
	if !last.After(now) {
		out.Kind, out.Line = "ended", tr(lang, "Ended %s", last.In(loc).Format("2006-01-02"))
	}
	return out
}

// windowLine is a quiet window as the list shows it.
type windowLine struct {
	ledger.Window
	When windowWhen
}

// previewSummary says a preview's repeats in one line when they are
// regular: the same hours, the same number of days apart ("Daily
// 10:00–11:00, 28 times, 11-04 → 12-01"); "" when they aren't, or are few.
func previewSummary(lang string, starts []previewStart, loc *time.Location) string {
	if len(starts) < 4 {
		return ""
	}
	first := starts[0]
	long := first.End.Sub(first.Start)
	gap := 0
	for i, s := range starts {
		st := s.Start.In(loc)
		if st.Format("15:04") != first.Start.In(loc).Format("15:04") || s.End.Sub(s.Start) != long {
			return ""
		}
		if i == 0 {
			continue
		}
		p := starts[i-1].Start.In(loc)
		d := int(time.Date(st.Year(), st.Month(), st.Day(), 12, 0, 0, 0, time.UTC).Sub(time.Date(p.Year(), p.Month(), p.Day(), 12, 0, 0, 0, time.UTC)).Hours() / 24)
		if gap == 0 {
			gap = d
		}
		if d != gap {
			return ""
		}
	}
	var every string
	switch gap {
	case 1:
		every = tr(lang, "Daily")
	case 7:
		every = tr(lang, "Weekly")
	default:
		every = tr(lang, "Every %d days", gap)
	}
	last := starts[len(starts)-1].Start.In(loc)
	return tr(lang, "%s %s, %d times, %s → %s", every, clockRange(first.Start.In(loc), first.End.In(loc)), len(starts), first.Start.In(loc).Format("01-02"), last.Format("01-02"))
}
