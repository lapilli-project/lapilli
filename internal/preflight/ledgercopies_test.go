package preflight

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/ledger/ledgertest"
)

// oldLedger makes a SQLite ledger one schema behind this release's, and says
// the directory it is in.
func oldLedger(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "ledger.db")
	l, err := ledger.Open(context.Background(), path, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range append(append([]string{}, ledgertest.Undo036...), "PRAGMA user_version = 35") {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	return dir
}

// A ledger an upgrade is due for is said, with copies kept, to be copied
// first, into which directory and how big the ledger is; with none kept,
// to need a copy first, as it was.
func TestLedgerSaysTheCopy(t *testing.T) {
	dir := oldLedger(t)
	for _, copies := range []int{1, 0} {
		c := config()
		c.Serve.Ledger, c.Serve.LedgerCopies = dir, copies
		p := newRun(c)
		p.ledger(context.Background())
		it := itemOf(p, "ledger.sqlite")
		if it == nil || it.State != OK {
			t.Fatalf("copies %d: %+v", copies, it)
		}
		if copies == 1 {
			if !strings.Contains(it.What, "keeps a copy first in before-schema-035 beside it (the ledger is ") || strings.Contains(it.What, "keep a copy first") {
				t.Errorf("copies kept: %q", it.What)
			}
		} else if !strings.Contains(it.What, "a release before 036 can't open it after: keep a copy first") {
			t.Errorf("copies 0: %q", it.What)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "before-schema-035")); err == nil {
		t.Error("preflight made the copy")
	}
}

// A volume known to have less room than the ledger is a problem when a copy
// is kept; one that isn't known, or has the room, is ok.
func TestCopySays(t *testing.T) {
	dir := oldLedger(t)
	pr := ledger.Probed{There: true, Version: 35, Knows: 36}
	size := ledgerBytes(dir)
	if size == 0 {
		t.Fatal("the ledger has no size")
	}
	for _, x := range []struct {
		free     uint64
		known    bool
		state    State
		saysFree bool
	}{
		{0, false, OK, false},
		{size, true, OK, true},
		{size - 1, true, Problem, true},
		{10 * size, true, OK, true},
	} {
		state, what, fix := copySays(pr, dir, x.free, x.known)
		if state != x.state || strings.Contains(what, " free") != x.saysFree {
			t.Errorf("%+v: %s %q", x, state, what)
		}
		if state == Problem && !strings.Contains(fix, "--ledger-copies 0") {
			t.Errorf("the fix doesn't say the way out: %q", fix)
		}
	}
}
