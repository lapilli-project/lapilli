package ledger

import (
	"context"
	"database/sql"
	"slices"
	"strings"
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
// every rule but those Skip names; on Longer or more by At, the ledger's
// cursor; Limit of them at most.
type StillQuery struct {
	Rule   string
	Skip   []string
	At     time.Time
	Longer time.Duration
	Limit  int
}

// StillFiring are the firings with no end that started Longer or more
// before At, the longest on first (and by id), and how many there are in
// all. Age is to At. One that started at or before the ledger's first
// replayed time was already on where the ledger begins (AtStart): it may
// have fired before. An open firing is read by the index on open firings
// alone: no firing that ended is looked at.
func (l *Ledger) StillFiring(ctx context.Context, q StillQuery) ([]StillOn, int, error) {
	if q.Limit <= 0 || q.At.IsZero() {
		return nil, 0, nil
	}
	from, err := l.ReplayedFrom(ctx)
	if err != nil {
		return nil, 0, err
	}
	where := "f.end_at IS NULL AND f.start_at <= ?"
	args := []any{q.At.Add(-q.Longer).Unix()}
	switch {
	case q.Rule != "":
		where += " AND r.name = ?"
		args = append(args, q.Rule)
	case len(q.Skip) > 0:
		marks := make([]string, len(q.Skip))
		for i, name := range q.Skip {
			marks[i] = "?"
			args = append(args, name)
		}
		where += " AND r.name NOT IN (" + strings.Join(marks, ", ") + ")"
	}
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
	}
	return out, total, nil
}
