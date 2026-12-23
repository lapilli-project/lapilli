package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// An alarm and its history, one rule (docs/design/alarms.md): a cloud's
// alarm Lapilli doesn't replay, read through --alarms SOURCE=URL, is judged
// by what really fired, its history copied in under SOURCE. The recorded
// rule of that history is the alarm's: named as the alarm is judged, not
// apart from it. Nothing in the ledger's schema changes: rules.source and
// rules.sent say it, as for every recorded rule.

// AlarmID is the label a recipe gives each firing with its alarm's own ID:
// what ties the history to the alarm, whatever it is named.
const AlarmID = "alarm_id"

// AlarmKey is what an alarm's ID is compared by: a Google policy's name by
// the policy alone (alertPolicies/ID), as one place names its project by
// ID and another by number, and --alarms names the one project; every
// other ID as it is.
func AlarmKey(id string) string { return verdict.AlarmKey(id) }

// alarmIs is an SQL condition on an alarm_id, v, being the alarm of the
// ID given as ?id, or, for a Google policy, of the key given as ?key, with
// its project named either way: through series_alarm and notified_alarm,
// the policy's names a range of them.
func alarmIs(d dialect, v, id, key string) string {
	p, is := d.alarmPrefix(v), v+" = "+id
	if d == postgres {
		is = p + " = " + d.alarmPrefix(id) + " AND " + is
	}
	return "((" + is + ") OR (" + key + " != " + id + " AND " + p + " >= 'projects/' AND " + p + " < 'projects0' AND substr(" + v +
		", " + d.strpos(v, "'/alertPolicies/'") + " + 1) = " + key + "))"
}

// A Tie is an alarm and the rule its history is copied in as.
type Tie struct {
	// Source is the --alarms source the alarm is read under, and its
	// history copied in under.
	Source string `json:"source"`
	// Rule is the name the alarm is judged under.
	Rule string `json:"rule"`
	// ID is the alarm's own, and Name the name its recipe gives it.
	ID   string `json:"id"`
	Name string `json:"name"`
	// Severity is the alarm's now, as its recipe labels its firings: a
	// history whose severity changed is two recorded rules of its ID.
	Severity string `json:"severity,omitempty"`
	// NewRelic is a New Relic condition's: its two priorities share its ID
	// and its name, and are told apart by Severity (docs/design/newrelic.md).
	NewRelic bool `json:"-"`
}

// nrSeverity is a severity as New Relic's two priorities are told apart:
// its warning is written warning in one place and high in another.
func nrSeverity(s string) string {
	s = strings.ToLower(s)
	if s == "high" {
		return "warning"
	}
	return s
}

// tieSuffix is what a tie's ID and name are keyed by besides them.
func (x Tie) tieSuffix() string {
	if x.NewRelic {
		return "\x00" + nrSeverity(x.Severity)
	}
	return ""
}

// Untied is why an alarm read through --alarms has no history tied to it,
// by the name it is judged under.
type Untied map[string]string

// Why an alarm has no history tied to it.
const (
	UntiedShared   = "another alarm read under its source has its name, and its history doesn't say which of the two it is"
	UntiedPolicy   = "its policy has several conditions, and a policy's alerts don't say which of them opened them"
	UntiedTwo      = "more than one rule of its source's history is tied to it, so which is its isn't known"
	UntiedNone     = "no history is copied in for it: copy its source's in with recipes/firings"
	UntiedReplayed = "" // a PromQL alarm: judged by its replay, its history apart
)

// TieKey is what an alarm read through --alarms is tied by: its ID, and
// the name its recipe gives it (Google's policy's display name, every
// other cloud's alarm's own). ok is false for an alarm Lapilli replays,
// judged by its replay, and for every rule that isn't a cloud's alarm read
// through --alarms.
func TieKey(r rules.Rule) (id, name string, ok bool) {
	if r.NRQL != nil {
		// A New Relic condition is judged by its replay, its history apart,
		// unless it isn't replayed: then by what really fired, under the
		// name its incidents have.
		if r.Namespace == "" || r.Unsupported == "" {
			return "", "", false
		}
		return r.NRQL.ID, r.AlertName(), r.NRQL.ID != ""
	}
	if r.Monitor != nil {
		// A Datadog monitor likewise: its document's source is its ID.
		if r.Namespace == "" || r.Unsupported == "" {
			return "", "", false
		}
		return r.Source, r.AlertName(), true
	}
	if r.Cloud == "" || r.Namespace == "" || r.Expr != "" {
		return "", "", false
	}
	name = r.Name
	if r.Cloud == "google" {
		name = r.Group // the policy's display name
	}
	return r.Source, name, true
}

// TiesOf are the ties a version's rules make, and why each alarm that is
// read through --alarms and isn't replayed has none: a name two alarms
// share ties neither by name, an ID two rules share (a policy's
// conditions, PromQL ones too) ties none.
func TiesOf(rs []rules.Rule, names []string) ([]Tie, Untied) {
	type key struct{ source, v string }
	ids, byName := map[key]int{}, map[key]int{}
	var cand []Tie
	for i, r := range rs {
		if r.Cloud != "" && r.Namespace != "" {
			// Every condition of a policy; a New Relic condition's two
			// priorities are two alarms, told apart by their severity.
			id := r.Source
			if c := r.NRQL; c != nil {
				id = c.ID + "\x00" + c.Priority
			}
			ids[key{r.Namespace, id}]++
		}
		id, name, ok := TieKey(r)
		if !ok || i >= len(names) || names[i] == "" {
			continue
		}
		sev := r.Labels["severity"]
		if sev == "" {
			sev = r.Says.Severity // a Google policy's that isn't PromQL
		}
		t := Tie{Source: r.Namespace, Rule: names[i], ID: id, Name: name, Severity: sev, NewRelic: r.NRQL != nil}
		cand = append(cand, t)
		byName[key{r.Namespace, strings.ToLower(name) + t.tieSuffix()}]++
	}
	var out []Tie
	untied := Untied{}
	for _, c := range cand {
		idKey := c.ID
		if c.NewRelic {
			idKey += c.tieSuffix()
		}
		if ids[key{c.Source, idKey}] > 1 {
			untied[c.Rule] = UntiedPolicy
			continue
		}
		if byName[key{c.Source, strings.ToLower(c.Name) + c.tieSuffix()}] > 1 {
			c.Name = "" // tied by its ID alone, where its history gives one
		}
		out = append(out, c)
	}
	return out, untied
}

// ties are the latest version's, worked out once a version, and the
// names its rules are judged under.
type ties struct {
	sync.Mutex
	version int64
	list    []Tie
	untied  Untied
	names   []string
}

// reader reads the ledger: in a write, or apart from one.
type reader interface {
	querier
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// latestTies are the ties of the latest version: its alarms', and those
// of its rules judged from Grafana's own alert state history
// (grafanaTies), which aren't kept with it.
func (l *Ledger) latestTies(ctx context.Context, q reader) ([]Tie, Untied, error) {
	var id int64
	var docText, names string
	err := q.QueryRowContext(ctx, "SELECT id, docs, names FROM versions ORDER BY since DESC, id DESC LIMIT 1").Scan(&id, &docText, &names)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	list, untied, ns, err := l.versionTies(ctx, q, id, docText, names)
	if err != nil {
		return nil, nil, err
	}
	more, err := l.grafanaTies(ctx, q, ns)
	if err != nil {
		return nil, nil, err
	}
	return slices.Concat(list, more), untied, nil
}

// versionTies are the ties a version's alarms make, worked out once a
// version, and the names its rules are judged under.
func (l *Ledger) versionTies(ctx context.Context, q reader, id int64, docText, names string) ([]Tie, Untied, []string, error) {
	l.ties.Lock()
	defer l.ties.Unlock()
	if l.ties.version == id {
		return l.ties.list, l.ties.untied, l.ties.names, nil
	}
	var refs []docRef
	var ns []string
	if err := json.Unmarshal([]byte(docText), &refs); err != nil {
		return nil, nil, nil, err
	}
	if err := json.Unmarshal([]byte(names), &ns); err != nil {
		return nil, nil, nil, err
	}
	// Only a version that reads alarms through --alarms makes ties.
	alarms := false
	for _, r := range refs {
		alarms = alarms || r.Namespace != ""
	}
	var list []Tie
	untied := Untied{}
	if alarms {
		docs, err := l.docsIn(ctx, q, refs)
		if err != nil {
			return nil, nil, nil, err
		}
		rs, err := rules.FromDocs(docs)
		if err != nil || len(rs) != len(ns) {
			return nil, nil, ns, nil // read afresh by serve, which names it again
		}
		list, untied = TiesOf(rs, ns)
	}
	l.ties.version, l.ties.list, l.ties.untied, l.ties.names = id, list, untied, ns
	return list, untied, ns, nil
}

// heldBy are a source's recorded rules, each with the one alarm ID its
// alerts carry, "" for none; many says they carry more than one. last is
// when its latest firing began. apart is, for a rule tied to an alarm at
// its severity now, the latest firing's of the alarm's history held apart
// at another severity.
type heldBy struct {
	id                          int64
	name, sent, severity, alarm string
	many                        bool
	series                      int
	last, apart                 int64
}

// recordedOf are the recorded rules of the sources ties are of.
func (l *Ledger) recordedOf(ctx context.Context, q reader, sources map[string]bool) (map[string][]heldBy, error) {
	out := map[string][]heldBy{}
	for src := range sources {
		rows, err := q.QueryContext(ctx, `SELECT r.id, r.name, r.sent, r.severity, count(s.id),
				count(DISTINCT `+l.d.text("s.labels", AlarmID)+`), coalesce(min(`+l.d.text("s.labels", AlarmID)+`), ''),
				coalesce((SELECT max(f.start_at) FROM firings f WHERE f.rule_id = r.id), 0)
			FROM rules r LEFT JOIN series s ON s.rule_id = r.id WHERE r.source = ? AND r.source != '' GROUP BY r.id`, src)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var h heldBy
			var ids int
			if err := rows.Scan(&h.id, &h.name, &h.sent, &h.severity, &h.series, &ids, &h.alarm, &h.last); err != nil {
				rows.Close()
				return nil, err
			}
			h.many = ids > 1
			out[src] = append(out[src], h)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// tied are, for ties, the recorded rule each is: by the alarm's ID where
// the history labels its alerts with one, by name where it gives none.
// Two rules tied to one alarm tie neither. It gives the recorded rule's id
// by the name the alarm is judged under, and why each tie that isn't made
// isn't.
func (l *Ledger) tied(ctx context.Context, q reader, list []Tie) (map[string]heldBy, Untied, error) {
	if len(list) == 0 {
		return nil, nil, nil
	}
	sources := map[string]bool{}
	for _, x := range list {
		sources[x.Source] = true
	}
	held, err := l.recordedOf(ctx, q, sources)
	if err != nil {
		return nil, nil, err
	}
	byID, byName := map[string]string{}, map[string]string{}
	for _, x := range list {
		if x.ID != "" {
			byID[x.Source+"\x00"+AlarmKey(x.ID)+x.tieSuffix()] = x.Rule
		}
		if x.Name != "" {
			byName[x.Source+"\x00"+x.Name+x.tieSuffix()] = x.Rule
		}
	}
	found := map[string][]heldBy{}
	for src, hs := range held {
		for _, h := range hs {
			var rule string
			switch {
			case src == GrafanaSource:
				// Grafana's history is of its rules by name: an alert's
				// alarm_id is a label of its own.
				rule = byName[src+"\x00"+h.sent]
			case h.many:
				continue // the alerts of two alarms
			case h.alarm != "":
				rule = byID[src+"\x00"+AlarmKey(h.alarm)]
				if rule == "" {
					// A New Relic condition's, by its priority.
					rule = byID[src+"\x00"+AlarmKey(h.alarm)+"\x00"+nrSeverity(h.severity)]
				}
				if rule == "" {
					// Azure's ids are compared in any letter case.
					for k, v := range byID {
						if strings.EqualFold(k, src+"\x00"+AlarmKey(h.alarm)) {
							rule = v
						}
					}
				}
			default:
				rule = byName[src+"\x00"+h.sent]
				if rule == "" {
					rule = byName[src+"\x00"+h.sent+"\x00"+nrSeverity(h.severity)]
				}
			}
			if rule != "" {
				found[rule] = append(found[rule], h)
			}
		}
	}
	out, untied := map[string]heldBy{}, Untied{}
	for _, x := range list {
		hs := found[x.Rule]
		if len(hs) > 1 && x.Name != "" {
			// An alarm renamed: the history under its name now is its.
			if named := slices.DeleteFunc(slices.Clone(hs), func(h heldBy) bool { return h.sent != x.Name }); len(named) == 1 {
				hs = named
			}
		}
		if len(hs) > 1 && x.Severity != "" {
			// Its severity changed: the history at its severity now is its,
			// the rest held apart, and said when it last fired (TieState).
			if same := slices.DeleteFunc(slices.Clone(hs), func(h heldBy) bool { return !strings.EqualFold(h.severity, x.Severity) }); len(same) == 1 {
				for _, h := range hs {
					if h.id != same[0].id {
						same[0].apart = max(same[0].apart, h.last)
					}
				}
				hs = same
			}
		}
		switch {
		case len(hs) == 1:
			out[x.Rule] = hs[0]
		case x.Source == GrafanaSource:
			// Nothing copied in for it yet, as it hasn't fired; or two of
			// its name, at two severities: not replayed, with no record.
		case len(hs) > 1:
			untied[x.Rule] = UntiedTwo
		case x.Name == "":
			untied[x.Rule] = UntiedShared
		default:
			untied[x.Rule] = UntiedNone
		}
	}
	return out, untied, nil
}

// tie names each recorded rule tied to an alarm as the alarm is judged,
// and gives the names so held, which yield leaves. An empty rule of that
// name, made for the alarm by a run, goes; a recorded rule holding it is
// named apart first.
func (l *Ledger) tie(t *txn, list []Tie) (map[string]bool, error) {
	found, _, err := l.tied(t.ctx, t, list)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	keep := map[string]bool{}
	claimed := map[string]bool{}
	for rule := range found {
		claimed[rule] = true
	}
	for rule, h := range found {
		keep[rule] = true
		if h.name == rule {
			continue
		}
		var other int64
		var source, grp, unsupported string
		var series int
		err := t.QueryRowContext(t.ctx, "SELECT r.id, r.source, r.grp, r.unsupported, (SELECT count(*) FROM series WHERE rule_id = r.id) FROM rules r WHERE r.name = ?", rule).
			Scan(&other, &source, &grp, &unsupported, &series)
		carry := false
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return nil, err
		case source == "" && series == 0:
			// What a run kept of the alarm, with nothing judged under it:
			// what it said of it, its group and why it isn't replayed, goes
			// with the name.
			if _, err := t.ExecContext(t.ctx, "DELETE FROM rules WHERE id = ?", other); err != nil {
				return nil, err
			}
			t.idsChanged, carry = true, true
		case source == "":
			delete(keep, rule) // a rule that fired under the name: not tied
			continue
		default:
			var sent, sev string
			if err := t.QueryRowContext(t.ctx, "SELECT sent, severity FROM rules WHERE id = ?", other).Scan(&sent, &sev); err != nil {
				return nil, err
			}
			name, err := l.freeName(t, source, recordedKey{sent, sev}, claimed)
			if err != nil {
				return nil, err
			}
			if err := l.rename(t, other, rule, name); err != nil {
				return nil, err
			}
		}
		if err := l.rename(t, h.id, h.name, rule); err != nil {
			return nil, err
		}
		if carry {
			if _, err := t.ExecContext(t.ctx, "UPDATE rules SET grp = ?, unsupported = ? WHERE id = ?", grp, unsupported, h.id); err != nil {
				return nil, err
			}
		}
	}
	return keep, nil
}

// rename names a rule anew, and what people kept about it under its old
// name goes with it.
func (l *Ledger) rename(t *txn, id int64, was, name string) error {
	if _, err := t.ExecContext(t.ctx, "UPDATE rules SET name = ? WHERE id = ?", name, id); err != nil {
		return err
	}
	for _, q := range []string{
		t.d.pick("UPDATE OR IGNORE notes SET rule = ? WHERE rule = ?",
			"UPDATE notes SET rule = ?1 WHERE rule = ?2 AND NOT EXISTS (SELECT 1 FROM notes n WHERE n.rule = ?1)"),
		"UPDATE tasks SET rule = ? WHERE rule = ?",
		"UPDATE comments SET on_key = ? WHERE on_kind = 'rule' AND on_key = ?",
	} {
		if _, err := t.ExecContext(t.ctx, q, name, was); err != nil {
			return err
		}
	}
	if t.gone == nil {
		t.gone = map[string]bool{}
	}
	t.gone[was] = true
	delete(t.rules, was)
	t.rules[name] = id
	t.all, t.recorded, t.idsChanged = true, true, true
	return nil
}

// TieState is what the ledger has of an alarm and its history: the
// source's rule tied to it, and the weeks its source's copies cover.
type TieState struct {
	Source string
	// Since and To are what the source's copies cover without a gap, up to
	// the end of the latest period copied in (Coverage): an alarm's record
	// covers the weeks between. Of a rule left out of the copies for a
	// while (LeaveOut), what they cover of it: from the end of the latest
	// such period, or, while it is left out, up to its start.
	Since, To int64
	// Out is, while the rule is left out of the source's copies
	// (LeaveOut), as of the latest of them, when that began: 0 otherwise.
	Out int64
	// Apart is when the latest firing of the alarm's history held apart
	// at another severity began: its severity changed. 0 for none.
	Apart int64
	// Why is why an alarm has no history tied to it, when it hasn't.
	Why string
}

// Ties are, by the name each alarm read through --alarms and not replayed
// is judged under, its history tied to it, or why none is.
func (l *Ledger) Ties(ctx context.Context) (map[string]TieState, error) {
	return l.tiesOf(ctx, nil)
}

// TieOf is Ties of one rule, by its name, alone: what is read of the
// periods rules were left out of their source's copies is that rule's.
func (l *Ledger) TieOf(ctx context.Context, name string) (TieState, bool, error) {
	ties, err := l.tiesOf(ctx, &name)
	st, ok := ties[name]
	return st, ok, err
}

// tiesOf are Ties, of the rule of name alone when it isn't nil.
func (l *Ledger) tiesOf(ctx context.Context, name *string) (map[string]TieState, error) {
	out := map[string]TieState{}
	list, untied, err := l.latestTies(ctx, l.r)
	if err != nil || (len(list) == 0 && len(untied) == 0) {
		return out, err
	}
	if name != nil {
		list = slices.DeleteFunc(list, func(x Tie) bool { return x.Rule != *name })
		if w, ok := untied[*name]; ok {
			untied = Untied{*name: w}
		} else {
			untied = nil
		}
	}
	found, why, err := l.tied(ctx, l.r, list)
	if err != nil {
		return nil, err
	}
	type cover struct {
		spans [][2]int64
		// out are the periods its rules were left out of them, by the name
		// the source sends each by.
		out map[string][][2]int64
	}
	covers := map[string]cover{}
	for rule, h := range found {
		src := ""
		for _, x := range list {
			if x.Rule == rule {
				src = x.Source
			}
		}
		if h.name != rule {
			if src != GrafanaSource {
				why[rule] = UntiedNone // not yet named as the alarm: the next copy or version names it
			}
			continue
		}
		c, ok := covers[src]
		if !ok {
			if c.spans, err = l.spans(ctx, l.r, src); err != nil {
				return nil, err
			}
			if name != nil {
				// One rule's periods alone.
				var ps [][2]int64
				if ps, err = l.leftOutOf(ctx, l.r, src, h.sent); err == nil && len(ps) > 0 {
					c.out = map[string][][2]int64{h.sent: ps}
				}
			} else {
				c.out, err = l.leftOut(ctx, l.r, src)
			}
			if err != nil {
				return nil, err
			}
			covers[src] = c
		}
		st := TieState{Source: src, Apart: h.apart}
		// A period the rule was left out of the copies is none of its
		// record: no gap, and none of those, since Since.
		left := c.out[h.sent]
		if own := without(c.spans, left); len(own) > 0 {
			st.Since, st.To = own[len(own)-1][0], own[len(own)-1][1]
		}
		if n, m := len(c.spans), len(left); n > 0 && m > 0 && left[m-1][1] >= c.spans[n-1][1] {
			st.Out = left[m-1][0]
		}
		out[rule] = st
	}
	for rule, w := range untied {
		out[rule] = TieState{Why: w}
	}
	for rule, w := range why {
		if _, ok := out[rule]; !ok {
			out[rule] = TieState{Why: w}
		}
	}
	return out, nil
}

// docsIn reads a version's documents.
func (l *Ledger) docsIn(ctx context.Context, q querier, refs []docRef) ([]rules.Doc, error) {
	out := make([]rules.Doc, 0, len(refs))
	for _, r := range refs {
		var z []byte
		if err := q.QueryRowContext(ctx, "SELECT data FROM docs WHERE hash = ?", r.Hash).Scan(&z); err != nil {
			return nil, fmt.Errorf("the document of %s: %w", r.Source, err)
		}
		var data []byte
		if err := ungz(z, &data); err != nil {
			return nil, err
		}
		out = append(out, rules.Doc{Source: r.Source, API: r.API, Data: data, Namespace: r.Namespace, Logs: r.Logs})
	}
	return out, nil
}
