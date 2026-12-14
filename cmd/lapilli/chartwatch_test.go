package main

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

var watchValues = []string{"--set", "serve.backtest.enabled=true", "--set", "serve.backtest.trust.configMap.name=trust",
	"--set", "serve.backtest.tokens[0].secretName=watch-serve", "--set", "serve.backtest.tokens[0].key=token",
	"--set", "serve.backtest.watch.enabled=true", "--set", "serve.backtest.watch.image=example.com/tools/recipes:1.0",
	"--set", "serve.backtest.watch.login=lapilli-watch[bot]",
	"--set", "serve.backtest.watch.repositories[0].repository=example/monitoring", "--set", "serve.backtest.watch.repositories[0].id=123456789012",
	"--set", "serve.backtest.watch.repositories[0].PATHS=alerts", "--set", "serve.backtest.watch.repositories[0].FAIL_MISSED=true",
	"--set", "serve.backtest.watch.serveTokenSecret.name=watch-serve"}

var watchApp = []string{"--set", "serve.backtest.watch.clientId=Iv1.client", "--set-string", "serve.backtest.watch.installationId=99",
	"--set", "serve.backtest.watch.keySecret.name=watch-app"}

// serve.backtest.watch is off by default and adds nothing; on, it is one
// Deployment of the recipes from the chart's files, a non-root pod with a
// read-only root and no service account token, its secrets read-only
// files, with nothing let into it and it alone added to who reaches the
// backtest port.
func TestChartWatch(t *testing.T) {
	parallel(t)
	net := []string{"--set", "serve.networkPolicy.enabled=true", "--set", "serve.networkPolicy.from[0].podSelector.matchLabels.app=proxy", "--set", "serve.userHeader=X-Forwarded-Email"}
	m, _ := render(t, slices.Concat(serveValues, net, watchValues[:8], []string{"--set", "serve.backtest.from[0].podSelector.matchLabels.app=runner"})...)
	for k, v := range m {
		if b, _ := json.Marshal(v); strings.Contains(k, "watch") || strings.Contains(k, "recipes-backtest") || strings.Contains(string(b), "backtest-watch") {
			t.Errorf("by default: %s", k)
		}
	}

	m, _ = render(t, slices.Concat(serveValues, net, watchValues, watchApp)...)
	data := func(name string) map[string]any {
		d, _ := dig(m["ConfigMap/"+name], "data").(map[string]any)
		return d
	}
	if d := data("ops-lapilli-recipes-watch"); len(d) != 2 || d["lib.sh"] == nil || d["github.sh"] == nil {
		t.Errorf("the watch's recipes: %d", len(d))
	}
	if d := data("ops-lapilli-recipes-backtest"); len(d) != 4 || d["lib.sh"] == nil || d["safe-path.sh"] == nil || d["status-words.sh"] == nil || d["github.sh"] == nil {
		t.Errorf("the backtest's recipes: %d", len(d))
	}
	want := `{"repositories":[{"FAIL_MISSED":true,"PATHS":"alerts","id":123456789012,"repository":"example/monitoring"}]}`
	if got := data("ops-lapilli-backtest-watch")["repositories.json"]; got != want {
		t.Errorf("repositories.json: %v", got)
	}
	d := m["Deployment/ops-lapilli-backtest-watch"]
	pod := dig(d, "spec", "template", "spec")
	c := dig(pod, "containers", 0)
	if dig(d, "spec", "replicas") != 1 || dig(d, "spec", "strategy", "type") != "Recreate" ||
		dig(pod, "automountServiceAccountToken") != false || dig(pod, "securityContext", "runAsNonRoot") != true ||
		dig(c, "securityContext", "readOnlyRootFilesystem") != true || dig(c, "securityContext", "capabilities", "drop", 0) != "ALL" {
		t.Errorf("the Deployment: %v", d)
	}
	env := map[string]any{}
	list, _ := dig(c, "env").([]any)
	for _, e := range list {
		env[dig(e, "name").(string)] = dig(e, "value")
	}
	for name, want := range map[string]string{
		"LAPILLI_SERVE":              "http://ops-lapilli-backtest.default.svc:8084",
		"LAPILLI_SERVE_TOKEN_FILE":   "/var/run/lapilli/serve-token/token",
		"WATCH_CONFIG":               "/etc/lapilli-watch/repositories.json",
		"GITHUB_LOGIN":               "lapilli-watch[bot]",
		"GITHUB_APP_CLIENT_ID":       "Iv1.client",
		"GITHUB_APP_INSTALLATION_ID": "99",
		"GITHUB_APP_KEY_FILE":        "/var/run/lapilli/app-key/private-key.pem",
		"WORK_DIR":                   "/tmp/watch",
	} {
		if env[name] != want {
			t.Errorf("%s: %v, want %s", name, env[name], want)
		}
	}
	if env["GITHUB_TOKEN_FILE"] != nil {
		t.Error("a token beside the App's key")
	}
	// The App's key is the watch's alone.
	if serve, _ := json.Marshal(m["Deployment/ops-lapilli"]); strings.Contains(string(serve), "watch-app") {
		t.Errorf("serve has the App's key: %s", serve)
	}
	// Nothing in, and serve lets it reach the backtest port alone.
	p := m["NetworkPolicy/ops-lapilli-backtest-watch"]
	if b, _ := json.Marshal(dig(p, "spec")); !strings.Contains(string(b), `"ingress":[]`) || !strings.Contains(string(b), `"policyTypes":["Ingress"]`) {
		t.Errorf("the watch's policy: %s", b)
	}
	serve, _ := json.Marshal(dig(m["NetworkPolicy/ops-lapilli"], "spec", "ingress"))
	if !strings.Contains(string(serve), `"app.kubernetes.io/component":"backtest-watch"`) {
		t.Errorf("serve's policy: %s", serve)
	}

	// Each other host: its token's variable, its recipes, and the account
	// named where the host is told it.
	for host, c := range map[string]struct {
		set  []string
		want map[string]bool
	}{
		"gitea":        {[]string{"--set", "serve.backtest.watch.env.GITEA_API=https://git.example.com/api/v1"}, map[string]bool{"GITEA_TOKEN_FILE": true, "GITEA_LOGIN": true}},
		"gitlab":       {nil, map[string]bool{"GITLAB_TOKEN_FILE": true, "GITLAB_LOGIN": false}},
		"azure-devops": {[]string{"--set", "serve.backtest.watch.env.AZURE_DEVOPS_ORG_URL=https://dev.azure.com/example"}, map[string]bool{"AZURE_DEVOPS_TOKEN_FILE": true, "AZURE_DEVOPS_LOGIN": false}},
		"bitbucket":    {nil, map[string]bool{"BITBUCKET_TOKEN_FILE": true, "BITBUCKET_LOGIN": false}},
	} {
		m, _ := render(t, slices.Concat(serveValues, watchValues, []string{"--set", "serve.backtest.watch.host=" + host, "--set", "serve.backtest.watch.tokenSecret.name=watch-token"}, c.set)...)
		all, _ := json.Marshal(m["Deployment/ops-lapilli-backtest-watch"])
		for name, want := range c.want {
			if strings.Contains(string(all), `"`+name+`"`) != want {
				t.Errorf("%s: %s: %s", host, name, all)
			}
		}
		if !strings.Contains(string(all), "/recipes/watch/"+host+".sh") || strings.Contains(string(all), "GITHUB") {
			t.Errorf("%s: %s", host, all)
		}
		for _, name := range []string{"ops-lapilli-recipes-watch", "ops-lapilli-recipes-backtest"} {
			if d, _ := dig(m["ConfigMap/"+name], "data").(map[string]any); d[host+".sh"] == nil || d["github.sh"] != nil {
				t.Errorf("%s: %s holds %d", host, name, len(d))
			}
		}
	}

	// A token in place of the App, and egress kept.
	m, _ = render(t, slices.Concat(serveValues, watchValues, []string{"--set", "serve.backtest.watch.tokenSecret.name=watch-token",
		"--set", "serve.backtest.watch.egress.enabled=true", "--set", "serve.backtest.watch.egress.to[0].to[0].ipBlock.cidr=192.0.2.0/24"})...)
	all, _ := json.Marshal(m["Deployment/ops-lapilli-backtest-watch"])
	if !strings.Contains(string(all), `"GITHUB_TOKEN_FILE"`) || strings.Contains(string(all), "GITHUB_APP") {
		t.Errorf("with a token: %s", all)
	}
	out, _ := json.Marshal(dig(m["NetworkPolicy/ops-lapilli-backtest-watch"], "spec", "egress"))
	for _, w := range []string{`"port":53`, `"port":8084`, `"app.kubernetes.io/component":"serve"`, "192.0.2.0/24"} {
		if !strings.Contains(string(out), w) {
			t.Errorf("egress without %s: %s", w, out)
		}
	}
}

func TestChartWatchRefused(t *testing.T) {
	parallel(t)
	set := func(more ...string) []string { return slices.Concat(serveValues, watchValues, watchApp, more) }
	for name, c := range map[string]struct {
		args []string
		say  string
	}{
		"an unknown host":     {set("--set", "serve.backtest.watch.host=sourceforge"), "serve.backtest.watch.host"},
		"no image":            {set("--set", "serve.backtest.watch.image="), "serve.backtest.watch.image is required"},
		"no repositories":     {set("--set", "serve.backtest.watch.repositories=null"), "serve.backtest.watch.repositories"},
		"no login":            {set("--set", "serve.backtest.watch.login="), "serve.backtest.watch.login"},
		"no backtest":         {set("--set", "serve.backtest.enabled=false"), "serve.backtest.enabled"},
		"a token not listed":  {set("--set", "serve.backtest.watch.serveTokenSecret.name=other"), "one of serve.backtest.tokens"},
		"an App and a token":  {set("--set", "serve.backtest.watch.tokenSecret.name=t"), "not both"},
		"neither":             {slices.Concat(serveValues, watchValues), "GitHub App's private key"},
		"no installation":     {set("--set-string", "serve.backtest.watch.installationId="), "installationId"},
		"a key with a slash":  {set("--set", "serve.backtest.watch.keySecret.key=a/b"), "a Secret's key"},
		"RENDER in env":       {set("--set", "serve.backtest.watch.env.RENDER=x"), "not taken by the watch"},
		"a token file in env": {set("--set", "serve.backtest.watch.env.GITHUB_TOKEN_FILE=x"), "set by the chart"},
		"no Gitea API":        {slices.Concat(serveValues, watchValues, []string{"--set", "serve.backtest.watch.host=gitea", "--set", "serve.backtest.watch.tokenSecret.name=t"}), "GITEA_API is required"},
		"an App on GitLab":    {set("--set", "serve.backtest.watch.host=gitlab"), "keySecret is a GitHub App's"},
		"egress to nowhere":   {set("--set", "serve.backtest.watch.egress.enabled=true"), "egress.to"},
	} {
		if out, err := helmTemplate(t, c.args...); err == nil || !strings.Contains(out, c.say) {
			t.Errorf("%s: %v, want %q: %s", name, err, c.say, out[:min(len(out), 600)])
		}
	}
}

// The watch's egress is off by default, as serve's own is; what a stolen
// key or token reaches is said where it is set, and how to turn it on.
func TestChartWatchEgressSaid(t *testing.T) {
	parallel(t)
	for _, f := range []string{"../../charts/lapilli/values.yaml", "../../charts/lapilli/README.md", "../../recipes/watch/README.md"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(strings.ReplaceAll(string(b), "#", " ")), " ")
		for _, want := range []string{"A stolen GitHub App key", "serve.backtest.watch.egress"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s doesn't say %q", f, want)
			}
		}
	}
}
