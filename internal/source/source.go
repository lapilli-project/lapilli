// Package source reads what lapilli judges from where it lives: the
// history in a Prometheus-compatible API, and alert rules in files, in that
// API or in a Grafana. Both lapilli verdict and lapilli serve read through
// it.
package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"lapilli.dev/internal/cloud"
	"lapilli.dev/internal/egress"
	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/incident"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/verdict"
)

// Prometheus is where the history is, and how to ask for it.
type Prometheus struct {
	URL string
	// GCPProject stands for Google Cloud Managed Service for Prometheus's
	// URL for the project, with Auth google.
	GCPProject string
	// Auth is the cloud whose credentials to send: aws, azure or google.
	Auth, AWSRegion string
	// TokenFile holds a bearer token to send with each query; it is read
	// again for each one, so a rotated token is picked up.
	TokenFile string
	// User, when set, is the user the token is the password of: Basic
	// authentication, not a bearer token.
	User string
	// Tenant, when set, is sent as X-Scope-OrgID: a Mimir's or a Cortex's
	// tenant, for one with tenants and no gateway to set it.
	Tenant string
	// MaxRate, when set, is how many requests a second it is asked at most
	// (--max-rate).
	MaxRate float64
	// MaxSamples, when set, is the most samples the answers to one range
	// may hold in all (--max-samples; prom.DefaultMaxSamples).
	MaxSamples int
	// GrafanaMathLimit is the limit on a Grafana rule's math step the
	// replay holds to (--grafana-math-limit): 0 for Grafana's default
	// (1 GiB), below 0 for none.
	GrafanaMathLimit int64
}

// History is a client for the API.
func (p Prometheus) History(ctx context.Context, agent string) (*prom.Client, error) {
	base, auth := p.URL, p.Auth
	if p.GCPProject != "" {
		base = "https://monitoring.googleapis.com/v1/projects/" + url.PathEscape(p.GCPProject) + "/location/global/prometheus"
		auth = "google"
	}
	opts := []prom.Option{prom.WithLimiter(prom.NewLimiter(p.MaxRate)), prom.WithMaxSamples(p.MaxSamples), prom.WithGrafanaMathLimit(p.GrafanaMathLimit)}
	if auth != "" {
		o, err := cloud.Auth(ctx, auth, base, p.AWSRegion)
		if err != nil {
			return nil, err
		}
		opts = append(opts, o)
	}
	if p.Tenant != "" {
		opts = append(opts, prom.WithHeader("X-Scope-OrgID", p.Tenant))
	}
	if p.TokenFile != "" {
		file := p.TokenFile
		opts = append(opts, prom.WithToken(func(context.Context) (string, error) {
			b, err := os.ReadFile(file)
			return strings.TrimSpace(string(b)), err
		}), prom.WithUser(p.User))
	}
	return prom.New(base, agent, opts...), nil
}

// Loaded asks the history's API for the alert rules it has loaded, and
// returns them and the answer they were read from.
func Loaded(ctx context.Context, h replay.History) ([]rules.Rule, rules.Doc, error) {
	api, ok := replay.Base(h).(interface {
		Rules(context.Context) ([]byte, error)
	})
	if !ok {
		return nil, rules.Doc{}, errors.New("--loaded-rules: this history has no rules API")
	}
	b, err := api.Rules(ctx)
	if err != nil {
		return nil, rules.Doc{}, fmt.Errorf("--loaded-rules: %w", err)
	}
	rs, err := rules.FromAPI(b)
	if err != nil {
		return nil, rules.Doc{}, fmt.Errorf("--loaded-rules: %w", err)
	}
	return rs, rules.Doc{Source: "api", API: true, Data: b}, nil
}

// ErrNoRulesAPI is what Listed answers for a history that has no rules API
// to ask: a stand-in, or no Prometheus at all.
var ErrNoRulesAPI = errors.New("this history has no rules API")

// Listed asks the history's rules API once for the groups it lists, to place
// a group read from a file where the history's server runs the group of
// its name (rules.Listing). once asks as a read lapilli can do without
// (prom's RulesOnce): not waited for, not heeding what the API said to
// wait. An API that isn't there, or answers with an error, is an error to
// say, and the groups are placed as without it.
func Listed(ctx context.Context, h replay.History, once bool) (*rules.Listing, error) {
	api, ok := replay.Base(h).(interface {
		Rules(context.Context) ([]byte, error)
	})
	if !ok {
		return nil, ErrNoRulesAPI
	}
	read := api.Rules
	if o, ok := api.(interface {
		RulesOnce(context.Context) ([]byte, error)
	}); ok && once {
		read = o.RulesOnce
	}
	b, err := read(ctx)
	if err != nil {
		return nil, fmt.Errorf("the history's rules API couldn't be read: %w", err)
	}
	l, err := rules.ReadListing(b)
	if err != nil {
		return nil, fmt.Errorf("the history's rules API: %w", err)
	}
	return l, nil
}

// client doesn't follow redirects, so a token goes nowhere it wasn't sent,
// and gives up on a Grafana that doesn't answer: its headers within
// grafanaHeaders, the whole within grafanaTimeout, whatever the context.
var client = &http.Client{
	Timeout:       grafanaTimeout,
	Transport:     egress.Wrap(withHeaderTimeout(grafanaHeaders)),
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// How long a Grafana is waited for.
const (
	grafanaTimeout = time.Minute
	grafanaHeaders = 30 * time.Second
)

// withHeaderTimeout is Go's default transport, waiting for an answer's
// headers d at most; cloned again once --ca-file is read.
func withHeaderTimeout(d time.Duration) http.RoundTripper {
	return egress.Following(func(t *http.Transport) { t.ResponseHeaderTimeout = d })
}

// Grafana asks a Grafana for its alert rules in the provisioning format
// lapilli reads from files, and returns them and the export they were read
// from. The token is read from a file and never shown, and redirects aren't
// followed, so it goes nowhere else.
func Grafana(ctx context.Context, base, tokenFile, agent string, warn io.Writer) ([]rules.Rule, rules.Doc, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/api/v1/provisioning/alert-rules/export?format=yaml", nil)
	if err != nil {
		return nil, rules.Doc{}, fmt.Errorf("--grafana: %w", err)
	}
	req.Header.Set("User-Agent", agent)
	if tokenFile != "" && strings.HasPrefix(base, "http://") && warn != nil {
		fmt.Fprintln(warn, "lapilli: --grafana is plain http: the token goes unencrypted")
	}
	if egress.Carries(base) && strings.HasPrefix(base, "http://") && warn != nil {
		fmt.Fprintln(warn, "lapilli: --grafana is plain http: --header-file's headers go unencrypted")
	}
	if tokenFile != "" {
		b, err := os.ReadFile(tokenFile)
		if err != nil {
			return nil, rules.Doc{}, fmt.Errorf("--grafana-token-file: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(b)))
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, rules.Doc{}, fmt.Errorf("--grafana: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, ListLimit+1))
	if err != nil {
		return nil, rules.Doc{}, fmt.Errorf("--grafana: %w", err)
	}
	if len(body) > ListLimit {
		return nil, rules.Doc{}, fmt.Errorf("--grafana: the export of its alert rules is over %d MB: not read", ListLimit>>20)
	}
	if resp.StatusCode/100 != 2 {
		return nil, rules.Doc{}, HTTPError{resp.StatusCode, fmt.Sprintf("--grafana: HTTP %d: %s", resp.StatusCode, answered([]byte(prom.Redact(string(body), req)), 200))}
	}
	doc := rules.Doc{Source: base, Data: body}
	// Grafana writes its export holding no YAML alias; one that does is
	// hostile, its aliases expanding a few KB into GBs.
	rs, err := rules.FromDocsContext(rules.NoAliases(ctx), []rules.Doc{doc})
	if err != nil {
		return nil, rules.Doc{}, fmt.Errorf("--grafana: %w", err)
	}
	if len(rs) > MaxRules {
		return nil, rules.Doc{}, fmt.Errorf("--grafana: the export holds more than %d rules (%d): not read", MaxRules, len(rs))
	}
	return rs, doc, nil
}

// GrafanaDataSources asks a Grafana for the scrape interval each of these
// data sources says it has (jsonData.timeInterval; 0 for none), with the
// token that reads its rules: what its Prometheus data source puts
// $__rate_interval in with (docs/design/states.md); and its type, which
// says whether its queries are PromQL, LogQL or neither
// (docs/design/loki.md). One that can't be read isn't among them, and is
// said in missed. It only reads.
func GrafanaDataSources(ctx context.Context, base, tokenFile, agent string, uids []string) (ds rules.DataSources, kinds map[string]string, missed []string, err error) {
	var token string
	if tokenFile != "" {
		b, err := os.ReadFile(tokenFile)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("--grafana-token-file: %w", err)
		}
		token = strings.TrimSpace(string(b))
	}
	ds, kinds = rules.DataSources{}, map[string]string{}
	for _, uid := range uids {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/api/datasources/uid/"+url.PathEscape(uid), nil)
		if err != nil {
			return nil, nil, nil, err
		}
		req.Header.Set("User-Agent", agent)
		req.Header.Set("Accept", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("--grafana: %w", err)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if err != nil {
			return nil, nil, nil, fmt.Errorf("--grafana: %w", err)
		}
		var d struct {
			Type     string `json:"type"`
			JSONData struct {
				TimeInterval string `json:"timeInterval"`
			} `json:"jsonData"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &d) != nil {
			missed = append(missed, fmt.Sprintf("%s (HTTP %d)", verdict.Clean(uid), resp.StatusCode))
			continue
		}
		ds[uid] = grafanaInterval(d.JSONData.TimeInterval)
		// A type is a plugin's id: lower case letters, digits and dashes.
		if t := strings.TrimSpace(d.Type); t != "" && len(t) <= 100 && strings.Trim(t, "abcdefghijklmnopqrstuvwxyz0123456789-_.") == "" {
			kinds[uid] = t
		}
	}
	return ds, kinds, missed, nil
}

// grafanaInterval reads an interval as a Grafana data source writes one
// (30s, 1m, 500ms, or seconds alone); 0 for one it can't read, which
// Grafana takes as none.
func grafanaInterval(s string) time.Duration {
	s = strings.TrimSpace(s)
	if n, err := strconv.ParseFloat(s, 64); err == nil && n > 0 && n < 1e6 {
		return time.Duration(n * float64(time.Second))
	}
	if d, err := time.ParseDuration(s); err == nil && d > 0 && d < 1000*time.Hour {
		return d
	}
	return 0
}

// GrafanaNotifications asks a Grafana for what its notifications are
// written with (docs/design/serveops.md): its notification templates,
// contact points and notification policies, as its provisioning API gives
// them, with the token that reads its rules. Each answer is 8 MB at most;
// redirects aren't followed. It only reads.
func GrafanaNotifications(ctx context.Context, base, tokenFile, agent string) (templates, contactPoints, policies []byte, err error) {
	get, err := grafanaGetter(ctx, base, tokenFile, agent)
	if err != nil {
		return nil, nil, nil, err
	}
	call := func(path string) ([]byte, error) {
		body, _, err := get(path)
		return body, err
	}
	if templates, err = call("/api/v1/provisioning/templates"); err != nil {
		return nil, nil, nil, err
	}
	if contactPoints, err = call("/api/v1/provisioning/contact-points"); err != nil {
		return nil, nil, nil, err
	}
	if policies, err = call("/api/v1/provisioning/policies"); err != nil {
		return nil, nil, nil, err
	}
	return templates, contactPoints, policies, nil
}

// GrafanaMuteTimings asks a Grafana for its mute timings (GET
// /api/v1/provisioning/mute-timings), which the notification policies name
// in their mute and active time intervals, as GrafanaNotifications asks for
// the rest of what routing reads (docs/design/routing.md). A Grafana that
// has no such endpoint (404) has none: the answer is empty, not an error.
func GrafanaMuteTimings(ctx context.Context, base, tokenFile, agent string) ([]byte, error) {
	get, err := grafanaGetter(ctx, base, tokenFile, agent)
	if err != nil {
		return nil, err
	}
	body, code, err := get("/api/v1/provisioning/mute-timings")
	if code == http.StatusNotFound {
		return nil, nil
	}
	return body, err
}

// grafanaGetter reads the token once and gives a read of a Grafana path:
// the body and the HTTP status, with an error for any status but 2xx (the
// status is still given). Each answer is 8 MB at most; no redirect is
// followed.
func grafanaGetter(ctx context.Context, base, tokenFile, agent string) (func(path string) ([]byte, int, error), error) {
	var token string
	if tokenFile != "" {
		b, err := os.ReadFile(tokenFile)
		if err != nil {
			return nil, fmt.Errorf("--grafana-token-file: %w", err)
		}
		token = strings.TrimSpace(string(b))
	}
	return func(path string) ([]byte, int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+path, nil)
		if err != nil {
			return nil, 0, err
		}
		req.Header.Set("User-Agent", agent)
		req.Header.Set("Accept", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, 0, err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20+1))
		if err != nil {
			return nil, resp.StatusCode, err
		}
		if len(body) > 8<<20 {
			return nil, resp.StatusCode, fmt.Errorf("%s: more than 8 MB", path)
		}
		if resp.StatusCode/100 != 2 {
			return nil, resp.StatusCode, fmt.Errorf("%s: HTTP %d: %s", path, resp.StatusCode, answered([]byte(prom.Redact(string(body), req)), 200))
		}
		return body, resp.StatusCode, nil
	}, nil
}

// Split sorts the rules in place (was) and those proposed (is) into the
// rules alike in both, those only in place, and those only proposed: alike
// as a whole (rules.Rule.Whole), their groups' labels and limits too.
func Split(was, is []rules.Rule) (same, before, after []rules.Rule) {
	left := map[string]int{}
	for _, r := range was {
		left[r.Exactly()]++
	}
	for _, r := range is {
		if k := r.Exactly(); left[k] > 0 {
			left[k]--
			same = append(same, r)
		} else {
			after = append(after, r)
		}
	}
	for _, r := range was {
		if k := r.Exactly(); left[k] > 0 {
			left[k]--
			before = append(before, r)
		}
	}
	return same, before, after
}

// Steady are the rules of the last of versions that every one of them has,
// alike (rules.Rule.Exactly, as Split tells them), under a name no other rule
// of that version has. A rule changed, added or removed within the period, or
// removed and put back, is left out, and so is a name shared by several
// rules. Of one version, all its rules are kept as they are. The order is the
// last version's.
func Steady(versions []replay.Version) []rules.Rule {
	switch len(versions) {
	case 0:
		return nil
	case 1:
		return versions[0].Rules
	}
	// What each earlier version has under each name: the one rule's
	// Exactly, or "" and false where the name is shared.
	type seen struct {
		exactly string
		one     bool
	}
	names := make([]map[string]seen, len(versions))
	for i, v := range versions {
		names[i] = map[string]seen{}
		for _, r := range v.Rules {
			if _, ok := names[i][r.Name]; ok {
				names[i][r.Name] = seen{}
				continue
			}
			names[i][r.Name] = seen{r.Exactly(), true}
		}
	}
	var out []rules.Rule
	for _, r := range versions[len(versions)-1].Rules {
		k := r.Exactly()
		if !slices.ContainsFunc(names, func(m map[string]seen) bool {
			s, ok := m[r.Name]
			return !ok || !s.one || s.exactly != k
		}) {
			out = append(out, r)
		}
	}
	return out
}

// TellApart names apart rules that share a name in one set, by their
// groups (a ruler's under their namespaces) or the labels they differ in:
// "HighErrorRate [severity=page]", "ScrapeSlow [payments/shop]". The
// name is worked out over every set the same way, so a rule keeps it from
// one set to the next. Rules alike in both are left to be counted together.
//
// A name made so can be a rule's own: an alert written "Errors [shop/api]"
// beside the Errors in shop/api, told apart. It is named apart again, until
// no two rules in a set share a name but those alike in group and labels;
// the name made first is kept, and the rule whose own name it was named
// apart from it.
func TellApart(sets ...[]rules.Rule) {
	tellMonitorsApart(sets)
	for pass := 0; pass < 8 && tellApart(sets, pass > 0); pass++ {
	}
	for _, rs := range sets {
		rules.NameParts(rs)
	}
}

// tellMonitorsApart names the monitors that share a name in a set by their
// IDs, "name [monitor 123]": Datadog lets two share one, and their history
// is tied by ID, so it follows. The name stays in Alert.
func tellMonitorsApart(sets [][]rules.Rule) {
	shared := map[string]bool{}
	for _, rs := range sets {
		first := map[string]string{}
		for _, r := range rs {
			if r.Monitor == nil {
				continue
			}
			if id, ok := first[r.Name]; ok && id != r.Identity() {
				shared[r.Name] = true
			} else if !ok {
				first[r.Name] = r.Identity()
			}
		}
	}
	for _, rs := range sets {
		for i := range rs {
			r := &rs[i]
			if r.Monitor == nil || !shared[r.Name] {
				continue
			}
			which := r.Address
			if r.Monitor.ID != 0 {
				which = "monitor " + strconv.FormatInt(r.Monitor.ID, 10)
			}
			if which != "" {
				r.Alert, r.Name = r.Name, r.Name+" ["+which+"]"
			}
		}
	}
}

// tellApart names apart once the rules that share a name, and says whether
// it named any. again is a pass after the first: of the rules sharing a
// name, those that have it of their own are named apart, when others were
// given it.
func tellApart(sets [][]rules.Rule, again bool) bool {
	twice := map[string]bool{}
	for _, rs := range sets {
		seen := map[string]bool{}
		for _, r := range rs {
			twice[r.Name] = twice[r.Name] || seen[r.Name]
			seen[r.Name] = true
		}
	}
	byName := map[string][]*rules.Rule{}
	for _, rs := range sets {
		for i := range rs {
			if twice[rs[i].Name] {
				byName[rs[i].Name] = append(byName[rs[i].Name], &rs[i])
			}
		}
	}
	// A ruler's rules are in a group in a namespace: ScrapeSlow
	// [payments/shop]; a cloud's alarms under their source: HighCPU
	// [cloudwatch-prod]. Each is counted by the pair, and written with a /
	// in either escaped, so namespace a/b's group c and namespace a's group
	// b/c are two: a%2Fb/c and a/b%2Fc.
	// A Loki ruler's rule is told apart from a Prometheus or a Mimir rule
	// in a namespace and group of the same name by loki: (ShopErrors
	// [loki:prod/api]): a tenant who may write Loki's rules could
	// otherwise write one that the ledger counts as another ruler's. Only
	// Loki's rules, new in 0.28, are named so; no other name changes.
	loki := func(r *rules.Rule) bool { return r.Logs == rules.LokiRuler && r.Graph == nil }
	group := func(r *rules.Rule) string {
		g := r.Group
		if r.Namespace != "" {
			g = r.Namespace + "\x00" + r.Group
		}
		if loki(r) {
			g = "loki\x00" + g
		}
		return g
	}
	part := func(r *rules.Rule) string {
		p := r.Group
		switch {
		case r.Namespace != "" && r.Cloud != "" && r.Group == "":
			p = nameEscape.Replace(r.Namespace)
		case r.Namespace != "":
			p = nameEscape.Replace(r.Namespace) + "/" + nameEscape.Replace(r.Group)
		}
		if loki(r) {
			p = "loki:" + p
		}
		return p
	}
	changed := false
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		rs := byName[name]
		pick := rs
		if again {
			var own []*rules.Rule
			for _, r := range rs {
				if r.Alert == "" {
					own = append(own, r)
				}
			}
			if len(own) > 0 && len(own) < len(rs) {
				pick = own
			}
		}
		groups, keys := map[string]bool{}, map[string]bool{}
		for _, r := range rs {
			groups[group(r)] = true
			for k := range r.Labels {
				keys[k] = true
			}
		}
		var differ []string
		for k := range keys {
			v0, ok0 := rs[0].Labels[k]
			for _, r := range rs[1:] {
				if v, ok := r.Labels[k]; v != v0 || ok != ok0 {
					differ = append(differ, k)
					break
				}
			}
		}
		slices.Sort(differ)
		for _, r := range pick {
			var parts []string
			if len(groups) > 1 {
				parts = append(parts, part(r))
			}
			for _, k := range differ {
				if v, ok := r.Labels[k]; ok {
					parts = append(parts, k+"="+v)
				}
			}
			if len(parts) > 0 {
				r.Alert = r.AlertName()
				r.Name = name + " [" + strings.Join(parts, ", ") + "]"
				changed = true
			}
		}
	}
	return changed
}

// nameEscape writes a ruler's namespace or group in a rule's name, so
// that no two pairs read alike: a / in either, and what would end or split
// the brackets, escaped as a URL's path escapes them.
var nameEscape = strings.NewReplacer("%", "%25", "/", "%2F", ",", "%2C", "]", "%5D")

// longerFors are the "for"s a noisy rule is replayed with, the shortest
// first.
var longerFors = verdict.ForSteps

// Suggest replays each noisy rule in rep with longer "for"s and keeps the
// shortest that would have caught every incident the rule caught, firing at
// most half as often. A rule whose condition counts events is never given
// one as long as the range it counts them over, or longer: one event alone
// could never fire it then (rules.Rule.OneEventHolds). A name shared by several
// rules has no one "for" to change, and is passed over. A period with no
// record has no noisy rule, and nothing suggested. excuse, when not nil, says which firings that
// caught nothing a quiet window excuses, as the ledger does. Up to parallel
// rules are replayed at once; done says each was, none cut short.
func Suggest(ctx context.Context, h replay.History, rs []rules.Rule, rep *verdict.Report, incs []incident.Incident, o verdict.Options, step time.Duration,
	parallel int, excuse func(firing.Firing) bool) (_ []verdict.Suggestion, done bool) {
	o.SomeRules = true // each is judged alone
	// With rules found noisy by what was done about them, the longer "for"
	// must also keep every useful firing: each is looked for among the
	// longer "for"'s firings, which are judged by stones alone. The useful
	// ones are those of rep, as it judged them: by a Responder, or by a
	// ledger that handed them judged (a caller with none).
	byUseful := o.NoisyBy == verdict.NoisyByUseful
	o.Responder = nil
	// The work: each noisy rule, with the longer "for"s to try.
	type try struct {
		rr   verdict.RuleResult
		rule rules.Rule
		fors []time.Duration
	}
	var tries []try
	for _, rr := range rep.Rules {
		if !rr.Noisy || !rr.Replayed {
			continue
		}
		i, ok := only(rs, rr.Rule)
		if !ok {
			continue
		}
		// A Datadog monitor has no "for" to lengthen.
		if rs[i].Monitor != nil {
			continue
		}
		var fors []time.Duration
		one, counts := rs[i].OneEventHolds()
		for _, d := range longerFors {
			if d > rs[i].For && !(counts && d >= one.Longest) {
				fors = append(fors, d)
			}
		}
		if len(fors) > 0 {
			tries = append(tries, try{rr, rs[i], fors})
		}
	}
	if len(tries) == 0 {
		return nil, true
	}
	wait := replayEach(ctx, `a longer "for" for the noisy rules`, tries, parallel, func(t try) (map[time.Duration][]firing.Firing, error) {
		return replay.WithFor(ctx, h, t.rule, t.fors, o.From, o.To, step)
	})
	var out []verdict.Suggestion
	done = true
	for n, t := range tries {
		a := wait(n)
		if a == nil {
			done = false
			continue
		}
		caught := caughtBy(rep, t.rr.Rule)
		for _, d := range t.fors {
			// Its firings with the longer "for" held that much before.
			for i := range a[d] {
				if a[d][i].Held.IsZero() && d+t.rule.Lag() > 0 {
					a[d][i].Held = a[d][i].Start.Add(-d - t.rule.Lag())
				}
			}
			after, quarters, kept, later := judgeAlternative(rep, t.rr, caught, a[d], incs, o, excuse, byUseful)
			if kept && 2*after.Firings <= t.rr.Firings {
				out = append(out, verdict.Suggestion{Rule: t.rr.Rule, For: t.rule.For, NewFor: d, Before: t.rr, After: after,
					Incidents: len(caught), Later: later, AfterQuarters: quarters})
				break
			}
		}
	}
	return out, done
}

// SuggestKeep replays each rule in rep that mostly fired again soon after
// resolving (more than half its firings Refired, as many firings as make a
// rule noisy, noisy or not) with longer keep_firing_fors (verdict.KeepSteps,
// those longer than its own and than one evaluation) and keeps the shortest
// that would have caught every incident the rule caught, and every firing
// marked useful where rules are found noisy by usefulness, firing at most
// half as often. A name shared by several rules has no one keep to change,
// and a rule whose source can't set one (rules.Rule.KeepSettable) is passed
// over. A period with no record has nothing suggested, as Suggest's has not.
// The arguments, and what done says, are Suggest's.
func SuggestKeep(ctx context.Context, h replay.History, rs []rules.Rule, rep *verdict.Report, incs []incident.Incident, o verdict.Options, step time.Duration,
	parallel int, excuse func(firing.Firing) bool) (_ []verdict.Suggestion, done bool) {
	// With no record, which catches a keep would lose can't be known.
	if rep.NoRecord {
		return nil, true
	}
	o.SomeRules = true
	byUseful := o.NoisyBy == verdict.NoisyByUseful
	o.Responder = nil
	type try struct {
		rr    verdict.RuleResult
		rule  rules.Rule
		keeps []time.Duration
	}
	var tries []try
	for _, rr := range rep.Rules {
		if !rr.Replayed || rr.Firings < rep.NoisyAt.Firings || 2*rr.Refired <= rr.Firings {
			continue
		}
		i, ok := only(rs, rr.Rule)
		if !ok || !rs[i].KeepSettable() {
			continue
		}
		// A keep shorter than the evaluations keeps nothing.
		every := replay.Every(rs[i], step)
		var keeps []time.Duration
		for _, k := range verdict.KeepSteps {
			if k > rs[i].KeepFiringFor && k >= every {
				keeps = append(keeps, k)
			}
		}
		if len(keeps) > 0 {
			tries = append(tries, try{rr, rs[i], keeps})
		}
	}
	if len(tries) == 0 {
		return nil, true
	}
	wait := replayEach(ctx, "a keep_firing_for for the rules that fired again", tries, parallel, func(t try) (map[time.Duration][]firing.Firing, error) {
		return replay.WithKeepFiringFor(ctx, h, t.rule, t.keeps, o.From, o.To, step)
	})
	var out []verdict.Suggestion
	done = true
	for n, t := range tries {
		a := wait(n)
		if a == nil {
			done = false
			continue
		}
		caught := caughtBy(rep, t.rr.Rule)
		for _, k := range t.keeps {
			after, quarters, kept, later := judgeAlternative(rep, t.rr, caught, a[k], incs, o, excuse, byUseful)
			if kept && 2*after.Firings <= t.rr.Firings {
				out = append(out, verdict.Suggestion{Rule: t.rr.Rule, For: t.rule.For, NewFor: t.rule.For,
					KeepFiringFor: t.rule.KeepFiringFor, NewKeepFiringFor: k, Before: t.rr, After: after, Incidents: len(caught), Later: later,
					AfterQuarters: quarters})
				break
			}
		}
	}
	return out, done
}

// only is where in rs the one rule of that name is, and false when there are
// none or several: a name shared has no one setting to change.
func only(rs []rules.Rule, name string) (int, bool) {
	i := slices.IndexFunc(rs, func(r rules.Rule) bool { return r.Name == name })
	if i < 0 || slices.ContainsFunc(rs[i+1:], func(r rules.Rule) bool { return r.Name == name }) {
		return 0, false
	}
	return i, true
}

// caughtBy is when the rule caught each incident it caught.
func caughtBy(r *verdict.Report, rule string) map[string]time.Duration {
	at := map[string]time.Duration{}
	for _, in := range r.Incidents {
		for _, c := range in.CaughtBy {
			if c.Rule == rule {
				at[in.ID] = c.Delay
			}
		}
	}
	return at
}

// judgeAlternative judges a rule's firings with another setting as the rule
// was judged: its result, the same firings by the quarter of an hour, whether it still catches every incident it caught
// (and, byUseful, every firing marked useful), and how much later it catches
// the latest of them. caught is when it caught each in rep.
func judgeAlternative(rep *verdict.Report, rr verdict.RuleResult, caught map[string]time.Duration, fs []firing.Firing, incs []incident.Incident,
	o verdict.Options, excuse func(firing.Firing) bool, byUseful bool) (after verdict.RuleResult, quarters []verdict.QuarterAfter, kept bool, later time.Duration) {
	alt := verdict.Judge(nil, fs, incs, o)
	after = verdict.RuleResult{Rule: rr.Rule}
	if j := slices.IndexFunc(alt.Rules, func(r verdict.RuleResult) bool { return r.Rule == rr.Rule }); j >= 0 {
		after = alt.Rules[j]
	}
	// Those excused are asked of once, for the count and for the quarters.
	excused := map[int]bool{}
	for i, j := range alt.Firings {
		if excuse != nil && j.Rule == rr.Rule && !j.White && excuse(j.Firing) {
			excused[i] = true
			after.Firings--
			after.Black--
			after.Excused++
		}
	}
	quarters = quartersOf(alt.Firings, rr.Rule, excused)
	still := caughtBy(alt, rr.Rule)
	kept = true
	for id, was := range caught {
		now, ok := still[id]
		kept = kept && ok
		later = max(later, now-was)
	}
	if byUseful {
		for _, j := range rep.Firings {
			if j.Rule == rr.Rule && j.Response != nil && j.Response.Useful != nil && *j.Response.Useful {
				kept = kept && keeps(j, alt.Firings, o.To)
			}
		}
	}
	return after, quarters, kept, later
}

// quartersOf are the rule's firings of js, but those excused, by the quarter
// of an hour they started in, the earliest first; empty, not nil, with none.
func quartersOf(js []verdict.Judged, rule string, excused map[int]bool) []verdict.QuarterAfter {
	const q = 15 * 60
	by := map[int64]verdict.QuarterAfter{}
	for i, j := range js {
		if j.Rule != rule || excused[i] {
			continue
		}
		at := j.Start.Unix() / q * q
		c := by[at]
		c.At = at
		switch {
		case j.White:
			c.Caught++
		case j.NoRecord:
			c.Unjudged++
		default:
			c.Nothing++
		}
		by[at] = c
	}
	out := make([]verdict.QuarterAfter, 0, len(by))
	for _, at := range slices.Sorted(maps.Keys(by)) {
		out = append(out, by[at])
	}
	return out
}

// replayEach runs run for each of tries, as many at once as parallel, and
// gives a function that waits for the nth and returns what it found, nil
// when it failed or the time ran out first. Each is a replay of the whole
// period again. What each would do is judged by the caller, one at a time,
// in the order of the rules, as soon as it and those before it are in, and
// let go: excuse may keep a map of its own, as the ledger's does, that it
// writes, and only so many replays are held at once.
func replayEach[T any](ctx context.Context, label string, tries []T, parallel int,
	run func(T) (map[time.Duration][]firing.Firing, error)) func(n int) map[time.Duration][]firing.Firing {
	st := replay.Begin(ctx, label, "rules", len(tries), false)
	alts := make([]map[time.Duration][]firing.Firing, len(tries))
	ready := make([]chan struct{}, len(tries))
	for n := range ready {
		ready[n] = make(chan struct{})
	}
	work := make(chan int)
	var wg sync.WaitGroup
	for range max(1, parallel) {
		wg.Go(func() {
			for n := range work {
				if a, err := run(tries[n]); err == nil {
					alts[n] = a
				}
				st.Did(1)
				close(ready[n])
			}
		})
	}
	// Those not sent, the time run out, are ready with nothing.
	go func() {
		n := 0
		for ; n < len(tries) && ctx.Err() == nil; n++ {
			select {
			case work <- n:
			case <-ctx.Done():
			}
			if ctx.Err() != nil {
				break
			}
		}
		close(work)
		wg.Wait()
		for ; n < len(tries); n++ {
			select {
			case <-ready[n]:
			default:
				close(ready[n])
			}
		}
	}()
	return func(n int) map[time.Duration][]firing.Firing {
		<-ready[n]
		a := alts[n]
		alts[n] = nil
		return a
	}
}
