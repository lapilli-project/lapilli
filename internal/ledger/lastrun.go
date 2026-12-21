package ledger

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// LastOK is when a run of the rules that didn't fail last ended, zero before
// the first. One recorded with every rule's query failed did fail, though the
// cursor went past it. Read from the latest back, as LastFailed is.
func (l *Ledger) LastOK(ctx context.Context) (time.Time, error) {
	var finished int64
	err := l.r.QueryRowContext(ctx, `SELECT finished FROM runs
		WHERE kind IN ('backfill', 'hourly') AND error = '' ORDER BY started DESC, id DESC LIMIT 1`).Scan(&finished)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return unix(finished), nil
}

// LastFailed is the latest run of a kind that failed, and whether there is
// one: read by the runs' index on when each started, from the latest back,
// as the runs are kept (--keep).
func (l *Ledger) LastFailed(ctx context.Context, kind string) (Run, bool, error) {
	var r Run
	var started, finished, from, to int64
	err := l.r.QueryRowContext(ctx, `SELECT id, kind, started, finished, period_from, period_to, error FROM runs
		WHERE kind = ? AND error != '' ORDER BY started DESC, id DESC LIMIT 1`, kind).Scan(&r.ID, &r.Kind, &started, &finished, &from, &to, &r.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, false, nil
	}
	if err != nil {
		return Run{}, false, err
	}
	r.Started, r.Finished = unix(started), unix(finished)
	if from > 0 {
		r.From, r.To = unix(from), unix(to)
	}
	return r, true, nil
}
