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

// QuarterFirings are the firings of one rule, of one stone, by the same
// signals, that started in the same quarter of an hour, and how many; of
// those N, Refired is how many fired again soon after the last of their
// series resolved (a firing's refired, as the ledger marked it).
type QuarterFirings struct {
	Rule, Signals  int64
	At             time.Time
	White, Excused bool
	N, Refired     int
}

// ReadQuarters reads the firings of [from, to) by the quarter of an hour
// they started in. No firing is read whole: there is a row for each rule,
// signals, quarter and stone, however many firings there were. What it
// gives stands until the ledger says firings changed (ChangedAny).
func (l *Ledger) ReadQuarters(ctx context.Context, from, to time.Time) ([]QuarterFirings, error) {
	q := int64(Quarter / time.Second)
	rows, err := l.r.QueryContext(ctx, `SELECT f.rule_id, s.signals, f.start_at / `+strconv.FormatInt(q, 10)+`, f.white, f.excused, count(*), sum(f.refired)
		FROM firings f JOIN series s ON s.id = f.series_id WHERE f.start_at >= ? AND f.start_at < ?
		GROUP BY f.rule_id, s.signals, f.start_at / `+strconv.FormatInt(q, 10)+`, f.white, f.excused`, from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []QuarterFirings
	for rows.Next() {
		var rule, signals, bucket, white, excused, n, refired int64
		if err := rows.Scan(&rule, &signals, &bucket, &white, &excused, &n, &refired); err != nil {
			return nil, err
		}
		out = append(out, QuarterFirings{Rule: rule, Signals: signals, At: unix(bucket * q), White: white != 0, Excused: excused != 0, N: int(n), Refired: int(refired)})
	}
	return out, rows.Err()
}

// JudgeQuarters counts what ReadQuarters gave by quarter, of those in
// [from, to), each judged as ReportFor's firings are (FiringJudged): of the
// rules in says, every rule's when nil, by the record that incidents keeps
// says keep, all when nil.
func (l *Ledger) JudgeQuarters(ctx context.Context, rows []QuarterFirings, from, to time.Time, o verdict.Options, keeps func(Incident) bool,
	in func(rule string) bool) (map[time.Time]QuarterCount, error) {
	out := map[time.Time]QuarterCount{}
	err := l.judgeQuarters(ctx, rows, from, to, o, keeps, in, func(_ string, at time.Time, add QuarterCount) {
		out[at] = out[at].plus(add)
	})
	return out, err
}

// JudgeQuartersByRule is JudgeQuarters, apart for each rule, in one reading
// of the record.
func (l *Ledger) JudgeQuartersByRule(ctx context.Context, rows []QuarterFirings, from, to time.Time, o verdict.Options, keeps func(Incident) bool,
	in func(rule string) bool) (map[string]map[time.Time]QuarterCount, error) {
	out := map[string]map[time.Time]QuarterCount{}
	err := l.judgeQuarters(ctx, rows, from, to, o, keeps, in, func(rule string, at time.Time, add QuarterCount) {
		if out[rule] == nil {
			out[rule] = map[time.Time]QuarterCount{}
		}
		out[rule][at] = out[rule][at].plus(add)
	})
	return out, err
}

func (c QuarterCount) plus(d QuarterCount) QuarterCount {
	return QuarterCount{White: c.White + d.White, Black: c.Black + d.Black, Unjudged: c.Unjudged + d.Unjudged, Excused: c.Excused + d.Excused}
}

func (l *Ledger) judgeQuarters(ctx context.Context, rows []QuarterFirings, from, to time.Time, o verdict.Options, keeps func(Incident) bool,
	in func(rule string) bool, add func(rule string, at time.Time, c QuarterCount)) error {
	o.From, o.To = from, to
	table, err := l.RuleTable(ctx)
	if err != nil {
		return err
	}
	rec, err := l.record(ctx, from, to, o, keeps)
	if err != nil {
		return err
	}
	for _, r := range rows {
		name := table[r.Rule].Name
		if r.At.Before(from) || !r.At.Before(to) || in != nil && !in(name) {
			continue
		}
		var c QuarterCount
		switch {
		case r.Excused:
			c.Excused = r.N
		case r.White:
			c.White = r.N
		case l.FiringJudged(rec, o, name, r.At, r.Signals):
			c.Black = r.N
		default:
			c.Unjudged = r.N
		}
		add(name, r.At, c)
	}
	return nil
}
