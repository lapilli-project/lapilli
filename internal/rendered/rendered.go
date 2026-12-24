package rendered

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"lapilli.dev/internal/rules"
)

// What is read of a repository and a render.
const (
	MaxOutput = 32 << 20
	maxFiles  = 200000
	maxEnvs   = 20
	maxValues = 100
)

// Change is what a proposal sets in a rule, as the changes API gives it to
// a recipe: everything in it is untrusted.
type Change struct {
	Group      string `json:"group"`
	Name       string `json:"name"`
	BeforeHash string `json:"before_hash"`
	AfterHash  string `json:"after_hash"`
	Field      string `json:"field"` // "for" or "threshold"
	Value      string `json:"value"`
	Bound      int    `json:"bound"`
}

// Env is one environment: what RENDER renders there, and the values files
// it reads, in helm's order. Before is rendered as the repository is,
// After with the value written.
type Env struct {
	Name   string   `json:"name"`
	Values []string `json:"values"`
	Before string   `json:"before"` // a file of the output
	After  string   `json:"after,omitempty"`
}

// Input is what `lapilli rendered` reads.
type Input struct {
	Change Change `json:"change"`
	// Repo is a clone of the base branch that nothing has been run in.
	Repo   string `json:"repo"`
	Envs   []Env  `json:"envs"`
	Add    bool   `json:"add"`
	Shared bool   `json:"shared"`
	// Templates are RENDER_TEMPLATES: those a literal for may be written in.
	Templates []string `json:"templates,omitempty"`
	// Literal says the value was written on a line of a template, so that
	// check holds to it as such: other rules may read that line, which
	// TemplatesShared (RENDER_TEMPLATES_SHARED) allows.
	Literal         bool `json:"literal,omitempty"`
	TemplatesShared bool `json:"templates_shared,omitempty"`
}

var (
	hexHash    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	alertName  = regexp.MustCompile(`^[^\x00-\x1f\x7f]{1,512}$`)
	sourceLine = regexp.MustCompile(`^# Source: (.+)$`)
	docMarker  = regexp.MustCompile(`^---([ \t].*)?$`)
)

func (in Input) check(after bool) error {
	c := in.Change
	kind := rules.DurationValue
	switch c.Field {
	case "for":
	case "threshold":
		kind = rules.NumberValue
	default:
		return fmt.Errorf("a change sets a for or a threshold, not %q", c.Field)
	}
	if err := rules.CheckValue(kind, c.Value); err != nil {
		return err
	}
	if !alertName.MatchString(c.Name) || len(c.Group) > 4096 || !hexHash.MatchString(c.BeforeHash) || !hexHash.MatchString(c.AfterHash) || c.Bound < 0 || c.Bound > 1000 {
		return errors.New("what Lapilli sent of the change isn't a rule's name, group and hashes")
	}
	if len(in.Envs) == 0 || len(in.Envs) > maxEnvs {
		return fmt.Errorf("want 1 to %d environments", maxEnvs)
	}
	for _, e := range in.Envs {
		if len(e.Values) == 0 || len(e.Values) > maxValues {
			return fmt.Errorf("environment %s: want 1 to %d values files", e.Name, maxValues)
		}
		if e.Before == "" || after && e.After == "" {
			return fmt.Errorf("environment %s: no render", e.Name)
		}
	}
	return nil
}

func (c Change) kind() rules.ValueKind {
	if c.Field == "for" {
		return rules.DurationValue
	}
	return rules.NumberValue
}

// document is one YAML document of a render, and the template helm says it
// is of.
type document struct {
	source string
	data   []byte
}

func readOutput(path string) ([]document, error) {
	data, err := readBounded(path, MaxOutput)
	if err != nil {
		return nil, fmt.Errorf("what RENDER wrote: %w", err)
	}
	var out []document
	var cur []string
	flush := func() {
		d := document{}
		body := false
		for _, l := range cur {
			t := strings.TrimRight(l, "\r\n")
			if m := sourceLine.FindStringSubmatch(t); m != nil && !body && d.source == "" {
				d.source = m[1]
			}
			if s := strings.TrimSpace(t); s != "" && !strings.HasPrefix(s, "#") {
				body = true
			}
		}
		if body {
			d.data = []byte(strings.Join(cur, ""))
			out = append(out, d)
		}
		cur = cur[:0]
	}
	for _, l := range strings.SplitAfter(string(data), "\n") {
		if docMarker.MatchString(strings.TrimRight(l, "\r\n")) {
			flush()
			// What follows --- on its line is the document's.
			if rest := strings.TrimSpace(strings.TrimRight(l, "\r\n")[3:]); rest != "" {
				cur = append(cur, rest+"\n")
			}
			continue
		}
		cur = append(cur, l)
	}
	flush()
	return out, nil
}

func readBounded(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("more than %d bytes", limit)
	}
	return data, nil
}

// repoFile is the bytes of a file of the repository at rel: a regular file,
// reached through no link.
func repoFile(repo, rel string, limit int64) ([]byte, error) {
	if !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("%s is not a path of the repository", rel)
	}
	p := repo
	parts := strings.Split(filepath.ToSlash(filepath.Clean(rel)), "/")
	for i, part := range parts {
		p = filepath.Join(p, part)
		st, err := os.Lstat(p)
		if err != nil {
			return nil, err
		}
		if i < len(parts)-1 && !st.IsDir() || i == len(parts)-1 && !st.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a file of the repository", rel)
		}
	}
	return readBounded(p, limit)
}

// match is the rule found in an environment's render.
type match struct {
	env    Env
	source string
	data   []byte // the document it is in
	rule   rules.Rule
	// doc and index are its document in the render and its place among that
	// document's rules.
	doc, index int
}

// find is the one rule of the change in each environment that renders it
// as Lapilli read it.
func find(in Input) ([]match, error) {
	var out []match
	for _, e := range in.Envs {
		docs, err := readOutput(e.Before)
		if err != nil {
			return nil, err
		}
		var here []match
		for i, d := range docs {
			// A document without rules, or that doesn't read as them, has
			// none to change.
			rs, err := rules.Parse(d.data)
			if err != nil {
				continue
			}
			for j, r := range rs {
				if r.Name == in.Change.Name && r.Group == in.Change.Group && hashOf(r) == in.Change.BeforeHash {
					here = append(here, match{env: e, source: d.source, data: d.data, rule: r, doc: i, index: j})
				}
			}
		}
		if len(here) > 1 {
			return nil, refuse("RENDER%s renders the rule %d times as Lapilli read it", label(e), len(here))
		}
		out = append(out, here...)
	}
	switch {
	case len(out) == 0:
		return nil, refuse("what RENDER renders holds no rule %q of group %q as Lapilli read it: it is rendered otherwise here, or the repository has moved on", in.Change.Name, in.Change.Group)
	case len(out) > 1 && !in.Shared:
		var names []string
		for _, m := range out {
			names = append(names, m.env.Name)
		}
		return nil, refuse("environments %s all render the rule as Lapilli read it, so it isn't known which the proposal is about: a change to all of them needs RENDER_SHARED=true", strings.Join(names, ", "))
	}
	return out, nil
}

// label names an environment in a message: _2 for RENDER_2, nothing for
// the one RENDER.
func label(e Env) string {
	if e.Name == "" {
		return ""
	}
	return "_" + e.Name
}

func hashOf(r rules.Rule) string { return rules.Hash([]byte(r.Key())) }

// Plan is where a change is written.
type Plan struct {
	File     string `json:"file"`
	Key      string `json:"key"`
	Kind     string `json:"kind"`
	Value    string `json:"value"`
	Template string `json:"template,omitempty"`
	Line     int    `json:"line"`
	// Content is the file with the value written, for a rule held as data:
	// its key goes through lists, which edit-values doesn't.
	Content string `json:"content,omitempty"`
	// Added says no values file of an environment that renders the rule
	// set the key.
	Added bool `json:"added"`
	// Literal says File is a template and Content has the value on Line.
	Literal bool `json:"literal,omitempty"`
}

// templateFile is the template helm names source in the repository: the
// templates/ file of the one chart of that name.
func templateFile(repo, source string) (string, error) {
	chart, file, ok := strings.Cut(source, "/")
	if !ok || !strings.HasPrefix(file, "templates/") || !filepath.IsLocal(file) || chart == "" {
		if strings.Contains(source, "/charts/") {
			return "", refuse("the rule comes from a subchart's template (%s), which isn't traced", sourceName(source))
		}
		return "", refuse("the rule comes from %s, which isn't a chart's template", sourceName(source))
	}
	var dirs []string
	n := 0
	err := filepath.WalkDir(repo, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if n++; n > maxFiles {
			return fmt.Errorf("the repository has more than %d files", maxFiles)
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() != "Chart.yaml" || !d.Type().IsRegular() {
			return nil
		}
		data, err := readBounded(p, 1<<20)
		if err != nil {
			return err
		}
		var meta struct {
			Name string `yaml:"name"`
		}
		if rules.Nodes(data) == nil && yaml.Unmarshal(data, &meta) == nil && meta.Name == chart {
			dirs = append(dirs, filepath.Dir(p))
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(dirs) != 1 {
		return "", refuse("the rule comes from the template %s, and %d charts of the repository have its chart's name", sourceName(source), len(dirs))
	}
	rel, err := filepath.Rel(repo, filepath.Join(dirs[0], file))
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(rel), nil
}

// trace is the values key the change's field reads, and where the template
// reads it.
func trace(in Input, m match) (key, template string, line int, err error) {
	template, err = templateFile(in.Repo, m.source)
	if err != nil {
		return "", "", 0, err
	}
	data, err := repoFile(in.Repo, template, MaxTemplate)
	if err != nil {
		return "", "", 0, refuse("the template %s can't be read: %v", template, err)
	}
	key, line, err = traceTemplate(data, m.rule, in.Change)
	if err != nil {
		if Refused(err) {
			err = refuse("%s, line %d: %v", template, max(line, 1), err)
		}
		return "", "", 0, err
	}
	return key, template, line, nil
}

// traceTemplate is the values key the rule's field reads in template, and
// the line that reads it.
func traceTemplate(template []byte, r rules.Rule, c Change) (string, int, error) {
	b, err := ruleBlock(template, c.Name)
	if err != nil {
		return "", 1, err
	}
	if c.Field == "for" {
		return forKey(b)
	}
	expr, keys, line, err := templateExpr(b)
	if err != nil {
		return "", line, err
	}
	// Which of the values stands where the number the proposal changes
	// does: the template's condition read as the rendered one is.
	written := rules.Rule{Expr: expr}.Bounds()
	read := rules.Rule{Expr: r.Expr}.Bounds()
	at := func(bs []rules.Bound) (rules.Bound, bool) {
		i := slices.IndexFunc(bs, func(x rules.Bound) bool { return x.At == c.Bound })
		if i < 0 {
			return rules.Bound{}, false
		}
		return bs[i], true
	}
	w, ok1 := at(written)
	got, ok2 := at(read)
	if ok1 && ok2 && w.Op == got.Op && len(written) == len(read) {
		for i, key := range keys {
			if w.Value == sentinel(i) {
				return key, line, nil
			}
		}
	}
	return "", line, refuse("the number the proposal changes in its expr is not one {{ .Values.… }}, so it isn't traced to a values key")
}

// MakePlan finds the rule in what each environment renders, traces the
// field to its values key and picks the file to write it in.
func MakePlan(in Input) (Plan, error) {
	if err := in.check(false); err != nil {
		return Plan{}, err
	}
	matches, err := find(in)
	if err != nil {
		return Plan{}, err
	}
	var plan Plan
	for i, m := range matches {
		p, err := planOf(in, m)
		if err != nil {
			return Plan{}, err
		}
		if i > 0 && (p.File != plan.File || p.Key != plan.Key) {
			return Plan{}, refuse("the environments that render the rule set it in different places (%s at %s, %s at %s)", plan.File, plan.Key, p.File, p.Key)
		}
		plan = p
	}
	return plan, nil
}

// planOf is where one environment's rule is written: the values key its
// template reads, or else its mapping in the values, when it is held as
// data.
func planOf(in Input, m match) (Plan, error) {
	key, template, line, err := trace(in, m)
	if err != nil {
		if !Refused(err) {
			return Plan{}, err
		}
		data, why := asData(in, m)
		switch {
		case why != nil:
			return Plan{}, why
		case !data:
			return Plan{}, err
		}
		return dataPlan(in, m)
	}
	file, added, err := pick(in, m.env, key)
	if err != nil {
		return Plan{}, err
	}
	return Plan{File: file, Key: key, Kind: string(in.Change.kind()), Value: in.Change.Value, Template: template, Line: line, Added: added}, nil
}

// pick is the values file the key is written in: the last of the
// environment's that sets it, or, with Add, the last of all.
func pick(in Input, e Env, key string) (file string, added bool, err error) {
	path, err := rules.ValuePath(key)
	if err != nil {
		return "", false, refuse("%v", err)
	}
	for i := len(e.Values) - 1; i >= 0; i-- {
		data, err := repoFile(in.Repo, e.Values[i], rules.MaxValuesFile)
		if err != nil {
			return "", false, refuse("the values file %s of RENDER_VALUES%s can't be read: %v", e.Values[i], label(e), err)
		}
		sets, err := rules.SetsValue(data, path)
		if err != nil {
			return "", false, refuse("the values file %s: %v", e.Values[i], err)
		}
		if sets {
			return e.Values[i], false, nil
		}
	}
	last := e.Values[len(e.Values)-1]
	if in.Add {
		return last, true, nil
	}
	return "", false, refuse("no file in RENDER_VALUES%s sets %s: it would go in %s (RENDER_VALUES_ADD=true adds it)", label(e), key, last)
}

// Changed is a rule an environment renders differently with the value
// written.
type Changed struct {
	Env  string `json:"env"`
	Diff string `json:"diff"`
	// Other says it is rendered elsewhere than where the proposal was
	// made (RENDER_SHARED).
	Other bool `json:"other"`
}

// Result is what the value written changes.
type Result struct {
	Changed []Changed `json:"changed"`
	// Rules are the other rules that read the line of a template written
	// (RENDER_TEMPLATES_SHARED).
	Rules []RuleRef `json:"rules,omitempty"`
}

// RuleRef names a rule.
type RuleRef struct {
	Group string `json:"group"`
	Name  string `json:"name"`
}

// Verify holds each environment's render with the value written to the one
// without: one rule's one field, to what Lapilli wrote, where the proposal
// was made; nothing anywhere else unless Shared, and then the same field of
// the same rule. Written on a line of a template (Literal), other rules that
// waited as long may change with it to the same, with TemplatesShared.
func Verify(ctx context.Context, in Input) (Result, error) {
	if err := in.check(true); err != nil {
		return Result{}, err
	}
	if in.Literal && in.Change.Field != "for" {
		return Result{}, refuse("only a for is written in a template")
	}
	matches, err := find(in)
	if err != nil {
		return Result{}, err
	}
	var res Result
	seen := map[RuleRef]bool{}
	for _, e := range in.Envs {
		made := slices.ContainsFunc(matches, func(m match) bool { return m.env.Name == e.Name })
		c, err := compare(ctx, in, matches[0].rule.For, e, made)
		if err != nil {
			return Result{}, err
		}
		switch {
		case made && !c.own:
			return Result{}, refuse("the value written changes nothing that RENDER%s renders", label(e))
		case !made && len(c.diffs) > 0 && !in.Shared:
			return Result{}, refuse("the value written would change the rule in environment %s too, where the proposal wasn't made: that needs RENDER_SHARED=true", e.Name)
		}
		for _, d := range c.diffs {
			res.Changed = append(res.Changed, Changed{Env: e.Name, Diff: d, Other: !made})
		}
		for _, r := range c.others {
			if !seen[r] {
				seen[r] = true
				res.Rules = append(res.Rules, r)
			}
		}
	}
	if len(res.Rules) > 0 && !in.TemplatesShared {
		var names []string
		for _, r := range res.Rules[:min(len(res.Rules), 10)] {
			names = append(names, fmt.Sprintf("%.60q of %.60q", r.Name, r.Group))
		}
		s := "s"
		if len(res.Rules) == 1 {
			s = ""
		}
		return Result{}, refuse("the line written sets the for of %d other rule%s too, which RENDER_TEMPLATES_SHARED=true writes with it: %s", len(res.Rules), s, strings.Join(names, ", "))
	}
	return res, nil
}

// compared is what an environment renders differently: the diff of each
// rule, whether the proposal's own is among them, and the others that read
// the template's line written.
type compared struct {
	diffs  []string
	own    bool
	others []RuleRef
}

// compare is what e renders differently after, an error when anything
// differs that may not. old is how long the proposal's rule waited.
func compare(ctx context.Context, in Input, old time.Duration, e Env, made bool) (compared, error) {
	var out compared
	c := in.Change
	before, err := readOutput(e.Before)
	if err != nil {
		return out, err
	}
	after, err := readOutput(e.After)
	if err != nil {
		return out, err
	}
	if len(before) != len(after) {
		return out, refuse("with the value written, RENDER%s renders %d documents, not %d", label(e), len(after), len(before))
	}
	for i := range before {
		if bytes.Equal(before[i].data, after[i].data) {
			continue
		}
		w := walker{change: c, any: in.Literal}
		a, err1 := rules.DecodeYAML(ctx, before[i].data)
		b, err2 := rules.DecodeYAML(ctx, after[i].data)
		if err1 != nil || err2 != nil || len(a) != len(b) {
			return out, refuse("with the value written, %s differs and doesn't read as YAML", describe(before[i], nil))
		}
		for j := range a {
			if err := w.walk(ctx, a[j], b[j], "", ""); err != nil {
				if Refused(err) {
					err = refuse("with the value written, %s would change at %v", describe(before[i], a[j]), err)
				}
				return out, err
			}
		}
		// The rules as Lapilli reads them: each changed one must be the
		// rule with the value set, and hash as Lapilli wrote it.
		was, err1 := rules.Parse(before[i].data)
		is, err2 := rules.Parse(after[i].data)
		if len(w.changed) == 0 {
			continue
		}
		if err1 != nil || err2 != nil || len(was) != len(is) {
			return out, refuse("with the value written, the rules of %s don't read", describe(before[i], a[0]))
		}
		differ := 0
		for j := range was {
			if was[j].Key() == is[j].Key() {
				continue
			}
			differ++
			r := was[j]
			named := r.Name == c.Name && r.Group == c.Group
			if !named && !in.Literal {
				return out, refuse("with the value written, the rule %q of group %q would change too", r.Name, r.Group)
			}
			want, err := expected(r, c)
			if err != nil {
				return out, err
			}
			if butDigest(want, c) != butDigest(is[j], c) {
				return out, refuse("RENDER%s renders the value as %s, not as Lapilli wrote it", label(e), shown(is[j], c))
			}
			if in.Literal {
				if r.For != old {
					return out, refuse("with the value written, the rule %q of group %q, which waited %s, would change too", r.Name, r.Group, rules.Duration(r.For))
				}
				// Another than the proposal's rule reads the line too.
				if !named || made && hashOf(r) != c.BeforeHash {
					out.others = append(out.others, RuleRef{Group: r.Group, Name: r.Name})
					continue
				}
			}
			// Where the proposal was made, the one rule it was made for
			// changes, to what Lapilli wrote: not another of its name.
			if made && (hashOf(r) != c.BeforeHash || hashOf(is[j]) != c.AfterHash) {
				return out, refuse("with the value written, another rule %q of group %q would change, or this one into something Lapilli didn't write", r.Name, r.Group)
			}
			out.own = true
		}
		// Each difference found is one of a rule Lapilli reads.
		if differ != len(w.changed) {
			return out, refuse("with the value written, %s differs where no rule is read", describe(before[i], a[0]))
		}
		out.diffs = append(out.diffs, w.changed...)
	}
	return out, nil
}

// butDigest is a rule's key without what a Grafana rule's says of how all of
// it is written, which a for changes too: the walker holds the rest of it.
func butDigest(r rules.Rule, c Change) string {
	if c.Field == "for" {
		r.Digest = ""
	}
	return r.Key()
}

// expected is r with the change made.
func expected(r rules.Rule, c Change) (rules.Rule, error) {
	if c.Field == "for" {
		d, err := duration(c.Value)
		if err != nil {
			return r, refuse("%q is not a duration Lapilli reads", c.Value)
		}
		r.For = d
		return r, nil
	}
	v, err := strconv.ParseFloat(c.Value, 64)
	if err != nil {
		return r, err
	}
	for _, b := range r.Bounds() {
		if b.At == c.Bound {
			return r.WithBound(b, v), nil
		}
	}
	return r, refuse("a rule %q of group %q has no number where the proposal changes one", r.Name, r.Group)
}

// shown is the field of a rendered rule, for a message.
func shown(r rules.Rule, c Change) string {
	if c.Field == "for" {
		return r.For.String()
	}
	for _, b := range r.Bounds() {
		if b.At == c.Bound {
			return strconv.FormatFloat(b.Value, 'g', -1, 64)
		}
	}
	return "something else"
}

var units = map[string]time.Duration{"ms": time.Millisecond, "s": time.Second, "m": time.Minute, "h": time.Hour, "d": 24 * time.Hour, "w": 7 * 24 * time.Hour, "y": 365 * 24 * time.Hour}

func duration(s string) (time.Duration, error) {
	i := strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' })
	if i <= 0 || units[s[i:]] == 0 {
		return 0, errors.New("not a duration")
	}
	n, err := strconv.ParseInt(s[:i], 10, 64)
	if err != nil || n > int64(100*365*24*time.Hour/units[s[i:]]) {
		return 0, errors.New("too long")
	}
	return time.Duration(n) * units[s[i:]], nil
}

// What a render says that a message may say again: a kind, a path. The
// render's other values are not said: a template can put anything it reads
// into them.
var (
	kindWord   = regexp.MustCompile(`^[A-Za-z]{1,40}$`)
	sourcePath = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)
)

// sourceName is the template helm names, when it is one's path.
func sourceName(s string) string {
	if sourcePath.MatchString(s) {
		return s
	}
	return "a template"
}

// describe names a document for a message: its kind and its template.
func describe(d document, v any) string {
	out := "a document"
	if m, ok := v.(map[string]any); ok {
		if kind, _ := m["kind"].(string); kindWord.MatchString(kind) {
			out = "a " + kind
		}
	}
	if d.source != "" {
		out += " (" + sourceName(d.source) + ")"
	}
	return out
}

// walker compares two documents, letting only the change's field of its
// rule differ.
type walker struct {
	change Change
	// any lets every rule's for differ, not the change's alone: what reads a
	// template's line is held by its rules as Lapilli reads them.
	any     bool
	changed []string // the diff of each rule that differs
	depth   int
}

func (w *walker) walk(ctx context.Context, a, b any, path, group string) error {
	if w.depth++; w.depth > 200 {
		return refuse("%.200s, nested too deep", path)
	}
	defer func() { w.depth-- }()
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok {
			return refuse("%.200s", path)
		}
		if name, ok := x["alert"].(string); ok && (w.any || name == w.change.Name && group == w.change.Group) {
			return w.rule(x, y, path)
		}
		isGroup := false
		if g, ok := x["name"].(string); ok {
			if _, rs := x["rules"]; rs {
				group, isGroup = g, true
			}
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		for k := range y {
			if _, ok := x[k]; !ok {
				return refuse("%.200s, which appears", join(path, k))
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			v, ok := y[k]
			if !ok {
				return refuse("%.200s, which goes", join(path, k))
			}
			if isGroup && k == "rules" && w.change.Field == "for" {
				if err := w.grafana(ctx, x, v, join(path, k), group); err != nil {
					return err
				}
				continue
			}
			if err := w.walk(ctx, x[k], v, join(path, k), group); err != nil {
				return err
			}
		}
		return nil
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return refuse("%.200s", path)
		}
		for i := range x {
			if err := w.walk(ctx, x[i], y[i], fmt.Sprintf("%s[%d]", path, i), group); err != nil {
				return err
			}
		}
		return nil
	case string:
		y, ok := b.(string)
		if !ok {
			return refuse("%.200s", path)
		}
		if x == y {
			return nil
		}
		// A rule file held in a string, as a ConfigMap holds one: it may
		// differ only where its rule does, not as text alone.
		p, err1 := rules.DecodeYAML(ctx, []byte(x))
		q, err2 := rules.DecodeYAML(ctx, []byte(y))
		if err1 != nil || err2 != nil || len(p) != 1 || len(q) != 1 {
			return refuse("%.200s", path)
		}
		if m, ok := p[0].(map[string]any); !ok || m["groups"] == nil {
			return refuse("%.200s", path)
		}
		n := len(w.changed)
		if err := w.walk(ctx, p[0], q[0], path, ""); err != nil {
			return err
		}
		if len(w.changed) == n {
			return refuse("%.200s, which is written otherwise", path)
		}
		return nil
	default:
		if !equal(a, b) {
			return refuse("%.200s", path)
		}
		return nil
	}
}

// grafana compares a group's rules, a Grafana provisioning file's among
// them: such a rule has no alert, and may differ in its for as a Prometheus
// rule may, when it is the change's as rules.Parse names it.
func (w *walker) grafana(ctx context.Context, g map[string]any, b any, path, group string) error {
	x, ok1 := g["rules"].([]any)
	y, ok2 := b.([]any)
	if !ok1 || !ok2 || len(x) != len(y) {
		return w.walk(ctx, g["rules"], b, path, group)
	}
	for i := range x {
		at := fmt.Sprintf("%s[%d]", path, i)
		a, ok1 := x[i].(map[string]any)
		c, ok2 := y[i].(map[string]any)
		if ok1 && ok2 && a["alert"] == nil && a["data"] != nil && !equal(a, c) && (w.any || w.isGrafana(g, a)) {
			if err := w.rule(a, c, at); err != nil {
				return err
			}
			continue
		}
		if err := w.walk(ctx, x[i], y[i], at, group); err != nil {
			return err
		}
	}
	return nil
}

// isGrafana reports whether rule, in the group g, reads as the change's:
// its name and group as rules.Parse gives them.
func (w *walker) isGrafana(g, rule map[string]any) bool {
	data, err := yaml.Marshal(map[string]any{"apiVersion": 1, "groups": []any{map[string]any{"name": g["name"], "folder": g["folder"], "rules": []any{rule}}}})
	if err != nil {
		return false
	}
	rs, err := rules.Parse(data)
	return err == nil && len(rs) == 1 && rs[0].Name == w.change.Name && rs[0].Group == w.change.Group
}

// rule compares the change's rule: only its for, or its expr, may differ.
func (w *walker) rule(a, b map[string]any, path string) error {
	field := "for"
	if w.change.Field == "threshold" {
		field = "expr"
	}
	differs := false
	for k := range b {
		if _, ok := a[k]; !ok && k != field {
			return refuse("%.200s, which appears", join(path, k))
		}
	}
	for k := range a {
		if _, ok := b[k]; !ok && k != field {
			return refuse("%.200s, which goes", join(path, k))
		}
		if k != field && !equal(a[k], b[k]) {
			return refuse("%.200s", join(path, k))
		}
	}
	if !equal(a[field], b[field]) {
		differs = true
	}
	if differs {
		x, err1 := yaml.Marshal([]any{a})
		y, err2 := yaml.Marshal([]any{b})
		if err1 != nil || err2 != nil {
			return errors.New("the rule can't be written")
		}
		w.changed = append(w.changed, rules.Diff("rule", x, y))
	}
	return nil
}

func equal(a, b any) bool {
	x, err1 := yaml.Marshal(a)
	y, err2 := yaml.Marshal(b)
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}

var unsaid = regexp.MustCompile(`[^A-Za-z0-9_./-]`)

// join is a path as a message says it: keys as keys are written, and no
// long one.
func join(path, k string) string {
	if len(k) > 60 {
		k = k[:60]
	}
	k = unsaid.ReplaceAllString(k, "_")
	if path == "" {
		return k
	}
	return path + "." + k
}
