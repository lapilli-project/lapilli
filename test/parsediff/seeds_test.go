package parsediff

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"testing"

	"lapilli.dev/internal/rules"
)

// testStrings are the string literals of the named functions of a Go test
// file of internal/rules, so that the seeds are the cases those tests hold,
// read from them as they stand; and the pairs among them, each a two-string
// composite literal.
func testStrings(t testing.TB, file string, funcs ...string) (all []string, pairs [][2]string) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filepath.Join("..", "..", "internal", "rules", file), nil, 0)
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
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || !want[fn.Name.Name] {
			continue
		}
		ast.Inspect(fn, func(n ast.Node) bool {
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
		})
	}
	if len(all) == 0 {
		t.Fatalf("no strings in %v of %s", funcs, file)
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
