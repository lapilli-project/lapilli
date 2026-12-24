package source

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"go.yaml.in/yaml/v3"

	"lapilli.dev/internal/cloud"
	"lapilli.dev/internal/egress"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// Reading a managed Prometheus ruler (docs/design/rulers.md): the rules as
// written, from the API that writes them, one document a namespace or rule
// group, each rule knowing its namespace. --ruler's host says which API it
// is.

// The kinds of ruler --ruler reads.
const (
	// RulerConfig is Mimir's or Cortex's configuration API: a YAML map of
	// every namespace to its groups.
	RulerConfig = "config"
	// RulerAmazon is Amazon Managed Service for Prometheus's control
	// plane: a workspace's rule groups namespaces.
	RulerAmazon = "amazon"
	// RulerAzure is Azure Resource Manager's Prometheus rule groups, in a
	// subscription or a resource group.
	RulerAzure = "azure"
)

// azureAPI is the api-version Azure's rule groups are read and written
// with.
const azureAPI = "2023-03-01"

// azureType is the path a rule group is under in Azure Resource Manager.
const azureType = "providers/Microsoft.AlertsManagement/prometheusRuleGroups"

var (
	amazonPath = regexp.MustCompile(`^/workspaces/([0-9A-Za-z][-.0-9A-Z_a-z]{0,63})/?$`)
	azurePath  = regexp.MustCompile(`(?i)^/subscriptions/([0-9A-Za-z-]{1,64})(?:/resourceGroups/([-\w.()]{1,90}))?/?$`)
	azureID    = regexp.MustCompile(`(?i)^/subscriptions/([0-9A-Za-z-]{1,64})/resourceGroups/([-\w.()]{1,90})/providers/Microsoft\.AlertsManagement/prometheusRuleGroups/([^/]{1,260})$`)
	amazonARN  = regexp.MustCompile(`^` + cloud.ARNStart + `aps:([a-z0-9-]+):[0-9]{12}:rulegroupsnamespace/([^/]+)/(.+)$`)
)

// RulerKind says which API a --ruler URL is: Mimir's or Cortex's
// configuration API (any URL but the two below), Amazon's control plane
// (aps in a region, a workspace's path), or Azure Resource Manager (a
// subscription, or a resource group in one). A workspace's query URL is
// refused, with the URL to give instead.
func RulerKind(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("--ruler %s: want the ruler's URL, such as http://mimir:8080/prometheus/config/v1/rules", raw)
	}
	if service, region, ok := cloud.AWSHost(u.Hostname()); ok {
		switch {
		case service == "aps-workspaces":
			ws := "WORKSPACE_ID"
			if m := regexp.MustCompile(`/workspaces/([^/]+)`).FindStringSubmatch(u.Path); m != nil {
				ws = m[1]
			}
			return "", fmt.Errorf("--ruler %s is a workspace's query URL: rules are read and written through the control plane, https://aps.%s.%s/workspaces/%s", raw, region, cloud.AWSSuffix(u.Hostname()), ws)
		case service != "aps":
			return "", fmt.Errorf("--ruler %s: CloudWatch holds no Prometheus rule groups", raw)
		case u.Scheme != "https" || !amazonPath.MatchString(u.Path):
			return "", fmt.Errorf("--ruler %s: want a workspace on the control plane, https://aps.%s.%s/workspaces/WORKSPACE_ID", raw, region, cloud.AWSSuffix(u.Hostname()))
		}
		return RulerAmazon, nil
	}
	if slices.ContainsFunc(cloud.AzureHosts, func(h string) bool { return strings.EqualFold(u.Hostname(), h) }) {
		if u.Scheme != "https" || u.Port() != "" || !azurePath.MatchString(u.Path) {
			return "", fmt.Errorf("--ruler %s: want a subscription, https://management.azure.com/subscriptions/SUB, or a resource group in one, .../subscriptions/SUB/resourceGroups/RG", raw)
		}
		return RulerAzure, nil
	}
	return RulerConfig, nil
}

// Creds authenticate a ruler's requests: a bearer token read from a file
// for each, so a rotated one is picked up, or a cloud's signature; neither,
// for a ruler reached only inside the cluster.
type Creds struct {
	TokenFile string
	// User, when set, sends the token as that user's password (Basic).
	User string
	Sign func(*http.Request) error
}

// Ruler reads a ruler's rules, and is where they are written through.
type Ruler struct {
	URL  string
	Kind string
	// Tenant, when set, is sent as X-Scope-OrgID: Mimir's, Cortex's or
	// Loki's tenant, for one with tenants and no gateway to set it.
	Tenant string
	Agent  string
	// Reads are the credentials the rules are read with.
	Reads Creds
	// Transport carries the requests; nil for the default.
	Transport http.RoundTripper
	// Warn, when set, is told of what a read passes over.
	Warn func(string)
	// Flag is the flag the ruler was named by, as what is told says it:
	// --ruler when empty.
	Flag string

	mu sync.Mutex
	// seen are Amazon's namespaces as last described, by name: one whose
	// modifiedAt hasn't moved isn't described again.
	seen map[string]amazonSeen
	// warned are the things passed over Warn was told of last.
	warned map[string]bool
}

type amazonSeen struct {
	modified string
	arn      string
	data     []byte
	// good is the last of its rule files that read: kept while one that
	// doesn't is there.
	good []byte
}

// NewRuler is a reader for the ruler at a --ruler URL.
func NewRuler(raw, agent string) (*Ruler, error) {
	kind, err := RulerKind(raw)
	if err != nil {
		return nil, err
	}
	return &Ruler{URL: strings.TrimRight(raw, "/"), Kind: kind, Agent: agent}, nil
}

// The most a ruler's answer may be: a list of every rule, and one unit; a
// Grafana's export, a cloud's page of alarms, as much. A list is parsed
// whole, its YAML some 20 to 60 times its size in memory (rules.Nodes):
// 64 MB is 25,000 of Grafana's rules, some 150,000 of a rule file's.
const (
	ListLimit = 64 << 20
	UnitLimit = 4 << 20
)

// MaxRules is the most rules a ruler's or a Grafana's answer may hold, as
// counted before they are written out again and read: a hostile one's few
// MB of tiny rules would otherwise be a GB of rules. maxGroupNodes is the
// most values one group of a ruler's list may be: it is written out again
// whole (encodeGroups), which takes some 450 bytes a value.
const (
	MaxRules      = 50000
	maxGroupNodes = 100000
)

// rulerTimeout is how long a request to a ruler may take.
const rulerTimeout = 30 * time.Second

// Call asks the ruler, and nowhere else: the URL must be on --ruler's host,
// as it was given, and a redirect isn't followed. The answer is read up to
// limit bytes; more is an error.
func (r *Ruler) Call(ctx context.Context, method, target string, body []byte, contentType string, c Creds, limit int64) (int, []byte, error) {
	h := http.Header{}
	h.Set("Accept", "application/json, application/yaml")
	if body != nil {
		h.Set("Content-Type", contentType)
	}
	if r.Tenant != "" && r.Kind == RulerConfig {
		h.Set("X-Scope-OrgID", r.Tenant)
	}
	e := endpoint{base: r.URL, what: "the ruler", flag: r.flag(), agent: r.Agent, transport: r.Transport}
	code, _, out, err := e.call(ctx, method, target, body, h, c, limit)
	return code, out, err
}

// endpoint is where a reader's requests go: to the host of the URL a flag
// gave, and nowhere else, following no redirect, within rulerTimeout, the
// answer bounded.
type endpoint struct {
	base, what, flag, agent string
	transport               http.RoundTripper
	// timeout is how long a request may take, 0 for rulerTimeout.
	timeout time.Duration
}

// call asks the endpoint, with header and the credentials c, and gives the
// answer's status, headers and body, read up to limit bytes; more is an
// error.
func (e endpoint) call(ctx context.Context, method, target string, body []byte, header http.Header, c Creds, limit int64) (int, http.Header, []byte, error) {
	base, _ := url.Parse(e.base)
	u, err := url.Parse(target)
	if err != nil || base == nil || u.Scheme != base.Scheme || !strings.EqualFold(u.Host, base.Host) || u.User != nil {
		return 0, nil, nil, fmt.Errorf("%s: %s is not on %s's host, so it isn't asked", e.what, clipURL(target), e.flag)
	}
	var in io.Reader
	if body != nil {
		in = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, in)
	if err != nil {
		return 0, nil, nil, err
	}
	for k, vs := range header {
		req.Header[k] = vs
	}
	req.Header.Set("User-Agent", e.agent)
	if c.TokenFile != "" {
		b, err := os.ReadFile(c.TokenFile)
		if err != nil {
			return 0, nil, nil, err
		}
		if c.User != "" {
			req.SetBasicAuth(c.User, strings.TrimSpace(string(b)))
		} else {
			req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(b)))
		}
	}
	if c.Sign != nil {
		if err := c.Sign(req); err != nil {
			return 0, nil, nil, err
		}
	}
	timeout := e.timeout
	if timeout == 0 {
		timeout = rulerTimeout
	}
	client := &http.Client{Timeout: timeout, Transport: egress.Wrap(e.transport),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("%s: %w", e.what, err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return 0, nil, nil, fmt.Errorf("%s: %w", e.what, err)
	}
	if int64(len(out)) > limit {
		return 0, nil, nil, &tooLarge{fmt.Sprintf("%s answered %s %s with more than %d MB", e.what, method, clipURL(target), limit>>20)}
	}
	if resp.StatusCode/100 == 3 {
		return resp.StatusCode, nil, nil, fmt.Errorf("%s answered %s %s with a redirect, which isn't followed", e.what, method, clipURL(target))
	}
	if resp.StatusCode/100 != 2 {
		// What an error answers is said, on pages, in the log, in a
		// change's reason, in Slack: without the token or the signature
		// it was asked with, which a server, or a proxy before it, may
		// echo.
		out = []byte(prom.Redact(string(out), req))
	}
	return resp.StatusCode, resp.Header, out, nil
}

// tooLarge is an answer past what is read of it.
type tooLarge struct{ msg string }

func (e *tooLarge) Error() string { return e.msg }

func clipURL(s string) string {
	if len(s) > 200 {
		s = s[:200]
	}
	return verdict.Clean(s)
}

// Failed is an answer from a ruler that isn't what was asked for.
func Failed(code int, body []byte) error {
	return HTTPError{code, fmt.Sprintf("the ruler: HTTP %d: %s", code, answered(body, 300))}
}

// answered is the text of an error's answer as an error says it: what
// doesn't show taken out, and any bearer token, which a server may echo,
// then cut to n bytes.
func answered(body []byte, n int) string {
	msg := prom.ServerText(strings.TrimSpace(string(body)), nil)
	if len(msg) > n {
		msg = strings.ToValidUTF8(msg[:n], "")
	}
	return msg
}

// NameOK checks a name read from a ruler, which goes into a path as one
// escaped segment: not empty, with no path segment . or .. or empty in
// it, without control characters, 1,024 bytes at most, and an Amazon
// namespace's 128.
func (r *Ruler) NameOK(name string, namespace bool) error {
	// A path segment . or .., or an empty one, which a proxy that decodes
	// the path could resolve to another namespace (shop-x/../payments).
	segs := strings.Split(strings.ReplaceAll(name, `\`, "/"), "/")
	switch {
	case name == "" || slices.ContainsFunc(segs, func(s string) bool { return s == "." || s == ".." || (s == "" && len(segs) > 1) }):
		return fmt.Errorf("the ruler names a namespace or group %q, which isn't written to", name)
	case len(name) > 1024 || (r.Kind == RulerAmazon && namespace && len(name) > 128):
		return errors.New("the ruler names a namespace or group too long to be written to")
	case strings.IndexFunc(name, func(c rune) bool { return unicode.IsControl(c) || c == unicode.ReplacementChar }) >= 0:
		return errors.New("the ruler names a namespace or group with a control character in it, which isn't written to")
	}
	return nil
}

// Read reads every rule the ruler holds, and one document a namespace (a
// rule group, for Azure).
//
// What one namespace, group or rule group holds that can't be read is
// passed over, and the rest read, as rules.Read passes over a file below
// the top: one that doesn't parse mustn't blind Lapilli to every other.
// Each is told to Warn, once while it lasts; an Amazon namespace that read
// before keeps its last rules read.
//
// What a ruler's API writes holds no YAML alias, and one that does isn't
// read (rules.NoAliases): its aliases would expand a few KB into GBs, each
// namespace a document of its own. An Amazon namespace holds the rule file
// someone wrote, which may have them. Each namespace is an input of its
// own, what it may make beyond its text its own (rules.FromDocsContext), so
// that one can't use up what another may make and have it passed over in
// its place; what they all make, refused ones' too, is bounded together
// (rules.Together), past which the read fails whole and the version in
// effect stays. Past MaxRules as read, none is.
func (r *Ruler) Read(ctx context.Context) ([]rules.Rule, []rules.Doc, error) {
	var docs []rules.Doc
	var passed []string
	var err error
	read := rules.NoAliases(rules.Together(ctx))
	if r.Kind == RulerAmazon {
		read = rules.OneInput(rules.Together(ctx))
	}
	switch r.Kind {
	case RulerConfig:
		docs, passed, err = r.readConfig(ctx)
	case RulerAmazon:
		docs, passed, err = r.readAmazon(ctx)
	case RulerAzure:
		docs, err = r.readAzure(ctx)
	default:
		err = fmt.Errorf("a ruler of kind %q", r.Kind)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", r.flag(), err)
	}
	var rs []rules.Rule
	kept := docs[:0]
	for _, d := range docs {
		x, err := rules.FromDocsContext(read, []rules.Doc{d})
		if ctx.Err() != nil {
			return nil, nil, fmt.Errorf("%s: %w", r.flag(), ctx.Err())
		}
		if rules.OverTotal(err) {
			return nil, nil, fmt.Errorf("%s: %w", r.flag(), err)
		}
		if err != nil {
			passed = append(passed, fmt.Sprintf("%s: %s can't be read, and is passed over: %s", r.flag(), clipURL(d.Source), clipErr(err)))
			continue
		}
		rs = append(rs, x...)
		kept = append(kept, d)
		if len(rs) > MaxRules {
			return nil, nil, fmt.Errorf("%s: the ruler holds more than %d rules: not read", r.flag(), MaxRules)
		}
	}
	r.tell(passed)
	return rs, kept, nil
}

func (r *Ruler) flag() string {
	if r.Flag != "" {
		return r.Flag
	}
	return "--ruler"
}

// tell gives Warn what is passed over that wasn't the last time.
func (r *Ruler) tell(passed []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := map[string]bool{}
	for _, m := range passed {
		now[m] = true
		if !r.warned[m] && r.Warn != nil {
			r.Warn(m)
		}
	}
	r.warned = now
}

func clipErr(err error) string {
	m := err.Error()
	if len(m) > 300 {
		m = m[:300]
	}
	return verdict.Clean(m)
}

// readConfig reads Mimir's or Cortex's configuration API: every
// namespace's groups, as written.
func (r *Ruler) readConfig(ctx context.Context) ([]rules.Doc, []string, error) {
	code, body, err := r.Call(ctx, http.MethodGet, r.URL, nil, "", r.Reads, ListLimit)
	if err != nil {
		return nil, nil, err
	}
	if code == http.StatusNotFound {
		return nil, nil, nil // none: Mimir answers {} instead
	}
	if code != http.StatusOK {
		return nil, nil, Failed(code, body)
	}
	docs, passed, err := ConfigDocs(r.URL, body)
	var told []string
	for _, p := range passed {
		told = append(told, r.flag()+": "+clipErr(p)+": passed over")
	}
	return docs, told, err
}

// ConfigDocs are the documents of a configuration API's list: one a
// namespace, a rule file of its groups, sourced at its URL under base. The
// list is read as YAML, whole, as it nearly always reads. When it doesn't,
// it is split at its namespaces, and each group read on its own: one that
// can't be read is passed over, with why, and the rest kept as the ruler
// gave them. Mimir 3.2.4 writes an expression whose first line starts
// with spaces as a block YAML can't read back (|4, its lines indented two
// less): one such group mustn't hide every rule.
func ConfigDocs(base string, body []byte) ([]rules.Doc, []error, error) {
	if t := strings.TrimSpace(string(body)); t == "" || t == "{}" {
		return nil, nil, nil
	}
	if err := rules.Nodes(body); err != nil {
		return nil, nil, err
	}
	var root yaml.Node
	if err := yaml.Unmarshal(body, &root); err == nil && len(root.Content) == 1 {
		m := root.Content[0]
		if m.Kind != yaml.MappingNode {
			return nil, nil, errors.New("not the rules a ruler's configuration API lists: want a map of namespaces")
		}
		// No ruler writes an alias: one would stand for rules countRules
		// doesn't count, many times over.
		if a := alias(m); a != nil {
			return nil, nil, fmt.Errorf("the ruler's list holds a YAML alias (*%.40s, line %d), which no ruler writes: not read", a.Value, a.Line)
		}
		if n := countRules(m); n > MaxRules {
			return nil, nil, fmt.Errorf("the ruler lists more than %d rules (%d): not read", MaxRules, n)
		}
		var docs []rules.Doc
		var passed []error
		for i := 0; i+1 < len(m.Content); i += 2 {
			ns, groups := m.Content[i].Value, m.Content[i+1]
			if groups.Kind != yaml.SequenceNode {
				passed = append(passed, fmt.Errorf("namespace %q: not a list of groups", ns))
				continue
			}
			if slices.ContainsFunc(groups.Content, func(g *yaml.Node) bool { return nodes(g, maxGroupNodes) > maxGroupNodes }) {
				passed = append(passed, fmt.Errorf("namespace %q: a group of more than %d values, more than is read", ns, maxGroupNodes))
				continue
			}
			// Written out again with two spaces, which reads back.
			b, err := encodeGroups(groups)
			if err != nil {
				passed = append(passed, fmt.Errorf("namespace %q: %v", ns, err))
				continue
			}
			docs = append(docs, rules.Doc{Source: base + "/" + url.PathEscape(ns), Namespace: ns, Data: b})
		}
		return docs, passed, nil
	}
	// Split at the namespaces: each a key at the first column, or, longer
	// than 128 bytes, as YAML writes a long key, "? NAME" and then its
	// value on a line starting ":".
	type chunk struct {
		key  []string
		body []string
		long bool // a "? " key, its value not begun yet
	}
	var chunks []*chunk
	for _, l := range strings.SplitAfter(string(body), "\n") {
		var last *chunk
		if len(chunks) > 0 {
			last = chunks[len(chunks)-1]
		}
		switch {
		case l == "":
		case l[0] == ':' && last != nil && last.long:
			last.long, last.body = false, append(last.body, " "+l[1:])
		case l[0] != ' ' && l[0] != '\t' && l[0] != '\n' && l[0] != '\r' && l[0] != '#':
			chunks = append(chunks, &chunk{key: []string{l}, long: l[0] == '?'})
		case last != nil && last.long:
			last.key = append(last.key, l)
		case last != nil:
			last.body = append(last.body, l)
		}
	}
	var docs []rules.Doc
	var passed []error
	namespaces, total := 0, 0
	for _, c := range chunks {
		var key yaml.Node
		head := strings.TrimRight(strings.Join(c.key, ""), "\r\n")
		text := head + " 0\n"
		if strings.HasPrefix(head, "?") {
			text = head + "\n: 0\n"
		}
		if err := yaml.Unmarshal([]byte(text), &key); err != nil || len(key.Content) != 1 || key.Content[0].Kind != yaml.MappingNode ||
			len(key.Content[0].Content) != 2 || c.long || (!strings.HasPrefix(head, "?") && !strings.HasSuffix(head, ":")) {
			passed = append(passed, fmt.Errorf("a line that isn't a namespace: %.80q", head))
			continue
		}
		namespaces++
		ns := key.Content[0].Content[0].Value
		var kept []string
		switch n, read := groupsRead(c.body); read {
		case readBig:
			passed = append(passed, fmt.Errorf("namespace %q: a group of more than %d values, more than is read", ns, maxGroupNodes))
			continue
		case readOK:
			kept, total = c.body, total+n
		default:
			for _, it := range listItems(c.body) {
				switch n, read := groupsRead(it); read {
				case readOK:
					kept, total = append(kept, it...), total+n
					continue
				case readBig:
					passed = append(passed, fmt.Errorf("namespace %q: a group of more than %d values, more than is read", ns, maxGroupNodes))
					continue
				}
				name := ""
				if m := groupName.FindStringSubmatch(it[0]); m != nil {
					name = m[1]
				}
				passed = append(passed, fmt.Errorf("namespace %q, group %.80q: the ruler gives it in a form that can't be read", ns, name))
			}
		}
		// As a list that reads whole is: past MaxRules, none is read, and
		// the rest isn't parsed.
		if total > MaxRules {
			return nil, nil, fmt.Errorf("the ruler lists more than %d rules: not read", MaxRules)
		}
		if len(kept) == 0 {
			continue
		}
		docs = append(docs, rules.Doc{Source: base + "/" + url.PathEscape(ns), Namespace: ns, Data: []byte("groups:\n" + strings.Join(kept, ""))})
	}
	if namespaces == 0 {
		return nil, nil, errors.New("not the rules a ruler's configuration API lists: want a map of namespaces")
	}
	return docs, passed, nil
}

// groupName is a group's name on its item's first line.
var groupName = regexp.MustCompile(`^\s*-\s+name:\s*(.*?)\s*$`)

// How lines read as a list of groups (groupsRead).
const (
	readNot = iota
	readOK
	readBig
)

// groupsRead reads lines as a rule file's list of groups: readOK, and the
// rules they hold, when they read as yaml.v3 decodes a list of mappings
// (rules.YAMLValue, in linear time); readBig when a group is of more than
// maxGroupNodes values, which isn't decoded. Lines holding an alias are
// readOK too, their rules counted as written, not decoded: Read refuses
// them (rules.NoAliases), as no ruler writes one, and says so.
func groupsRead(lines []string) (int, int) {
	var root yaml.Node
	if yaml.Unmarshal([]byte("groups:\n"+strings.Join(lines, "")), &root) != nil || len(root.Content) != 1 {
		return 0, readNot
	}
	if m := root.Content[0]; m.Kind == yaml.MappingNode && len(m.Content) >= 2 &&
		slices.ContainsFunc(m.Content[1].Content, func(g *yaml.Node) bool { return nodes(g, maxGroupNodes) > maxGroupNodes }) {
		return 0, readBig
	}
	if alias(&root) != nil {
		return countRules(root.Content[0]), readOK
	}
	v, err := rules.YAMLValueContext(rules.NoAliases(context.Background()), &root)
	if err != nil {
		return 0, readNot
	}
	doc, _ := v.(map[string]any)
	groups, _ := doc["groups"].([]any)
	if len(groups) == 0 {
		return 0, readNot
	}
	n := 0
	for _, g := range groups {
		var rs any
		switch m := g.(type) {
		case map[string]any:
			rs = m["rules"]
		case map[any]any:
			rs = m["rules"]
		case nil:
		default:
			return 0, readNot
		}
		l, _ := rs.([]any)
		n += len(l)
	}
	return n, readOK
}

// listItems splits a block list's lines at its items: each starts on a
// line indented as the first is, with "- ".
func listItems(lines []string) [][]string {
	ind := -1
	var items [][]string
	for _, l := range lines {
		t := strings.TrimLeft(l, " ")
		if ind < 0 {
			if strings.TrimSpace(l) == "" {
				continue
			}
			ind = len(l) - len(t)
		}
		if len(l)-len(t) == ind && (strings.HasPrefix(t, "- ") || strings.TrimRight(t, "\r\n") == "-") {
			items = append(items, []string{l})
			continue
		}
		if len(items) > 0 {
			items[len(items)-1] = append(items[len(items)-1], l)
		}
	}
	return items
}

// countRules is how many rules a configuration API's list holds: the
// items of each group's rules, in each namespace.
func countRules(m *yaml.Node) int {
	n := 0
	for i := 1; i < len(m.Content); i += 2 {
		for _, g := range m.Content[i].Content {
			for j := 0; g.Kind == yaml.MappingNode && j+1 < len(g.Content); j += 2 {
				if g.Content[j].Value == "rules" {
					n += len(g.Content[j+1].Content)
				}
			}
		}
	}
	return n
}

// encodeGroups is a namespace's groups as one rule file, groups: and the
// list: a group at a time when the list is in block style and nothing in
// it is an anchor, an alias or a comment on the list, as each item is then
// written as it would be in the whole; the yaml.v3 emitter holds every
// event of what it writes until it ends, many times the text.
//
// What is written whole is of maxGroupNodes values at most, as a group
// written alone is: a namespace in flow style of millions of values (ns:
// [0, 0, ...]), each a group of one, took 6.6 GiB from 24 MB.
func encodeGroups(groups *yaml.Node) ([]byte, error) {
	whole := func(seq *yaml.Node) ([]byte, error) {
		if nodes(seq, maxGroupNodes+1) > maxGroupNodes+1 {
			return nil, fmt.Errorf("its groups, written whole, are of more than %d values, more than is read", maxGroupNodes)
		}
		return encodeYAML(&yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Value: "groups"}, seq}})
	}
	if groups.Style&yaml.FlowStyle != 0 || groups.HeadComment != "" || groups.LineComment != "" || groups.FootComment != "" || linked(groups) {
		return whole(groups)
	}
	var b bytes.Buffer
	b.WriteString("groups:\n")
	for _, g := range groups.Content {
		one, err := whole(&yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{g}})
		if err != nil {
			return nil, err
		}
		rest, ok := bytes.CutPrefix(one, []byte("groups:\n"))
		if !ok {
			return whole(groups)
		}
		b.Write(rest)
	}
	if len(groups.Content) == 0 {
		return whole(groups)
	}
	return b.Bytes(), nil
}

// nodes is how many nodes are in n, counted up to past most.
func nodes(n *yaml.Node, most int) int {
	c := 1
	for _, x := range n.Content {
		if c > most {
			break
		}
		c += nodes(x, most-c)
	}
	return c
}

// alias is the first alias in n, nil for none; looked for without
// recursion, as a list may be nested deep.
func alias(n *yaml.Node) *yaml.Node {
	stack := []*yaml.Node{n}
	for len(stack) > 0 {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if x.Kind == yaml.AliasNode {
			return x
		}
		stack = append(stack, x.Content...)
	}
	return nil
}

// linked reports whether an anchor or an alias is in n.
func linked(n *yaml.Node) bool {
	if n.Anchor != "" || n.Kind == yaml.AliasNode {
		return true
	}
	return slices.ContainsFunc(n.Content, linked)
}

func encodeYAML(n *yaml.Node) ([]byte, error) {
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(n); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// amazonNamespaces is ListRuleGroupsNamespaces's answer.
type amazonNamespaces struct {
	RuleGroupsNamespaces []amazonNamespace `json:"ruleGroupsNamespaces"`
	NextToken            string            `json:"nextToken"`
}

// amazonNamespace is a rule groups namespace, as listed or described.
type amazonNamespace struct {
	ARN        string            `json:"arn"`
	Name       string            `json:"name"`
	Data       string            `json:"data"`
	ModifiedAt json.RawMessage   `json:"modifiedAt"`
	Status     amazonStatus      `json:"status"`
	Tags       map[string]string `json:"tags"`
}

type amazonStatus struct {
	Code   string `json:"statusCode"`
	Reason string `json:"statusReason"`
}

// AmazonList reads a ListRuleGroupsNamespaces answer.
func AmazonList(body []byte) (amazonNamespaces, error) {
	var a amazonNamespaces
	if err := json.Unmarshal(body, &a); err != nil {
		return a, fmt.Errorf("not ListRuleGroupsNamespaces's answer: %w", err)
	}
	return a, nil
}

// AmazonDescribed reads a DescribeRuleGroupsNamespace answer: the
// namespace, and its rule file as it was uploaded.
func AmazonDescribed(body []byte) (amazonNamespace, []byte, error) {
	var a struct {
		NS amazonNamespace `json:"ruleGroupsNamespace"`
	}
	if err := json.Unmarshal(body, &a); err != nil {
		return a.NS, nil, fmt.Errorf("not DescribeRuleGroupsNamespace's answer: %w", err)
	}
	data, err := base64.StdEncoding.DecodeString(a.NS.Data)
	if err != nil {
		return a.NS, nil, fmt.Errorf("rule groups namespace %q: its data: %w", a.NS.Name, err)
	}
	return a.NS, data, nil
}

func (r *Ruler) amazonURL(ns string) string {
	return r.URL + "/rulegroupsnamespaces/" + url.PathEscape(ns)
}

// readAmazon lists a workspace's namespaces, and describes those whose
// modifiedAt moved since they were read.
func (r *Ruler) readAmazon(ctx context.Context) ([]rules.Doc, []string, error) {
	var all []amazonNamespace
	token := ""
	for pages := 0; ; pages++ {
		if pages >= 1000 {
			return nil, nil, errors.New("ListRuleGroupsNamespaces gave more than a thousand pages")
		}
		q := url.Values{"maxResults": {"100"}}
		if token != "" {
			q.Set("nextToken", token)
		}
		code, body, err := r.Call(ctx, http.MethodGet, r.URL+"/rulegroupsnamespaces?"+q.Encode(), nil, "", r.Reads, ListLimit)
		if err != nil {
			return nil, nil, err
		}
		if code != http.StatusOK {
			return nil, nil, Failed(code, body)
		}
		a, err := AmazonList(body)
		if err != nil {
			return nil, nil, err
		}
		all = append(all, a.RuleGroupsNamespaces...)
		if a.NextToken == "" || a.NextToken == token {
			break
		}
		token = a.NextToken
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.seen == nil {
		r.seen = map[string]amazonSeen{}
	}
	listed := map[string]bool{}
	var docs []rules.Doc
	var passed []string
	for _, ns := range all {
		if err := r.NameOK(ns.Name, true); err != nil || listed[ns.Name] {
			continue // nothing written to can be named so
		}
		listed[ns.Name] = true
		was, ok := r.seen[ns.Name]
		if !ok || was.modified != string(ns.ModifiedAt) || was.arn != ns.ARN || len(ns.ModifiedAt) == 0 {
			code, body, err := r.Call(ctx, http.MethodGet, r.amazonURL(ns.Name), nil, "", r.Reads, UnitLimit)
			if err != nil {
				return nil, nil, err
			}
			if code == http.StatusNotFound {
				continue // deleted since it was listed
			}
			if code != http.StatusOK {
				return nil, nil, Failed(code, body)
			}
			d, data, err := AmazonDescribed(body)
			if err != nil {
				return nil, nil, err
			}
			if d.Name != ns.Name {
				return nil, nil, fmt.Errorf("DescribeRuleGroupsNamespace answered for %q with %q", ns.Name, d.Name)
			}
			good := was.good
			if _, err := rules.Parse(data); err == nil {
				good = data
			}
			was = amazonSeen{modified: string(ns.ModifiedAt), arn: d.ARN, data: data, good: good}
			r.seen[ns.Name] = was
		}
		// One namespace whose file doesn't read is passed over, or keeps the
		// last of its files that did; the rest are read.
		data := was.data
		if _, err := rules.Parse(data); err != nil {
			if was.good == nil {
				passed = append(passed, fmt.Sprintf("--ruler: namespace %q can't be read, and is passed over: %s", ns.Name, clipErr(err)))
				continue
			}
			passed = append(passed, fmt.Sprintf("--ruler: namespace %q can't be read: its last rules read are kept: %s", ns.Name, clipErr(err)))
			data = was.good
		}
		docs = append(docs, rules.Doc{Source: was.arn, Namespace: ns.Name, Data: data})
	}
	for name := range r.seen {
		if !listed[name] {
			delete(r.seen, name)
		}
	}
	return docs, passed, nil
}

// azureScope is --ruler's subscription, and its resource group when it
// names one.
func (r *Ruler) azureScope() (sub, rg string) {
	u, _ := url.Parse(r.URL)
	if u == nil {
		return "", ""
	}
	m := azurePath.FindStringSubmatch(u.Path)
	if m == nil {
		return "", ""
	}
	return m[1], m[2]
}

func (r *Ruler) azureBase() string {
	u, _ := url.Parse(r.URL)
	return u.Scheme + "://" + u.Host
}

// AzureList reads a list of rule groups, as Resource Manager answers one:
// each resource as it is, and the next page's link.
func AzureList(body []byte) ([]json.RawMessage, string, error) {
	var a struct {
		Value    []json.RawMessage `json:"value"`
		NextLink string            `json:"nextLink"`
	}
	if err := json.Unmarshal(body, &a); err != nil {
		return nil, "", fmt.Errorf("not a list of Azure rule groups: %w", err)
	}
	return a.Value, a.NextLink, nil
}

// readAzure lists the rule groups in --ruler's subscription or resource
// group, following nextLink on the same host, over https.
func (r *Ruler) readAzure(ctx context.Context) ([]rules.Doc, error) {
	sub, rg := r.azureScope()
	next := r.azureBase() + "/subscriptions/" + url.PathEscape(sub)
	if rg != "" {
		next += "/resourceGroups/" + url.PathEscape(rg)
	}
	next += "/" + azureType + "?api-version=" + azureAPI
	var docs []rules.Doc
	seen := map[string]bool{}
	for pages := 0; next != ""; pages++ {
		if pages >= 1000 {
			return nil, errors.New("the list of rule groups gave more than a thousand pages")
		}
		code, body, err := r.Call(ctx, http.MethodGet, next, nil, "", r.Reads, ListLimit)
		if err != nil {
			return nil, err
		}
		if code != http.StatusOK {
			return nil, Failed(code, body)
		}
		items, link, err := AzureList(body)
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			d, ok, err := r.azureDoc(it)
			if err != nil {
				return nil, err
			}
			if ok && !seen[strings.ToLower(d.Source)] {
				seen[strings.ToLower(d.Source)] = true
				docs = append(docs, d)
			}
		}
		if link != "" {
			u, err := url.Parse(link)
			if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, mustHost(r.URL)) || u.User != nil {
				return nil, fmt.Errorf("the list's next page is at %s, not on --ruler's host: it isn't followed", clipURL(link))
			}
		}
		next = link
	}
	return docs, nil
}

func mustHost(raw string) string {
	u, _ := url.Parse(raw)
	if u == nil {
		return ""
	}
	return u.Host
}

// azureDoc is a rule group as a document: under --ruler's scope, by its id,
// or none.
func (r *Ruler) azureDoc(item json.RawMessage) (rules.Doc, bool, error) {
	var head struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(item, &head); err != nil {
		return rules.Doc{}, false, fmt.Errorf("an Azure rule group: %w", err)
	}
	ns, name, ok := r.azureOwn(head.ID)
	if !ok || name != head.Name {
		return rules.Doc{}, false, nil // not one of --ruler's: not read
	}
	b, err := rules.CanonJSON(item)
	if err != nil {
		return rules.Doc{}, false, fmt.Errorf("the Azure rule group %s: %w", name, err)
	}
	// Azure compares names in any letter case, and may give a resource
	// group's in another from one read to the next: the rule's key, and its
	// document's source, mustn't change with it.
	return rules.Doc{Source: canonID(head.ID), Namespace: strings.ToLower(ns), Data: b}, true, nil
}

// canonID is a rule group's id as Lapilli keeps it: its subscription and
// resource group in lower case, as Azure compares them, and may give them
// in another case from one read to the next.
func canonID(id string) string {
	m := azureID.FindStringSubmatch(id)
	if m == nil {
		return id
	}
	return "/subscriptions/" + strings.ToLower(m[1]) + "/resourceGroups/" + strings.ToLower(m[2]) + "/" + azureType + "/" + m[3]
}

// azureOwn reports whether a rule group's id is under --ruler's scope, and
// of the form a rule group's is, in any letter case, and gives its
// resource group and name.
func (r *Ruler) azureOwn(id string) (rg, name string, ok bool) {
	m := azureID.FindStringSubmatch(id)
	sub, scope := r.azureScope()
	if m == nil || !strings.EqualFold(m[1], sub) || (scope != "" && !strings.EqualFold(m[2], scope)) {
		return "", "", false
	}
	return m[2], m[3], true
}

func (r *Ruler) azureURL(rg, name string) string {
	sub, _ := r.azureScope()
	return r.azureBase() + "/subscriptions/" + url.PathEscape(sub) + "/resourceGroups/" + url.PathEscape(rg) + "/" + azureType + "/" +
		url.PathEscape(name) + "?api-version=" + azureAPI
}

// Unit is what one write replaces: a Mimir or Cortex group, an Amazon
// namespace, an Azure rule group; read from the ruler as it is now.
type Unit struct {
	Namespace, Group string
	// Source is the document the unit is in, as Read names it: a
	// namespace's URL, its ARN, a rule group's id.
	Source string
	// Raw is the unit as Lapilli keeps it: a Mimir or Cortex group as a
	// rule file of that one group ("groups: []" when it is gone), an Amazon
	// namespace's rule file as it was uploaded, an Azure rule group's
	// resource as JSON with its keys in order.
	Raw  []byte
	Hash string
	Gone bool
	// Status and StatusReason are an Amazon namespace's; Tags an Amazon
	// namespace's or an Azure rule group's.
	Status, StatusReason string
	Tags                 map[string]string
	// At is where it is read and written.
	At string
}

// Gone is a Mimir or Cortex group that isn't there, as a rule file.
const goneGroup = "groups: []\n"

// Unit reads one unit again from the ruler: the group (Mimir, Cortex), the
// namespace (Amazon) or the rule group (Azure) a rule of a namespace and a
// group is in.
func (r *Ruler) Unit(ctx context.Context, ns, group string) (Unit, error) {
	u := Unit{Namespace: ns, Group: group}
	if err := r.NameOK(ns, true); err != nil {
		return u, err
	}
	if err := r.NameOK(group, false); err != nil {
		return u, err
	}
	switch r.Kind {
	case RulerConfig:
		u.Source = r.URL + "/" + url.PathEscape(ns)
		u.At = u.Source + "/" + url.PathEscape(group)
		code, body, err := r.Call(ctx, http.MethodGet, u.At, nil, "", r.Reads, UnitLimit)
		if err != nil {
			return u, err
		}
		switch code {
		case http.StatusOK:
			if u.Raw, err = WrapGroup(body); err != nil {
				return u, fmt.Errorf("%w: %v", ErrUnreadable, err)
			}
		case http.StatusNotFound:
			u.Raw, u.Gone = []byte(goneGroup), true
		default:
			return u, Failed(code, body)
		}
		u.Hash, err = rules.TreeHash(u.Raw)
		return u, err
	case RulerAmazon:
		u.At = r.amazonURL(ns)
		code, body, err := r.Call(ctx, http.MethodGet, u.At, nil, "", r.Reads, UnitLimit)
		if err != nil {
			return u, err
		}
		if code == http.StatusNotFound {
			u.Gone = true
			return u, nil
		}
		if code != http.StatusOK {
			return u, Failed(code, body)
		}
		d, data, err := AmazonDescribed(body)
		if err != nil {
			return u, err
		}
		if d.Name != ns {
			return u, fmt.Errorf("DescribeRuleGroupsNamespace answered for %q with %q", ns, d.Name)
		}
		if err := r.Owns(d.ARN, ns, group); err != nil {
			return u, err
		}
		u.Source, u.Raw, u.Hash = d.ARN, data, rules.Hash(data)
		u.Status, u.StatusReason, u.Tags = d.Status.Code, d.Status.Reason, d.Tags
		return u, nil
	case RulerAzure:
		u.At = r.azureURL(ns, group)
		if _, rg := r.azureScope(); rg != "" && !strings.EqualFold(rg, ns) {
			return u, fmt.Errorf("the rule group is in the resource group %s, not --ruler's", ns)
		}
		code, body, err := r.Call(ctx, http.MethodGet, u.At, nil, "", r.Reads, UnitLimit)
		if err != nil {
			return u, err
		}
		if code == http.StatusNotFound {
			u.Gone = true
			return u, nil
		}
		if code != http.StatusOK {
			return u, Failed(code, body)
		}
		var head struct {
			ID   string            `json:"id"`
			Tags map[string]string `json:"tags"`
		}
		if err := json.Unmarshal(body, &head); err != nil {
			return u, fmt.Errorf("the Azure rule group %s: %w", group, err)
		}
		if err := r.Owns(head.ID, ns, group); err != nil {
			return u, err
		}
		if u.Raw, err = rules.CanonJSON(body); err != nil {
			return u, fmt.Errorf("the Azure rule group %s: %w", group, err)
		}
		u.Source, u.Tags = canonID(head.ID), head.Tags
		u.Hash, err = AzureHash(u.Raw)
		return u, err
	}
	return u, fmt.Errorf("a ruler of kind %q", r.Kind)
}

// AzureSets are what Azure sets on a rule group itself: left out of what
// is hashed, and of what is written.
var AzureSets = []string{"id", "name", "type", "systemData"}

// AzureHash is what an Azure rule group hashes to, but for what Azure sets.
func AzureHash(raw []byte) (string, error) {
	b, err := AzureBody(raw)
	if err != nil {
		return "", err
	}
	return rules.TreeHash(b)
}

// AzureBody is an Azure rule group as it is written: whole, but for what
// Azure sets.
func AzureBody(raw []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil {
		return nil, errors.New("an Azure rule group that isn't a JSON object")
	}
	for _, k := range AzureSets {
		delete(m, k)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(m); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Owns checks that a unit's source is this ruler's, for its namespace and
// group: a proposal is written where it was read, and a unit read is the
// one asked for.
func (r *Ruler) Owns(source, ns, group string) error {
	switch r.Kind {
	case RulerConfig:
		if source == r.URL+"/"+url.PathEscape(ns) {
			return nil
		}
	case RulerAmazon:
		m := amazonARN.FindStringSubmatch(source)
		u, _ := url.Parse(r.URL)
		var ws string
		if w := amazonPath.FindStringSubmatch(u.Path); w != nil {
			ws = w[1]
		}
		_, region, _ := cloud.AWSHost(u.Hostname())
		if m != nil && m[1] == region && m[2] == ws && m[3] == ns {
			return nil
		}
	case RulerAzure:
		if rg, name, ok := r.azureOwn(source); ok && strings.EqualFold(rg, ns) && name == group {
			return nil
		}
	}
	return ErrElsewhere
}

// ErrUnreadable is a group a ruler gives in a form that can't be read back
// as it was written: it is for a person to change.
var ErrUnreadable = errors.New("the ruler gives the group in a form that can't be read back as written")

// ErrOtherTenant is a proposal made in another tenant than the one its
// ruler is asked in now: --ruler-tenant or --loki-tenant changed since,
// or was set since a proposal that recorded none.
var ErrOtherTenant = errors.New("the rule was read in another tenant (X-Scope-OrgID) than the one serve sends now: propose it again")

// ErrElsewhere is a unit, or a proposal's source, that isn't --ruler's for
// its namespace and group.
var ErrElsewhere = errors.New("the rules were read from another ruler, or another namespace or group, than --ruler's: propose it again")

// WriteAt is where a unit is written: Mimir's or Cortex's namespace, which
// a group is posted to, or the unit itself.
func (r *Ruler) WriteAt(u Unit) string {
	if r.Kind == RulerConfig {
		return u.Source
	}
	return u.At
}

// WrapGroup is a Mimir or Cortex group, as GET .../NAMESPACE/GROUP answers
// it, as a rule file of that one group, read back to check it reads alike.
func WrapGroup(group []byte) ([]byte, error) {
	var b strings.Builder
	b.WriteString("groups:\n")
	first := true
	for _, l := range strings.SplitAfter(string(group), "\n") {
		switch {
		case l == "":
		case strings.TrimSpace(l) == "":
			b.WriteString(l)
		case first:
			b.WriteString("  - " + l)
			first = false
		default:
			b.WriteString("    " + l)
		}
	}
	out := b.String()
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	g, err := rules.UnmarshalYAML(group)
	if err != nil {
		return nil, errors.New("the ruler's group isn't YAML")
	}
	if _, ok := g.(map[string]any); !ok {
		return nil, errors.New("the ruler's answer isn't a group")
	}
	w, err := rules.UnmarshalYAML([]byte(out))
	if err != nil {
		return nil, errors.New("the ruler's group can't be read as a rule file")
	}
	file, _ := w.(map[string]any)
	gs, _ := file["groups"].([]any)
	if len(gs) != 1 || !reflect.DeepEqual(gs[0], g) {
		return nil, errors.New("the ruler's group can't be read as a rule file")
	}
	return []byte(out), nil
}

// GroupOf is the one group of a rule file WrapGroup made, as it is posted
// to Mimir or Cortex; ok is false when the file holds none, as when the
// group went with its last rule.
func GroupOf(file []byte) ([]byte, bool, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(file, &doc); err != nil || len(doc.Content) != 1 {
		return nil, false, errors.New("not a rule file of one group")
	}
	var groups *yaml.Node
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "groups" {
			groups = root.Content[i+1]
		}
	}
	switch {
	case groups == nil || groups.Kind != yaml.SequenceNode || len(root.Content) != 2:
		return nil, false, errors.New("not a rule file of one group")
	case len(groups.Content) == 0:
		return nil, false, nil
	case len(groups.Content) > 1:
		return nil, false, errors.New("not a rule file of one group")
	}
	b, err := encodeYAML(groups.Content[0])
	if err != nil {
		return nil, false, err
	}
	// Read back: the group as the file has it.
	a, err := rules.UnmarshalYAML(b)
	if err != nil {
		return nil, false, errors.New("the group can't be written out")
	}
	w, err := rules.UnmarshalYAML(file)
	if err != nil {
		return nil, false, errors.New("not a rule file of one group")
	}
	whole, _ := w.(map[string]any)
	gs, _ := whole["groups"].([]any)
	if len(gs) != 1 || !reflect.DeepEqual(gs[0], a) {
		return nil, false, errors.New("the group can't be written out as it reads")
	}
	return b, true, nil
}

// ResourceGroup is the resource group --ruler names on Azure, "" when it
// names a subscription.
func (r *Ruler) ResourceGroup() string {
	if r.Kind != RulerAzure {
		return ""
	}
	_, rg := r.azureScope()
	return rg
}
