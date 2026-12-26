package serve

import (
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"lapilli.dev/internal/rules"
)

var sourceVerb = regexp.MustCompile(`%(\.\d+)?[a-z]`)

// literal is a string built in the source, with %s where it isn't written
// out: a constant of consts, or else what is put in.
func literal(e ast.Expr, consts map[string]string) (string, bool) {
	switch x := e.(type) {
	case *ast.BasicLit:
		s, err := strconv.Unquote(x.Value)
		return s, err == nil && x.Kind == gotoken.STRING
	case *ast.Ident:
		s, ok := consts[x.Name]
		return s, ok
	case *ast.BinaryExpr:
		a, aok := literal(x.X, consts)
		b, bok := literal(x.Y, consts)
		if !aok {
			a = "%s"
		}
		if !bok {
			b = "%s"
		}
		return a + b, aok || bok
	}
	return "", false
}

// sourceReasons are the texts of the errors and refusals written in the
// parts of a file that take says, each verb as %s.
func sourceReasons(t *testing.T, path string, take func(name string) bool) []string {
	t.Helper()
	f, err := parser.ParseFile(gotoken.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	consts := map[string]string{}
	ast.Inspect(f, func(n ast.Node) bool {
		if v, ok := n.(*ast.ValueSpec); ok && len(v.Names) == 1 && len(v.Values) == 1 {
			if s, ok := literal(v.Values[0], nil); ok {
				consts[v.Names[0].Name] = s
			}
		}
		return true
	})
	var out []string
	add := func(e ast.Expr) {
		s, ok := literal(e, consts)
		if !ok {
			return
		}
		s = strings.ReplaceAll(sourceVerb.ReplaceAllString(s, "%s"), "%w", "%s")
		if s != "%s" {
			out = append(out, s)
		}
	}
	inError := false
	visit := func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			name := ""
			switch fn := x.Fun.(type) {
			case *ast.Ident:
				name = fn.Name
			case *ast.SelectorExpr:
				if p, ok := fn.X.(*ast.Ident); ok {
					name = p.Name + "." + fn.Sel.Name
				}
			}
			if slices.Contains([]string{"refuse", "errors.New", "fmt.Errorf", "fmt.Sprintf"}, name) && len(x.Args) > 0 {
				add(x.Args[0])
				// An error's own words, not what is passed into them.
				return name != "errors.New"
			}
		case *ast.CompositeLit:
			if id, ok := x.Type.(*ast.Ident); ok && (id.Name == "notReplayed" || id.Name == "tooLarge") {
				for _, e := range x.Elts {
					add(e)
				}
			}
		case *ast.AssignStmt:
			if id, ok := x.Lhs[0].(*ast.Ident); ok && id.Name == "missing" && x.Tok == gotoken.DEFINE {
				add(x.Rhs[0])
			}
		case *ast.ReturnStmt:
			// An Error method's text.
			for _, e := range x.Results {
				if !inError {
					break
				}
				if b, ok := e.(*ast.BinaryExpr); ok {
					add(b)
				}
			}
		}
		return true
	}
	for _, d := range f.Decls {
		switch x := d.(type) {
		case *ast.FuncDecl:
			if take(x.Name.Name) {
				inError = x.Name.Name == "Error"
				ast.Inspect(x, visit)
				inError = false
			}
		case *ast.GenDecl:
			for _, s := range x.Specs {
				v, ok := s.(*ast.ValueSpec)
				if !ok || !take(v.Names[0].Name) {
					continue
				}
				if v.Names[0].Name == "monitorTypes" || v.Names[0].Name == "otherEngine" {
					ast.Inspect(v, func(n ast.Node) bool {
						switch x := n.(type) {
						case *ast.KeyValueExpr:
							if s, ok := literal(x.Value, consts); ok && s != "" {
								out = append(out, s)
							}
							return false
						case *ast.BasicLit:
							add(x)
						}
						return true
					})
					continue
				}
				ast.Inspect(v, visit)
			}
		}
	}
	return out
}

// Every reason a monitor isn't replayed that the source gives has a matcher,
// and every matcher a reason in the source.
func TestDatadogReasonsMatched(t *testing.T) {
	parallel(t)
	named := func(names ...string) func(string) bool {
		return func(n string) bool { return slices.Contains(names, n) }
	}
	got := sourceReasons(t, "../rules/datadog.go", named("monitorTypes", "otherEngine", "monitorRule", "monitorOptions",
		"parseMonitorQuery", "changeAgo", "errNotPlain", "unreplayed", "scopeOK"))
	got = append(got, sourceReasons(t, "../rules/datadogmath.go", func(string) bool { return true })...)
	got = append(got, sourceReasons(t, "../rules/datadogpercentile.go", func(string) bool { return true })...)
	got = append(got, sourceReasons(t, "../rules/datadogtop.go", func(string) bool { return true })...)
	got = append(got, sourceReasons(t, "../rules/datadogcount.go", func(string) bool { return true })...)
	got = append(got, sourceReasons(t, "../replay/monitorpercentile.go", func(string) bool { return true })...)
	got = append(got, sourceReasons(t, "../rules/datadogcomposite.go", func(string) bool { return true })...)
	got = append(got, sourceReasons(t, "../replay/monitorcomposite.go", func(string) bool { return true })...)
	got = append(got, sourceReasons(t, "../rules/terraform.go", named("terraformMonitor"))...)
	got = append(got, sourceReasons(t, "../replay/monitor.go", func(string) bool { return true })...)
	// The list of monitors and the client's start give no rule a reason.
	got = append(got, sourceReasons(t, "../datadog/client.go", func(n string) bool {
		return n != "New" && !strings.Contains(n, "onitor")
	})...)
	known := slices.Concat(datadogMonitorReasons, datadogReplayReasons, datadogTooLargeWhys)
	// A request past the deadline leaves the rule Unfinished, not this.
	unfinished := []string{"the next request's turn comes after the deadline: %s", "Datadog's rate limit resets after the deadline: %s"}
	if len(got) < 50 {
		t.Fatalf("only %d reasons found in the source: %q", len(got), got)
	}
	for _, f := range got {
		if !slices.Contains(known, f) && !slices.Contains(unfinished, f) {
			t.Errorf("no matcher for %q", f)
		}
	}
	for _, f := range known {
		// The wrappers' words are made by the replay around any history's.
		if f != datadogUnread && !slices.Contains(got, f) {
			t.Errorf("%q isn't in the source", f)
		}
	}
}

// datadogSample is a reason of the format f.
func datadogSample(f string) string {
	arg := "7"
	if strings.HasPrefix(f, "%s is Datadog's own model") {
		arg = "anomalies"
	}
	return strings.ReplaceAll(f, "%s", arg)
}

// Each reason is said in each language with as many %s as in English, and
// its words come back translated, the arguments in them.
func TestDatadogReasonsTranslated(t *testing.T) {
	parallel(t)
	all := slices.Concat(datadogMonitorReasons, datadogReplayReasons, datadogTooLargeWhys, []string{notYetDatadogChange})
	for _, lang := range Langs()[1:] {
		for _, f := range all {
			x, ok := catalogs[lang][f]
			if !ok {
				t.Errorf("%s: no translation for %q", lang, f)
			} else if a, b := strings.Count(f, "%s"), strings.Count(x, "%s"); a != b {
				t.Errorf("%s: %q has %d %%s, its translation %d", lang, f, a, b)
			}
		}
		for _, f := range slices.Concat(datadogMonitorReasons, datadogReplayReasons) {
			in := datadogSample(f)
			if f == datadogUnread {
				in = "the history couldn't be read: Datadog's answer isn't a timeseries response"
			}
			got := unsupportedText(lang, in)
			if got == in || strings.Contains(got, "%!") {
				t.Errorf("%s: %q is said %q", lang, in, got)
			}
		}
	}
}

// Several reasons are each said on their own, though a part's own words hold
// "; ", and what isn't known stays as it is.
func TestDatadogReasonsJoined(t *testing.T) {
	parallel(t)
	const (
		draft  = "it is a draft, which doesn't notify"
		window = `its window "last_5m; x" isn't last_Nm, last_Nh, last_1d or last_1w`
		multi  = "its multi field disagrees with its query"
		model  = "anomalies is Datadog's own model, which isn't replayed"
	)
	ko := catalogs["ko"]
	said := func(f string, args ...any) string { return tr("ko", f, args...) }
	for in, want := range map[string]string{
		draft + "; " + multi: ko[draft] + "; " + ko[multi],
		window + "; " + draft: said("its window %s isn't last_Nm, last_Nh, last_1d or last_1w", `"last_5m; x"`) +
			"; " + ko[draft],
		draft + "; " + window:                                 ko[draft] + "; " + said("its window %s isn't last_Nm, last_Nh, last_1d or last_1w", `"last_5m; x"`),
		draft + "; " + model:                                  ko[draft] + "; " + said("%s is Datadog's own model, which isn't replayed", "anomalies"),
		"something new; " + draft + "; more of it":            "something new; " + ko[draft] + "; more of it",
		"Datadog answered an error: a; " + draft:              said("Datadog answered an error: %s", "a; "+draft),
		rules.QueryFailed + "Datadog answered an error: a; b": said(newRelicQueryFailed, said("Datadog answered an error: %s", "a; b")),
		rules.HistoryUnread + "the type of metric a.b: Datadog's answer is too large: more than 7 series": said(newRelicQueryFailed,
			said(datadogUnread, said(datadogTypeOf, "a.b", said(datadogTooLarge, said("more than %s series", "7"))))),
		rules.HistoryUnread + "the type of metric a.b: connection refused": said(newRelicQueryFailed,
			said(datadogUnread, said(datadogTypeOf, "a.b", "connection refused"))),
		// Another history's failure isn't touched.
		rules.HistoryUnread + "connection refused": rules.HistoryUnread + "connection refused",
		"something new; and more":                  "something new; and more",
	} {
		if got := unsupportedText("ko", in); got != want {
			t.Errorf("%q\n got %q\nwant %q", in, got, want)
		}
		if got := unsupportedText("en", in); got != in {
			t.Errorf("in English %q is said %q", in, got)
		}
	}
}
