package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"time"

	"lapilli.dev/internal/graph"
	"lapilli.dev/internal/verdict"
)

// Setting is a judging setting changed through the UI.
type Setting struct {
	Value   string
	Updated time.Time
	By      string
}

// Settings are the judging settings changed through the UI, by name.
func (l *Ledger) Settings(ctx context.Context) (map[string]Setting, error) {
	return settingsOf(ctx, l.r)
}

// settingsOf reads the settings changed through the UI, as Settings, or
// within a write.
func settingsOf(ctx context.Context, q reader) (map[string]Setting, error) {
	rows, err := q.QueryContext(ctx, "SELECT key, value, updated, updated_by FROM settings")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Setting{}
	for rows.Next() {
		var k string
		var s Setting
		var at int64
		if err := rows.Scan(&k, &s.Value, &at, &s.By); err != nil {
			return nil, err
		}
		s.Updated = unix(at)
		out[k] = s
	}
	return out, rows.Err()
}

// SetSettings changes judging settings; an empty value goes back to the
// one the command line gives.
func (l *Ledger) SetSettings(ctx context.Context, values map[string]string, by string) error {
	return l.write(ctx, func(t *txn) error { return putSettings(t, values, by, true) })
}

// putSettings changes judging settings within a write, each noted in the
// activity log with its before and after when logged; else the caller
// notes them, as it says them.
func putSettings(t *txn, values map[string]string, by string, logged bool) error {
	now := time.Now().Unix()
	for k, v := range values {
		var was string
		err := t.QueryRowContext(t.ctx, "SELECT value FROM settings WHERE key = ?", k).Scan(&was)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if was == v {
			continue
		}
		if v == "" {
			_, err = t.ExecContext(t.ctx, "DELETE FROM settings WHERE key = ?", k)
		} else {
			_, err = t.ExecContext(t.ctx, `INSERT INTO settings (key, value, updated, updated_by) VALUES (?, ?, ?, ?)
				ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated = excluded.updated, updated_by = excluded.updated_by`,
				k, v, now, by)
		}
		if err != nil {
			return err
		}
		if logged {
			if err := change(t, by, "setting "+k, was, v); err != nil {
				return err
			}
		}
	}
	return nil
}

// pruneChanges is the step of Prune that drops the activity log's changes,
// by the time PruneKeeping keeps it to.
const pruneChanges = "DELETE FROM changes WHERE id IN (SELECT id FROM changes WHERE at < ? LIMIT 5000)"

// Change is a change made through the UI or API.
type Change struct {
	At            time.Time
	By, What      string
	Before, After string
}

// Changes are the latest changes, the latest first.
func (l *Ledger) Changes(ctx context.Context, limit int) ([]Change, error) {
	return l.changesWhere(ctx, "", limit)
}

// SettingChanges are the latest changes of the settings, the latest first:
// asked for apart from the others, which, however many one person makes
// (notes, comments, verdicts), don't push an admin's off what the Settings
// page shows.
func (l *Ledger) SettingChanges(ctx context.Context, limit int) ([]Change, error) {
	return l.changesWhere(ctx, "WHERE what LIKE 'setting %'", limit)
}

// changesWhere are the latest changes where says, the latest first.
func (l *Ledger) changesWhere(ctx context.Context, where string, limit int) ([]Change, error) {
	rows, err := l.r.QueryContext(ctx, "SELECT at, by, what, before, after FROM changes "+where+" ORDER BY at DESC, id DESC LIMIT ?", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Change
	for rows.Next() {
		var c Change
		var at int64
		if err := rows.Scan(&at, &c.By, &c.What, &c.Before, &c.After); err != nil {
			return nil, err
		}
		c.At = unix(at)
		out = append(out, c)
	}
	return out, rows.Err()
}

// Runs are the latest runs, the latest first.
func (l *Ledger) Runs(ctx context.Context, limit int) ([]Run, error) {
	rows, err := l.r.QueryContext(ctx, `SELECT id, kind, started, finished, period_from, period_to, firings, failed, error
		FROM runs ORDER BY started DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Run
	for rows.Next() {
		var r Run
		var started, finished, from, to int64
		var failed string
		if err := rows.Scan(&r.ID, &r.Kind, &started, &finished, &from, &to, &r.Firings, &failed, &r.Error); err != nil {
			return nil, err
		}
		r.Started, r.Finished = unix(started), unix(finished)
		if from > 0 {
			r.From, r.To = unix(from), unix(to)
		}
		if err := json.Unmarshal([]byte(failed), &r.Failed); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Result is something worked out with Prometheus over a period: the
// suggestions of a week, a review of a change to the rules.
type Result struct {
	ID       int64
	Kind     string
	At       time.Time
	From, To time.Time
	body     []byte
}

// Decode reads the result into v.
func (r Result) Decode(v any) error { return ungz(r.body, v) }

// AddResult keeps a result.
func (l *Ledger) AddResult(ctx context.Context, kind string, at, from, to time.Time, v any) error {
	z, err := gz(v)
	if err != nil {
		return err
	}
	return l.write(ctx, func(t *txn) error {
		_, err := t.ExecContext(t.ctx, "INSERT INTO results (kind, at, period_from, period_to, body) VALUES (?, ?, ?, ?, ?)",
			kind, at.Unix(), from.Unix(), to.Unix(), z)
		return err
	})
}

// Results are the latest results of a kind, the latest first.
func (l *Ledger) Results(ctx context.Context, kind string, limit int) ([]Result, error) {
	return l.results(ctx, "SELECT id, kind, at, period_from, period_to, body FROM results WHERE kind = ? ORDER BY at DESC, id DESC LIMIT ?", kind, limit)
}

// ReplaceResult keeps a result in place of those of its kind kept for the
// same period's start.
func (l *Ledger) ReplaceResult(ctx context.Context, kind string, at, from, to time.Time, v any) error {
	z, err := gz(v)
	if err != nil {
		return err
	}
	return l.write(ctx, func(t *txn) error {
		if _, err := t.ExecContext(t.ctx, "DELETE FROM results WHERE kind = ? AND period_from = ?", kind, from.Unix()); err != nil {
			return err
		}
		_, err := t.ExecContext(t.ctx, "INSERT INTO results (kind, at, period_from, period_to, body) VALUES (?, ?, ?, ?, ?)",
			kind, at.Unix(), from.Unix(), to.Unix(), z)
		return err
	})
}

// DeleteResults takes away the results of a kind kept for the period
// starting at from.
func (l *Ledger) DeleteResults(ctx context.Context, kind string, from time.Time) error {
	return l.write(ctx, func(t *txn) error {
		_, err := t.ExecContext(t.ctx, "DELETE FROM results WHERE kind = ? AND period_from = ?", kind, from.Unix())
		return err
	})
}

// ByPeriod are, of the results of a kind for periods from since on, the
// latest for each period's start, the latest period first.
func (l *Ledger) ByPeriod(ctx context.Context, kind string, since time.Time) ([]Result, error) {
	return l.results(ctx, `SELECT id, kind, at, period_from, period_to, body FROM (
			SELECT *, row_number() OVER (PARTITION BY period_from ORDER BY at DESC, id DESC) AS n
			FROM results WHERE kind = ? AND period_from >= ?) AS latest
		WHERE n = 1 ORDER BY period_from DESC`, kind, since.Unix())
}

// ForPeriod is the latest result of a kind for the period starting at from;
// ok is false when there is none.
func (l *Ledger) ForPeriod(ctx context.Context, kind string, from time.Time) (r Result, ok bool, err error) {
	rs, err := l.results(ctx, "SELECT id, kind, at, period_from, period_to, body FROM results WHERE kind = ? AND period_from = ? ORDER BY at DESC, id DESC LIMIT 1",
		kind, from.Unix())
	if err != nil || len(rs) == 0 {
		return Result{}, false, err
	}
	return rs[0], true, nil
}

func (l *Ledger) results(ctx context.Context, q string, args ...any) ([]Result, error) {
	rows, err := l.r.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Result
	for rows.Next() {
		var r Result
		var at, from, to int64
		if err := rows.Scan(&r.ID, &r.Kind, &at, &from, &to, &r.body); err != nil {
			return nil, err
		}
		r.At, r.From, r.To = unix(at), unix(from), unix(to)
		out = append(out, r)
	}
	return out, rows.Err()
}

// JudgeAll gives every firing in the ledger its stones again, a week at a
// time so that other writes get their turn: after a change to the
// settings that decide them. done is told how far it has got.
func (l *Ledger) JudgeAll(ctx context.Context, o verdict.Options, done func(float64)) error {
	var lo, hi sql.NullInt64
	if err := l.r.QueryRowContext(ctx, `SELECT min(t), max(t) FROM (SELECT start_at AS t FROM firings
		UNION ALL SELECT start_at FROM incidents) AS starts`).Scan(&lo, &hi); err != nil || !lo.Valid {
		return err
	}
	const week = 7 * 86400
	for at := lo.Int64; at <= hi.Int64; at += week {
		end := min(at+week-1, hi.Int64)
		if err := l.write(ctx, func(t *txn) error { return l.judge(t, at, end, o) }); err != nil {
			return err
		}
		if done != nil {
			done(float64(end-lo.Int64+1) / float64(hi.Int64-lo.Int64+1))
		}
	}
	return nil
}

// Prune drops what started before a time: firings, impact windows, runs,
// results, changes, notifications, mutes and the periods rules were left
// out of their sources' copies. Incidents written down are kept, and so is
// a replayed alert still on, with people's verdict of it: the next run
// continues it from its start, as it does any (docs/design/longfirings.md).
// It deletes a few thousand rows at a time, so other writes get their turn,
// and gives the space back a little at a time.
func (l *Ledger) Prune(ctx context.Context, before time.Time) error {
	return l.PruneKeeping(ctx, before, before)
}

// PruneKeeping is Prune with the activity log (changes) kept apart: its
// changes made before activity go, none with activity zero
// (docs/design/serveops.md, "The activity log"). The rest goes before
// before, as Prune drops it.
func (l *Ledger) PruneKeeping(ctx context.Context, before, activity time.Time) error {
	at := before.Unix()
	steps := []string{
		// A replayed alert still on is kept, however long ago it started:
		// a run ends it once it no longer finds it on, or its rule is gone,
		// so there are no more of them than alerts on. A recorded one goes
		// with the rest: only its source ends it, and a source that stopped
		// writing, or wrote one with no end into a period long past, would
		// keep it on, and growing, for good.
		"DELETE FROM firings WHERE id IN (SELECT id FROM firings WHERE start_at < ? AND (end_at IS NOT NULL OR rule_id IN (SELECT id FROM rules WHERE source != '')) LIMIT 5000)",
		// People's verdicts with their firings, and those on no firing
		// once their start is as old.
		"DELETE FROM verdicts WHERE id IN (SELECT v.id FROM verdicts v WHERE v.start_at < ? AND NOT EXISTS (SELECT 1 FROM firings f WHERE f.series_id = v.series_id AND f.start_at = v.start_at) LIMIT 5000)",
		"DELETE FROM catches WHERE incident_id IN (SELECT id FROM incidents WHERE origin = 'impact' AND end_at < ? LIMIT 5000)",
		"DELETE FROM incidents WHERE id IN (SELECT id FROM incidents WHERE origin = 'impact' AND end_at < ? AND id NOT IN (SELECT incident_id FROM catches) LIMIT 5000)",
		// What people did, as firings are: the pages, the changes read and the
		// workloads their pods belonged to, once past it.
		"DELETE FROM response_rules WHERE sent_at < ?",
		"DELETE FROM responses WHERE sent_at < ?",
		"DELETE FROM rollouts WHERE at < ?",
		"DELETE FROM rollout_spans WHERE to_at < ?",
		"DELETE FROM rollout_retries WHERE to_at < ?",
		"DELETE FROM rollout_owners WHERE seen_at < ?",
		// The service graph, as firings are: its edges by their hour, and the
		// spans it was read over and to be read again.
		l.d.pick("DELETE FROM edges WHERE rowid IN (SELECT rowid FROM edges WHERE hour < ? LIMIT 5000)",
			"DELETE FROM edges WHERE (hour, from_svc, to_svc) IN (SELECT hour, from_svc, to_svc FROM edges WHERE hour < ? LIMIT 5000)"),
		"DELETE FROM edge_spans WHERE to_at < ?",
		"DELETE FROM edge_retries WHERE to_at < ?",
		"DELETE FROM runs WHERE id IN (SELECT id FROM runs WHERE started < ? LIMIT 5000)",
		"DELETE FROM results WHERE id IN (SELECT id FROM results WHERE at < ? LIMIT 5000)",
		"DELETE FROM link_answers WHERE id IN (SELECT id FROM link_answers WHERE time_at < ? LIMIT 5000)",
		pruneChanges,
		// A window --config declares stays while it does: the file would make
		// it again, and tell of it, each time.
		"DELETE FROM windows WHERE id IN (SELECT id FROM windows WHERE declared = 0 AND ((every = '' AND end_at < ?1) OR (every != '' AND until_at < ?1)) LIMIT 5000)",
		// A marked window made in the UI, or found by an expression, once
		// its last occurrence is over, which a repeat's is up to 33 days
		// after its until (31 days long, from the end of its day): until
		// then, its firings are kept, and its kind with them. The marked
		// file's and --config's are theirs.
		"DELETE FROM marked WHERE id IN (SELECT id FROM marked WHERE origin IN ('ui', 'expr') AND ((every = '' AND end_at < ?1) OR (every != '' AND until_at + 2851200 < ?1)) LIMIT 5000)",
		"DELETE FROM outbox WHERE id IN (SELECT id FROM outbox WHERE created < ?1 LIMIT 5000)",
		// Their alerts go with them.
		"DELETE FROM notifications WHERE id IN (SELECT id FROM notifications WHERE at < ?1 LIMIT 5000)",
		// What the model worked out, as firings are (what each firing reached
		// goes with it).
		"DELETE FROM routed WHERE id IN (SELECT id FROM routed WHERE at < ?1 LIMIT 5000)",
		// And the mutes, as the notifications.
		"DELETE FROM mutes WHERE id IN (SELECT id FROM mutes WHERE last_at < ?1 LIMIT 5000)",
		// A source nothing was written to since is forgotten.
		"DELETE FROM sources WHERE written < ?",
		// And what its copies covered.
		"DELETE FROM meta WHERE key > 'copied.' AND key < 'copied/' AND substr(key, 8) NOT IN (SELECT name FROM sources WHERE written >= ?)",
		// The periods a rule was left out of its source's copies, once over
		// before it, as the firings beside them are.
		"DELETE FROM left_out WHERE id IN (SELECT id FROM left_out WHERE to_at < ?1 LIMIT 5000)",
		// The replay beside what really fired, as firings are.
		"DELETE FROM check_misses WHERE id IN (SELECT id FROM check_misses WHERE start_at < ? LIMIT 5000)",
		// On-call turns over before it.
		l.d.pick("DELETE FROM on_call_turns WHERE rowid IN (SELECT rowid FROM on_call_turns WHERE end_at < ? LIMIT 5000)",
			"DELETE FROM on_call_turns WHERE (schedule, start_at) IN (SELECT schedule, start_at FROM on_call_turns WHERE end_at < ? LIMIT 5000)"),
	}
	for _, q := range steps {
		arg := at
		if q == pruneChanges {
			if activity.IsZero() {
				continue // the activity log kept whole
			}
			arg = activity.Unix()
		}
		for {
			var n int64
			err := l.write(ctx, func(t *txn) error {
				res, err := t.ExecContext(t.ctx, q, arg)
				if err != nil {
					return err
				}
				n, err = res.RowsAffected()
				t.all = n > 0 && q == steps[0] // firings
				return err
			})
			if err != nil {
				return err
			}
			if n < 5000 {
				break
			}
		}
	}
	err := l.write(ctx, func(t *txn) error {
		// Where the record begins now, for Bounds: the replayed alerts
		// still on from before it, kept, don't move it back. A prune to an
		// earlier time finds nothing before this one left to drop.
		was, err := l.meta(t.ctx, t, "pruned")
		if err != nil {
			return err
		}
		if n, err := strconv.ParseInt(was, 10, 64); err != nil || n < at {
			if err := setMeta(t.ctx, t, "pruned", strconv.FormatInt(at, 10)); err != nil {
				return err
			}
		}
		if _, err := t.ExecContext(t.ctx, "DELETE FROM days WHERE day < ?", l.day(at)); err != nil {
			return err
		}
		// A span the graph was read over that began before the edges kept
		// begins where they do: the hour after the last one pruned.
		cut := graph.HourStart(graph.Hour(unix(at))).Unix()
		if cut < at {
			cut += 3600
		}
		if _, err := t.ExecContext(t.ctx, "UPDATE edge_spans SET from_at = ? WHERE from_at < ? AND to_at >= ?", cut, cut, cut); err != nil {
			return err
		}
		// The hours worked out begin where the firings do.
		if err := l.trimCover(t, at); err != nil {
			return err
		}
		if _, err := t.ExecContext(t.ctx, "DELETE FROM weeks WHERE week < ?", Week(l.day(at))); err != nil {
			return err
		}
		// Pages dated past what a write may send (an hour ahead of this
		// clock) are not kept either: they would be read by every judge and
		// outlive --keep by as much as they are ahead.
		ahead := time.Now().Add(skew).Unix()
		for _, q := range []string{"DELETE FROM response_rules WHERE sent_at > ?", "DELETE FROM responses WHERE sent_at > ?"} {
			if _, err := t.ExecContext(t.ctx, q, ahead); err != nil {
				return err
			}
		}
		if _, err := t.ExecContext(t.ctx, "DELETE FROM response_sources WHERE NOT EXISTS (SELECT 1 FROM responses r WHERE r.source = response_sources.source)"); err != nil {
			return err
		}
		if _, err := t.ExecContext(t.ctx, "DELETE FROM marked_days WHERE day < ?", l.day(at)); err != nil {
			return err
		}
		if _, err := t.ExecContext(t.ctx, "DELETE FROM marked_weeks WHERE week < ?", Week(l.day(at))); err != nil {
			return err
		}
		for _, q := range []string{"DELETE FROM checked WHERE day < ?", "DELETE FROM check_elsewhere WHERE day < ?"} {
			if _, err := t.ExecContext(t.ctx, q, l.day(at)); err != nil {
				return err
			}
		}
		// Versions replaced before then, but the one in effect then, and
		// the documents no version holds.
		if _, err := t.ExecContext(t.ctx, `DELETE FROM versions WHERE since < ? AND id != (SELECT id FROM versions
			WHERE since < ? ORDER BY since DESC, id DESC LIMIT 1)`, at, at); err != nil {
			return err
		}
		if _, err := t.ExecContext(t.ctx, t.d.pick(`DELETE FROM docs WHERE hash NOT IN (SELECT json_extract(d.value, '$.hash')
			FROM versions v, json_each(v.docs) d)`, `DELETE FROM docs WHERE hash NOT IN (SELECT d ->> 'hash'
			FROM versions v, jsonb_array_elements(v.docs::jsonb) d)`)); err != nil {
			return err
		}
		// Alerts with no firing left: their labels go too.
		if _, err := t.ExecContext(t.ctx, "DELETE FROM series WHERE id NOT IN (SELECT DISTINCT series_id FROM firings) AND id NOT IN (SELECT series_id FROM verdicts)"); err != nil {
			return err
		}
		t.recorded, t.idsChanged = true, true
		l.ids.Lock()
		clear(l.ids.series)
		clear(l.ids.labels)
		l.ids.seriesBytes, l.ids.labelsBytes = 0, 0
		l.ids.Unlock()
		return nil
	})
	if err != nil {
		return err
	}
	// SQLite gives the space back a little at a time; Postgres's
	// autovacuum keeps it for the rows that come.
	q := l.d.pick("PRAGMA incremental_vacuum(2000)", "")
	if q == "" {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_, err = l.w.ExecContext(ctx, q)
	return err
}
