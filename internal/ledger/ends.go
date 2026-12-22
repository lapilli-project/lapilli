package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"
)

// RuleStart is a rule and when one of its firings started, to the second.
type RuleStart struct {
	Rule  string
	Start int64 // Unix seconds
}

// FiringEnds are when the firings of each rule that started at each time
// were resolved, read in one query (docs/design/lists.md): the latest end of
// the rule's alerts that started then, those that caught something before
// the others; the zero time where one is still on. A pair with no firing
// kept isn't in the answer.
func (l *Ledger) FiringEnds(ctx context.Context, at []RuleStart) (map[RuleStart]time.Time, error) {
	out := map[RuleStart]time.Time{}
	if len(at) == 0 {
		return out, nil
	}
	want := map[RuleStart]bool{}
	var names []string
	var starts []int64
	for _, x := range at {
		want[x] = true
		if !slices.Contains(names, x.Rule) {
			names = append(names, x.Rule)
		}
		if !slices.Contains(starts, x.Start) {
			starts = append(starts, x.Start)
		}
	}
	n, err := json.Marshal(names)
	if err != nil {
		return nil, err
	}
	s, err := json.Marshal(starts)
	if err != nil {
		return nil, err
	}
	rows, err := l.r.QueryContext(ctx, `SELECT r.name, f.start_at, f.end_at, f.white FROM firings f JOIN rules r ON r.id = f.rule_id
		WHERE f.start_at IN (`+l.d.ints("?")+`) AND r.name IN (`+l.d.texts("?")+`)`, string(s), string(n))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	white := map[RuleStart]bool{}
	for rows.Next() {
		var x RuleStart
		var end sql.NullInt64
		var w int
		if err := rows.Scan(&x.Rule, &x.Start, &end, &w); err != nil {
			return nil, err
		}
		if !want[x] {
			continue
		}
		was, seen := out[x]
		switch {
		case !seen || w != 0 && !white[x]:
			out[x], white[x] = fromNull(end), w != 0
		case w == 0 && white[x] || was.IsZero():
		case !end.Valid || fromNull(end).After(was):
			out[x] = fromNull(end)
		}
	}
	return out, rows.Err()
}
