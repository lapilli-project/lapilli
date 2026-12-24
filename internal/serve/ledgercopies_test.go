package serve

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/ledger/ledgertest"
)

// serve opens its SQLite ledger keeping Config.LedgerCopies copies from
// before an upgrade: one in before-schema-NNN beside it, none with 0.
func TestOpenLedgerKeepsCopies(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, copies := range []int{1, 0} {
		dir := t.TempDir()
		path := filepath.Join(dir, "ledger.db")
		l, err := ledger.Open(ctx, path, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		l.Close()
		db, err := sql.Open("sqlite", "file:"+path)
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range append(slices.Concat(ledgertest.Undo038, ledgertest.Undo037, ledgertest.Undo036), "PRAGMA user_version = 35") {
			if _, err := db.Exec(q); err != nil {
				t.Fatal(q, err)
			}
		}
		db.Close()
		l, err = openLedger(ctx, Config{Ledger: dir, LedgerCopies: copies, Loc: time.UTC}, log)
		if err != nil {
			t.Fatal(err)
		}
		l.Close()
		_, err = os.Stat(filepath.Join(dir, "before-schema-035", "ledger.db"))
		if (err == nil) != (copies == 1) {
			t.Errorf("copies %d: the copy's stat says %v", copies, err)
		}
	}
}
