package ledger

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
)

// Option changes how Open opens a SQLite ledger.
type Option func(*openConfig)

type openConfig struct {
	copies int
	// onCopy is told of a copy before it is made; failMigration, set by
	// tests, makes a schema file fail.
	onCopy        func(dir string, bytes int64, from, to int)
	failMigration func(file string) error
}

// OnCopy is called before Open copies a ledger, which can take long: with the
// directory the copy goes into, how many bytes the ledger takes (ledger.db
// and its write-ahead log), and the schema it is at and the one it is
// upgraded to.
func OnCopy(f func(dir string, bytes int64, from, to int)) Option {
	return func(c *openConfig) { c.onCopy = f }
}

// DefaultCopies is how many copies of the ledger Open keeps from before a
// schema upgrade when it isn't told.
const DefaultCopies = 1

// KeepCopies is how many copies of the ledger Open keeps, each from before
// an upgrade of its schema (KeptName), the oldest removed once a new one is
// complete. 0 keeps none: the ledger is upgraded as it is.
func KeepCopies(n int) Option {
	return func(c *openConfig) { c.copies = max(n, 0) }
}

// keptPrefix starts the name of a directory that holds a copy of the ledger
// from before an upgrade.
const keptPrefix = "before-schema-"

// KeptName is the name of the directory, beside ledger.db, that holds the
// copy of the ledger as it was at schema version: before-schema-036 for
// 36. A release that knows that schema opens it as a ledger of its own, in
// that directory (lapilli serve --ledger DIR/before-schema-036).
func KeptName(version int) string { return fmt.Sprintf("%s%03d", keptPrefix, version) }

// keptDir matches the name of such a directory, and nothing else.
var keptDir = regexp.MustCompile(`^` + keptPrefix + `(\d{3})$`)

// ErrCopy is a copy of the ledger that couldn't be made before an upgrade:
// the ledger is not upgraded.
var ErrCopy = errors.New("couldn't keep a copy of the ledger before upgrading it")

// copyHint says what to do about a copy that failed.
const copyHint = "free space on the volume or grow it, or start with --ledger-copies 0 to upgrade without a copy"

// markerName is the file in a copy's directory that says what the copy was
// when it was complete.
const markerName = "kept"

// marker is what a copy's marker says of its ledger.db: its size and its
// modification time in nanoseconds.
func marker(file string) (string, error) {
	fi, err := os.Stat(file)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("size=%d mtime=%d\n", fi.Size(), fi.ModTime().UnixNano()), nil
}

// keepCopy copies the ledger, at schema version have and upgraded to
// version to, into dir/before-schema-NNN/ledger.db, after removing the
// copies of lower schemas down to keep-1. A copy of a higher schema (one
// from before a ledger was put back at an older one) is left, and the copy
// just made is never removed.
// It runs before the first step of an upgrade, when nothing else writes:
// VACUUM INTO reads through the connection, so what is only in the
// write-ahead log is in the copy. The copy is made in a directory of its
// own name and moved into place when it is complete, with a marker that says
// what it was, so none that is partial is ever under the final name; one of
// the same schema from an earlier try is replaced only then. A copy that
// fails leaves nothing behind.
func (l *Ledger) keepCopy(ctx context.Context, dir string, have, to int, cfg *openConfig) error {
	keep := cfg.copies
	final := filepath.Join(dir, KeptName(have))
	part := final + ".partial"
	old := final + ".replaced"
	fail := func(what string, err error) error {
		os.RemoveAll(part)
		return fmt.Errorf("%w: %s: %v: %s", ErrCopy, what, err, copyHint)
	}
	// What an earlier try that was killed left, ours by name.
	for _, p := range []string{part, old} {
		if err := os.RemoveAll(p); err != nil {
			return fail("clearing "+p, err)
		}
	}
	// Room for the new copy first: the older ones that go anyway.
	l.prune(dir, have, keep-1)
	if cfg.onCopy != nil {
		cfg.onCopy(dir, ledgerSize(filepath.Join(dir, "ledger.db")), have, to)
	}
	if err := os.Mkdir(part, 0o750); err != nil {
		return fail("making "+part, err)
	}
	file := filepath.Join(part, "ledger.db")
	if _, err := l.w.ExecContext(ctx, "VACUUM INTO ?", file); err != nil {
		return fail("copying the ledger into "+part, err)
	}
	if err := syncFile(file); err != nil {
		return fail("writing "+file, err)
	}
	m, err := marker(file)
	if err != nil {
		return fail("reading "+file, err)
	}
	if err := os.WriteFile(filepath.Join(part, markerName), []byte(m), 0o640); err != nil {
		return fail("writing the copy's marker", err)
	}
	replaced := false
	if _, err := os.Lstat(final); err == nil {
		if err := os.Rename(final, old); err != nil {
			return fail("moving the earlier copy aside", err)
		}
		replaced = true
	}
	if err := os.Rename(part, final); err != nil {
		if replaced {
			os.Rename(old, final)
		}
		return fail("moving the copy to "+final, err)
	}
	if replaced {
		os.RemoveAll(old)
	}
	l.kept = final
	return nil
}

// ledgerSize is what the ledger at file takes: the file and its write-ahead
// log.
func ledgerSize(file string) int64 {
	var n int64
	for _, f := range []string{file, file + "-wal"} {
		if fi, err := os.Stat(f); err == nil {
			n += fi.Size()
		}
	}
	return n
}

// copyOf is a copy of the ledger in dir that is to go: its path and the
// bytes it holds.
type copyOf struct {
	path  string
	bytes int64
}

// stale is the copies in dir of a schema below the one given, beyond the
// keep newest of them, that may be removed, and a sentence for each that
// may not. A copy may be removed only if it is as it was when it was
// complete: it has its marker, its ledger.db is as the marker says, no log
// (-wal, -shm) is beside it and it holds no copies of its own. A copy that
// was opened as a ledger since, as one is to go back to it, holds what was
// written there, and no other copy of it exists.
func stale(dir string, below, keep int) (rm []copyOf, said []string) {
	es, err := os.ReadDir(dir)
	if err != nil {
		return nil, []string{fmt.Sprintf("the copies of the ledger in %s can't be listed to remove the oldest: %v", dir, err)}
	}
	type kept struct {
		version int
		name    string
	}
	var all []kept
	for _, e := range es {
		m := keptDir.FindStringSubmatch(e.Name())
		if m == nil || !e.IsDir() {
			continue
		}
		v, _ := strconv.Atoi(m[1])
		if v < below {
			all = append(all, kept{v, e.Name()})
		}
	}
	slices.SortFunc(all, func(a, b kept) int { return b.version - a.version })
	for _, k := range all[min(max(keep, 0), len(all)):] {
		p := filepath.Join(dir, k.name)
		if why := used(p); why != "" {
			said = append(said, fmt.Sprintf("the copy %s of the ledger is not removed: %s", p, why))
			continue
		}
		rm = append(rm, copyOf{p, treeSize(p)})
	}
	return rm, said
}

// used says why the copy in dir is not as it was when it was complete, "" if
// it is.
func used(dir string) string {
	want, err := os.ReadFile(filepath.Join(dir, markerName))
	if err != nil {
		return "it has no marker, so it isn't known to be one serve made and left as it was"
	}
	got, err := marker(filepath.Join(dir, "ledger.db"))
	if err != nil || got != string(want) {
		return "it was opened as a ledger since it was kept, and written to"
	}
	for _, f := range []string{"ledger.db-wal", "ledger.db-shm"} {
		if _, err := os.Lstat(filepath.Join(dir, f)); err == nil {
			return "it was opened as a ledger since it was kept: " + f + " is beside it"
		}
	}
	es, err := os.ReadDir(dir)
	if err != nil {
		return "it can't be listed: " + err.Error()
	}
	for _, e := range es {
		if keptDir.MatchString(e.Name()) {
			return "it was opened as a ledger since it was kept, and holds copies of its own"
		}
	}
	return ""
}

// treeSize is the bytes of the files under dir.
func treeSize(dir string) int64 {
	var n int64
	filepath.WalkDir(dir, func(_ string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			if fi, err := e.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}

// Prunable is the bytes that the copies in dir hold that Open removes before
// it copies a ledger at schema have, keeping copies: those of a lower schema
// beyond copies-1 of them that are as they were when kept. It is what
// lapilli preflight counts as room.
func Prunable(dir string, have, copies int) int64 {
	rm, _ := stale(dir, have, copies-1)
	var n int64
	for _, c := range rm {
		n += c.bytes
	}
	return n
}

// prune removes the copies in dir of a schema below the one given beyond
// the keep newest of them that stale says may go. One that can't be removed,
// and one that mustn't, is left, and said in Warnings.
func (l *Ledger) prune(dir string, below, keep int) {
	rm, said := stale(dir, below, keep)
	for _, c := range rm {
		if err := os.RemoveAll(c.path); err != nil {
			said = append(said, fmt.Sprintf("the copy %s of the ledger can't be removed: %v", c.path, err))
		}
	}
	for _, w := range said {
		if !slices.Contains(l.warnings, w) {
			l.warnings = append(l.warnings, w)
		}
	}
}

// Kept is the directory that holds the copy Open made of the ledger before
// upgrading it, "" if it made none.
func (l *Ledger) Kept() string { return l.kept }

// syncFile writes what the file holds to disk.
func syncFile(name string) error {
	f, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	err = f.Sync()
	return errors.Join(err, f.Close())
}
