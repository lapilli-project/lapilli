package ledger

import (
	"context"
	"encoding/json"
	"time"

	"lapilli.dev/internal/firing"
)

// RecordedFirings are the firings copied in under a source that start in
// [from, to), each under the name the source sent it by, with its labels:
// what a cloud's alarm really fired, set beside its replay
// (docs/design/inputs.md).
func (l *Ledger) RecordedFirings(ctx context.Context, source string, from, to time.Time) ([]firing.Firing, error) {
	return l.firingsWhere(ctx, `f.start_at >= ? AND f.start_at < ? AND r.source = ?`, from.Unix(), to.Unix(), source)
}

// RecordedFiringsOn are the firings source recorded that were on at any time
// from from to to, to itself included, those begun before from too, each as
// RecordedFirings gives it.
func (l *Ledger) RecordedFiringsOn(ctx context.Context, source string, from, to time.Time) ([]firing.Firing, error) {
	return l.firingsWhere(ctx, `r.source = ? AND f.start_at <= ? AND (f.end_at IS NULL OR f.end_at > ?)`, source, to.Unix(), from.Unix())
}

// firingsWhere reads the firings where picks, each as RecordedFirings gives it.
func (l *Ledger) firingsWhere(ctx context.Context, where string, args ...any) ([]firing.Firing, error) {
	rows, err := l.r.QueryContext(ctx, `SELECT r.sent, s.labels, f.start_at, f.end_at FROM firings f
		JOIN series s ON s.id = f.series_id JOIN rules r ON r.id = f.rule_id
		WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []firing.Firing
	for rows.Next() {
		var f firing.Firing
		var labels string
		var start int64
		var end *int64
		if err := rows.Scan(&f.Rule, &labels, &start, &end); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(labels), &f.Labels); err != nil {
			return nil, err
		}
		f.Start = unix(start)
		if end != nil {
			f.End = unix(*end)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// RuleFiringsOn counts the firings source recorded of the rule it sent as name
// that were on at any time from from to to, to itself included, as
// RecordedFiringsOn gives them.
func (l *Ledger) RuleFiringsOn(ctx context.Context, source, name string, from, to time.Time) (int, error) {
	var n int
	err := l.r.QueryRowContext(ctx, `SELECT count(*) FROM firings f JOIN rules r ON r.id = f.rule_id
		WHERE r.source = ? AND r.sent = ? AND f.start_at <= ? AND (f.end_at IS NULL OR f.end_at > ?)`,
		source, name, to.Unix(), from.Unix()).Scan(&n)
	return n, err
}

// Covered reports whether a source's copies cover [from, to) without a
// gap.
func (l *Ledger) Covered(ctx context.Context, source string, from, to time.Time) (bool, error) {
	spans, err := l.spans(ctx, l.r, source)
	if err != nil {
		return false, err
	}
	for _, s := range spans {
		if s[0] <= from.Unix() && s[1] >= to.Unix() {
			return true, nil
		}
	}
	return false, nil
}
