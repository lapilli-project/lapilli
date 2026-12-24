// Package ledger keeps what lapilli serve finds: firings, incidents and
// versions of the rules, in SQLite, or in Postgres (postgres.go).
//
// It keeps each firing's stones, given against every incident it has, and
// each rule's stones by day and by week, so that reading twelve weeks costs
// about what reading one does. A write gives stones again only where they
// can have changed: the firings that start near what it changed.
package ledger

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed schema/*.sql
var schema embed.FS

// Ledger is a ledger open for reading and writing. Its methods may be
// called at once from several goroutines; writes take turns.
type Ledger struct {
	// linkAnswers counts the kept answers since this ledger was opened.
	linkAnswers struct{ kept, attached, lapsed atomic.Int64 }
	// replayed is when the earliest run that replayed the rules replayed
	// from (ReplayedFrom), read once for each generation of the ledger.
	replayed struct {
		sync.Mutex
		gen  int64
		have bool
		at   time.Time
	}

	// tried is whether a replay run is recorded (ReplayTried), for one
	// generation of the ledger.
	tried struct {
		sync.Mutex
		gen  int64
		have bool
		yes  bool
	}

	// edgesIn is what EdgesIn counted, by the span asked, for one
	// generation of the ledger.
	edgesIn struct {
		sync.Mutex
		gen int64
		by  map[[2]int64]int
	}

	w, r *sql.DB
	loc  *time.Location
	// floorWeek is whether an impact signal's data floor is a week's, not a
	// day's (SetFloorByWeek).
	floorWeek atomic.Bool
	// critical are the severities counted as critical where none are named
	// (SetCritical); nil for DefaultCritical.
	critical atomic.Pointer[[]string]
	// d is the database's dialect; pg, for a Postgres ledger, its writer's
	// lock; rep, for one serve's replicas share, what one keeps of the
	// others (replicas.go).
	d   dialect
	pg  *pgWriter
	rep *replicas
	// warnings are what to say of how the ledger is reached.
	warnings []string
	// kept is the directory that holds the copy made before an upgrade.
	kept string
	// mu is held by every write, start to commit: in a ledger replicas
	// share, the writers' turn across them is taken too (replicas.go).
	// heldSince is when it was taken, in Unix nanoseconds, 0 while free.
	mu        sync.Mutex
	heldSince atomic.Int64
	// gen counts writes, for whoever caches what it reads: in a ledger
	// replicas share, the other replicas' too, as Refresh reads them.
	gen atomic.Int64
	// pagesRead counts the pages judging read (pagesNear), for tests.
	pagesRead atomic.Int64
	// pageCuts counts the statements asking for the pages near firings.
	pageCuts atomic.Int64
	// changed is, by week, the generation the firings in it last changed
	// in, since the ledger was opened; all, the last in which every week's
	// may have.
	changed struct {
		sync.Mutex
		by  map[int64]int64
		all int64
	}
	// tellTo are where what happens is to be sent, by the outbox: none,
	// and nothing is written there.
	tellTo atomic.Pointer[[]string]
	// router picks, of those places, the ones each event goes to (RouteBy):
	// nil for all of them.
	router atomic.Pointer[Router]
	// recorded counts the writes that may have changed recorded rules or
	// their alerts; shared keeps what was worked out from them at a count.
	recorded atomic.Int64
	// ties keeps the latest version's ties, worked out once a version.
	ties   ties
	shared struct {
		sync.Mutex
		at int64
		m  map[string]map[string]string
	}
	// ids caches rule and series ids, and series labels; written under mu,
	// only after the transaction that made them commits. It holds
	// maxCached bytes of their text at most (cached), any one let go of
	// past it, and read again from the ledger when asked for.
	ids struct {
		sync.RWMutex
		rules  map[string]int64
		series map[seriesKey]int64
		labels map[int64]labelsOf
		// bytes are what each holds, by its text.
		rulesBytes, seriesBytes, labelsBytes int
	}
}

// maxCached is the most the cache of ids and labels holds, by their text:
// what a replay finds is an API's answer, and a hostile one's label sets
// would otherwise be kept, a few MB more each run, for good. Replaced in
// tests.
var maxCached = 32 << 20

// trimCached lets go of what the cache holds past maxCached, any of it, the
// most held first. l.ids is locked.
func (l *Ledger) trimCached() {
	for l.ids.rulesBytes+l.ids.seriesBytes+l.ids.labelsBytes > maxCached {
		switch max(l.ids.rulesBytes, l.ids.seriesBytes, l.ids.labelsBytes) {
		case 0:
			return
		case l.ids.labelsBytes:
			if len(l.ids.labels) == 0 {
				l.ids.labelsBytes = 0
			}
			for id, c := range l.ids.labels {
				delete(l.ids.labels, id)
				l.ids.labelsBytes -= labelsCost(c.text)
				break
			}
		case l.ids.seriesBytes:
			if len(l.ids.series) == 0 {
				l.ids.seriesBytes = 0
			}
			for k := range l.ids.series {
				delete(l.ids.series, k)
				l.ids.seriesBytes -= seriesCost(k)
				break
			}
		default:
			if len(l.ids.rules) == 0 {
				l.ids.rulesBytes = 0
			}
			for name := range l.ids.rules {
				delete(l.ids.rules, name)
				l.ids.rulesBytes -= len(name) + 24
				break
			}
		}
	}
}

func seriesCost(k seriesKey) int { return len(k.labels) + 32 }
func labelsCost(text string) int { return 2*len(text) + 64 }

// labelsOf are a series' labels, and the text they were read from: an id
// a series pruned or rolled back had can come back as another's.
type labelsOf struct {
	text string
	m    map[string]string
}

type seriesKey struct {
	rule   int64
	labels string
}

// ErrNewer is a ledger written by a newer lapilli, which this one won't
// touch.
var ErrNewer = errors.New("the ledger was written by a newer lapilli")

// fileURI is an absolute path as a file URI, escaped. A path that doesn't
// start with a slash (C:\ledger on Windows) gets one, so its drive isn't
// read as the URI's host.
func fileURI(abs string) url.URL {
	p := filepath.ToSlash(abs)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return url.URL{Scheme: "file", Path: p}
}

// Open opens the ledger at path, making it if it isn't there, in the time
// zone its days and weeks are counted in. Opened in another zone than
// before, it counts them again; with none (nil), it keeps the one it has.
//
// A ledger that has a schema and needs an upgrade is copied first, into a
// directory beside it (KeptName), as many as KeepCopies says, one if it
// doesn't.
func Open(ctx context.Context, path string, loc *time.Location, opts ...Option) (*Ledger, error) {
	cfg := openConfig{copies: DefaultCopies}
	for _, o := range opts {
		o(&cfg)
	}
	// A URI, with the path escaped: a # or a ? in a directory's name would
	// otherwise end the path there, and open another ledger. The path is
	// made absolute first: a relative one (--ledger's default,
	// lapilli-ledger) would be written file://lapilli-ledger/..., its first
	// directory read as the URI's host, which SQLite refuses.
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := fileURI(abs)
	pragmas := "_pragma=busy_timeout(10000)&_pragma=temp_store(MEMORY)&_pragma=foreign_keys(1)"
	w, err := sql.Open("sqlite", u.String()+"?"+pragmas+
		"&_pragma=auto_vacuum(INCREMENTAL)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	// One connection writes: SQLite takes one writer at a time anyway, and
	// this way a write waits here rather than failing as busy.
	w.SetMaxOpenConns(1)
	w.SetConnMaxIdleTime(0)
	r, err := sql.Open("sqlite", u.String()+"?"+pragmas+"&_pragma=query_only(1)")
	if err != nil {
		w.Close()
		return nil, err
	}
	r.SetMaxOpenConns(4)
	l := &Ledger{w: w, r: r, loc: loc, d: sqlite}
	l.ids.rules = map[string]int64{}
	l.ids.series = map[seriesKey]int64{}
	l.ids.labels = map[int64]labelsOf{}
	if err := l.migrate(ctx, filepath.Dir(abs), &cfg); err != nil {
		l.Close()
		return nil, err
	}
	if err := l.zone(ctx); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// Close closes the ledger. A Postgres ledger's lock is let go first, so
// the next process takes it at once, not once the server has seen this
// one's sessions end.
func (l *Ledger) Close() error {
	if l.rep != nil {
		l.rep.close()
	}
	if l.pg != nil {
		l.pg.release(l.w)
	}
	return errors.Join(l.r.Close(), l.w.Close())
}

// Gen changes whenever anything in the ledger does.
func (l *Ledger) Gen() int64 { return l.gen.Load() }

// Changed is the generation in which the firings of the week from the
// Monday week last changed, or might have: what was read of the week at that
// generation or later still stands.
func (l *Ledger) Changed(week int64) int64 {
	l.changed.Lock()
	defer l.changed.Unlock()
	return max(l.changed.by[week], l.changed.all)
}

// ChangedAny is the generation in which the firings of any week last
// changed, or might have: what was read of firings at that generation or
// later still stands. Writes that change no firing, such as a notification
// kept, leave it.
func (l *Ledger) ChangedAny() int64 {
	l.changed.Lock()
	defer l.changed.Unlock()
	g := l.changed.all
	for _, v := range l.changed.by {
		g = max(g, v)
	}
	return g
}

// Location is the time zone the ledger counts days and weeks in.
func (l *Ledger) Location() *time.Location { return l.loc }

// migrate brings the schema up to date, one numbered file at a time, all of
// them and the schema's number in one transaction: an upgrade that stops
// partway leaves the ledger at the schema it was at, the one the copy kept
// before it is of, and not at one no release has ever ended at. A ledger that
// has a schema is first copied into dir, if cfg says to (keepCopy), and is
// not upgraded if that fails.
func (l *Ledger) migrate(ctx context.Context, dir string, cfg *openConfig) error {
	files, err := fs.Glob(schema, "schema/*.sql")
	if err != nil {
		return err
	}
	slices.Sort(files)
	var have int
	if err := l.w.QueryRowContext(ctx, "PRAGMA user_version").Scan(&have); err != nil {
		return err
	}
	if have > len(files) {
		return fmt.Errorf("%w (schema %d; this one knows %d)", ErrNewer, have, len(files))
	}
	if have == len(files) {
		return nil
	}
	if have > 0 && cfg.copies > 0 {
		if err := l.keepCopy(ctx, dir, have, len(files), cfg); err != nil {
			return err
		}
	}
	tx, err := l.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	for i := have; i < len(files); i++ {
		b, err := schema.ReadFile(files[i])
		if err != nil {
			tx.Rollback()
			return err
		}
		if cfg.failMigration != nil {
			if err := cfg.failMigration(files[i]); err != nil {
				tx.Rollback()
				return fmt.Errorf("%s: %w", files[i], err)
			}
		}
		if _, err := tx.ExecContext(ctx, string(b)); err != nil {
			tx.Rollback()
			return fmt.Errorf("%s: %w", files[i], err)
		}
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", len(files))); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// zone counts days and weeks again when the ledger was last opened in
// another time zone. When no firing falls on another day there, all that is
// counted by the day stands, and only the zone's name is written: the
// machine's own, named now where it was Go's Local, is most often that.
func (l *Ledger) zone(ctx context.Context) error {
	was, err := l.meta(ctx, l.w, "zone")
	if err != nil {
		return err
	}
	if l.loc == nil {
		// Opened as it is (Copy): in the zone it was last counted in, UTC
		// for a new one.
		l.loc = time.UTC
		if was != "" {
			l.loc, err = time.LoadLocation(was)
			return err
		}
	}
	if was == l.loc.String() {
		return nil
	}
	return l.write(ctx, func(tx *txn) error {
		// Another replica, opened at once, may have done it.
		if was, err := l.meta(ctx, tx, "zone"); err != nil || was == l.loc.String() {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT id, start_at, day FROM firings")
		if err != nil {
			return err
		}
		type fix struct{ id, day int64 }
		var fixes []fix
		for rows.Next() {
			var id, start, day int64
			if err := rows.Scan(&id, &start, &day); err != nil {
				rows.Close()
				return err
			}
			if d := l.day(start); d != day {
				fixes = append(fixes, fix{id, d})
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(fixes) == 0 {
			return setMeta(ctx, tx, "zone", l.loc.String())
		}
		st, err := tx.PrepareContext(ctx, "UPDATE firings SET day = ? WHERE id = ?")
		if err != nil {
			return err
		}
		defer st.Close()
		for _, f := range fixes {
			if _, err := st.ExecContext(ctx, f.day, f.id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM days; DELETE FROM weeks; DELETE FROM marked_days; DELETE FROM marked_weeks"); err != nil {
			return err
		}
		// Episodes are parted by the days, which changed: counted again a
		// week a write, not in this one (docs/design/judging.md, item 2).
		if err := l.uncountEpisodes(tx); err != nil {
			return err
		}
		var lo, hi sql.NullInt64
		if err := tx.QueryRowContext(ctx, "SELECT min(start_at), max(start_at) FROM firings").Scan(&lo, &hi); err != nil {
			return err
		}
		if lo.Valid {
			if err := l.tally(tx, lo.Int64, hi.Int64); err != nil {
				return err
			}
		}
		return setMeta(ctx, tx, "zone", l.loc.String())
	})
}

// txn is a write in progress. Ids it makes are kept apart until it
// commits, so a write that fails leaves the caches as they were.
type txn struct {
	*sql.Tx
	ctx    context.Context
	d      dialect
	rules  map[string]int64
	series map[seriesKey]int64
	// gone are names a rule was known by that it no longer is: named
	// apart, it gave its name to another.
	gone map[string]bool
	// recorded says it may have changed recorded rules or their alerts;
	// count, that a write that isn't counted (writeAside) changed what a
	// page shows after all; idsChanged, that it deleted or renamed rules or
	// alerts, whose ids the other replicas may cache.
	recorded, count, idsChanged bool
	// weeks are those whose firings it changed; all, that it may have
	// changed any week's.
	weeks []int64
	all   bool
	// answers are the kept answers this write kept, attached and lapsed,
	// counted once it commits (linkanswers.go).
	answers LinkAnswerCounts
	// versioned are the names the versions of the rules hold, read once.
	versioned map[string]bool
	// marking is whether the ledger keeps a kind of marked window: 0 not
	// read yet, 1 it does, 2 it doesn't (marks).
	marking int
	// pended are the spans pend kept in it, to be judged again.
	pended [][2]int64
	// naming is whether the ledger keeps a named impact signal: 0 not read
	// yet, 1 it does, 2 it doesn't (untied).
	naming int
	// stale is whether the options it judges with were read before the
	// named signals last changed: 0 not read yet, 1 they were, 2 not
	// (staleSignals).
	stale int
	// realOf is, in "This was real"'s write, the alert and start of the
	// firing the incident it writes is from (realKey): kept as its
	// real_of.
	realOf string
}

// versionNames are the names any version of the rules holds, read the
// first time they are asked for in a transaction.
func (t *txn) versionNames() (map[string]bool, error) {
	if t.versioned != nil {
		return t.versioned, nil
	}
	rows, err := t.QueryContext(t.ctx, "SELECT DISTINCT n.value FROM versions v, "+t.d.elems("v.names", "n"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		m[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	t.versioned = m
	return m, nil
}

// write runs f in a transaction, one write at a time, and counts it.
func (l *Ledger) write(ctx context.Context, f func(*txn) error) error {
	return l.writeTx(ctx, true, f)
}

// writeAside is a write that changes nothing a page shows, such as noting a
// notice sent, so pages kept for the generation stay.
func (l *Ledger) writeAside(ctx context.Context, f func(*txn) error) error {
	return l.writeTx(ctx, false, f)
}

// writeTx runs f in a transaction, one write at a time: in a ledger
// replicas share, across them, the writers' turn taken first, and the
// generations read under it and counted in it. A write made with a lease's
// context (Elect) is made only while this replica leads: checked in the
// database at its start, and by this process's clock before it commits.
func (l *Ledger) writeTx(ctx context.Context, counted bool, f func(*txn) error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.heldSince.Store(time.Now().UnixNano())
	defer l.heldSince.Store(0)
	if l.pg != nil && !unbounded(ctx) {
		// No write waits on a server that stopped answering longer than
		// writeWithin, holding up every other.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, writeWithin)
		defer cancel()
	}
	ld := leaseOf(ctx)
	if ld != nil && !ld.valid() {
		return ErrNotLeading
	}
	tx, err := l.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if l.pg != nil && l.pg.again.Swap(false) {
		// The writer connected again: what is cached of the ledger is read
		// again, should the server have lost what it last wrote (a
		// failover).
		l.forget()
	}
	t := &txn{Tx: tx, ctx: ctx, rules: map[string]int64{}, series: map[seriesKey]int64{}, d: l.d}
	var before, after gens
	var nonce int64
	if l.rep != nil {
		if before, err = l.rep.turn(ctx, tx); err != nil {
			tx.Rollback()
			return err
		}
		if before.ids != l.rep.idsAt.Load() {
			// Another replica deleted or renamed ids cached here: none of
			// it can change again until this write is done.
			l.forgetIDs()
			l.rep.idsAt.Store(before.ids)
		}
		if ld != nil && ld.r == l.rep {
			if err := l.rep.fenced(t, ld); err != nil {
				tx.Rollback()
				return err
			}
		}
	}
	if err := f(t); err != nil {
		tx.Rollback()
		return err
	}
	if l.rep != nil && t.counts(counted) {
		if after, nonce, err = l.rep.bump(ctx, t); err != nil {
			tx.Rollback()
			return err
		}
	}
	if ld != nil && ld.r == l.rep && l.rep != nil {
		if err := l.rep.arm(t, ld); err != nil {
			tx.Rollback()
			return err
		}
	}
	if ld != nil && !ld.valid() {
		tx.Rollback()
		return ErrNotLeading
	}
	if err := tx.Commit(); err != nil {
		if notLeading(err) {
			return ErrNotLeading
		}
		return err
	}
	if t.recorded {
		l.recorded.Add(1)
	}
	l.countAnswers(t.answers)
	if len(t.weeks) > 0 || t.all {
		// The generation this write is counted in, or will be.
		g := l.gen.Load() + 1
		l.changed.Lock()
		if l.changed.by == nil {
			l.changed.by = map[int64]int64{}
		}
		for _, w := range t.weeks {
			l.changed.by[w] = g
		}
		if t.all {
			l.changed.all = g
		}
		l.changed.Unlock()
	}
	l.ids.Lock()
	for k := range t.gone {
		if _, ok := l.ids.rules[k]; ok {
			delete(l.ids.rules, k)
			l.ids.rulesBytes -= len(k) + 24
		}
	}
	for k, v := range t.rules {
		if _, ok := l.ids.rules[k]; !ok {
			l.ids.rulesBytes += len(k) + 24
		}
		l.ids.rules[k] = v
	}
	for k, v := range t.series {
		if _, ok := l.ids.series[k]; !ok {
			l.ids.seriesBytes += seriesCost(k)
		}
		l.ids.series[k] = v
	}
	l.trimCached()
	l.ids.Unlock()
	if counted || t.count {
		l.gen.Add(1)
	}
	if l.rep != nil && t.counts(counted) {
		if t.idsChanged {
			l.rep.idsAt.Store(after.ids)
		}
		l.rep.wrote(before, after, nonce)
	}
	return nil
}

// forget drops what is cached of the ledger, ids and labels, and takes
// every week's firings for changed: all is read again. Called under mu.
func (l *Ledger) forget() {
	l.ids.Lock()
	clear(l.ids.rules)
	clear(l.ids.series)
	clear(l.ids.labels)
	l.ids.Unlock()
	l.changed.Lock()
	l.changed.all = l.gen.Load() + 1
	l.changed.Unlock()
	l.recorded.Add(1)
	l.gen.Add(1)
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (l *Ledger) meta(ctx context.Context, q querier, key string) (string, error) {
	var v string
	err := q.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = ?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func setMeta(ctx context.Context, tx *txn, key, value string) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value", key, value)
	return err
}

// Cursor is when the last run that finished found firings up to; zero
// before the first.
func (l *Ledger) Cursor(ctx context.Context) (time.Time, error) {
	v, err := l.meta(ctx, l.r, "cursor")
	if err != nil || v == "" {
		return time.Time{}, err
	}
	n, err := strconv.ParseInt(v, 10, 64)
	return unix(n), err
}

// Meta reads a value kept for lapilli serve, "" when there is none.
func (l *Ledger) Meta(ctx context.Context, key string) (string, error) {
	return l.meta(ctx, l.r, "x."+key)
}

// SetMeta keeps a value for lapilli serve.
func (l *Ledger) SetMeta(ctx context.Context, key, value string) error {
	return l.write(ctx, func(tx *txn) error { return setMeta(ctx, tx, "x."+key, value) })
}

// UpdateMeta changes a value kept for lapilli serve in one transaction: f
// is given the value the ledger holds, so two processes sharing a ledger
// merge what they keep rather than write over each other. It changes
// nothing a page shows.
func (l *Ledger) UpdateMeta(ctx context.Context, key string, f func(old string) string) error {
	return l.writeAside(ctx, func(tx *txn) error {
		old, err := l.meta(ctx, tx, "x."+key)
		if err != nil {
			return err
		}
		return setMeta(ctx, tx, "x."+key, f(old))
	})
}

// UpdateMetaCounted is UpdateMeta for a value read on every request and
// changed seldom: f says whether it changed the value, and only a change is
// written, counted in the same transaction (MetaCount), so a reader reads
// the value again only when its count moved.
func (l *Ledger) UpdateMetaCounted(ctx context.Context, key string, f func(old string) (string, bool)) error {
	return l.writeAside(ctx, func(tx *txn) error {
		old, err := l.meta(ctx, tx, "x."+key)
		if err != nil {
			return err
		}
		v, changed := f(old)
		if !changed {
			return nil
		}
		if err := setMeta(ctx, tx, "x."+key, v); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO meta (key, value) VALUES (?, '1') ON CONFLICT (key) DO UPDATE SET value = CAST(CAST(meta.value AS INTEGER) + 1 AS TEXT)", "n."+key)
		return err
	})
}

// MetaCount is how often a value kept with UpdateMetaCounted was changed:
// 0 before the first.
func (l *Ledger) MetaCount(ctx context.Context, key string) (int64, error) {
	v, err := l.meta(ctx, l.r, "n."+key)
	if err != nil || v == "" {
		return 0, err
	}
	return strconv.ParseInt(v, 10, 64)
}

// SetSwitch keeps a switch a person turned for lapilli serve, and notes in
// the changes who turned it which way: what says so.
func (l *Ledger) SetSwitch(ctx context.Context, key string, on bool, by, what string) error {
	v := "0"
	if on {
		v = "1"
	}
	return l.write(ctx, func(tx *txn) error {
		if err := setMeta(ctx, tx, "x."+key, v); err != nil {
			return err
		}
		return change(tx, by, what, nil, nil)
	})
}

// day is the date a time falls on in the ledger's zone, as days since
// 1970-01-01.
func (l *Ledger) day(t int64) int64 {
	y, m, d := time.Unix(t, 0).In(l.loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400
}

// midnight is when a day starts in the ledger's zone: its first instant.
// Where the clocks skip midnight (America/Santiago, Atlantic/Azores), Go
// gives the hour before it, which is the day before: the day starts an hour
// on, when the clocks jump.
func (l *Ledger) midnight(day int64) int64 {
	y, m, d := time.Unix(day*86400, 0).UTC().Date()
	t := time.Date(y, m, d, 0, 0, 0, 0, l.loc)
	for l.day(t.Unix()) < day {
		t = t.Add(time.Hour)
	}
	return t.Unix()
}

// Day is the date t falls on in the ledger's zone, as days since
// 1970-01-01.
func (l *Ledger) Day(t time.Time) int64 { return l.day(t.Unix()) }

// Midnight is when a day starts.
func (l *Ledger) Midnight(day int64) time.Time { return unix(l.midnight(day)) }

// Week is the day its Monday falls on.
func Week(day int64) int64 { return day - (day+3)%7 }

func unix(t int64) time.Time { return time.Unix(t, 0).UTC() }

func nullable(t time.Time) sql.NullInt64 {
	if t.IsZero() {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: t.Unix(), Valid: true}
}

func fromNull(n sql.NullInt64) time.Time {
	if !n.Valid {
		return time.Time{}
	}
	return unix(n.Int64)
}

func gz(v any) ([]byte, error) {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	if err := json.NewEncoder(z).Encode(v); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func ungz(b []byte, v any) error {
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return err
	}
	defer z.Close()
	return json.NewDecoder(io.LimitReader(z, 256<<20)).Decode(v)
}
