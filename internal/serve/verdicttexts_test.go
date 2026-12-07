package serve

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/verdict"
)

// verdictTexts are the texts internal/verdict gives its Say, read from its
// source: the format of every call of say, a string literal, a sum of them
// or a constant of the package. A call of any other kind is a text the
// catalogs can't be held to, so it is an error (bad).
func verdictTexts(t *testing.T) (texts []string, bad []string) {
	t.Helper()
	dir := filepath.Join("..", "verdict")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	fset := gotoken.NewFileSet()
	var files []*ast.File
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, n), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	// The package's constants that are strings, by name.
	consts := map[string]ast.Expr{}
	for _, f := range files {
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != gotoken.CONST {
				continue
			}
			for _, sp := range g.Specs {
				vs := sp.(*ast.ValueSpec)
				for i, name := range vs.Names {
					if i < len(vs.Values) {
						consts[name.Name] = vs.Values[i]
					}
				}
			}
		}
	}
	var eval func(e ast.Expr, depth int) (string, bool)
	eval = func(e ast.Expr, depth int) (string, bool) {
		if depth > 8 {
			return "", false
		}
		switch x := e.(type) {
		case *ast.BasicLit:
			if x.Kind != gotoken.STRING {
				return "", false
			}
			s, err := strconv.Unquote(x.Value)
			return s, err == nil
		case *ast.Ident:
			if v, ok := consts[x.Name]; ok {
				return eval(v, depth+1)
			}
		case *ast.BinaryExpr:
			if x.Op != gotoken.ADD {
				return "", false
			}
			a, ok1 := eval(x.X, depth+1)
			b, ok2 := eval(x.Y, depth+1)
			return a + b, ok1 && ok2
		case *ast.ParenExpr:
			return eval(x.X, depth+1)
		}
		return "", false
	}
	// Only in a function that has a say of type Say: another say (a rule
	// name's) is not the report's.
	hasSay := func(fd *ast.FuncDecl) bool {
		for _, p := range fd.Type.Params.List {
			if id, ok := p.Type.(*ast.Ident); !ok || id.Name != "Say" {
				continue
			}
			for _, n := range p.Names {
				if n.Name == "say" {
					return true
				}
			}
		}
		return false
	}
	for _, f := range files {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil || !hasSay(fd) {
				continue
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				c, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if id, ok := c.Fun.(*ast.Ident); !ok || id.Name != "say" {
					return true
				}
				pos := fset.Position(c.Pos())
				if len(c.Args) == 0 {
					bad = append(bad, fmt.Sprintf("%s: say with no text", pos))
					return true
				}
				s, ok := eval(c.Args[0], 0)
				if !ok {
					bad = append(bad, fmt.Sprintf("%s: the text given to say is not a string literal or a constant", pos))
					return true
				}
				texts = append(texts, s)
				return true
			})
		}
	}
	return texts, bad
}

// Every text internal/verdict gives its Say, so that lapilli serve may say
// the report in its language, is in every catalog.
func TestVerdictTextsInCatalogs(t *testing.T) {
	parallel(t)
	texts, bad := verdictTexts(t)
	for _, b := range bad {
		t.Error(b)
	}
	// The scan must find them: a rename of say would find none.
	if len(texts) < 100 {
		t.Fatalf("found %d texts given to say in internal/verdict, want more than 100", len(texts))
	}
	t.Logf("%d calls of say in internal/verdict", len(texts))
	if dump := os.Getenv("LAPILLI_DUMP_VERDICT_TEXTS"); dump != "" {
		var uniq []string
		for _, x := range texts {
			if !slices.Contains(uniq, x) {
				uniq = append(uniq, x)
			}
		}
		var b strings.Builder
		for _, x := range uniq {
			b.WriteString(strconv.Quote(x) + "\n")
		}
		if err := os.WriteFile(dump, []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	for _, x := range texts {
		if seen[x] {
			continue
		}
		seen[x] = true
		for lang, m := range catalogs {
			if _, ok := m[x]; !ok {
				t.Errorf("%s has no translation of %q", lang, x)
			}
		}
	}
	t.Logf("%d different texts", len(seen))
}

// A digest in Korean says its report in Korean: the first lines, the
// tables' heads, the notes and the sections, with no text missing from the
// catalog.
func TestDigestReportInKorean(t *testing.T) {
	ctx := context.Background()
	s, _ := server(t, func(c *Config) { c.Lang = "ko" })
	from := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 0, 7)
	at := from.Add(26 * time.Hour)
	rep := &verdict.Report{
		From: from, To: to,
		NoisyAt:  verdict.NoisyAt{Firings: 5, Precision: 0.2},
		Unjudged: 30,
		Rules: []verdict.RuleResult{
			{Rule: "HighErrorRate", Severity: "page", Firings: 41, Black: 41, Noisy: true, Replayed: true, AsleepBlack: 3, OffHoursBlack: 2},
			{Rule: "DiskFillingUp", Severity: "ticket", Firings: 6, White: 2, Black: 4, Refired: 1, Incidents: 2, First: 1, Alone: 1, Replayed: true},
			{Rule: "Watchdog", Firings: 30, Black: 30, Unjudged: 30, Replayed: true},
			{Rule: "Idle", Replayed: true},
			{Rule: "Odd", Unsupported: "not PromQL"},
		},
		Incidents: []verdict.IncidentResult{
			{Incident: incident.Incident{ID: "INC-1", Title: "Checkout errors", Start: at, End: at.Add(time.Hour)}, CaughtBy: []verdict.Catch{{Rule: "DiskFillingUp", Delay: 2 * time.Minute, Noisy: true}}},
			{Incident: incident.Incident{ID: "INC-2", Title: "Queue stuck", Start: at.Add(5 * time.Hour), End: at.Add(6 * time.Hour)}},
		},
		Suggestions: []verdict.Suggestion{{Rule: "HighErrorRate", For: 5 * time.Minute, NewFor: 15 * time.Minute, Before: verdict.RuleResult{Firings: 41}, After: verdict.RuleResult{Firings: 9}, Incidents: 2, Later: 3 * time.Minute}},
		NearMisses: []verdict.NearMiss{{Incident: "INC-2", Rule: "HighErrorRate", Held: 3 * time.Minute, For: 5 * time.Minute, NewFor: time.Minute, Delay: time.Minute,
			Before: verdict.RuleResult{Firings: 41, Black: 41}, After: &verdict.RuleResult{Firings: 60, Black: 58}}},
		Hours: &verdict.HoursUsed{Zone: "UTC", Work: "09:00-18:00", Sleep: "22:00-08:00"},
	}
	missing.Lock()
	clear(missing.m)
	missing.Unlock()
	text, err := s.digestText(ctx, rep, nil, from, to, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, en := range []string{"firings,", "written down", "Out of hours", "What each rule adds", "Rules that nearly caught", "RULE ", "INCIDENT ", "Noisy rules that", "never fired", "had no alert", "PRECISION"} {
		if strings.Contains(text, en) {
			t.Errorf("the digest still says %q:\n%s", en, text)
		}
	}
	for _, ko := range []string{"알림 ", "정탐률", "인시던트", "업무 시간 밖", "규칙별 기여", "거의 탐지할 뻔한 규칙", "한 번도 울리지 않은 규칙"} {
		if !strings.Contains(text, ko) {
			t.Errorf("the digest doesn't say %q:\n%s", ko, text)
		}
	}
	missing.Lock()
	for k := range missing.m {
		t.Errorf("no translation: %q", k)
	}
	missing.Unlock()
	t.Log("\n" + text)
}
