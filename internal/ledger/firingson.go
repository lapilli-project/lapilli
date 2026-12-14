package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"lapilli.dev/internal/verdict"
)

// FiringsOn are the firings that were on at some time in [from, to):
// started before to, and not ended by from, those started more than back
// before from left out; the earliest first, limit of them at most. What an
// incident's timeline draws: those that caught it, which started in it or
// just before, come before any that started after them.
func (l *Ledger) FiringsOn(ctx context.Context, from, to time.Time, back time.Duration, limit int) ([]Firing, error) {
	rows, err := l.r.QueryContext(ctx, `SELECT f.id, r.name, s.id, s.labels, f.start_at, f.end_at, f.white, f.refired, f.excused, f.deploy
		FROM firings f JOIN series s ON s.id = f.series_id JOIN rules r ON r.id = f.rule_id
		WHERE f.start_at >= ? AND f.start_at < ? AND (f.end_at IS NULL OR f.end_at > ?)
		ORDER BY f.start_at, f.id LIMIT ?`, from.Add(-back).Unix(), to.Unix(), from.Unix(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Firing
	for rows.Next() {
		var f Firing
		var sid, start int64
		var end sql.NullInt64
		var labels string
		if err := rows.Scan(&f.ID, &f.Rule, &sid, &labels, &start, &end, &f.White, &f.Refired, &f.Excused, &f.Deploy); err != nil {
			return nil, err
		}
		if f.Labels, err = l.labels(sid, labels); err != nil {
			return nil, err
		}
		f.Start, f.End = unix(start), fromNull(end)
		out = append(out, f)
	}
	return out, rows.Err()
}

// StillOn is an alert the ledger has as still on (docs/design/
// longfirings.md): its firing's id, and the firing as a long one is shown.
type StillOn struct {
	ID int64
	verdict.LongFiring
}

// StillQuery asks for the alerts still on: those of Rule alone, or of
// every rule but those Skip names; with OnlyRules, of the rules Rules names
// alone (a team's: none for none); on Longer or more by At, the ledger's
// cursor; Limit of them at most.
type StillQuery struct {
	Rule      string
	Skip      []string
	OnlyRules bool
	Rules     []string
	At        time.Time
	Longer    time.Duration
	Limit     int
}

// StillFiring are the firings with no end that started Longer or more
// before At, the longest on first (and by id), and how many there are in
// all. Age is to At. One that started at or before the ledger's first
// replayed time was already on where the ledger begins (AtStart): it may
// have fired before. An open firing is read by the index on open firings
// alone: no firing that ended is looked at. The rules picked are picked in
// both statements, so that a limit is of their alerts and the count too.
func (l *Ledger) StillFiring(ctx context.Context, q StillQuery) ([]StillOn, int, error) {
	if q.Limit <= 0 || q.At.IsZero() {
		return nil, 0, nil
	}
	if q.OnlyRules && len(q.Rules) == 0 {
		return nil, 0, nil
	}
	from, err := l.ReplayedFrom(ctx)
	if err != nil {
		return nil, 0, err
	}
	where, args := stillWhere(l.d, q)
	rows, err := l.r.QueryContext(ctx, `SELECT f.id, r.name, s.id, s.labels, f.start_at
		FROM firings f JOIN series s ON s.id = f.series_id JOIN rules r ON r.id = f.rule_id
		WHERE `+where+` ORDER BY f.start_at, f.id LIMIT ?`, append(slices.Clone(args), q.Limit)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []StillOn
	for rows.Next() {
		var x StillOn
		var sid, start int64
		var labels string
		if err := rows.Scan(&x.ID, &x.Rule, &sid, &labels, &start); err != nil {
			return nil, 0, err
		}
		if x.Labels, err = l.labels(sid, labels); err != nil {
			return nil, 0, err
		}
		x.Start = unix(start)
		x.Age, x.AtStart = q.At.Sub(x.Start), !from.IsZero() && !x.Start.After(from)
		out = append(out, x)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	rows.Close()
	total := len(out)
	if total == q.Limit {
		if err := l.r.QueryRowContext(ctx, `SELECT count(*) FROM firings f JOIN rules r ON r.id = f.rule_id WHERE `+where, args...).Scan(&total); err != nil {
			return nil, 0, err
		}
		// The count is a second statement: an alert that ended between
		// the two is not to make it fewer than those read ("and -1 more").
		total = max(total, len(out))
	}
	return out, total, nil
}

// stillWhere picks, of firings f joined to rules r, those a StillQuery asks
// for, with its arguments. They are read by the index on open firings: the
// rules picked are a condition beside it (+f.rule_id), not a way into the
// index of each rule's firings, which would read every firing of theirs
// that ended too, a team's thousand rules' twelve weeks. The names go as
// one JSON list, one parameter however many there are (Postgres takes
// 65,535 parameters at most), as byRuleSet's.
func stillWhere(d dialect, q StillQuery) (string, []any) {
	where := "f.end_at IS NULL AND f.start_at <= ?"
	args := []any{q.At.Add(-q.Longer).Unix()}
	if q.Rule != "" {
		where += " AND +f.rule_id IN (SELECT id FROM rules WHERE name = ?)"
		args = append(args, q.Rule)
	}
	if len(q.Skip) > 0 {
		b, _ := json.Marshal(q.Skip)
		where += " AND r.name NOT IN (" + d.texts("?") + ")"
		args = append(args, string(b))
	}
	if q.OnlyRules {
		b, _ := json.Marshal(q.Rules)
		where += " AND +f.rule_id IN (SELECT id FROM rules WHERE name IN (" + d.texts("?") + "))"
		args = append(args, string(b))
	}
	return where, args
}
