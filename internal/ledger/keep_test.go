package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// ledgerAt makes a ledger in a new directory and takes it back to the schema
// before 036, with a row in meta that says what was in it. The row is
// written through a connection that is left open, with the log never
// checkpointed, so it is in ledger.db-wal and not in ledger.db when the
// ledger is opened again: the copy has to hold it all the same.
func ledgerAt(t *testing.T) (dir, path string) {
	t.Helper()
	ctx := context.Background()
	dir = t.TempDir()
	path = filepath.Join(dir, "ledger.db")
	l, err := Open(ctx, path, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range append(slices.Concat(undo038, undo037, undo036), "PRAGMA user_version = 35") {
		if _, err := l.w.ExecContext(ctx, q); err != nil {
			t.Fatal(q, err)
		}
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return dir, path
}

// onlyInLog writes a meta row to the ledger at path through a connection
// that never checkpoints and stays open, and says the log holds it.
func onlyInLog(t *testing.T, path string) {
	t.Helper()
	u := fileURI(path)
	db, err := sql.Open("sqlite", u.String()+"?_pragma=journal_mode(WAL)&_pragma=wal_autocheckpoint(0)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec("INSERT INTO meta (key, value) VALUES ('only-in-the-log', 'yes')"); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path + "-wal"); err != nil || fi.Size() == 0 {
		t.Fatalf("the log should hold the row: %v", err)
	}
}

// metaOf reads a ledger file's schema and the value of a meta key, as an
// older release would open it.
func metaOf(t *testing.T, file, key string) (version int, value string) {
	t.Helper()
	db, err := sql.Open("sqlite", func() string { u := fileURI(file); return u.String() }()+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	err = db.QueryRow("SELECT value FROM meta WHERE key = ?", key).Scan(&value)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	return version, value
}

func entriesOf(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

// madeCopy makes a directory as a complete copy is, with a marker.
func madeCopy(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(p, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, "ledger.db"), []byte("a copy"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := marker(filepath.Join(p, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, markerName), []byte(m), 0o640); err != nil {
		t.Fatal(err)
	}
	return p
}

// Opening a ledger that an upgrade is due for keeps a copy first, in
// before-schema-NNN beside it: the schema it was at and every row, those
// only in the write-ahead log among them.
func TestUpgradeKeepsACopy(t *testing.T) {
	ctx := context.Background()
	dir, path := ledgerAt(t)
	onlyInLog(t, path)
	l, err := Open(ctx, path, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	want := filepath.Join(dir, "before-schema-035")
	if l.Kept() != want {
		t.Errorf("Kept %q, want %q", l.Kept(), want)
	}
	v, got := metaOf(t, filepath.Join(want, "ledger.db"), "only-in-the-log")
	if v != 35 || got != "yes" {
		t.Errorf("the copy is at schema %d and holds %q: want 35 and the row that was only in the log", v, got)
	}
	if v, _ := metaOf(t, path, "x"); v != 38 {
		t.Errorf("the ledger is at schema %d after opening, want 38", v)
	}
	// The copy opens as a ledger of its own, and is upgraded, in its
	// directory, with a copy of its own kept first.
	c, err := Open(ctx, filepath.Join(want, "ledger.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.Kept() != filepath.Join(want, "before-schema-035") {
		t.Errorf("the copy upgraded kept its copy at %q", c.Kept())
	}
}

// A ledger that is new, or has nothing to upgrade, or is opened keeping no
// copies, gets no copy.
func TestNoCopyWhenNothingToKeep(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "ledger.db")
	for range 2 { // new, then up to date
		l, err := Open(ctx, path, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		if l.Kept() != "" {
			t.Errorf("a copy made at %q", l.Kept())
		}
		l.Close()
	}
	for _, n := range entriesOf(t, dir) {
		if strings.HasPrefix(n, keptPrefix) {
			t.Errorf("%s was made", n)
		}
	}
	d2, p2 := ledgerAt(t)
	l, err := Open(ctx, p2, time.UTC, KeepCopies(0))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if v, _ := metaOf(t, p2, "x"); v != 38 {
		t.Errorf("not upgraded with no copies: schema %d", v)
	}
	for _, n := range entriesOf(t, d2) {
		if strings.HasPrefix(n, keptPrefix) {
			t.Errorf("%s was made with copies 0", n)
		}
	}
}

// Keeping one copy, a second upgrade from another schema leaves only the
// newer copy; what else is in the directory stays, even what is named
// nearly as a copy is.
func TestCopiesKept(t *testing.T) {
	ctx := context.Background()
	dir, path := ledgerAt(t)
	stay := []string{"notes.txt", "before-schema-9", "before-schema-0xx", "before-schema-035.bak", "xbefore-schema-001"}
	for _, n := range stay {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("mine"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A directory of a copy a ledger at schema 20 made, with no marker, so
	// not known as one serve made and left as it was: kept; and a file named
	// so, which isn't a copy.
	if err := os.MkdirAll(filepath.Join(dir, "before-schema-020"), 0o750); err != nil {
		t.Fatal(err)
	}
	stay = append(stay, "before-schema-020")
	if err := os.WriteFile(filepath.Join(dir, "before-schema-021"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	stay = append(stay, "before-schema-021")
	// The ledger is at 35: back to 34, upgraded, which keeps a copy of 34
	// (and removes the one of 20); back to 35, upgraded, which keeps one of
	// 35, and removes that of 34.
	step := func(undo []string, to int, kept string) {
		t.Helper()
		l, err := Open(ctx, path, time.UTC, KeepCopies(0))
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range append(slices.Clone(undo), fmt.Sprintf("PRAGMA user_version = %d", to)) {
			if _, err := l.w.ExecContext(ctx, q); err != nil {
				t.Fatal(q, err)
			}
		}
		l.Close()
		l, err = Open(ctx, path, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		if l.Kept() != filepath.Join(dir, kept) {
			t.Fatalf("kept %q, want %s", l.Kept(), kept)
		}
	}
	step(slices.Concat(undo038, undo037, undo036, undo035), 34, "before-schema-034")
	if !slices.Contains(entriesOf(t, dir), "before-schema-034") {
		t.Fatal("the copy of 34 isn't there")
	}
	step(slices.Concat(undo038, undo037, undo036), 35, "before-schema-035")
	got := entriesOf(t, dir)
	for _, n := range stay {
		if !slices.Contains(got, n) {
			t.Errorf("%s was removed: %v", n, got)
		}
	}
	for _, n := range []string{"before-schema-034"} {
		if slices.Contains(got, n) {
			t.Errorf("%s is left, with one copy kept: %v", n, got)
		}
	}
	if !slices.Contains(got, "before-schema-035") {
		t.Errorf("the newest copy is missing: %v", got)
	}
	// Two kept: the two newest stay.
	d2, p2 := ledgerAt(t)
	for _, v := range []string{"030", "031", "032"} {
		madeCopy(t, d2, "before-schema-"+v)
	}
	l, err := Open(ctx, p2, time.UTC, KeepCopies(2))
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	var kept []string
	for _, n := range entriesOf(t, d2) {
		if keptDir.MatchString(n) {
			kept = append(kept, n)
		}
	}
	if !slices.Equal(kept, []string{"before-schema-032", "before-schema-035"}) {
		t.Errorf("two kept: %v", kept)
	}
}

// A copy that can't be made stops the upgrade: the schema stays, nothing
// partial is left, and the error says the flag.
func TestFailedCopyStopsTheUpgrade(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a directory can't be made unwritable here")
	}
	ctx := context.Background()
	dir, path := ledgerAt(t)
	// A directory that is not writable: the copy can't be made in it; the
	// ledger's own files are written through connections already opened,
	// and so is the ledger when it is opened, so make it unwritable only
	// for what is made new in it, by occupying the temporary name with a
	// file the copy can't remove.
	block := filepath.Join(dir, "before-schema-035.partial")
	if err := os.Mkdir(block, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(block, "stuck"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(block, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(block, 0o750) })
	_, err := Open(ctx, path, time.UTC)
	if !errors.Is(err, ErrCopy) {
		t.Fatalf("want ErrCopy, got %v", err)
	}
	if !strings.Contains(err.Error(), "--ledger-copies 0") {
		t.Errorf("the error doesn't say the flag: %v", err)
	}
	if v, _ := metaOf(t, path, "x"); v != 35 {
		t.Errorf("the schema is %d after a failed copy, want 35", v)
	}
	if slices.Contains(entriesOf(t, dir), "before-schema-035") {
		t.Error("a copy is under its name")
	}
}

// A copy that fails after its directory is made (here the ledger's context
// is done) leaves no partial directory.
func TestFailedCopyLeavesNothing(t *testing.T) {
	dir, path := ledgerAt(t)
	l, err := Open(context.Background(), path, time.UTC, KeepCopies(0))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	done, cancel := context.WithCancel(context.Background())
	cancel()
	err = l.keepCopy(done, dir, 35, 36, &openConfig{copies: 1})
	if !errors.Is(err, ErrCopy) {
		t.Fatalf("want ErrCopy, got %v", err)
	}
	for _, n := range entriesOf(t, dir) {
		if strings.HasPrefix(n, keptPrefix) {
			t.Errorf("%s is left", n)
		}
	}
}

// A complete copy for the same schema, from an earlier try, is replaced
// by the new one.
func TestCopyReplacesTheSameSchemas(t *testing.T) {
	ctx := context.Background()
	dir, path := ledgerAt(t)
	old := filepath.Join(dir, "before-schema-035")
	if err := os.MkdirAll(old, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "ledger.db"), []byte("an earlier try"), 0o600); err != nil {
		t.Fatal(err)
	}
	onlyInLog(t, path)
	l, err := Open(ctx, path, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	v, got := metaOf(t, filepath.Join(old, "ledger.db"), "only-in-the-log")
	if v != 35 || got != "yes" {
		t.Errorf("the copy is at schema %d and holds %q after replacing an earlier one", v, got)
	}
	for _, n := range entriesOf(t, dir) {
		if strings.HasSuffix(n, ".partial") || strings.HasSuffix(n, ".replaced") {
			t.Errorf("%s is left", n)
		}
	}
}

// setBack takes the ledger at path back to schema v (34 to 38), as an
// older ledger.
func setBack(t *testing.T, path string, v int) {
	t.Helper()
	ctx := context.Background()
	l, err := Open(ctx, path, time.UTC, KeepCopies(0))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	undos := [][]string{undo038, undo037, undo036, undo035}
	for i, u := range undos {
		if 38-i > v {
			for _, q := range u {
				if _, err := l.w.ExecContext(ctx, q); err != nil {
					t.Fatal(q, err)
				}
			}
		}
	}
	if _, err := l.w.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", v)); err != nil {
		t.Fatal(err)
	}
}

// An upgrade of two steps that fails at the second leaves the ledger at the
// schema it was at, with no step applied and the copy of it kept; the next
// try does the same, so the copy is never replaced by one of a schema no
// release ended at.
func TestFailedUpgradeLeavesTheLedger(t *testing.T) {
	ctx := context.Background()
	dir, path := ledgerAt(t)
	setBack(t, path, 34)
	failing := func(c *openConfig) {
		c.failMigration = func(f string) error {
			if f == "schema/036.sql" {
				return errors.New("no room")
			}
			return nil
		}
	}
	for range 2 {
		if _, err := Open(ctx, path, time.UTC, failing); err == nil || !strings.Contains(err.Error(), "036.sql") {
			t.Fatalf("want the second step to fail, got %v", err)
		}
		if v, _ := metaOf(t, path, "x"); v != 34 {
			t.Fatalf("schema %d after a failed upgrade, want 34", v)
		}
		db, err := sql.Open("sqlite", func() string { u := fileURI(path); return u.String() }()+"?mode=ro")
		if err != nil {
			t.Fatal(err)
		}
		var n int
		err = db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'routed'").Scan(&n)
		db.Close()
		if err != nil || n != 0 {
			t.Fatalf("the first step is applied: %d %v", n, err)
		}
		if v, _ := metaOf(t, filepath.Join(dir, "before-schema-034", "ledger.db"), "x"); v != 34 {
			t.Fatalf("the copy of 34 is at %d", v)
		}
		if slices.Contains(entriesOf(t, dir), "before-schema-035") {
			t.Fatal("a copy of 35 was made")
		}
	}
	l, err := Open(ctx, path, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	if v, _ := metaOf(t, path, "x"); v != 38 {
		t.Errorf("schema %d after the upgrade that works, want 38", v)
	}
}

// pruneAfter takes a ledger to 34, upgrades it (a copy of 34), does mutate to
// the copy, takes the ledger back to 35 and opens it, which would remove
// the copy of 34: it says the warnings of that open, and whether the copy
// is still there.
func pruneAfter(t *testing.T, mutate func(copyDir string)) (warnings []string, there bool) {
	t.Helper()
	ctx := context.Background()
	dir, path := ledgerAt(t)
	setBack(t, path, 34)
	l, err := Open(ctx, path, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	cp := filepath.Join(dir, "before-schema-034")
	mutate(cp)
	setBack(t, path, 35)
	l, err = Open(ctx, path, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, err = os.Stat(cp)
	return l.Warnings(), err == nil
}

// A copy is removed to make room for a newer one only if it is as it was
// when it was complete; one opened as a ledger, one with a copy of its own
// and one with no marker stay, and are said.
func TestPruneLeavesWhatWasUsed(t *testing.T) {
	ctx := context.Background()
	if w, there := pruneAfter(t, func(string) {}); there || len(w) != 0 {
		t.Errorf("an untouched copy: there %t, warned %v", there, w)
	}
	used := func(cp string) {
		l, err := Open(ctx, filepath.Join(cp, "ledger.db"), time.UTC, KeepCopies(0))
		if err != nil {
			t.Fatal(err)
		}
		if err := l.SetMeta(ctx, "written-while-back", "yes"); err != nil {
			t.Fatal(err)
		}
		l.Close()
	}
	w, there := pruneAfter(t, used)
	if !there || len(w) != 1 || !strings.Contains(w[0], "opened as a ledger since it was kept") {
		t.Errorf("a copy that was used: there %t, warned %v", there, w)
	}
	w, there = pruneAfter(t, func(cp string) { os.Mkdir(filepath.Join(cp, "before-schema-033"), 0o750) })
	if !there || len(w) != 1 || !strings.Contains(w[0], "copies of its own") {
		t.Errorf("a copy with a copy: there %t, warned %v", there, w)
	}
	w, there = pruneAfter(t, func(cp string) { os.Remove(filepath.Join(cp, markerName)) })
	if !there || len(w) != 1 || !strings.Contains(w[0], "no marker") {
		t.Errorf("a copy with no marker: there %t, warned %v", there, w)
	}
	w, there = pruneAfter(t, func(cp string) { os.WriteFile(filepath.Join(cp, "ledger.db-wal"), nil, 0o600) })
	if !there || len(w) != 1 {
		t.Errorf("a copy with a log: there %t, warned %v", there, w)
	}
}

// What Open removes before it copies is what Prunable says, so that
// preflight counts it as room: the copies of a lower schema beyond copies-1
// of them, as they were when kept, not those with no marker.
func TestPrunable(t *testing.T) {
	dir := t.TempDir()
	size := func(names ...string) (n int64) {
		for _, name := range names {
			fi, err := os.Stat(filepath.Join(dir, name, markerName))
			if err != nil {
				t.Fatal(err)
			}
			n += fi.Size() + int64(len("a copy"))
		}
		return n
	}
	madeCopy(t, dir, "before-schema-030")
	madeCopy(t, dir, "before-schema-031")
	madeCopy(t, dir, "before-schema-040")
	os.MkdirAll(filepath.Join(dir, "before-schema-029"), 0o750)
	if n, want := Prunable(dir, 35, 1), size("before-schema-030", "before-schema-031"); n != want {
		t.Errorf("keeping 1: %d, want %d", n, want)
	}
	if n, want := Prunable(dir, 35, 2), size("before-schema-030"); n != want {
		t.Errorf("keeping 2: %d, want %d", n, want)
	}
}

// OnCopy is told of a copy before it is made: where, how big the ledger is,
// and the schemas; and not told when there is none to make.
func TestOnCopy(t *testing.T) {
	ctx := context.Background()
	dir, path := ledgerAt(t)
	var got []string
	var size int64
	on := OnCopy(func(d string, n int64, from, to int) {
		size = n
		got = append(got, fmt.Sprint(filepath.Base(d), from, to))
		if _, err := os.Stat(filepath.Join(d, "before-schema-035")); err == nil {
			t.Error("told after the copy was made")
		}
	})
	l, err := Open(ctx, path, time.UTC, on)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	if !slices.Equal(got, []string{fmt.Sprint(filepath.Base(dir), 35, 38)}) || size == 0 {
		t.Errorf("told %v, size %d", got, size)
	}
	got = nil
	l, err = Open(ctx, path, time.UTC, on)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	if got != nil {
		t.Errorf("told of a copy of an up-to-date ledger: %v", got)
	}
}

// The copy just made is never removed, even with a copy of a higher schema
// beside it (one kept before the ledger was put back at an older one): that
// one is left too.
func TestNewCopyStays(t *testing.T) {
	dir, path := ledgerAt(t)
	madeCopy(t, dir, "before-schema-036")
	l, err := Open(context.Background(), path, time.UTC, KeepCopies(1))
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	got := entriesOf(t, dir)
	for _, n := range []string{"before-schema-035", "before-schema-036"} {
		if !slices.Contains(got, n) {
			t.Errorf("%s was removed: %v", n, got)
		}
	}
}
