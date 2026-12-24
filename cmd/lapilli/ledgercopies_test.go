package main

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/ledger/ledgertest"
)

// lapilli serve takes --ledger-copies: 1 when it isn't given, a number of
// copies, 0 or more; refused beside --ledger-url-file, whose Postgres ledger
// it doesn't copy; and the help lists it.
func TestServeLedgerCopies(t *testing.T) {
	parallel(t)
	base := []string{"--rules", "rules.yaml", "--prometheus", "http://x"}
	st, err := readServe(base, true)
	if err != nil || st.cfg.LedgerCopies != 1 {
		t.Errorf("by default: %d %v", st.cfg.LedgerCopies, err)
	}
	for in, want := range map[string]int{"0": 0, "1": 1, "3": 3} {
		st, err := readServe(append([]string{"--ledger-copies", in}, base...), true)
		if err != nil || st.cfg.LedgerCopies != want {
			t.Errorf("--ledger-copies %s: %d %v", in, st.cfg.LedgerCopies, err)
		}
	}
	for _, bad := range []string{"-1", "two", ""} {
		if _, err := readServe(append([]string{"--ledger-copies", bad}, base...), true); err == nil || !strings.Contains(err.Error(), "--ledger-copies") {
			t.Errorf("--ledger-copies %q: %v", bad, err)
		}
	}
	_, err = readServe(append([]string{"--ledger-copies", "1", "--ledger-url-file", "url"}, base...), true)
	if err == nil || !strings.Contains(err.Error(), "--ledger-copies") || !strings.Contains(err.Error(), "--ledger-url-file") {
		t.Errorf("beside --ledger-url-file: %v", err)
	}
	// Given with the default, too: asked for, so refused where it can't be.
	_, err = readServe(append([]string{"--ledger-copies", "0", "--ledger-url-file", "url"}, base...), true)
	if err == nil {
		t.Error("--ledger-copies 0 beside --ledger-url-file isn't refused")
	}
	var out, errs bytes.Buffer
	if code := run([]string{"serve", "-h"}, &out, &errs); code != 0 || !strings.Contains(out.String(), "--ledger-copies N") {
		t.Errorf("the help: %d", code)
	}
}

// lapilli ledger copy takes --ledger-copies as serve does: 1 by default, so
// the SQLite ledger it upgrades is kept as it was; 0 keeps none; a bad number
// and two Postgres ledgers are refused; and the help lists it.
func TestLedgerCopyCopies(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	old := func() string {
		dir := filepath.Join(t.TempDir(), "ledger")
		os.MkdirAll(dir, 0o750)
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
		defer db.Close()
		for _, q := range append(slices.Concat(ledgertest.Undo038, ledgertest.Undo037, ledgertest.Undo036), "PRAGMA user_version = 35") {
			if _, err := db.Exec(q); err != nil {
				t.Fatal(q, err)
			}
		}
		return dir
	}
	var out, errs bytes.Buffer
	kept := func(dir string) bool {
		_, err := os.Stat(filepath.Join(dir, "before-schema-035", "ledger.db"))
		return err == nil
	}
	from := old()
	if code := run([]string{"ledger", "copy", "--ledger", from, "--to", filepath.Join(t.TempDir(), "to")}, &out, &errs); code != 0 {
		t.Fatalf("%d %s", code, errs.String())
	}
	if !kept(from) {
		t.Error("no copy of the ledger as it was, by default")
	}
	from = old()
	if code := run([]string{"ledger", "copy", "--ledger", from, "--ledger-copies", "0", "--to", filepath.Join(t.TempDir(), "to")}, &out, &errs); code != 0 {
		t.Fatalf("%d %s", code, errs.String())
	}
	if kept(from) {
		t.Error("a copy with --ledger-copies 0")
	}
	for _, args := range [][]string{
		{"ledger", "copy", "--ledger", from, "--ledger-copies", "-1", "--to", t.TempDir()},
		{"ledger", "copy", "--ledger", from, "--ledger-copies", "x", "--to", t.TempDir()},
		{"ledger", "copy", "--ledger-url-file", "a", "--ledger-copies", "1", "--to-url-file", "b"},
	} {
		errs.Reset()
		if code := run(args, &out, &errs); code != 2 || !strings.Contains(errs.String(), "--ledger-copies") {
			t.Errorf("%q: %d %s", args, code, errs.String())
		}
	}
	out.Reset()
	if code := run([]string{"ledger", "-h"}, &out, &errs); code != 0 || !strings.Contains(out.String(), "--ledger-copies N") {
		t.Errorf("the help: %d", code)
	}
}
