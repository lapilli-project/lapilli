package ledger

import (
	"context"
	"strconv"
	"time"

	"lapilli.dev/internal/verdict"
)

// QuarterCount is how many firings of a quarter of an hour, by what the
// report says of each: caught something, caught nothing and judged, caught
// nothing and not judged (verdict.Judged.NoRecord), and, apart, excused by a
// quiet window, which the report leaves out.
type QuarterCount struct {
	White, Black, Unjudged, Excused int
}

// FiringsByQuarter counts the firings of [from, to) by the quarter of an
// hour they started in (its start, as a time), in one read, each judged as
// ReportFor's firings are (FiringJudged): of the rules in says, every rule's
// when nil, by the record that incidents keeps says keep, all when nil. No
// firing is read whole: what is counted is a row for each rule, signals,
// quarter and stone, however many firings there were.
func (l *Ledger) FiringsByQuarter(ctx context.Context, from, to time.Time, o verdict.Options, keeps func(Incident) bool,
	in func(rule string) bool) (map[time.Time]QuarterCount, error) {
	o.From, o.To = from, to
	table, err := l.RuleTable(ctx)
	if err != nil {
		return nil, err
	}
	rec, err := l.record(ctx, from, to, o, keeps)
	if err != nil {
		return nil, err
	}
	q := int64(Quarter / time.Second)
	rows, err := l.r.QueryContext(ctx, `SELECT f.rule_id, s.signals, f.start_at / `+strconv.FormatInt(q, 10)+`, f.white, f.excused, count(*)
		FROM firings f JOIN series s ON s.id = f.series_id WHERE f.start_at >= ? AND f.start_at < ?
		GROUP BY f.rule_id, s.signals, f.start_at / `+strconv.FormatInt(q, 10)+`, f.white, f.excused`, from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[time.Time]QuarterCount{}
	for rows.Next() {
		var rule, signals, bucket, white, excused, n int64
		if err := rows.Scan(&rule, &signals, &bucket, &white, &excused, &n); err != nil {
			return nil, err
		}
		name := table[rule].Name
		if in != nil && !in(name) {
			continue
		}
		at := unix(bucket * q)
		c := out[at]
		switch {
		case excused != 0:
			c.Excused += int(n)
		case white != 0:
			c.White += int(n)
		case l.FiringJudged(rec, o, name, at, signals):
			c.Black += int(n)
		default:
			c.Unjudged += int(n)
		}
		out[at] = c
	}
	return out, rows.Err()
}
