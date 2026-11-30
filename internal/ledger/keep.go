package ledger

import (
	"context"
	"errors"
	"fmt"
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

// keepCopy copies the ledger, at schema version have, into
// dir/before-schema-NNN/ledger.db, then removes the oldest copies beyond
// keep. It runs before the first step of an upgrade, when nothing else
// writes: VACUUM INTO reads through the connection, so what is only in the
// write-ahead log is in the copy. The copy is made in a directory of its
// own name and moved into place when it is complete, so none that is partial
// is ever under the final name; one of the same schema from an earlier try
// is replaced only then. A copy that fails leaves nothing behind.
func (l *Ledger) keepCopy(ctx context.Context, dir string, have, keep int) error {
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
	l.prune(dir, keep)
	return nil
}

// prune removes the oldest copies in dir beyond keep, by schema: only
// directories named as a copy is (KeptName), nothing else in dir. One that
// can't be removed is left, and said in Warnings.
func (l *Ledger) prune(dir string, keep int) {
	es, err := os.ReadDir(dir)
	if err != nil {
		l.warnings = append(l.warnings, fmt.Sprintf("the copies of the ledger in %s can't be listed to remove the oldest: %v", dir, err))
		return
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
		all = append(all, kept{v, e.Name()})
	}
	slices.SortFunc(all, func(a, b kept) int { return b.version - a.version })
	for _, k := range all[min(keep, len(all)):] {
		if err := os.RemoveAll(filepath.Join(dir, k.name)); err != nil {
			l.warnings = append(l.warnings, fmt.Sprintf("the copy %s of the ledger can't be removed: %v", filepath.Join(dir, k.name), err))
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
