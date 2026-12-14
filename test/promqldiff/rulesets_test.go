package promqldiff

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// ruleSetExprs are the expressions of every alerting and recording rule of
// the public rule sets (test/rulesets), by file.
func ruleSetExprs(t *testing.T) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	dir := filepath.Join(Root, "test", "rulesets", "files")
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		dec := yaml.NewDecoder(strings.NewReader(string(b)))
		for {
			var doc struct {
				Groups []struct {
					Rules []struct {
						Expr string `yaml:"expr"`
					} `yaml:"rules"`
				} `yaml:"groups"`
			}
			if err := dec.Decode(&doc); err != nil {
				break
			}
			for _, g := range doc.Groups {
				for _, r := range g.Rules {
					out[p] = append(out[p], strings.TrimSpace(r.Expr))
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestRuleSets: every expression of the public rule sets is read as
// Prometheus reads it, and none that Prometheus reads is refused.
func TestRuleSets(t *testing.T) {
	files := ruleSetExprs(t)
	n, refused, promRefused := 0, 0, 0
	for p, es := range files {
		for _, e := range es {
			n++
			if _, ok := ParseAny(e); !ok {
				promRefused++
			}
			for _, d := range Compare(e) {
				switch {
				case d.Class == "":
					t.Errorf("%s: %s", p, d)
				case d.Kind == "refuse":
					refused++
					t.Errorf("%s: Lapilli refuses %q, which Prometheus reads", p, e)
				}
			}
		}
	}
	t.Logf("%d files, %d expressions; Prometheus refuses %d, Lapilli refuses %d of the rest", len(files), n, promRefused, refused)
	if n < 1000 {
		t.Fatalf("%d expressions: the rule sets are not where the test looks", n)
	}
}
