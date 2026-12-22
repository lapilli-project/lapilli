// Package content checks what an alert says when it fires, and how its
// rule is written (docs/design/content.md): a summary, a runbook, a
// template that parses and names labels the alert has, a severity, a
// condition no other rule has.
//
// What a rule says comes from whoever writes the rules, or a cloud's API.
// A template is parsed, never executed; a link is checked to be an http or
// https URL, never visited.
package content

import (
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"text/template"
	"text/template/parse"
	"time"
	"unicode"
	"unicode/utf8"

	"lapilli.dev/internal/rules"
)

// The kinds of check: a fact says what the rule is; a measured check uses
// what was judged; a heuristic guesses, and is shown apart.
const (
	Fact      = "fact"
	Measured  = "measured"
	Heuristic = "heuristic"
)

// The checks, each of one kind (Class).
const (
	NoText          = "no_text"          // fact: no summary or description
	NoRunbook       = "no_runbook"       // fact: no runbook link
	RunbookNotURL   = "runbook_not_url"  // fact: a runbook that isn't an http or https URL
	TemplateError   = "template_error"   // fact: a template that doesn't parse
	NoSeverity      = "no_severity"      // fact
	UnknownSeverity = "unknown_severity" // fact: not in --severities
	Duplicate       = "duplicate"        // fact: the same condition as another rule
	ForOutlasts     = "for_outlasts"     // fact: a for one event can't outlast
	LabelNeverSeen  = "label_never_seen" // measured: a label no firing had
	NoisyNoFor      = "noisy_no_for"     // measured: noisy, and no for
	LabelNotGiven   = "label_not_given"  // heuristic: a label the expression can't give
	RareSeverity    = "rare_severity"    // heuristic: a severity fewer than two rules use
	ShortRange      = "short_range"      // heuristic: a range shorter than two scrapes
	AbsentNoFor     = "absent_no_for"    // heuristic: absent() with no for

	// What a rule's notification templates show: Grafana's
	// (docs/design/serveops.md) and Alertmanager's (docs/design/content.md).
	NotifyNoText         = "notify_no_text"          // fact: an annotation a template shows the rule hasn't
	NotifyTemplateError  = "notify_template_error"   // fact: an Alertmanager template that doesn't parse
	NotifyLabelNeverSeen = "notify_label_never_seen" // measured: a label a template names no firing had
	NotifyLabelNotGiven  = "notify_label_not_given"  // heuristic: a label a template names the expression can't give
)

// Checks are every check, in the order they are shown: facts, then what is
// measured, then heuristics.
var Checks = []string{NoText, NoRunbook, RunbookNotURL, TemplateError, NoSeverity, UnknownSeverity, Duplicate, ForOutlasts, NotifyNoText,
	NotifyTemplateError, LabelNeverSeen, NoisyNoFor, NotifyLabelNeverSeen, LabelNotGiven, RareSeverity, ShortRange, AbsentNoFor, NotifyLabelNotGiven}

// Class is the kind of check a check is.
func Class(check string) string {
	switch check {
	case LabelNeverSeen, NoisyNoFor, NotifyLabelNeverSeen:
		return Measured
	case LabelNotGiven, RareSeverity, ShortRange, AbsentNoFor, NotifyLabelNotGiven:
		return Heuristic
	}
	return Fact
}

// A Finding is one problem with what a rule says, or how it is written.
type Finding struct {
	Check string `json:"check"`
	Class string `json:"class"`
	// Detail is what in particular: a label, a severity, another rule, a
	// range, a template's error. It comes from the rules: data, bounded.
	Detail string `json:"detail,omitempty"`
}

// RunbookAnnotations are the annotations a rule's runbook is read from by
// default, the first it has: Prometheus's and Grafana's own, and those
// teams use beside them.
var RunbookAnnotations = []string{"runbook_url", "runbook", "playbook_url", "playbook"}

// Runbook is the runbook a rule says: the first of the annotations names
// (RunbookAnnotations when nil) it has, for a rule whose text is in
// annotations; for one whose isn't, such as a cloud's alarm, the link its
// source gives.
func Runbook(s rules.Says, names []string) string {
	if s.Annotations == nil {
		return s.Runbook
	}
	if names == nil {
		names = RunbookAnnotations
	}
	for _, n := range names {
		if v := strings.TrimSpace(s.Annotations[n]); v != "" {
			return s.Annotations[n]
		}
	}
	// Past the annotations kept, a runbook named may have been cut: the
	// source's own, runbook_url or runbook, which is always read.
	if s.AnnotationsCut {
		return s.Runbook
	}
	return ""
}

// Text is what an alert says in the annotations names (--text-annotations),
// beside summary and description: the first of them with a value; "" for
// none, and for a rule whose text isn't in annotations.
func Text(s rules.Says, names []string) string {
	for _, n := range names {
		if v := s.Annotations[n]; strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// Options are what the checks know besides the rules.
type Options struct {
	// Runbooks are the annotations a runbook is read from, the first a
	// rule has: nil for RunbookAnnotations.
	Runbooks []string
	// Texts are the annotations that hold what an alert says beside summary
	// and description (--text-annotations).
	Texts []string
	// SeverityLabels are the labels a severity is read from, in order
	// (rules.SeverityOf): nil for severity alone.
	SeverityLabels []string
	// Severities are the severities the team uses (--severities); others
	// are a problem of fact. Empty, a rare one is a guess.
	Severities []string
	// Scrape is the scrape interval the range check counts with; 0 turns
	// it off. Jobs, when known, are each job's own, by its job label: a
	// range over a selector that names its job is counted with that job's
	// (docs/design/serveops.md).
	Scrape time.Duration
	Jobs   map[string]time.Duration
	// JobsOf, when known, are the jobs each selector's series come from
	// (ToAsk), by the selector as RangeUse.Selector writes it: a range
	// over a selector that names no job is counted with the longest of
	// their intervals. One not in it is counted as before.
	JobsOf map[string][]string
	// Seen, when firings were judged, gives the label names a rule's
	// firings had and whether it fired at all; nil when nothing is known.
	Seen func(rule string) (names map[string]bool, fired bool)
	// Noisy, when firings were judged, says whether a rule was noisy.
	Noisy func(rule string) bool
	// Failed, when not nil, is told of a rule whose check failed: a fault
	// of the checks', not of the rule, which then has no findings.
	Failed func(rule string, err error)
	// Notify, when not nil, is what Grafana's notification templates show,
	// and which a Grafana rule's notifications are written with. Routing
	// the rules to them stops by NotifyBy, when given, and after a budget
	// of work for all the rules together; Unchecked, when not nil, is told
	// of each rule whose templates weren't checked, and why (WhyWays and
	// the rest).
	Notify    *Notifications
	NotifyBy  time.Time
	Unchecked func(rule, why string)
	notify    *notifyRun
	// Alertmanager, when not nil, is what Alertmanager's notification
	// templates show (ReadAlertmanager), and which a rule written in
	// Prometheus's templates is sent with: routed as Notify is, with a
	// budget of its own.
	Alertmanager *Notifications
	am           *notifyRun
	// GrafanaExternal says Grafana sends its alerts to the Alertmanager
	// that Alertmanager reads: a Grafana rule is checked against its
	// routes and templates as a ruler's rule is. When Grafana sends to
	// it alone, Notify is left nil by the caller.
	GrafanaExternal bool
	// scrapes are Scrape and Jobs, read once for every rule.
	scrapes Scrapes
}

// always are the labels every alert of a rule has, whatever its
// expression: a template naming one is never faulted.
var always = map[string]bool{"alertname": true}

// rareAmong is how many rules of a kind must have a severity before one
// fewer than two use is guessed to be a typo: in a small set, every value
// is rare.
const rareAmong = 10

// maxDetail is how much of a detail is kept.
const maxDetail = 200

// maxExpr is the longest expression the expression checks read; a longer
// one is left alone, so no rule costs the checks more than a bound.
const maxExpr = 64 << 10

// Check checks each rule, and gives its findings in the order of Checks,
// nil for a rule with none. A rule turned off or paused fires nothing, so
// what it says costs no one: it isn't checked.
//
// A rule whose check fails, which is the checks' fault, has none, and is
// told to o.Failed: no rule stops the others being checked.
func Check(rs []rules.Rule, o Options) [][]Finding {
	out := make([][]Finding, len(rs))
	o.scrapes = Scrapes{Global: o.Scrape, Jobs: o.Jobs}
	if o.Notify != nil {
		o.notify = o.Notify.run(o.NotifyBy)
	}
	if o.Alertmanager != nil {
		o.am = o.Alertmanager.run(o.NotifyBy)
		o.am.grafana = o.GrafanaExternal
	}
	o.scrapes.names = o.scrapes.sorted()
	sevs := severityCounts(rs, o.SeverityLabels)
	dups := duplicates(rs, o)
	for i, r := range rs {
		if off(r) {
			continue
		}
		protect(r, o, func() { out[i] = checkOne(r, o, sevs, dups[i]) })
	}
	return out
}

// protect runs f, for rule r; a panic in it is told to o.Failed, and ok is
// false.
func protect(r rules.Rule, o Options, f func()) (ok bool) {
	defer func() {
		if p := recover(); p != nil {
			ok = false
			if o.Failed != nil {
				o.Failed(r.Name, fmt.Errorf("%v", p))
			}
		}
	}()
	f()
	return true
}

// checkOne checks one rule, of those sevs counts; dups are the other rules
// of its condition.
func checkOne(r rules.Rule, o Options, sevs map[string]*sevCount, dups []string) []Finding {
	var fs []Finding
	add := func(check, detail string) {
		fs = append(fs, Finding{Check: check, Class: Class(check), Detail: bound(detail)})
	}
	// No summary or description: a cloud's alarm is summed up by its
	// name, so there it is the description that counts. Where the source
	// didn't say, neither it nor a runbook in it is known.
	// An annotation of Texts is text too; past the annotations kept, one
	// may have been cut, so then none is missing for sure.
	if r.Says.Description == "" && (r.Says.Summary == "" || r.Says.Template == "") && !r.Says.TextUnknown &&
		Text(r.Says, o.Texts) == "" && !(r.Says.AnnotationsCut && len(o.Texts) > 0) {
		add(NoText, "")
	}
	runbook := Runbook(r.Says, o.Runbooks)
	switch ok, known := linkOK(runbook, r.Says.Template); {
	case runbook == "" && r.Says.TextUnknown:
	case runbook == "":
		add(NoRunbook, "")
	case known && !ok:
		add(RunbookNotURL, runbook)
	}
	// The labels named where a missing one would show: not in an if
	// or with's condition, nor under one whose condition names it.
	var named []string
	texts := []string{r.Says.Summary, r.Says.Description, runbook}
	for _, n := range o.Texts {
		texts = append(texts, r.Says.Annotations[n])
	}
	for _, text := range texts {
		names, err := templateNames(r.Says.Template, text, false)
		if err != nil {
			add(TemplateError, err.Error())
			named = nil
			break
		}
		for _, n := range names {
			if !n.guarded && !always[n.label] {
				named = append(named, n.label)
			}
		}
	}
	slices.Sort(named)
	named = slices.Compact(named)
	sev := severity(r, o.SeverityLabels)
	switch {
	case sev == "" && !r.Says.NoSeverity:
		add(NoSeverity, "")
	case sev != "" && len(o.Severities) > 0 && !known(o.Severities, o.SeverityLabels, r, sev):
		add(UnknownSeverity, sev)
	}
	for _, other := range dups {
		add(Duplicate, other)
	}
	// A condition that counts events, whose for one event can't outlast:
	// it fires only on events that keep coming for all of its for.
	if h, ok := r.ForOutlasts(); ok {
		add(ForOutlasts, fmt.Sprintf("for %s ≥ %s", promDuration(r.For), promDuration(h.Longest)))
	}
	var seen map[string]bool
	fired := false
	if o.Seen != nil {
		seen, fired = o.Seen(r.Name)
	}
	if fired {
		for _, n := range named {
			if !seen[n] && r.Labels[n] == "" {
				add(LabelNeverSeen, n)
			}
		}
	}
	if o.Noisy != nil && r.For == 0 && r.Unsupported == "" && o.Noisy(r.Name) {
		add(NoisyNoFor, "")
	}
	// LogQL's ranges are of log lines, not scrapes, and its parsers add
	// labels an aggregation's text doesn't say: neither guess is made of
	// a Loki ruler's rule (docs/design/loki.md).
	logs := r.Logs != ""
	if !fired && !logs {
		if gives, ok := Gives(r.Expr); ok {
			for _, n := range named {
				if !gives[n] && r.Labels[n] == "" {
					add(LabelNotGiven, n)
				}
			}
		}
	}
	if sev != "" && len(o.Severities) == 0 {
		if c := sevs[kindOf(r)]; c.total >= rareAmong && c.by[sev] < 2 {
			add(RareSeverity, sev)
		}
	}
	if o.Scrape > 0 && !logs {
		for _, u := range Ranges(r.Expr) {
			d, job := o.scrapes.For(u.Jobs)
			if jobs, asked := o.JobsOf[u.Selector]; asked && u.Selector != "" {
				if x, j, ok := o.scrapes.ForJobs(jobs); ok {
					d, job = x, j
				}
			}
			if u.Range >= 2*d {
				continue
			}
			detail := fmt.Sprintf("%s[%s] < 2 × %s", u.Func, u.Text, promDuration(d))
			if job != "" {
				detail += fmt.Sprintf(" (job %q)", job)
			}
			add(ShortRange, detail)
		}
	}
	if r.For == 0 && Absent(r.Expr) {
		add(AbsentNoFor, "")
	}
	notifyChecks(r, o, seen, fired, add)
	slices.SortStableFunc(fs, func(a, b Finding) int {
		return slices.Index(Checks, a.Check) - slices.Index(Checks, b.Check)
	})
	return fs
}

// off is a rule turned off or paused.
func off(r rules.Rule) bool {
	return r.Unsupported == rules.Disabled || r.Unsupported == rules.Paused
}

// severity is a rule's severity: its label (rules.SeverityOf, of the labels
// names), or its source's own field.
func severity(r rules.Rule, names []string) string {
	if s := rules.SeverityOf(r.Labels, names); s != "" {
		return s
	}
	return r.Says.Severity
}

// known is whether a severity is one of the team's. A label is matched
// exactly, as an alert manager's routes match it; a cloud's own field, in
// any case.
func known(list, names []string, r rules.Rule, sev string) bool {
	if slices.Contains(list, sev) {
		return true
	}
	if l := rules.SeverityOf(r.Labels, names); l == "" || l == r.Says.Severity {
		for _, s := range list {
			if strings.EqualFold(s, sev) {
				return true
			}
		}
	}
	return false
}

// kindOf is where a rule comes from, as its severities are written: a
// cloud's own words (Sev0, CRITICAL) aren't counted with a label's.
func kindOf(r rules.Rule) string { return r.Cloud }

type sevCount struct {
	total int
	by    map[string]int
}

func severityCounts(rs []rules.Rule, names []string) map[string]*sevCount {
	m := map[string]*sevCount{}
	for _, r := range rs {
		if off(r) {
			continue
		}
		s := severity(r, names)
		if s == "" {
			continue
		}
		c := m[kindOf(r)]
		if c == nil {
			c = &sevCount{by: map[string]int{}}
			m[kindOf(r)] = c
		}
		c.total++
		c.by[s]++
	}
	return m
}

// duplicates are, for each rule, the other rules with the same condition:
// the same expression (spaces aside), for and labels, under another alert
// name. Rules of one alert name and condition are one alert to an alert
// manager, whichever groups they are in and however they were named apart
// (rules.Rule.Alert).
func duplicates(rs []rules.Rule, o Options) map[int][]string {
	by := map[string][]int{}
	for i, r := range rs {
		if r.Expr == "" || off(r) {
			continue
		}
		var k string
		if !protect(r, o, func() { k = fmt.Sprintf("%s\x00%d\x00%v", Squeeze(r.Expr), r.For, sortedLabels(r.Labels)) }) {
			continue
		}
		by[k] = append(by[k], i)
	}
	out := map[int][]string{}
	for _, is := range by {
		alerts := map[string]bool{}
		for _, i := range is {
			alerts[rs[i].AlertName()] = true
		}
		if len(alerts) < 2 {
			continue
		}
		byName := slices.Clone(is)
		slices.SortStableFunc(byName, func(a, b int) int { return strings.Compare(rs[a].Name, rs[b].Name) })
		for _, i := range is {
			for _, j := range byName {
				if len(out[i]) >= maxDuplicates {
					break
				}
				if rs[j].AlertName() != rs[i].AlertName() && !slices.Contains(out[i], rs[j].Name) {
					out[i] = append(out[i], rs[j].Name)
				}
			}
		}
	}
	return out
}

// maxDuplicates is how many other rules of the same condition a rule is
// told of.
const maxDuplicates = 3

func sortedLabels(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	slices.Sort(out)
	return out
}

// bound cuts a detail to maxDetail bytes, as valid UTF-8, and drops what
// isn't printable.
func bound(s string) string {
	s = strings.Map(func(r rune) rune {
		if Unprintable(r) {
			return ' '
		}
		return r
	}, s)
	if len(s) > maxDetail {
		s = s[:maxDetail]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
		s += "…"
	}
	return s
}

// Unprintable is a control character, or one that turns text around,
// which a detail from the rules is given none of.
func Unprintable(r rune) bool {
	return r < ' ' || r >= 0x7f && r < 0xa0 || r >= 0x200e && r <= 0x200f || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069
}

// repoPath is a runbook kept beside the rules, as a path in their
// repository, with an anchor or not: docs/runbooks/disk.md#full.
var repoPath = regexp.MustCompile(`^/?[\w.~-]+(?:/[\w.~%-]+)*/?(?:#[\w.~%:/-]*)?$`)

// fileName is a file's name with its extension: runbook.md.
var fileName = regexp.MustCompile(`^[\w~-][\w.~-]*\.[A-Za-z0-9]+$`)

// placeholders are what teams write where a runbook would go, which no
// path is, in any letter case, a full stop after them or not.
var placeholders = []string{"n/a", "na", "n.a", "none", "null", "nil", "tbd", "tba", "todo", "fixme", "wip", "later", "unknown", "xxx", "-", "?"}

// RepoPath reports whether a runbook is a path in a repository: a file's
// name with its extension, or names joined by a slash, at least one of
// them with a letter or a digit, before any anchor; no "..", and nothing
// teams write in a runbook's place (N/A, TODO, ...).
func RepoPath(link string) bool {
	if !repoPath.MatchString(link) || strings.Contains(link, "//") {
		return false
	}
	path, _, _ := strings.Cut(link, "#")
	if slices.Contains(placeholders, strings.ToLower(strings.TrimRight(path, "."))) {
		return false
	}
	var names []string
	for _, n := range strings.Split(path, "/") {
		switch {
		case n == "..":
			return false
		case n != "":
			names = append(names, n)
		}
	}
	alnum := slices.ContainsFunc(names, func(n string) bool {
		return strings.ContainsFunc(n, func(r rune) bool { return r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)) })
	})
	if !alnum {
		return false
	}
	// Names joined by a slash, a directory's (docs/), or a file's name.
	return len(names) > 1 || strings.Contains(path, "/") || fileName.MatchString(names[0])
}

// CheckBase refuses a base for runbooks in the rules' repository
// (--runbook-base) that isn't an https URL with a host, or that has a
// user name, a query or an anchor.
func CheckBase(base string) error {
	u, err := url.Parse(base)
	switch {
	case err != nil, u.Scheme != "https", u.Host == "", u.Opaque != "":
		return fmt.Errorf("--runbook-base %q: want an https URL, such as https://git.example.com/org/monitoring/blob/main/", base)
	case u.User != nil:
		return fmt.Errorf("--runbook-base %q: a user name in a link makes it look like one site's and go to another's", base)
	case u.RawQuery != "" || u.Fragment != "":
		return fmt.Errorf("--runbook-base %q: no query or anchor: a runbook's path and anchor go after it", base)
	}
	return nil
}

// RepoLink is a runbook that is a path in the rules' repository as a link
// under base (CheckBase's), on base's host; "" when it isn't one, or base
// is "".
func RepoLink(base, runbook string) string {
	if base == "" || !RepoPath(runbook) {
		return ""
	}
	b, err := url.Parse(strings.TrimSuffix(base, "/") + "/")
	if err != nil || CheckBase(base) != nil {
		return ""
	}
	path, anchor, _ := strings.Cut(strings.TrimLeft(runbook, "/"), "#")
	u := b.JoinPath(path)
	u.Fragment = anchor
	if u.Scheme != "https" || u.Host != b.Host || u.User != nil {
		return ""
	}
	return u.String()
}

// linkOK is whether a runbook link is an http or https URL, or a path in a
// repository; known is false when a template decides where it starts, as
// {{ $externalURL }}/x does.
func linkOK(link, lang string) (ok, known bool) {
	link = strings.TrimSpace(link)
	if link == "" {
		return false, true
	}
	var act *regexp.Regexp
	switch lang {
	case rules.TemplatePrometheus, rules.TemplateGrafana:
		act = goAction
	case rules.TemplateGoogle:
		act = googleVar
	}
	if act != nil {
		if loc := act.FindStringIndex(link); loc != nil && loc[0] == 0 {
			return false, false
		}
		link = act.ReplaceAllString(link, "x")
	}
	if RepoPath(link) {
		return true, true
	}
	u, err := url.Parse(link)
	if err != nil {
		return false, true
	}
	// A user name makes a link look like one site's and go to another's:
	// https://wiki.example.com@evil.example/ is evil.example's.
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil, true
}

var (
	goAction  = regexp.MustCompile(`\{\{.*?\}\}`)
	googleVar = regexp.MustCompile(`\$\{[^}]*\}`)
)

// Template parses a text in its template language, never running it, and
// gives the labels it names ($labels.x, index $labels "x"). A function the
// language may have that isn't known here is taken as one: only what can't
// be parsed whatever the functions is an error.
func Template(lang, text string) ([]string, error) {
	names, err := templateNames(lang, text, false)
	var out []string
	for _, n := range names {
		out = append(out, n.label)
	}
	return out, err
}

// TemplateStrict parses a text to be written as an annotation, as Template
// does, but takes only the functions its language has: Prometheus refuses a
// whole file for a function it hasn't, a misspelt humanize as much as one
// that doesn't exist. Plain text, and Google's variables, have none.
func TemplateStrict(lang, text string) error {
	_, err := templateNames(lang, text, true)
	return err
}

// A label named in a template; guarded when it is named in an if's or a
// with's condition, or under one whose condition names it, where a label
// the alert hasn't renders nothing.
type label struct {
	label   string
	guarded bool
}

func templateNames(lang, text string, strict bool) ([]label, error) {
	switch lang {
	case rules.TemplatePrometheus, rules.TemplateGrafana:
		return goTemplate(lang, text, strict)
	case rules.TemplateGoogle:
		return nil, googleTemplate(text)
	}
	return nil, nil
}

// The variables each language's templates begin with, as Prometheus and
// Grafana define them, so that $labels and the rest parse.
var preambles = map[string]string{
	rules.TemplatePrometheus: "{{$labels := .Labels}}{{$externalLabels := .ExternalLabels}}{{$externalURL := .ExternalURL}}{{$value := .Value}}",
	rules.TemplateGrafana:    "{{$labels := .Labels}}{{$values := .Values}}{{$value := .Value}}",
}

// funcs are the names of the functions Prometheus's and Grafana's templates
// have, and Alertmanager's, stubbed: none is ever called. A rule read is
// checked with them all, and any other a newer version may have.
var funcs = []string{"query", "first", "label", "value", "strvalue", "args", "reReplaceAll", "safeHtml", "safeUrl",
	"match", "title", "toUpper", "toLower", "graphLink", "tableLink", "sortByLabel", "humanize", "humanize1024",
	"humanizeDuration", "humanizePercentage", "humanizeTimestamp", "toTime", "toDuration", "pathPrefix",
	"externalURL", "parseDuration", "stripPort", "stripDomain", "now", "urlQueryEscape", "join", "trimSpace"}

// ownFuncs are the functions each language's templates have, as a text
// written for it may call: Prometheus's, those every Prometheus since 2.45
// has (toDuration and now came in 3.6, urlQueryEscape in 3.8, and an older
// one refuses a file calling them); Grafana's, Prometheus's with its own,
// as Grafana has had them since 10.4.
var ownFuncs = map[string][]string{
	rules.TemplatePrometheus: promFuncs,
	rules.TemplateGrafana: append(slices.Clone(promFuncs), "filterLabels", "filterLabelsRe", "removeLabels", "removeLabelsRe",
		"mergeLabelValues"),
}

var promFuncs = []string{"query", "first", "label", "value", "strvalue", "args", "reReplaceAll", "safeHtml", "match", "title",
	"toUpper", "toLower", "graphLink", "tableLink", "sortByLabel", "stripPort", "stripDomain", "humanize", "humanize1024",
	"humanizeDuration", "humanizePercentage", "humanizeTimestamp", "toTime", "pathPrefix", "externalURL", "parseDuration"}

// undefinedFunc is the parse error of a function not stubbed; the lexer
// gives it only names a function can have.
var undefinedFunc = regexp.MustCompile(`function "([^"]+)" not defined`)

// maxStubs bounds how many unknown functions a text may name.
const maxStubs = 16

func goTemplate(lang, text string, strict bool) (names []label, err error) {
	if !strings.Contains(text, "{{") {
		return nil, nil
	}
	// What can't be parsed is the text's fault, and an error; anything
	// else that goes wrong is this check's, and says nothing of the text.
	defer func() {
		if recover() != nil {
			names, err = nil, nil
		}
	}()
	stubs := template.FuncMap{}
	known := funcs
	if strict {
		known = ownFuncs[lang]
	}
	for _, f := range known {
		stubs[f] = stub
	}
	for range maxStubs {
		t, err := template.New("t").Funcs(stubs).Parse(preambles[lang] + text)
		if err == nil {
			var names []label
			for _, tt := range t.Templates() {
				// In a template defined in the text, . is whatever it is
				// given.
				if tt.Tree != nil {
					walk(tt.Tree.Root, tt.Name() != "t", nil, &names)
				}
			}
			return names, nil
		}
		m := undefinedFunc.FindStringSubmatch(err.Error())
		if m == nil || strict {
			return nil, templateErr(err)
		}
		stubs[m[1]] = stub
	}
	return nil, nil // too many unknown functions to tell: not taken as wrong
}

func stub(...any) any { return nil }

var errAt = regexp.MustCompile(`^template: t:(\d+)(?::\d+)?: `)

// templateErr is what a parse error says, without the name given here.
func templateErr(err error) error {
	msg := err.Error()
	if m := errAt.FindStringSubmatch(msg); m != nil {
		msg = "line " + m[1] + ": " + msg[len(m[0]):]
	}
	return fmt.Errorf("%s", msg)
}

// walk finds the labels a template names: $labels.x, index $labels "x",
// and, where . is still the alert, .Labels.x; guarded, those named in
// guards or in an if's or a with's condition.
func walk(n parse.Node, moved bool, guards map[string]bool, out *[]label) {
	add := func(name string) { *out = append(*out, label{name, guards[name]}) }
	switch n := n.(type) {
	case *parse.ListNode:
		if n == nil {
			return
		}
		for _, c := range n.Nodes {
			walk(c, moved, guards, out)
		}
	case *parse.ActionNode:
		walk(n.Pipe, moved, guards, out)
	case *parse.IfNode:
		branch(&n.BranchNode, moved, moved, guards, out)
	case *parse.RangeNode:
		walk(n.Pipe, moved, guards, out)
		walk(n.List, true, guards, out)
		walk(n.ElseList, moved, guards, out)
	case *parse.WithNode:
		branch(&n.BranchNode, moved, true, guards, out)
	case *parse.TemplateNode:
		walk(n.Pipe, moved, guards, out)
	case *parse.PipeNode:
		if n == nil {
			return
		}
		for _, c := range n.Cmds {
			walk(c, moved, guards, out)
		}
	case *parse.CommandNode:
		if len(n.Args) == 3 {
			if id, ok := n.Args[0].(*parse.IdentifierNode); ok && id.Ident == "index" && isLabels(n.Args[1], moved) {
				if s, ok := n.Args[2].(*parse.StringNode); ok {
					add(s.Text)
				}
			}
		}
		for _, a := range n.Args {
			walk(a, moved, guards, out)
		}
	case *parse.VariableNode:
		if len(n.Ident) > 1 && n.Ident[0] == "$labels" {
			add(n.Ident[1])
		}
	case *parse.FieldNode:
		if !moved && len(n.Ident) > 1 && n.Ident[0] == "Labels" {
			add(n.Ident[1])
		}
	case *parse.ChainNode:
		walk(n.Node, moved, guards, out)
	}
}

// branch walks an if or a with: the labels its condition names are guarded
// there and in what it shows when the condition holds (moved there, for a
// with), not in its else.
func branch(b *parse.BranchNode, moved, movedIn bool, guards map[string]bool, out *[]label) {
	var cond []label
	walk(b.Pipe, moved, guards, &cond)
	in := guards
	if len(cond) > 0 {
		in = maps.Clone(guards)
		if in == nil {
			in = map[string]bool{}
		}
		for _, c := range cond {
			in[c.label] = true
			*out = append(*out, label{c.label, true})
		}
	}
	walk(b.List, movedIn, in, out)
	walk(b.ElseList, moved, guards, out)
}

func isLabels(n parse.Node, moved bool) bool {
	switch n := n.(type) {
	case *parse.VariableNode:
		return len(n.Ident) == 1 && n.Ident[0] == "$labels"
	case *parse.FieldNode:
		return !moved && len(n.Ident) == 1 && n.Ident[0] == "Labels"
	}
	return false
}

// googleTemplate checks Cloud Monitoring's ${...} variables are closed;
// $$ is a dollar sign.
func googleTemplate(text string) error {
	for i := 0; i < len(text); i++ {
		if text[i] != '$' || i+1 >= len(text) {
			continue
		}
		switch text[i+1] {
		case '$':
			i++
		case '{':
			end := strings.IndexByte(text[i:], '}')
			if end < 0 {
				return fmt.Errorf("a ${ with no }")
			}
			if strings.TrimSpace(text[i+2:i+end]) == "" {
				return fmt.Errorf("an empty ${}")
			}
			i += end
		}
	}
	return nil
}

// Link is a rule's runbook when it is a link a page can show to follow:
// an http or https URL, with nothing in it a template fills in. It is
// never visited here.
func Link(s rules.Says) string {
	if goAction.MatchString(s.Runbook) || googleVar.MatchString(s.Runbook) || strings.ContainsAny(s.Runbook, " \t\r\n") {
		return ""
	}
	if ok, known := linkOK(s.Runbook, ""); ok && known && !RepoPath(s.Runbook) {
		return s.Runbook
	}
	return ""
}
