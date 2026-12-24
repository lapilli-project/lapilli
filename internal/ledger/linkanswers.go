package ledger

// Answers to "did this need someone to act?" said from a notification's link
// before its firing was recorded (docs/design/firinglinks.md, "Not recorded
// yet"): kept in link_answers, attached by the judging that records the
// firing, or lapsed once the runs that should have recorded it have gone by.
// "Needed action" alone is kept: the other verdicts need the firing judged.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"lapilli.dev/internal/response"
	"lapilli.dev/internal/verdict"
)

const (
	// MaxLinkAnswers is how many answers wait for their firings, in all.
	MaxLinkAnswers = 10000
	// maxAnswerWithin bounds how far an answer's time may be from its
	// firing's, so that a judging reads only the answers near its span.
	maxAnswerWithin = 24 * time.Hour
	// keepAhead is how far past serve's clock the start of an alert an
	// answer is kept for may be: the alert manager's clock and no more.
	keepAhead = 5 * time.Minute
)

var (
	// ErrTooManyLinkAnswers is an answer kept past MaxLinkAnswers.
	ErrTooManyLinkAnswers = errors.New("too many answers are waiting for their firings")
	// ErrLinkRecorded is an answer to keep for a firing that no longer waits
	// to be recorded.
	ErrLinkRecorded = errors.New("Lapilli has recorded since this page was read: open the link again and answer there")
	// ErrLinkNotExact is an answer to keep from a link that can't tie one
	// firing before it is recorded: a group's link, which says a time the
	// alert was on, a cloud alarm's, or one with no time.
	ErrLinkNotExact = errors.New("Lapilli keeps no answer from this link, which doesn't name one firing by its start: answer after the next run records the firing")
	// ErrLinkAhead is an answer to keep for an alert that starts past
	// keepAhead of serve's clock.
	ErrLinkAhead = errors.New("Lapilli keeps no answer for a time still ahead of its clock: answer once the alert has started")
)

// What the change rows of kept answers start with. A kept answer's starts
// with "verdict", so that it counts among its writer's VerdictsAnHour; an
// attached one's doesn't, counted when it was kept.
const (
	linkKeptWhat   = "verdict kept from a link for "
	linkAnswerWhat = "needed action: "
	linkLapsedWhat = "needed action said from a link on "
	viaLink        = "link"
)

// Why a kept answer ended without being attached, as its change row says it
// after what it was about.
const (
	linkUnrecorded = "no firing of it was recorded"
	linkUntied     = "recorded, but the link tied none or several of its firings"
	linkAnswered   = "not taken, the firing was answered since"
	linkNotTheirs  = "not kept, the rule is no longer of a team its writer edits"
	linkTooOld     = "not taken, the firing is older than its writer may answer"
	linkRoleGone   = "not taken, its writer's role was taken away or ended since"
)

// LinkEnds are those reasons, which a page says in its reader's language.
var LinkEnds = []string{linkUnrecorded, linkUntied, linkAnswered, linkNotTheirs, linkTooOld, linkRoleGone}

// LinkEndWhat is what the change row of an answer let go starts with.
const LinkEndWhat = linkLapsedWhat

// LinkAnswerCounts are the kept answers since the ledger was opened.
type LinkAnswerCounts struct {
	Kept, Attached, Lapsed int64
}

// LinkAnswerCounts is what this process kept, attached and lapsed.
func (l *Ledger) LinkAnswerCounts() LinkAnswerCounts {
	return LinkAnswerCounts{l.linkAnswers.kept.Load(), l.linkAnswers.attached.Load(), l.linkAnswers.lapsed.Load()}
}

func (l *Ledger) countAnswers(c LinkAnswerCounts) {
	l.linkAnswers.kept.Add(c.Kept)
	l.linkAnswers.attached.Add(c.Attached)
	l.linkAnswers.lapsed.Add(c.Lapsed)
}

// shownVia is a verdict as a change keeps it, noting how it was said.
func shownVia(v Verdict, via string) any {
	shown := verdictShown(v)
	if m, ok := shown.(map[string]any); ok && via != "" {
		m["via"] = via
	}
	return shown
}

// LinkKeepable says why no answer of w's is kept from a link, nil when one
// may be: only a link that says when its alert started can tie one firing
// before it is recorded, so a time it was on, a cloud alarm's source and no
// time keep none (ErrLinkNotExact); nor does a start past a few minutes of
// the clock (ErrLinkAhead), or, but for an admin, one more than VerdictAge
// ago (ErrTooOld).
func LinkKeepable(q LinkQuery, w VerdictBy) error {
	switch {
	case q.Start.IsZero() || q.Source != "":
		return ErrLinkNotExact
	case q.Start.After(w.now().Add(keepAhead)):
		return ErrLinkAhead
	case !w.Admin && q.Start.Before(w.now().Add(-VerdictAge)):
		return ErrTooOld
	}
	return nil
}

// KeepLinkAnswer keeps w's answer to "needed action" about the firing a
// link names, which isn't recorded yet, and says when it lapses: its start,
// two evaluations, and wait (--settle and one --every) past it. w's answer
// about the same link again replaces the one kept; the same answer again
// writes nothing. It is refused as LinkKeepable says; with ErrLinkRecorded
// once the link names a firing recorded or one that should have been; with
// ErrNotFound for a rule the ledger doesn't have; with ErrNotYourTeam for a
// team's editor of no such rule's team; and past VerdictsAnHour or
// MaxLinkAnswers.
func (l *Ledger) KeepLinkAnswer(ctx context.Context, q LinkQuery, answer, note string, w VerdictBy, wait time.Duration) (time.Time, error) {
	if answer != verdict.ActionYes && answer != verdict.ActionNo {
		return time.Time{}, invalid("needed action is yes or no")
	}
	if err := LinkKeepable(q, w); err != nil {
		return time.Time{}, err
	}
	if len(q.Labels) > maxKeptLabels {
		return time.Time{}, invalid("an answer is kept with %d labels at most", maxKeptLabels)
	}
	if err := checkNote(&note); err != nil {
		return time.Time{}, err
	}
	at := q.Start.UTC().Truncate(time.Second)
	var lapse time.Time
	err := l.write(ctx, func(t *txn) error {
		if err := verdictsLeft(t, w); err != nil {
			return err
		}
		// Read in the write: a run that recorded it since the page was
		// read is seen, writes taking turns.
		m, err := l.FiringsForLink(t.ctx, q)
		switch {
		case err != nil:
			return err
		case len(m.Rules) == 0:
			return ErrNoFiring
		case m.State != LinkNotRecorded:
			return ErrLinkRecorded
		}
		var within time.Duration
		for _, name := range m.Rules {
			if err := l.ruleScope(t, name, q.Labels); err != nil {
				return err
			}
			if q.Within != nil {
				within = max(within, q.Within(name))
			}
		}
		if q.Within == nil {
			within = 2 * time.Minute
		}
		within = min(within, maxAnswerWithin)
		teams := ""
		if ids, limited := scopeOf(t.ctx); limited {
			b, err := json.Marshal(ids)
			if err != nil {
				return err
			}
			teams = string(b)
		}
		labels, err := json.Marshal(orEmptyMap(q.Labels))
		if err != nil {
			return err
		}
		said := w.now().UTC().Truncate(time.Second)
		lapse = at.Add(within + wait)
		admin := 0
		if w.Admin {
			admin = 1
		}
		var id, lapsed int64
		var was, wasNote string
		err = t.QueryRowContext(t.ctx, "SELECT id, answer, note, lapse_at FROM link_answers WHERE time_at = ? AND by = ? AND rule = ? AND labels = ?",
			at.Unix(), w.By, q.Alert, string(labels)).Scan(&id, &was, &wasNote, &lapsed)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			var n int
			if err := t.QueryRowContext(t.ctx, "SELECT count(*) FROM link_answers").Scan(&n); err != nil {
				return err
			}
			if n >= MaxLinkAnswers {
				return ErrTooManyLinkAnswers
			}
			if _, err := t.ExecContext(t.ctx, `INSERT INTO link_answers (rule, labels, time_at, within_s, answer, note, by, admin, said_at, teams, lapse_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, q.Alert, string(labels), at.Unix(), int64(within/time.Second),
				answer, note, w.By, admin, said.Unix(), teams, lapse.Unix()); err != nil {
				return err
			}
			t.answers.Kept++
		case err != nil:
			return err
		case was == answer && wasNote == note:
			lapse = unix(lapsed)
			return nil
		default:
			if _, err := t.ExecContext(t.ctx, "UPDATE link_answers SET within_s = ?, answer = ?, note = ?, admin = ?, said_at = ?, teams = ?, lapse_at = ? WHERE id = ?",
				int64(within/time.Second), answer, note, admin, said.Unix(), teams, lapse.Unix(), id); err != nil {
				return err
			}
		}
		after := map[string]any{"action": answer, "action_by": w.By, "via": viaLink}
		if note != "" {
			after["action_note"] = note
		}
		return changeAt(t, w.now(), w.By, linkKeptWhat+alertName(q.Alert, q.Labels)+" at "+at.Format(time.RFC3339)+": needed action "+answer, nil, after)
	})
	if err != nil {
		return time.Time{}, err
	}
	return lapse, nil
}

// KeptLinkAnswer is the answer by keeps about the firing a link names, and
// its note; "" when none is kept.
func (l *Ledger) KeptLinkAnswer(ctx context.Context, q LinkQuery, by string) (answer, note string, err error) {
	labels, err := json.Marshal(orEmptyMap(q.Labels))
	if err != nil {
		return "", "", err
	}
	err = l.r.QueryRowContext(ctx, "SELECT answer, note FROM link_answers WHERE time_at = ? AND by = ? AND rule = ? AND labels = ?",
		q.Start.UTC().Unix(), by, q.Alert, string(labels)).Scan(&answer, &note)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	return answer, note, err
}

// maxKeptLabels is how many labels a kept answer holds, as a link does.
const maxKeptLabels = 64

// keptAnswer is a row of link_answers.
type keptAnswer struct {
	id, at, within, said, lapse   int64
	admin                         bool
	rule, answer, note, by, teams string
	labels                        map[string]string
}

// query is the link the answer was kept from.
func (a keptAnswer) query() LinkQuery {
	return LinkQuery{Alert: a.rule, Labels: a.labels, Start: unix(a.at)}
}

// ties are, of firings of the answer's rule, those its link fits and those
// it ties exactly (linkTies).
func (a keptAnswer) ties(fs []Firing) (fit, exact []Firing) {
	return linkTies(fs, a.query(), func(string) time.Duration { return time.Duration(a.within) * time.Second }, LinkLabels(a.labels))
}

// what names the answer's alert and time, as its change rows do.
func (a keptAnswer) what() string {
	return alertName(a.rule, a.labels) + " at " + unix(a.at).UTC().Format(time.RFC3339)
}

const answerCols = "id, rule, labels, time_at, within_s, answer, note, by, admin, said_at, teams, lapse_at"

func readAnswers(t *txn, where string, args ...any) ([]keptAnswer, error) {
	// In the order they were said: a later answer of the same firing wins.
	rows, err := t.QueryContext(t.ctx, "SELECT "+answerCols+" FROM link_answers "+where+" ORDER BY said_at, id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []keptAnswer
	for rows.Next() {
		var a keptAnswer
		var admin int64
		var labels string
		if err := rows.Scan(&a.id, &a.rule, &labels, &a.at, &a.within, &a.answer, &a.note, &a.by, &admin, &a.said, &a.teams, &a.lapse); err != nil {
			return nil, err
		}
		a.admin = admin != 0
		if err := json.Unmarshal([]byte(labels), &a.labels); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// answerFirings reads, for each of the answers' rules once, the firings that
// started where any of its answers could tie.
func (l *Ledger) answerFirings(t *txn, as []keptAnswer) (func(keptAnswer) ([]Firing, error), error) {
	rules, err := ruleIDs(t)
	if err != nil {
		return nil, err
	}
	type span struct{ from, to int64 }
	spans := map[string]span{}
	for _, a := range as {
		s, ok := spans[a.rule]
		if !ok {
			s = span{a.at - a.within, a.at + a.within}
		}
		spans[a.rule] = span{min(s.from, a.at-a.within), max(s.to, a.at+a.within)}
	}
	read := map[string][]Firing{}
	return func(a keptAnswer) ([]Firing, error) {
		fs, ok := read[a.rule]
		if ok {
			return fs, nil
		}
		s := spans[a.rule]
		for _, r := range rules {
			if !slices.Contains(response.RuleNames(r.name), a.rule) {
				continue
			}
			of, err := l.firingsOn(t, r.id, r.name, s.from, s.to)
			if err != nil {
				return nil, err
			}
			fs = append(fs, of...)
		}
		read[a.rule] = fs
		return fs, nil
	}, nil
}

// attachLinkAnswers ties each kept answer whose time is in [lo, hi], or
// within its tolerance of it, to the one firing its link ties exactly, as
// its "needed action" part, said by its person when they said it, unless the
// firing's answer was said later, or its person may no longer say it. Two
// that tie at one distance tie none. It returns the span, widened to the
// firings it wrote to, which are judged with the rest.
func (l *Ledger) attachLinkAnswers(t *txn, lo, hi int64, o verdict.Options) (int64, int64, error) {
	reach := int64(maxAnswerWithin / time.Second)
	as, err := readAnswers(t, "WHERE time_at >= ? AND time_at <= ?", lo-reach, hi+reach)
	if err != nil {
		return lo, hi, err
	}
	as = slices.DeleteFunc(as, func(a keptAnswer) bool { return a.at+a.within < lo || a.at-a.within > hi })
	if len(as) == 0 {
		return lo, hi, nil
	}
	firings, err := l.answerFirings(t, as)
	if err != nil {
		return lo, hi, err
	}
	var own *ownership
	for _, a := range as {
		fs, err := firings(a)
		if err != nil {
			return lo, hi, err
		}
		_, exact := a.ties(fs)
		if len(exact) != 1 {
			continue
		}
		f := exact[0]
		// The team the firing is of, 0 for none, and the team the answer
		// was limited to it by, 0 for one that wasn't limited.
		if own == nil {
			if own, err = l.ownership(t.ctx, t); err != nil {
				return lo, hi, err
			}
		}
		of, team := own.of(f.Rule, f.Labels), int64(0)
		if a.teams != "" {
			var teams []int64
			if err := json.Unmarshal([]byte(a.teams), &teams); err != nil {
				return lo, hi, err
			}
			if of <= 0 || !slices.Contains(teams, of) {
				if err := l.letGo(t, a, a.said, linkNotTheirs); err != nil {
					return lo, hi, err
				}
				continue
			}
			team = of
		}
		was, err := l.verdictAt(t, f.Series, f.Start)
		if err != nil {
			return lo, hi, err
		}
		said := unix(a.said).UTC()
		if was.Action != "" && was.ActionAt.After(said) {
			// Answered: the answer isn't lost, and counts as neither.
			if err := l.dropAnswer(t, a, a.said, linkAnswered); err != nil {
				return lo, hi, err
			}
			continue
		}
		if !a.admin {
			if f.Start.Before(said.Add(-VerdictAge)) {
				if err := l.letGo(t, a, a.said, linkTooOld); err != nil {
					return lo, hi, err
				}
				continue
			}
			gone, err := roleGone(t, a.by, a.said, team, of)
			if err != nil {
				return lo, hi, err
			}
			if gone {
				if err := l.letGo(t, a, a.said, linkRoleGone); err != nil {
					return lo, hi, err
				}
				continue
			}
		}
		now := was
		now.Series, now.Start, now.End, now.Rule, now.Labels = f.Series, f.Start, f.End, f.Rule, f.Labels
		now.Action, now.ActionBy, now.ActionAt, now.ActionNote = a.answer, a.by, said, a.note
		if err := writeVerdict(t, was, now); err != nil {
			return lo, hi, err
		}
		what := linkAnswerWhat + a.answer + " on " + firingName(f) + ", said from a link at " + said.Format(time.RFC3339)
		if err := changeAt(t, said, a.by, what, verdictShown(was), shownVia(now, viaLink)); err != nil {
			return lo, hi, err
		}
		if _, err := t.ExecContext(t.ctx, "DELETE FROM link_answers WHERE id = ?", a.id); err != nil {
			return lo, hi, err
		}
		t.answers.Attached++
		lo, hi = min(lo, f.Start.Unix()), max(hi, f.Start.Unix())
	}
	return lo, hi, nil
}

// roleGone reports whether the ledger knows that by, who said an answer at
// said about a firing of the team of (0, of none), may no longer say it: an
// editor's role of the team they said it by (0, of every team) was taken
// from them or has ended since, and they hold none that covers the firing.
// A role a flag or a group gives isn't in the ledger, and is taken as still
// theirs unless one given to their name was taken away or ended. A service
// account's role is the ledger's alone (serviceGone).
func roleGone(t *txn, by string, said, team, of int64) (bool, error) {
	now := time.Now()
	if IsServiceName(by) {
		return serviceGone(t, by, said, of, now)
	}
	who := "user:" + by
	rows, err := t.QueryContext(t.ctx, "SELECT before FROM changes WHERE at >= ? AND what = ?", said, RoleTaken+who)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	lost := false
	for rows.Next() {
		var before string
		if err := rows.Scan(&before); err != nil {
			return false, err
		}
		var g struct {
			TeamID int64 `json:"team_id"`
		}
		lost = lost || json.Unmarshal([]byte(before), &g) == nil && g.TeamID == team
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return false, err
	}
	gs, err := grants(t.ctx, t)
	if err != nil {
		return false, err
	}
	held := false
	for _, g := range gs {
		if g.Who != who {
			continue
		}
		if !g.Ended(now) {
			held = held || g.TeamID == 0 || g.TeamID == of
		} else if g.TeamID == team && g.Expires.Unix() > said {
			lost = true
		}
	}
	return lost && !held, nil
}

// serviceGone reports whether the service account by no longer edits a
// firing of the team of: it was removed since said, made again under its name
// or not, has ended, or its role isn't an editor's that covers the team. A
// token taken back takes nothing from what was said with it, as for a verdict
// on a firing.
func serviceGone(t *txn, by string, said, of int64, now time.Time) (bool, error) {
	var removed int
	if err := t.QueryRowContext(t.ctx, "SELECT count(*) FROM changes WHERE at >= ? AND what = ?", said, ServiceNote+by+" removed").Scan(&removed); err != nil {
		return false, err
	}
	a, err := scanAccount(t.QueryRowContext(t.ctx, "SELECT "+serviceAccountColumns+" FROM service_accounts WHERE name = ?", by))
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return removed > 0 || !a.Expires.IsZero() && !a.Expires.After(now) ||
		a.Role != ServiceEditor || a.TeamID != 0 && a.TeamID != of, nil
}

// dropAnswer takes a kept answer away, saying why in the activity log, at
// a time.
func (l *Ledger) dropAnswer(t *txn, a keptAnswer, at int64, why string) error {
	if _, err := t.ExecContext(t.ctx, "DELETE FROM link_answers WHERE id = ?", a.id); err != nil {
		return err
	}
	return changeAt(t, unix(at), a.by, linkLapsedWhat+a.what()+": "+why, nil, nil)
}

// letGo drops an answer that lapses: never attached, and not for a later
// one.
func (l *Ledger) letGo(t *txn, a keptAnswer, at int64, why string) error {
	t.answers.Lapsed++
	return l.dropAnswer(t, a, at, why)
}

// lapseLinkAnswers drops the answers whose firing the ledger, replayed up to
// cursor, should have recorded and tied: saying whether it recorded one the
// link didn't tie alone, or none.
func (l *Ledger) lapseLinkAnswers(t *txn, cursor int64) error {
	as, err := readAnswers(t, "WHERE lapse_at < ?", cursor)
	if err != nil || len(as) == 0 {
		return err
	}
	firings, err := l.answerFirings(t, as)
	if err != nil {
		return err
	}
	for _, a := range as {
		fs, err := firings(a)
		if err != nil {
			return err
		}
		why := linkUnrecorded
		if fit, _ := a.ties(fs); len(fit) > 0 {
			why = linkUntied
		}
		if err := l.letGo(t, a, cursor, why); err != nil {
			return err
		}
	}
	return nil
}

type ruleID struct {
	id   int64
	name string
}

func ruleIDs(t *txn) ([]ruleID, error) {
	rows, err := t.QueryContext(t.ctx, "SELECT id, name FROM rules ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ruleID
	for rows.Next() {
		var r ruleID
		if err := rows.Scan(&r.id, &r.name); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// firingsOn are a rule's firings that started in [from, to], in t.
func (l *Ledger) firingsOn(t *txn, rule int64, name string, from, to int64) ([]Firing, error) {
	rows, err := t.QueryContext(t.ctx, `SELECT f.id, s.id, s.labels, f.start_at, f.end_at FROM firings f JOIN series s ON s.id = f.series_id
		WHERE f.rule_id = ? AND f.start_at >= ? AND f.start_at <= ? ORDER BY f.start_at, f.id`, rule, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Firing
	for rows.Next() {
		var f Firing
		var start int64
		var end sql.NullInt64
		var labels string
		if err := rows.Scan(&f.ID, &f.Series, &labels, &start, &end); err != nil {
			return nil, err
		}
		if f.Labels, err = l.labels(f.Series, labels); err != nil {
			return nil, err
		}
		f.Rule, f.Start, f.End = name, unix(start), fromNull(end)
		out = append(out, f)
	}
	return out, rows.Err()
}

// LinkAnswered counts the firings people answered from a notification's link
// since a time, service accounts too, and how many people, from the changes
// noted.
func (l *Ledger) LinkAnswered(ctx context.Context, since time.Time) (firings, people int, err error) {
	seen, who := map[string]bool{}, map[string]bool{}
	err = l.eachRow(ctx, func(row scanner) error {
		var by, what, after string
		if err := row.Scan(&by, &what, &after); err != nil {
			return err
		}
		var v struct {
			Via string `json:"via"`
		}
		if json.Unmarshal([]byte(after), &v) != nil || v.Via != viaLink {
			return nil
		}
		name, ok := linkAnsweredOn(what)
		if !ok {
			return nil
		}
		seen[name] = true
		if by != "" && by != "anonymous" && !IsServiceName(by) {
			who[FoldName(by)] = true
		}
		return nil
	}, "SELECT by, what, after FROM changes WHERE at >= ? AND after LIKE ?", since.Unix(), `%"via":"`+viaLink+`"%`)
	return len(seen), len(who), err
}

// LinkFollowUp reports whether a change is a kept answer's end, attached or
// let go, rather than something its writer did then.
func LinkFollowUp(what string) bool {
	return strings.HasPrefix(what, linkAnswerWhat) || strings.HasPrefix(what, linkLapsedWhat)
}

// linkAnsweredOn is the firing a change said from a link answered: a verdict
// on it, or a kept answer attached to it; not one only kept.
func linkAnsweredOn(what string) (string, bool) {
	if rest, ok := strings.CutPrefix(what, "verdict on "); ok {
		return rest, true
	}
	for _, a := range []string{verdict.ActionYes, verdict.ActionNo} {
		if rest, ok := strings.CutPrefix(what, linkAnswerWhat+a+" on "); ok {
			if i := strings.LastIndex(rest, ", said from a link at "); i >= 0 {
				return rest[:i], true
			}
		}
	}
	return "", false
}

// MayKeepFor reports whether an editor of teams alone may keep an answer
// about the rules a link names, with its labels: each is their team's.
func (l *Ledger) MayKeepFor(ctx context.Context, rules []string, labels map[string]string, teams []int64) (bool, error) {
	own, err := l.ownership(ctx, l.r)
	if err != nil {
		return false, err
	}
	for _, r := range rules {
		if team := own.of(r, labels); team <= 0 || !slices.Contains(teams, team) {
			return false, nil
		}
	}
	return len(rules) > 0, nil
}
