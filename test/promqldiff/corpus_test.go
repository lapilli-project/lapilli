package promqldiff

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestCorpus: every expression of the repository's rule files, tests and
// docs is read as Prometheus reads it. Differences that are classed in the
// README are no failure; one that isn't is.
func TestCorpus(t *testing.T) {
	corpus, err := Corpus()
	if err != nil {
		t.Fatal(err)
	}
	if len(corpus) < 100 {
		t.Fatalf("%d expressions in the repository: its files are not where the corpus looks", len(corpus))
	}
	for _, e := range corpus {
		for _, d := range Findings(e) {
			t.Errorf("%s", d)
		}
	}
}

// TestCases: the same, of the expressions written by hand.
func TestCases(t *testing.T) {
	for _, e := range Cases {
		for _, d := range Findings(e) {
			t.Errorf("%s", d)
		}
	}
}

// TestRefusedIsRare: the repository's own rules are all read by Lapilli:
// what it refuses of Prometheus's grammar is not what its users write.
func TestRefusedIsRare(t *testing.T) {
	corpus, err := Corpus()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range corpus {
		for _, d := range Compare(e) {
			// Names with a dot or a letter that isn't ASCII, which
			// Prometheus reads and ParsedExpr refuses (as MetricsQL reads
			// them otherwise), are what the tests of those names hold; and
			// a verb of a Go format, r%02d, is not a rule.
			if d.Kind == "refuse" && !strings.Contains(e, "%02d") && isASCII(e) && !dotted.MatchString(e) {
				t.Errorf("Lapilli refuses %q, which Prometheus reads", e)
			}
		}
	}
}

var classSpan = regexp.MustCompile("`((?:subset|harmless) / [a-z A-Z]+)`")

var dotted = regexp.MustCompile(`[A-Za-z_]\.[A-Za-z_]`)

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// TestClassesAreListed: each class of difference found is in the README,
// and each one the README lists is found, so that it is kept as it is.
func TestClassesAreListed(t *testing.T) {
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	corpus, _ := Corpus()
	seen := map[string]bool{}
	for _, e := range append(append([]string{}, Cases...), corpus...) {
		for _, d := range Compare(e) {
			if d.Class != "" {
				seen[d.Class+" / "+d.Why] = true
			}
		}
	}
	var missing []string
	for c := range seen {
		if !strings.Contains(string(readme), "`"+c+"`") {
			missing = append(missing, c)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("classes not in README.md: %v", missing)
	}
	// And the other way: each class the README names is found.
	var stale []string
	for _, m := range classSpan.FindAllStringSubmatch(string(readme), -1) {
		if !seen[m[1]] {
			stale = append(stale, m[1])
		}
	}
	if len(stale) > 0 {
		t.Errorf("classes in README.md that no case or corpus expression has: %v", stale)
	}
}

// TestSurvey lists every difference, classed or not, into the file named by
// SURVEY.
func TestSurvey(t *testing.T) {
	out := os.Getenv("SURVEY")
	if out == "" {
		t.Skip("SURVEY=file lists every difference into it")
	}
	corpus, _ := Corpus()
	var b strings.Builder
	for _, e := range append(append([]string{}, Cases...), corpus...) {
		for _, d := range Compare(e) {
			fmt.Fprintln(&b, d)
		}
	}
	os.WriteFile(out, []byte(b.String()), 0o644)
}
