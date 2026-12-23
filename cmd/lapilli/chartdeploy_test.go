package main

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// deployOn turns on every pod the chart makes in serve mode.
const deployOn = `
mode: serve
prometheus: {url: "http://prometheus:9090"}
rules: {configMaps: [rules]}
serve:
  userHeader: X-Forwarded-Email
  networkPolicy: {othersKeptOut: true}
  roles: {admins: ["ana@example.com"]}
  incidentsAPI: {tokenSecret: {name: inc}}
  jobsAPI:
    copy:
      enabled: true
      image: example.com/tools:1
      jobs: [{name: pd, recipe: pagerduty, tokenFiles: {PAGERDUTY_TOKEN_FILE: {name: pd}}}]
  changes:
    enabled: true
    recipeTokenSecret: {name: changes}
    pullRequests:
      enabled: true
      host: github
      image: example.com/tools:1
      tokenSecret: {name: gh}
      env: {CLONE: "https://git.example.com/shop/rules.git", RULES_PATHS: alerts}
  trackers:
    tokenSecret: {name: tasks}
    tracker: github
    trackerTokenSecret: {name: tracker}
    image: "example.com/tools@sha256:0000000000000000000000000000000000000000000000000000000000000000"
    env: {GITHUB_REPOSITORY: shop/rules}
  rulesHistory:
    repository: https://git.example.com/shop/rules.git
    paths: alerts/
  backtest:
    enabled: true
    trust: {configMap: {name: trust}}
    tokens: [{secretName: watch, key: token}]
    watch:
      enabled: true
      image: example.com/tools:1
      login: "bot[bot]"
      repositories: [{repository: shop/rules, id: 1, rules: [alerts]}]
      serveTokenSecret: {name: watch}
      tokenSecret: {name: gh}
    hooks:
      enabled: true
      webhookSecret: {name: hook}
      from: [{ipBlock: {cidr: 10.0.0.0/8}}]
`

// deployFollow follows the history's branch: its sidecars too.
const deployFollow = `
mode: serve
prometheus: {url: "http://prometheus:9090"}
serve:
  rulesHistory: {repository: "https://git.example.com/shop/rules.git", paths: alerts/}
`

const deployCron = `
prometheus: {url: "http://prometheus:9090"}
rules: {configMaps: [rules]}
impact: up
`

func valuesFile(t *testing.T, body string) []string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "values.yaml")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return []string{"-f", p}
}

type chartPod struct {
	name string
	spec map[string]any
}

// chartPods are the pod specs a rendering holds.
func chartPods(t *testing.T, out string) []chartPod {
	t.Helper()
	at := func(m map[string]any, keys ...string) map[string]any {
		for _, k := range keys {
			m, _ = m[k].(map[string]any)
		}
		return m
	}
	var pods []chartPod
	for kind, docs := range chartDocs(t, out) {
		for _, d := range docs {
			var spec map[string]any
			switch kind {
			case "Deployment":
				spec = at(d, "spec", "template", "spec")
			case "CronJob":
				spec = at(d, "spec", "jobTemplate", "spec", "template", "spec")
			case "Job", "Pod", "StatefulSet", "DaemonSet":
				t.Fatalf("a %s: teach this test where its pod spec is", kind)
			default:
				continue
			}
			if spec == nil {
				t.Fatalf("%s with no pod spec: %v", kind, d)
			}
			pods = append(pods, chartPod{at(d, "metadata")["name"].(string), spec})
		}
	}
	return pods
}

// containers are a pod's, its init containers too, with each one's env; a
// name twice in one env list fails.
func (p chartPod) containers(t *testing.T) map[string]map[string]string {
	t.Helper()
	all := map[string]map[string]string{}
	for _, k := range []string{"initContainers", "containers"} {
		list, _ := p.spec[k].([]any)
		for _, c := range list {
			c := c.(map[string]any)
			env := map[string]string{}
			vars, _ := c["env"].([]any)
			for _, v := range vars {
				v := v.(map[string]any)
				n := v["name"].(string)
				if _, twice := env[n]; twice {
					t.Errorf("%s/%s: %s twice", p.name, c["name"], n)
				}
				env[n], _ = v["value"].(string)
			}
			all[c["name"].(string)] = env
		}
	}
	return all
}

const deployExtras = `
imagePullSecrets: [{name: registry}]
priorityClassName: shop-high
topologySpreadConstraints:
  - {maxSkew: 1, topologyKey: kubernetes.io/hostname, whenUnsatisfiable: ScheduleAnyway}
podSecurityContext: {runAsUser: null, runAsGroup: null, fsGroup: null}
`

// Every pod the chart makes has the pull secrets, the priority class and the
// pods' securityContext; the spread constraints are serve's alone.
func TestChartDeployEveryPod(t *testing.T) {
	parallel(t)
	n := 0
	for values, want := range map[string]int{deployOn: 6, deployCron: 1} {
		out, err := helmTemplate(t, append(valuesFile(t, values), valuesFile(t, deployExtras)...)...)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		pods := chartPods(t, out)
		if len(pods) != want {
			t.Errorf("%d pods, want %d", len(pods), want)
		}
		for _, p := range pods {
			n++
			secrets, _ := yaml.Marshal(p.spec["imagePullSecrets"])
			if strings.TrimSpace(string(secrets)) != "- name: registry" {
				t.Errorf("%s: imagePullSecrets %s", p.name, secrets)
			}
			if p.spec["priorityClassName"] != "shop-high" {
				t.Errorf("%s: priorityClassName %v", p.name, p.spec["priorityClassName"])
			}
			sc, _ := p.spec["securityContext"].(map[string]any)
			if got := slices.Sorted(maps.Keys(sc)); !slices.Equal(got, []string{"runAsNonRoot", "seccompProfile"}) {
				t.Errorf("%s: securityContext %v", p.name, sc)
			}
			if _, ok := p.spec["topologySpreadConstraints"]; ok != (p.name == "ops-lapilli" && values == deployOn) {
				t.Errorf("%s: topologySpreadConstraints %v", p.name, ok)
			}
		}
	}
	if n != 7 {
		t.Errorf("%d pods in all", n)
	}
}

// proxy's variables reach every container that uses the network, in both
// cases, NO_PROXY with the names the chart's jobs reach lapilli by; a job's
// own env wins.
func TestChartDeployProxy(t *testing.T) {
	parallel(t)
	const proxy = `
proxy: {http: "http://proxy.example.com:3128", https: "http://proxy.example.com:3129", no: ".svc,.cluster.local"}
`
	// The clouds' metadata servers, as Go takes them (an IPv6 one without
	// brackets).
	const node = "169.254.169.254,169.254.170.2,169.254.170.23,fd00:ec2::23,metadata.google.internal"
	const no = ".svc,.cluster.local," + node + ",ops-lapilli,ops-lapilli-backtest.default.svc,ops-lapilli-backtest-wakes.default.svc"
	seen := map[string]bool{}
	for values, wantNo := range map[string]string{
		deployOn:     no,
		deployFollow: ".svc,.cluster.local," + node + ",ops-lapilli",
		deployCron:   ".svc,.cluster.local," + node,
	} {
		out, err := helmTemplate(t, append(valuesFile(t, values), valuesFile(t, proxy)...)...)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		for _, p := range chartPods(t, out) {
			for name, env := range p.containers(t) {
				seen[name] = true
				for k, want := range map[string]string{
					"HTTP_PROXY": "http://proxy.example.com:3128", "HTTPS_PROXY": "http://proxy.example.com:3129", "NO_PROXY": wantNo,
				} {
					if env[k] != want || env[strings.ToLower(k)] != want {
						t.Errorf("%s/%s: %s %q and %q, want %q", p.name, name, k, env[k], env[strings.ToLower(k)], want)
					}
				}
			}
		}
	}
	want := []string{"copy", "hooks", "lapilli", "pull-requests", "rules-history", "rules-history-clone", "rules-history-fetch", "rules-history-follow", "trackers", "watch"}
	if got := slices.Sorted(maps.Keys(seen)); !slices.Equal(got, want) {
		t.Errorf("containers %v, want %v", got, want)
	}

	// Each job's own env: one case of a name keeps the chart's two out.
	own := strings.NewReplacer(
		"env: {CLONE:", "env: {NO_PROXY: pr.example.com, CLONE:",
		"env: {GITHUB_REPOSITORY:", "env: {https_proxy: \"http://trackers.example.com\", GITHUB_REPOSITORY:",
		"name: pd, recipe", "name: pd, env: {http_proxy: \"http://copy.example.com\"}, recipe",
		"login: \"bot[bot]\"", "login: \"bot[bot]\"\n      env: {HTTPS_PROXY: \"http://watch.example.com\"}",
	).Replace(deployOn)
	out, err := helmTemplate(t, append(valuesFile(t, own), valuesFile(t, proxy)...)...)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	got := map[string]map[string]string{}
	for _, p := range chartPods(t, out) {
		maps.Copy(got, p.containers(t))
	}
	for c, w := range map[string][2]map[string]string{
		"pull-requests": {{"NO_PROXY": "pr.example.com"}, {"no_proxy": ""}},
		"trackers":      {{"https_proxy": "http://trackers.example.com"}, {"HTTPS_PROXY": ""}},
		"copy":          {{"http_proxy": "http://copy.example.com"}, {"HTTP_PROXY": ""}},
		"watch":         {{"HTTPS_PROXY": "http://watch.example.com"}, {"https_proxy": ""}},
	} {
		for k, v := range w[0] {
			if got[c][k] != v {
				t.Errorf("%s: %s %q", c, k, got[c][k])
			}
		}
		for k := range w[1] {
			if _, ok := got[c][k]; ok {
				t.Errorf("%s: %s set beside the job's own", c, k)
			}
		}
	}

	// no, quoted or not (YAML reads an unquoted no as false), and "*" alone.
	for given, want := range map[string]string{
		`proxy: {https: "http://p.example.com", "no": a.example.com}`: "a.example.com," + node + ",ops-lapilli",
		`proxy: {https: "http://p.example.com", no: a.example.com}`:   "a.example.com," + node + ",ops-lapilli",
		`proxy: {https: "http://p.example.com"}`:                      node + ",ops-lapilli",
		`proxy: {https: "http://p.example.com", no: "*"}`:             "*",
	} {
		out, err := helmTemplate(t, append(valuesFile(t, deployFollow), valuesFile(t, given)...)...)
		if err != nil {
			t.Fatalf("%s: %v\n%s", given, err, out)
		}
		env := chartPods(t, out)[0].containers(t)["lapilli"]
		if env["NO_PROXY"] != want || env["no_proxy"] != want {
			t.Errorf("%s: NO_PROXY %q", given, env["NO_PROXY"])
		}
		if _, ok := env["HTTP_PROXY"]; ok {
			t.Errorf("%s: HTTP_PROXY with no proxy.http", given)
		}
	}
}

// extraEnv goes to lapilli's own containers alone, a Secret's proxy too.
func TestChartDeployExtraEnv(t *testing.T) {
	parallel(t)
	const extra = `
proxy: {"no": .svc}
extraEnv:
  - {name: TEAM, value: shop}
  - {name: HTTPS_PROXY, valueFrom: {secretKeyRef: {name: proxy, key: url}}}
`
	for _, values := range []string{deployOn, deployCron} {
		out, err := helmTemplate(t, append(valuesFile(t, values), valuesFile(t, extra)...)...)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		for _, p := range chartPods(t, out) {
			for name, env := range p.containers(t) {
				if _, ok := env["TEAM"]; ok != (name == "lapilli") {
					t.Errorf("%s/%s: TEAM %v", p.name, name, ok)
				}
			}
		}
		if !regexp.MustCompile(`- name: HTTPS_PROXY\n +valueFrom:\n +secretKeyRef:\n +key: url\n +name: proxy\n`).MatchString(out) {
			t.Errorf("valueFrom: %s", out)
		}
	}
}

// Wrong shapes are refused with a sentence, and a proxy's password is not
// repeated.
func TestChartDeployRefused(t *testing.T) {
	parallel(t)
	for given, says := range map[string]string{
		`imagePullSecrets: registry`:                                                        "imagePullSecrets is a list",
		`imagePullSecrets: [registry]`:                                                      "each entry is {name: SECRET}",
		`imagePullSecrets: [{secretName: registry}]`:                                        "each entry is {name: SECRET}",
		`proxy: "http://p.example.com"`:                                                     "proxy is {http, https, no}",
		`proxy: {htp: "http://p.example.com"}`:                                              "proxy has http, https and no",
		`proxy: {"no": [a.example.com]}`:                                                    "proxy.no is a string",
		`proxy: {http: "http://ana:hunter2@p.example.com"}`:                                 "give HTTP_PROXY in extraEnv from a Secret",
		`proxy: {https: "ana:hunter2@p.example.com:3128"}`:                                  "give HTTPS_PROXY in extraEnv from a Secret",
		`proxy: {no: a.example.com, "no": b.example.com}`:                                   "proxy.no is given twice",
		`extraEnv: {A: b}`:                                                                  "extraEnv is a list",
		`extraEnv: [a]`:                                                                     "a variable with a name",
		`extraEnv: [{value: b}]`:                                                            "a variable with a name",
		`extraEnv: [{name: GOMEMLIMIT, value: 1GiB}]`:                                       "GOMEMLIMIT is set by the chart",
		`extraEnv: [{name: A, value: b}, {name: A}]`:                                        "A is given twice",
		"proxy: {http: \"http://p.example.com\"}\nextraEnv: [{name: http_proxy, value: x}]": "http_proxy is set by the chart",
		"proxy: {\"no\": .svc}\nextraEnv: [{name: NO_PROXY, value: x}]":                     "NO_PROXY is set by the chart",
		`podSecurityContext: restricted`:                                                    "podSecurityContext is a map",
		`priorityClassName: [high]`:                                                         "priorityClassName is a PriorityClass's name",
		`topologySpreadConstraints: {maxSkew: 1}`:                                           "topologySpreadConstraints is a list",
		`topologySpreadConstraints: [kubernetes.io/hostname]`:                               "each entry is a constraint",
	} {
		out, err := helmTemplate(t, append(valuesFile(t, deployCron), valuesFile(t, given)...)...)
		if err == nil || !strings.Contains(out, says) {
			t.Errorf("%s: %v\n%s", given, err, out)
		}
		if strings.Contains(out, "hunter2") {
			t.Errorf("%s: the password is repeated: %s", given, out)
		}
	}
}

// The pods' securityContext: today's by default and in a release from before
// the value; a null takes one away, and stays away with --reuse-values.
func TestChartDeployPodSecurity(t *testing.T) {
	parallel(t)
	const today = `      securityContext:
        runAsNonRoot: true
        runAsUser: 65532
        runAsGroup: 65532
        fsGroup: 65532
        seccompProfile:
          type: RuntimeDefault
`
	out, err := helmTemplate(t, serveValues...)
	if err != nil || !strings.Contains(out, today) {
		t.Errorf("by default: %v\n%s", err, out)
	}
	out, err = helmTemplate(t, append(serveValues, "--set", "podSecurityContext.runAsUser=1000650000")...)
	if err != nil || !strings.Contains(out, "runAsUser: 1000650000\n") {
		t.Errorf("another UID: %v\n%s", err, out)
	}

	chart := renamedChart(t, "")
	own, err := os.ReadFile(filepath.Join(chart, "files", "values.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	// The values without what this adds, as an older release's are.
	before := regexp.MustCompile(`(?s)\n# For a cluster with rules of its own\..*?\nextraEnv: \[\]\n`).ReplaceAll(own, []byte("\n"))
	if len(before) == len(own) {
		t.Fatal("values.yaml: the block isn't found")
	}
	for name, values := range map[string][]byte{
		"its own marker": before,
		"an older one":   []byte(strings.Replace(string(before), `chartValues: "dev"`, `chartValues: "v0.1.0"`, 1)),
	} {
		if err := os.WriteFile(filepath.Join(chart, "values.yaml"), values, 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := renderChart(t, chart, serveValues...)
		if err != nil || !strings.Contains(out, today) {
			t.Errorf("without the values, %s: %v\n%s", name, err, out)
		}
	}
	// A later release, --reuse-values keeping this one's values: the null
	// is not filled back.
	older := strings.Replace(string(own), `chartValues: "dev"`, `chartValues: "v0.1.0"`, 1)
	if err := os.WriteFile(filepath.Join(chart, "values.yaml"), []byte(older), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err = renderChart(t, chart, append(serveValues, "--set", "podSecurityContext.runAsUser=null")...)
	if err != nil || strings.Contains(out, "runAsUser") || !strings.Contains(out, "fsGroup: 65532") {
		t.Errorf("a null kept: %v\n%s", err, out)
	}
}
