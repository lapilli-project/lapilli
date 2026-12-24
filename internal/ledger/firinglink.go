package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/response"
	"lapilli.dev/internal/verdict"
)

// The firing a notification's link names (docs/design/firinglinks.md): a
// rule, the labels of the alert, and when it started or was on. Everything
// of the link is a key to look up; nothing of it is kept or believed.

// The bounds on finding a link's firing.
const (
	// MaxLinkFirings is how many of a rule's firings a link is set beside;
	// past it, the link needs more of the alert's labels.
	MaxLinkFirings = 1000
	// linkNear is how many nearby firings a link that finds none names, and
	// linkNearSpan how far from its time they are looked for.
	linkNear     = 5
	linkNearSpan = 24 * time.Hour
)

// LinkState is what a link came to.
type LinkState string

const (
	LinkFound       LinkState = "found"
	LinkSeveral     LinkState = "several"
	LinkNotRecorded LinkState = "not_recorded"
	LinkNone        LinkState = "none"
)

// LinkQuery is what a notification's link names.
type LinkQuery struct {
	// Alert is the rule's name as its alerts carry it, or the rule's as the
	// link gives it; Source the source a cloud alarm's firings are copied
	// in as, "" for none.
	Alert, Source string
	// Labels are the labels the link gives, as given.
	Labels map[string]string
	// Start is when the alert started, At a time it was on; neither, the
	// firings on now, else the latest. Start wins over At.
	Start, At time.Time
	// Within is how far apart an alert's time and its firing's may be, by
	// rule (two evaluations); nil for two minutes.
	Within Within
}

// time is the time the link asks about, zero for none.
func (q LinkQuery) time() time.Time {
	if !q.Start.IsZero() {
		return q.Start
	}
	return q.At
}

// LinkMatch is what the ledger has of a link.
type LinkMatch struct {
	State LinkState
	// Rules are the ledger's rules the link names, in order; none when it
	// names no rule the ledger has, and then nothing of it is to be shown.
	Rules []string
	// Firings are the one found, or those to pick among.
	Firings []Firing
	// Near are, of a link that found none, the firings nearest its time
	// whose labels are all among the link's, five at most.
	Near []Firing
	// More says more firings fit than are listed: none are.
	More bool
	// Exact says the one found ties exactly (every label of it in the
	// link); not set for one a link with no time or a cloud alarm's opens.
	Exact bool
	// Cursor is how far the ledger has been replayed.
	Cursor time.Time
}

// LinkLabels are a link's labels as they are compared with a firing's, cut
// as the ledger keeps them: each name and value cut, with the fold a whole
// set past 4 KB has (verdict.KeptLabels), so that one a firing folded
// compares with it. A link that carries the fold already, as a firing's own
// link does, and nothing else past the bounds, is compared as given: folding
// it again would hash the fold.
func LinkLabels(labels map[string]string) map[string]string {
	if _, folded := labels[verdict.CutLabel]; folded {
		rest := maps.Clone(labels)
		delete(rest, verdict.CutLabel)
		if maps.Equal(verdict.KeptLabels(rest), rest) {
			return maps.Clone(labels)
		}
	}
	out := make(map[string]string, len(labels))
	for k, v := range labels {
		out[verdict.KeptName(k)] = verdict.KeptValue(v)
	}
	if cut, ok := verdict.KeptLabels(labels)[verdict.CutLabel]; ok {
		out[verdict.CutLabel] = cut
	}
	return out
}

// agrees reports whether a firing's labels and a link's agree on every label
// both carry.
func agrees(firing, link map[string]string) bool {
	for k, v := range firing {
		if w, ok := link[k]; ok && !sameValue(k, v, w) {
			return false
		}
	}
	return true
}

// linkRules are the ledger's rules a link names: their ids and names, by
// name.
func (l *Ledger) linkRules(ctx context.Context, q LinkQuery) ([]int64, []string, error) {
	name := q.Alert
	if name == "" {
		return nil, nil, nil
	}
	// With the source a cloud alarm's firings are copied in as, the rule of
	// it the alert names, as a notification's alert is tied to it.
	if q.Source != "" {
		rec, err := l.recordedNames(ctx)
		if err != nil {
			return nil, nil, err
		}
		if id := q.Labels[AlarmID]; id != "" {
			if err := rec.alarmIDs(ctx, []string{id}); err != nil {
				return nil, nil, err
			}
		}
		name = rec.of(q.Source, Alert{Rule: name, Labels: q.Labels})
	}
	type ruled struct {
		id   int64
		name string
	}
	var found []ruled
	if err := l.eachRow(ctx, func(row scanner) error {
		var r ruled
		if err := row.Scan(&r.id, &r.name); err != nil {
			return err
		}
		if slices.Contains(response.RuleNames(r.name), name) {
			found = append(found, r)
		}
		return nil
	}, "SELECT id, name FROM rules"); err != nil {
		return nil, nil, err
	}
	slices.SortFunc(found, func(a, b ruled) int { return strings.Compare(a.name, b.name) })
	ids, names := make([]int64, len(found)), make([]string, len(found))
	for i, r := range found {
		ids[i], names[i] = r.id, r.name
	}
	return ids, names, nil
}

// linkFirings reads the rules' firings where says, in order, MaxLinkFirings
// and one at most.
func (l *Ledger) linkFirings(ctx context.Context, rules []int64, where, order string, args ...any) ([]Firing, error) {
	ids, err := json.Marshal(rules)
	if err != nil {
		return nil, err
	}
	q := selectFirings + " WHERE f.rule_id IN (" + l.d.ints("?") + ")" + where + " ORDER BY " + order + " LIMIT ?"
	a := append([]any{string(ids)}, args...)
	rows, err := l.r.QueryContext(ctx, q, append(a, MaxLinkFirings+1)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return l.readFirings(ctx, rows)
}

// FiringsForLink finds the firing a link names (docs/design/firinglinks.md,
// "How serve finds the firing"): the rules its name is of; of their
// firings, those that started within two evaluations of its start, or were
// on at its time, or else are on now, or else started latest; one whose
// labels are all among the link's, the nearest start winning, is found, and
// two at one distance aren't picked between; otherwise those that agree
// with it are listed, and never picked, but for a link with no time or a
// cloud alarm's, which opens the one that agrees. It reads, and writes
// nothing, in a fixed number of statements however much the rule fired.
func (l *Ledger) FiringsForLink(ctx context.Context, q LinkQuery) (LinkMatch, error) {
	m := LinkMatch{State: LinkNone}
	ids, names, err := l.linkRules(ctx, q)
	if err != nil || len(ids) == 0 {
		return m, err
	}
	m.Rules = names
	if m.Cursor, err = l.Cursor(ctx); err != nil {
		return m, err
	}
	labels := LinkLabels(q.Labels)
	within := q.Within
	if within == nil {
		within = func(string) time.Duration { return 2 * time.Minute }
	}
	var widest time.Duration
	for _, n := range names {
		widest = max(widest, within(n))
	}
	at := q.time()
	w := int64(widest / time.Second)

	// The firings looked at, and of them those that agree.
	var looked []Firing
	switch {
	case !q.Start.IsZero():
		s := q.Start.Unix()
		looked, err = l.linkFirings(ctx, ids, " AND f.start_at >= ? AND f.start_at <= ?", "f.start_at, f.id", s-w, s+w)
	case !q.At.IsZero():
		t := q.At.Unix()
		looked, err = l.linkFirings(ctx, ids, " AND f.start_at <= ? AND (f.end_at IS NULL OR f.end_at >= ?)", "f.start_at DESC, f.id DESC", t+w, t-w)
	default:
		if looked, err = l.linkFirings(ctx, ids, " AND f.end_at IS NULL", "f.start_at DESC, f.id DESC"); err == nil &&
			!slices.ContainsFunc(looked, func(f Firing) bool { return agrees(f.Labels, labels) }) {
			looked, err = l.linkFirings(ctx, ids, "", "f.start_at DESC, f.id DESC")
		}
	}
	if err != nil {
		return m, err
	}
	// A time asked about that fits more than are read can't be told apart:
	// none is listed. With no time, the latest read stand for them.
	if len(looked) > MaxLinkFirings {
		if !at.IsZero() {
			m.State, m.More = LinkSeveral, true
			return m, nil
		}
		looked = looked[:MaxLinkFirings]
	}
	fit, exact := linkTies(looked, q, within, labels)
	switch {
	case len(exact) == 1:
		m.State, m.Firings, m.Exact = LinkFound, exact, true
	case len(exact) > 1:
		m.State, m.Firings = LinkSeveral, exact
	case len(fit) == 1 && (q.Source != "" || at.IsZero()):
		m.State, m.Firings = LinkFound, fit
	case len(fit) > 0:
		m.State, m.Firings = LinkSeveral, fit
	case !at.IsZero() && (m.Cursor.IsZero() || at.After(m.Cursor.Add(-widest))):
		m.State = LinkNotRecorded
	case !at.IsZero():
		span := int64(linkNearSpan / time.Second)
		near, err := l.linkFirings(ctx, ids, " AND f.start_at >= ? AND f.start_at <= ?", "abs(f.start_at - ?), f.id",
			at.Unix()-span, at.Unix()+span, at.Unix())
		if err != nil {
			return m, err
		}
		for _, f := range near {
			if len(m.Near) < linkNear && among(f.Labels, labels) {
				m.Near = append(m.Near, f)
			}
		}
	}
	return m, nil
}

// CaughtIncident is an incident a firing catches, as it is judged.
type CaughtIncident struct {
	ID, Title string
	// Delay is from the incident's start to the firing's: below zero for
	// one that fired before it began.
	Delay time.Duration
	// Linked says it caught it as one of the alerts the incident lists
	// (docs/design/links.md); Via is the way through the service graph,
	// when it reached it so.
	Linked bool
	Via    []string
}

// CaughtByFiring are the incidents f catches now, as Lapilli judges it,
// those a person said it is unrelated to left out: the order of their
// starts.
func (l *Ledger) CaughtByFiring(ctx context.Context, f Firing, o verdict.Options) ([]CaughtIncident, error) {
	at := f.Start.Unix()
	incs, err := l.counting(ctx, l.r, at, at, o)
	if err != nil {
		return nil, err
	}
	plain := make([]incident.Incident, len(incs))
	for i, c := range incs {
		plain[i] = c.Incident
	}
	if o, err = l.withGraph(ctx, l.r, o, plain); err != nil {
		return nil, err
	}
	var out []CaughtIncident
	for _, in := range incs {
		if slices.Contains(f.Unrelated, in.ID) {
			continue
		}
		by := verdict.CatchesBy(f.Firing, in.Incident, o)
		if !by.Caught {
			continue
		}
		c := CaughtIncident{ID: in.ID, Title: in.Title, Delay: f.Start.Sub(in.Start), Linked: by.Linked}
		if by.Dependency != nil {
			c.Via = slices.Clone(by.Dependency)
		}
		out = append(out, c)
	}
	return out, nil
}

// ExcusedBy is the title of the quiet window that excuses f, "" when none
// does now.
func (l *Ledger) ExcusedBy(ctx context.Context, f Firing) (string, error) {
	at := f.Start.Unix()
	ws, err := l.windowsMeeting(ctx, l.r, at, at)
	if err != nil {
		return "", err
	}
	for _, w := range ws {
		if Excusing([]Window{w}, f.Start, f.Start)(f.Firing) {
			return w.Title, nil
		}
	}
	return "", nil
}

// PreviousStart is when the same alert's firing before f started, zero for
// none.
func (l *Ledger) PreviousStart(ctx context.Context, f Firing) (time.Time, error) {
	var at int64
	err := l.r.QueryRowContext(ctx, "SELECT start_at FROM firings WHERE series_id = ? AND start_at < ? ORDER BY start_at DESC LIMIT 1",
		f.Series, f.Start.Unix()).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return unix(at), nil
}

// notifiedLooked is how many alerts of a rule, notified near a link's time,
// are set beside its labels.
const notifiedLooked = 200

// NotifiedAlert is when the first notification kept told of an alert of the
// rule the link names that started within w of at, with labels that agree
// with the link's, and to which receiver; ok is false for none.
func (l *Ledger) NotifiedAlert(ctx context.Context, q LinkQuery, w time.Duration) (at time.Time, receiver string, ok bool, err error) {
	t := q.time()
	if q.Alert == "" || t.IsZero() {
		return
	}
	labels := LinkLabels(q.Labels)
	s, d := t.Unix(), int64(w/time.Second)
	err = l.eachRow(ctx, func(row scanner) error {
		var sent int64
		var recv, text string
		if err := row.Scan(&sent, &recv, &text); err != nil {
			return err
		}
		if ok {
			return nil
		}
		m := map[string]string{}
		if err := json.Unmarshal([]byte(text), &m); err != nil {
			return err
		}
		if agrees(m, labels) {
			at, receiver, ok = unix(sent), recv, true
		}
		return nil
	}, `SELECT n.at, n.receiver, x.labels FROM notified x JOIN notifications n ON n.id = x.notification_id
		WHERE x.rule = ? AND x.start_at >= ? AND x.start_at <= ? ORDER BY n.at, n.id LIMIT ?`, q.Alert, s-d, s+d, notifiedLooked)
	return
}

// onTime reports whether f is one a link's time could be of: it started
// within d of the link's start, or was on within d of its time; any, with no
// time.
func (q LinkQuery) onTime(f Firing, d time.Duration) bool {
	s := int64(d / time.Second)
	switch {
	case !q.Start.IsZero():
		return abs(f.Start.Unix()-q.Start.Unix()) <= s
	case !q.At.IsZero():
		return f.Start.Unix() <= q.At.Unix()+s && (f.End.IsZero() || f.End.Unix() >= q.At.Unix()-s)
	}
	return true
}

// linkTies are, of the firings looked at, those a link fits (its time, and
// every label both carry), and of them those that tie exactly: every label
// of the firing in the link; of several, those nearest its start; of those,
// the one whose labels are the link's own.
func linkTies(looked []Firing, q LinkQuery, within Within, labels map[string]string) (fit, exact []Firing) {
	for _, f := range looked {
		if q.onTime(f, within(f.Rule)) && agrees(f.Labels, labels) {
			fit = append(fit, f)
		}
	}
	// With no time and none on now, the latest start alone.
	if q.time().IsZero() && len(fit) > 0 && !fit[0].End.IsZero() {
		latest := fit[0].Start
		fit = slices.DeleteFunc(fit, func(f Firing) bool { return !f.Start.Equal(latest) })
	}
	exact = slices.DeleteFunc(slices.Clone(fit), func(f Firing) bool { return !among(f.Labels, labels) })
	if !q.Start.IsZero() && len(exact) > 1 {
		s := q.Start.Unix()
		near := abs(exact[0].Start.Unix() - s)
		for _, f := range exact {
			near = min(near, abs(f.Start.Unix()-s))
		}
		exact = slices.DeleteFunc(exact, func(f Firing) bool { return abs(f.Start.Unix()-s) != near })
	}
	// Of firings at one distance, one whose labels are the link's own, none
	// more and none fewer, is the one: so that its own link opens it, and
	// not also a firing with fewer of those labels.
	if len(exact) > 1 {
		if same := slices.DeleteFunc(slices.Clone(exact), func(f Firing) bool { return len(f.Labels) != len(labels) }); len(same) == 1 {
			exact = same
		}
	}
	return fit, exact
}
