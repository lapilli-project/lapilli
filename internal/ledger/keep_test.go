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
	for _, q := range append(slices.Clone(undo036), "PRAGMA user_version = 35") {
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
	if v, _ := metaOf(t, path, "x"); v != 36 {
		t.Errorf("the ledger is at schema %d after opening, want 36", v)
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
	if v, _ := metaOf(t, p2, "x"); v != 36 {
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
	// A directory of a copy a ledger at schema 20 made, and a file named so,
	// which isn't a copy.
	if err := os.MkdirAll(filepath.Join(dir, "before-schema-020"), 0o750); err != nil {
		t.Fatal(err)
	}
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
	step(slices.Concat(undo036, undo035), 34, "before-schema-034")
	if !slices.Contains(entriesOf(t, dir), "before-schema-034") {
		t.Fatal("the copy of 34 isn't there")
	}
	step(undo036, 35, "before-schema-035")
	got := entriesOf(t, dir)
	for _, n := range stay {
		if !slices.Contains(got, n) {
			t.Errorf("%s was removed: %v", n, got)
		}
	}
	for _, n := range []string{"before-schema-020", "before-schema-034"} {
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
		os.MkdirAll(filepath.Join(d2, "before-schema-"+v), 0o750)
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
	err = l.keepCopy(done, dir, 35, 1)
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
