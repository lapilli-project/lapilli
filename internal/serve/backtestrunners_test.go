package serve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/signin/idptest"
)

// Made up: a Buildkite organization and pipeline, a CircleCI organization
// and project, and others'.
const (
	bkOrg        = "11111111-aaaa-4bbb-8ccc-000000000001"
	bkPipeline   = "11111111-aaaa-4bbb-8ccc-000000000002"
	bkOtherOrg   = "11111111-aaaa-4bbb-8ccc-000000000009"
	cciOrg       = "22222222-aaaa-4bbb-8ccc-000000000003"
	cciProject   = "22222222-aaaa-4bbb-8ccc-000000000004"
	cciOtherOrg  = "22222222-aaaa-4bbb-8ccc-000000000009"
	cciIssuerURL = "https://oidc.circleci.com/org/" + cciOrg
)

// hosted sends a request for a runner's host to its stand-in, and any
// other where it says.
type hosted map[string]*idptest.CI

func (h hosted) RoundTrip(r *http.Request) (*http.Response, error) {
	if c, ok := h[r.URL.Host]; ok {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host = "http", c.Listener.Addr().String()
	}
	return http.DefaultTransport.RoundTrip(r)
}

// runnerServer is btServer's serve with a Buildkite pipeline and a
// CircleCI project trusted beside the others, each by its issuer as the
// runner's is written, served by a stand-in.
func runnerServer(t *testing.T) (b *btSet, bk, cci *idptest.CI) {
	t.Helper()
	clock := func() time.Time { return now }
	bk = idptest.NewCI(t, "", clock)
	bk.Issuer = buildkiteIssuer
	cci = idptest.NewCI(t, "/org/"+cciOrg, clock)
	cci.Issuer = cciIssuerURL
	extra := fmt.Sprintf(`  - name: monitoring-buildkite
    issuer: %s
    audience: %s
    claims:
      organization_id: %s
      pipeline_id: %s
      build_source: webhook
  - name: monitoring-circleci
    issuer: %s
    audience: %s
    claims:
      oidc.circleci.com/org-id: %s
      oidc.circleci.com/project-id: %s
`, buildkiteIssuer, btAudience, bkOrg, bkPipeline, cciIssuerURL, btAudience, cciOrg, cciProject)
	b = btServer(t, nil, extra, func(c *Config) {
		c.BacktestTransport = hosted{"agent.buildkite.com": bk, "oidc.circleci.com": cci}
	})
	return b, bk, cci
}

func runnerToken(c *idptest.CI, claims, change map[string]any) string {
	for k, v := range change {
		claims[k] = v
	}
	return c.Token(btAudience, claims)
}

// A Buildkite job's token and a CircleCI job's, as each writes it, get a
// backtest. The repository kept is Buildkite's pipeline's slug and
// CircleCI's project's id; the pull request is the job's word, and one
// job's backtest takes no other's place.
func TestBacktestRunnerTokens(t *testing.T) {
	parallel(t)
	b, bk, cci := runnerServer(t)
	for trust, c := range map[string]struct {
		token      string
		repository string
	}{
		"monitoring-buildkite": {runnerToken(bk, idptest.Buildkite(bkOrg, bkPipeline), nil), "monitoring"},
		"monitoring-circleci":  {runnerToken(cci, idptest.CircleCI(cciOrg, cciProject), nil), cciProject},
	} {
		md, rep := b.done(t, c.token, btBody(ruleFile, changedRules, map[string]any{"days": 3, "pull_request": 7}))
		if !strings.Contains(md, "judged by lapilli serve's record") || rep["judged_by"] != "lapilli serve" {
			t.Errorf("%s: %s", trust, md)
		}
		bs, _ := b.s.l.Backtests(context.Background(), 10)
		n := 0
		for _, x := range bs {
			if x.Trust != trust {
				continue
			}
			n++
			if x.Repository != c.repository || x.PullRequest != 7 {
				t.Errorf("%s: kept %+v", trust, x)
			}
		}
		if n != 1 {
			t.Errorf("%s: %d kept", trust, n)
		}
	}
}

// What a runner's token must be to be taken, each refused with the same
// 401, its body unread: the pinned organization and pipeline or project,
// a build a person asked for, no SSH rerun, serve's audience alone, the
// entry's issuer.
func TestBacktestRunnerTokensRefused(t *testing.T) {
	parallel(t)
	b, bk, cci := runnerServer(t)
	elsewhere := idptest.NewCI(t, "/org/"+cciOtherOrg, func() time.Time { return now })
	elsewhere.Issuer = "https://oidc.circleci.com/org/" + cciOtherOrg
	bkt := func(change map[string]any) string {
		return runnerToken(bk, idptest.Buildkite(bkOrg, bkPipeline), change)
	}
	cct := func(change map[string]any) string {
		return runnerToken(cci, idptest.CircleCI(cciOrg, cciProject), change)
	}
	unsaid := idptest.CircleCI(cciOrg, cciProject)
	delete(unsaid, "oidc.circleci.com/ssh-rerun")
	for name, token := range map[string]string{
		"no ssh-rerun claim": runnerToken(cci, unsaid, nil),
		// The issuer is every organization's, and another's pipeline may
		// have the same slug.
		"another organization's pipeline, the same slug": bkt(map[string]any{"organization_id": bkOtherOrg, "pipeline_id": bkOtherOrg}),
		"another organization":                           bkt(map[string]any{"organization_id": bkOtherOrg}),
		"another pipeline":                               bkt(map[string]any{"pipeline_id": bkOtherOrg}),
		"a scheduled build":                              bkt(map[string]any{"build_source": "schedule"}),
		"a triggered build":                              bkt(map[string]any{"build_source": "trigger_job"}),
		"no build_source":                                bkt(map[string]any{"build_source": nil}),
		"Buildkite's default audience":                   bkt(map[string]any{"aud": "https://buildkite.com/example"}),
		"an SSH rerun":                                   cct(map[string]any{"oidc.circleci.com/ssh-rerun": true}),
		"an SSH rerun said as a string":                  cct(map[string]any{"oidc.circleci.com/ssh-rerun": "true"}),
		"ssh-rerun a list":                               cct(map[string]any{"oidc.circleci.com/ssh-rerun": []any{}}),
		"another project":                                cct(map[string]any{"oidc.circleci.com/project-id": cciOtherOrg}),
		"another organization's id":                      cct(map[string]any{"oidc.circleci.com/org-id": cciOtherOrg}),
		"no project":                                     cct(map[string]any{"oidc.circleci.com/project-id": nil}),
		"CircleCI's default audience":                    cct(map[string]any{"aud": cciOrg}),
		"the default beside serve's":                     cct(map[string]any{"aud": []string{cciOrg, btAudience}}),
		"another organization's issuer":                  runnerToken(elsewhere, idptest.CircleCI(cciOrg, cciProject), nil),
		"another organization's key":                     runnerToken(elsewhere, idptest.CircleCI(cciOrg, cciProject), map[string]any{"iss": cciIssuerURL}),
		"Buildkite's claims from CircleCI's issuer":      runnerToken(cci, idptest.Buildkite(bkOrg, bkPipeline), nil),
	} {
		code, _, read := btPostCounting(t, b, token, btBody(ruleFile, changedRules, nil))
		if code != http.StatusUnauthorized || read != 0 {
			t.Errorf("%s: %d, %d bytes read", name, code, read)
		}
	}
}

// An SSH rerun's refusal is said as one in the log.
func TestBacktestRunnerSSHRerunSaid(t *testing.T) {
	parallel(t)
	b, _, cci := runnerServer(t)
	token := runnerToken(cci, idptest.CircleCI(cciOrg, cciProject), map[string]any{"oidc.circleci.com/ssh-rerun": true})
	btPostCounting(t, b, token, btBody(ruleFile, changedRules, nil))
	if !strings.Contains(b.log.String(), "rerun with SSH") {
		t.Error(b.log.String())
	}
}

// ssh-rerun is taken only as false or absent.
func TestSSHRerun(t *testing.T) {
	parallel(t)
	for value, want := range map[string]bool{"": true, "false": false, " false ": false, "true": true, `"false"`: true, "null": true, "0": true} {
		claims := map[string]json.RawMessage{}
		if value != "" {
			claims["oidc.circleci.com/ssh-rerun"] = json.RawMessage(value)
		}
		if got := sshRerun(claims); got != want {
			t.Errorf("%q: %v", value, got)
		}
	}
}

// What the trust file takes of a runner's entry, and what it refuses.
func TestReadTrustRunners(t *testing.T) {
	parallel(t)
	dir := t.TempDir()
	f := filepath.Join(dir, "trust.yaml")
	entry := func(issuer, ci, audience, claims string) string {
		s := "trust:\n  - name: runner\n    issuer: " + issuer + "\n    audience: " + audience + "\n"
		if ci != "" {
			s += "    ci: " + ci + "\n"
		}
		return s + "    claims:\n" + claims
	}
	org, pipeline := "      organization_id: "+bkOrg+"\n", "      pipeline_id: "+bkPipeline+"\n"
	source := "      build_source: webhook\n"
	bk := func(claims string) string { return entry(buildkiteIssuer, "", btAudience, claims) }
	cOrg, project := "      oidc.circleci.com/org-id: "+cciOrg+"\n", "      oidc.circleci.com/project-id: "+cciProject+"\n"
	cci := func(claims string) string { return entry(cciIssuerURL, "", btAudience, claims) }
	for name, c := range map[string]struct{ file, says string }{
		"Buildkite, no organization":         {bk(pipeline + source), "pin organization_id"},
		"Buildkite, no pipeline":             {bk(org + source), "pin pipeline_id"},
		"Buildkite, no build_source":         {bk(org + pipeline), "pin build_source"},
		"Buildkite, schedule":                {bk(org + pipeline + "      build_source: schedule\n"), "webhook, ui or api"},
		"Buildkite, trigger_job":             {bk(org + pipeline + "      build_source: trigger_job\n"), "any pipeline of the organization"},
		"Buildkite, a list of sources":       {bk(org + pipeline + "      build_source: [webhook, ui]\n"), "is a list"},
		"Buildkite's default audience":       {entry(buildkiteIssuer, "", "https://buildkite.com/example", org+pipeline+source), "Buildkite's default"},
		"CircleCI, no organization":          {cci(project), "pin oidc.circleci.com/org-id"},
		"CircleCI, no project":               {cci(cOrg), "pin oidc.circleci.com/project-id"},
		"Buildkite, another issuer":          {entry("https://ci.example.com", "buildkite", btAudience, org+pipeline+source), "takes Buildkite's"},
		"Buildkite, its issuer with a slash": {entry(buildkiteIssuer+"/", "buildkite", btAudience, org+pipeline+source), "takes Buildkite's"},
		"CircleCI, another issuer":           {entry("https://ci.example.com", "circleci", btAudience, cOrg+project), "takes CircleCI's"},
		"CircleCI, a slug issuer":            {entry("https://oidc.circleci.com/org/example", "circleci", btAudience, cOrg+project), "takes CircleCI's"},
		"CircleCI's default audience":        {entry(cciIssuerURL, "", cciOrg, cOrg+project), "CircleCI's default"},
		"CircleCI, another UUID as audience": {entry(cciIssuerURL, "", cciOtherOrg, cOrg+project), "CircleCI's default"},
	} {
		os.WriteFile(f, []byte(c.file), 0o600)
		_, err := ReadTrust(f, nil, true)
		var tr *TrustRefused
		if !errors.As(err, &tr) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want it to say %q", name, err, c.says)
			continue
		}
		// In Lapilli's words, nothing of an id the file holds.
		if said := tr.Said(); strings.Contains(said, "aaaa") || strings.Contains(said, "example") && !strings.Contains(said, "example.com") {
			t.Errorf("%s: %q says what the file holds", name, said)
		}
	}
	for name, c := range map[string]struct{ file, ci string }{
		"Buildkite by its issuer": {bk(org + pipeline + source), "buildkite"},
		"Buildkite, ui":           {bk(org + pipeline + "      build_source: ui\n"), "buildkite"},
		"CircleCI by its issuer":  {cci(cOrg + project), "circleci"},
		"CircleCI, two projects":  {cci(cOrg + "      oidc.circleci.com/project-id: [" + cciProject + ", " + cciOtherOrg + "]\n"), "circleci"},
		// A UUID is CircleCI's default alone: another entry's audience may
		// be one, as before.
		"a UUID as GitHub's audience": {entry("https://token.actions.githubusercontent.com", "", cciOrg, "      repository_id: \"1\"\n      event_name: push\n"), "github"},
	} {
		os.WriteFile(f, []byte(c.file), 0o600)
		trust, err := ReadTrust(f, nil, true)
		if err != nil || len(trust) != 1 || trust[0].CI != c.ci {
			t.Errorf("%s: %v %+v", name, err, trust)
		}
	}
}

// An entry written for another issuer's path, before Buildkite and CircleCI
// were known (sub and the event pinned, no ci:), is read as theirs now.
// Without what theirs pins, or with their default audience, serve doesn't
// start. With it, the entry is read; a pin of the event left in it takes no
// token, since neither CI's holds one, and without that pin a token is
// taken. CHANGELOG.md says each of these under Changed.
func TestBacktestRunnerGenericEntries(t *testing.T) {
	parallel(t)
	entry := func(issuer, audience string, claims ...string) string {
		return "  - name: generic\n    issuer: " + issuer + "\n    audience: " + audience +
			"\n    claims:\n      " + strings.Join(claims, "\n      ") + "\n"
	}
	bkSub, _ := idptest.Buildkite(bkOrg, bkPipeline)["sub"].(string)
	cciSub, _ := idptest.CircleCI(cciOrg, cciProject)["sub"].(string)
	bk := []string{`sub: "` + bkSub + `"`, "event_name: push"}
	cci := []string{`sub: "` + cciSub + `"`, "pipeline_source: push"}
	bkPins := []string{"organization_id: " + bkOrg, "pipeline_id: " + bkPipeline, "build_source: webhook"}
	cciPins := []string{"oidc.circleci.com/org-id: " + cciOrg, "oidc.circleci.com/project-id: " + cciProject}

	f := filepath.Join(t.TempDir(), "trust.yaml")
	for name, c := range map[string]struct{ entry, says string }{
		"Buildkite, sub and the event": {entry(buildkiteIssuer, btAudience, bk...), "pin pipeline_id"},
		"Buildkite, no organization":   {entry(buildkiteIssuer, btAudience, append(bk, bkPins[1], bkPins[2])...), "pin organization_id"},
		"Buildkite, no build_source":   {entry(buildkiteIssuer, btAudience, append(bk, bkPins[0], bkPins[1])...), "pin build_source"},
		"Buildkite, its default audience": {entry(buildkiteIssuer, "https://buildkite.com/example", append(bk, bkPins...)...),
			"Buildkite's default"},
		"CircleCI, sub and the event":    {entry(cciIssuerURL, btAudience, cci...), "pin oidc.circleci.com/project-id"},
		"CircleCI, its default audience": {entry(cciIssuerURL, cciOrg, append(cci, cciPins...)...), "CircleCI's default"},
	} {
		os.WriteFile(f, []byte("trust:\n"+c.entry), 0o600)
		if _, err := ReadTrust(f, nil, true); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want it to say %q", name, err, c.says)
		}
	}

	clock := func() time.Time { return now }
	for name, c := range map[string]struct {
		issuer, path string
		claims       []string
		token        map[string]any
		taken        bool
	}{
		"Buildkite, the event still pinned": {buildkiteIssuer, "", append(bk, bkPins...), idptest.Buildkite(bkOrg, bkPipeline), false},
		"Buildkite, sub kept":               {buildkiteIssuer, "", append(bk[:1:1], bkPins...), idptest.Buildkite(bkOrg, bkPipeline), true},
		"CircleCI, the event still pinned":  {cciIssuerURL, "/org/" + cciOrg, append(cci, cciPins...), idptest.CircleCI(cciOrg, cciProject), false},
		"CircleCI, sub kept":                {cciIssuerURL, "/org/" + cciOrg, append(cci[:1:1], cciPins...), idptest.CircleCI(cciOrg, cciProject), true},
	} {
		ci := idptest.NewCI(t, c.path, clock)
		ci.Issuer = c.issuer
		u, err := url.Parse(c.issuer)
		if err != nil {
			t.Fatal(err)
		}
		b := btServer(t, nil, entry(c.issuer, btAudience, c.claims...), func(cfg *Config) {
			cfg.BacktestTransport = hosted{u.Host: ci}
		})
		token := runnerToken(ci, c.token, nil)
		if !c.taken {
			if code, _, read := btPostCounting(t, b, token, btBody(ruleFile, changedRules, nil)); code != http.StatusUnauthorized || read != 0 {
				t.Errorf("%s: %d, %d bytes read", name, code, read)
			}
			continue
		}
		if md, _ := b.done(t, token, btBody(ruleFile, changedRules, map[string]any{"days": 3})); !strings.Contains(md, "judged by lapilli serve's record") {
			t.Errorf("%s: %s", name, md)
		}
	}
}
