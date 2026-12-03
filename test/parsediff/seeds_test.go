package parsediff

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"lapilli.dev/internal/rules"
)

// testStrings are the string literals of the named functions of a Go test
// file of internal/rules, so that the seeds are the cases those tests hold,
// read from them as they stand; and the pairs among them, each a two-string
// composite literal.
func testStrings(t testing.TB, file string, funcs ...string) (all []string, pairs [][2]string) {
	t.Helper()
	return goStrings(t, filepath.Join("..", "..", "internal", "rules", file), funcs...)
}

// goStrings is testStrings of any Go file, by its path; with no funcs, of
// the whole file.
func goStrings(t testing.TB, path string, funcs ...string) (all []string, pairs [][2]string) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{}
	for _, n := range funcs {
		want[n] = true
	}
	str := func(e ast.Expr) (string, bool) {
		l, ok := e.(*ast.BasicLit)
		if !ok || l.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(l.Value)
		return s, err == nil
	}
	collect := func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BasicLit:
			if s, ok := str(n); ok {
				all = append(all, s)
			}
		case *ast.CompositeLit:
			if len(n.Elts) == 2 {
				a, ok1 := str(n.Elts[0])
				b, ok2 := str(n.Elts[1])
				if ok1 && ok2 {
					pairs = append(pairs, [2]string{a, b})
				}
			}
		}
		return true
	}
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && len(want) > 0 && !want[fn.Name.Name] {
			continue
		}
		ast.Inspect(d, collect)
	}
	if len(all) == 0 {
		t.Fatalf("no strings in %v of %s", funcs, path)
	}
	return all, pairs
}

// ruleExprs are the expressions of the rule files in the repository's test
// data.
func ruleExprs(t testing.TB) []string {
	t.Helper()
	var out []string
	for _, pat := range []string{
		"../../internal/rules/testdata/*.yaml",
		"../../internal/replay/testdata/*/rules.yml",
		"../../internal/replay/testdata/*.yaml",
	} {
		files, _ := filepath.Glob(pat)
		for _, p := range files {
			rs, err := rules.Load(p)
			if err != nil {
				continue
			}
			for _, r := range rs {
				out = append(out, r.Expr)
			}
		}
	}
	return out
}

// logqlSeeds are the LogQL expressions of the repository's tests, and the
// pairs among them: the whole of the files of internal/rules and
// internal/serve that test LogQL, read as they stand, each string that holds
// a stream selector and isn't a file of YAML.
func logqlSeeds(t testing.TB) (all []string, pairs [][2]string) {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join("..", "..", "internal", "rules", "*logql*_test.go"))
	for _, f := range []string{"loki_test.go"} {
		files = append(files, filepath.Join("..", "..", "internal", "rules", f))
	}
	for _, f := range []string{"backtest_grafana_test.go", "backtestmissed_test.go", "backtestwrite_test.go", "loki_test.go", "lokiadds_test.go", "lokifiles_test.go", "replayednone_test.go"} {
		files = append(files, filepath.Join("..", "..", "internal", "serve", f))
	}
	plausible := func(s string) bool {
		return len(s) <= 2000 && strings.Contains(s, "{") && strings.Contains(s, "}") &&
			!strings.Contains(s, "groups:") && !strings.Contains(s, "apiVersion")
	}
	for _, f := range files {
		a, p := goStrings(t, f)
		for _, s := range a {
			if plausible(s) {
				all = append(all, s)
			}
		}
		for _, q := range p {
			if plausible(q[0]) && plausible(q[1]) {
				pairs = append(pairs, q)
			}
		}
	}
	for _, s := range ruleExprs(t) {
		if plausible(s) {
			all = append(all, s)
		}
	}
	if len(all) == 0 {
		t.Fatal("no LogQL seeds")
	}
	return all, pairs
}

// rulesParsed is Lapilli's one form of a LogQL expression.
func rulesParsed(s string) (string, bool) { return rules.ParsedLogQL(s) }
