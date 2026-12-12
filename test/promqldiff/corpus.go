package promqldiff

import (
	"bytes"
	"encoding/json"
	"go/ast"
	goparser "go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Root is the repository's root, from this directory.
const Root = "../.."

// exprKeys are the keys an expression is the value of: a Prometheus rule's,
// a Grafana rule's and dashboard's, a cloud alarm's.
var exprKeys = map[string]bool{"expr": true, "expression": true, "query": true, "promql": true, "promqlquery": true}

var (
	exprLine = regexp.MustCompile(`(?m)^\s*(?:-\s*)?(?:expr|query|expression|promql)"?:\s*(\S.*)$`)
	fence    = regexp.MustCompile("(?s)```(?:promql|PromQL)\\s*\n(.*?)```")
)

// walk collects the string values of exprKeys in a decoded document.
func walk(v any, out *[]string) {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			if s, ok := x.(string); ok && exprKeys[strings.ToLower(k)] {
				*out = append(*out, s)
				continue
			}
			walk(x, out)
		}
	case map[any]any:
		for k, x := range v {
			if s, ok := x.(string); ok && exprKeys[strings.ToLower(strconvAny(k))] {
				*out = append(*out, s)
				continue
			}
			walk(x, out)
		}
	case []any:
		for _, x := range v {
			walk(x, out)
		}
	}
}

func strconvAny(k any) string {
	s, _ := k.(string)
	return s
}

// ExprsIn are the expressions that text holds as a document of YAML or
// JSON, in lines of expr: or query:, or in a fence of promql.
func ExprsIn(text string) []string {
	var out []string
	dec := yaml.NewDecoder(strings.NewReader(text))
	for {
		var doc any
		if err := dec.Decode(&doc); err != nil {
			break
		}
		walk(doc, &out)
	}
	var j any
	if json.Unmarshal([]byte(text), &j) == nil {
		walk(j, &out)
	}
	for _, m := range exprLine.FindAllStringSubmatch(text, -1) {
		v := strings.TrimSpace(m[1])
		if i := strings.Index(v, " #"); i >= 0 && !strings.ContainsAny(v[:i], `"'`) {
			v = strings.TrimSpace(v[:i])
		}
		if v == "|" || v == ">" || v == "|-" || v == ">-" {
			continue
		}
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			if u, err := strconv.Unquote(v); err == nil && v[0] == '"' {
				v = u
			} else {
				v = strings.ReplaceAll(v[1:len(v)-1], "''", "'")
			}
		}
		out = append(out, v)
	}
	for _, m := range fence.FindAllStringSubmatch(text, -1) {
		out = append(out, strings.TrimSpace(m[1]))
	}
	return out
}

// goStrings are the string literals of a Go file.
func goStrings(path string) []string {
	f, err := goparser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		return nil
	}
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		if l, ok := n.(*ast.BasicLit); ok && l.Kind == token.STRING {
			if s, err := strconv.Unquote(l.Value); err == nil {
				out = append(out, s)
			}
		}
		return true
	})
	return out
}

// Corpus is every expression of an alert rule that the repository's files
// hold: its rule files, test data, docs, charts and the string literals of
// its tests, in the order they are found, each once.
func Corpus() ([]string, error) {
	var out []string
	seen := map[string]bool{}
	add := func(es []string) {
		for _, e := range es {
			e = strings.TrimSpace(e)
			if e != "" && len(e) <= 16<<10 && !seen[e] {
				seen[e] = true
				out = append(out, e)
			}
		}
	}
	err := filepath.WalkDir(Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "promqldiff", "parsediff":
				return filepath.SkipDir
			}
			return nil
		}
		switch filepath.Ext(p) {
		case ".yaml", ".yml", ".json", ".md", ".sh", ".tpl", ".txt", ".rules":
			b, err := os.ReadFile(p)
			if err != nil || bytes.IndexByte(b, 0) >= 0 {
				return nil
			}
			add(ExprsIn(string(b)))
		case ".go":
			for _, s := range goStrings(p) {
				if strings.Contains(s, "expr") || strings.Contains(s, "query") {
					add(ExprsIn(s))
				}
			}
		}
		return nil
	})
	slices.Sort(out)
	return out, err
}
