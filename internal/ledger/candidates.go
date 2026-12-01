package ledger

import (
	"context"
	"slices"
	"strings"
)

// RulesWithLabels are the rules, by name, with an alert that carries one of
// the values given for a label: an incident's labels, as the names that
// match rules to incidents give them. A rule that never fired has no alert,
// and so isn't here. At most limit, in order of name; more says there were
// more.
func (l *Ledger) RulesWithLabels(ctx context.Context, labels map[string][]string, limit int) (names []string, more bool, err error) {
	var conds []string
	var args []any
	for _, k := range slices.Sorted(mapKeys(labels)) {
		if len(labels[k]) == 0 {
			continue
		}
		conds = append(conds, "(j.key = ? AND j.value IN ("+marks(len(labels[k]))+"))")
		args = append(append(args, k), anys(labels[k])...)
	}
	if len(conds) == 0 {
		return nil, false, nil
	}
	rows, err := l.r.QueryContext(ctx, `SELECT DISTINCT r.name FROM series s JOIN rules r ON r.id = s.rule_id, `+l.d.keys("s.labels", "j")+
		` WHERE `+strings.Join(conds, " OR ")+` ORDER BY r.name LIMIT ?`, append(args, limit+1)...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, false, err
		}
		names = append(names, n)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if len(names) > limit {
		names, more = names[:limit], true
	}
	return names, more, nil
}

func mapKeys[V any](m map[string][]V) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}
