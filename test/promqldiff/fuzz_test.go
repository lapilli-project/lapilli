package promqldiff

import (
	"testing"
	"unicode/utf8"
)

// FuzzCompare: whatever the input, Lapilli's readers and Prometheus's parser
// agree on what an expression is, or the difference is one that
// README.md classes. Seeded with the corpus and the cases written by hand.
func FuzzCompare(f *testing.F) {
	corpus, err := Corpus()
	if err != nil {
		f.Fatal(err)
	}
	for _, e := range Cases {
		f.Add(e)
	}
	for _, e := range corpus {
		f.Add(e)
	}
	f.Fuzz(func(t *testing.T, expr string) {
		// What no history is asked: Lapilli reads 16 KiB at most, and a
		// string that isn't UTF-8 is a rule file that doesn't load.
		if len(expr) > 2048 || !utf8.ValidString(expr) {
			return
		}
		for _, d := range Findings(expr) {
			t.Errorf("%s", d)
		}
	})
}
