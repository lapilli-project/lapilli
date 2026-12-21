package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// The doorbell's values (docs/design/hooks.md, "In the chart"): the watch's
// own, the Secrets, and the controller's pods let in.
var hooksValues = []string{"--set", "serve.backtest.hooks.enabled=true",
	"--set", "serve.backtest.hooks.webhookSecret.name=hook-secret",
	"--set", "serve.backtest.hooks.from[0].podSelector.matchLabels.app=ingress",
	"--set", "serve.backtest.hooks.ingress.enabled=true", "--set", "serve.backtest.hooks.ingress.hosts[0]=hooks.example.com",
	"--set", "serve.backtest.hooks.ingress.tls[0].secretName=hooks-tls", "--set", "serve.backtest.hooks.ingress.tls[0].hosts[0]=hooks.example.com"}

func hooksSet(more ...string) []string {
	return slices.Concat(serveValues, watchValues, watchApp, hooksValues, more)
}

func envOf(c any) map[string]any {
	env := map[string]any{}
	list, _ := dig(c, "env").([]any)
	for _, e := range list {
		env[dig(e, "name").(string)] = dig(e, "value")
	}
	return env
}

// serve.backtest.hooks is off by default and adds nothing; on, it is a
// Deployment of its own with Lapilli's image, two ClusterIP Services, an
// Ingress, and a NetworkPolicy letting in the controller, the watch's pod
// and Prometheus, and letting out nothing; the watch is told where to ask.
func TestChartHooks(t *testing.T) {
	parallel(t)
	m, _ := render(t, slices.Concat(serveValues, watchValues, watchApp)...)
	for k := range m {
		if strings.Contains(k, "hooks") || strings.Contains(k, "wakes") {
			t.Errorf("by default: %s", k)
		}
	}
	// (The watch's recipe, in a ConfigMap, names HOOKS_URL: the env doesn't.)
	if env := envOf(dig(m["Deployment/ops-lapilli-backtest-watch"], "spec", "template", "spec", "containers", 0)); env["POLL"] != nil || env["HOOKS_URL"] != nil {
		t.Errorf("POLL %v, HOOKS_URL %v without the doorbell", env["POLL"], env["HOOKS_URL"])
	}
	if b, _ := json.Marshal(m["NetworkPolicy/ops-lapilli-backtest-watch"]); strings.Contains(string(b), "backtest-hooks") {
		t.Errorf("the watch's policy: %s", b)
	}

	m, _ = render(t, hooksSet("--set", "serve.networkPolicy.metricsFrom[0].podSelector.matchLabels.app=prometheus")...)
	d := m["Deployment/ops-lapilli-backtest-hooks"]
	pod := dig(d, "spec", "template", "spec")
	c := dig(pod, "containers", 0)
	if dig(d, "spec", "replicas") != 1 || dig(pod, "automountServiceAccountToken") != false || dig(pod, "securityContext", "runAsNonRoot") != true ||
		dig(c, "securityContext", "readOnlyRootFilesystem") != true || dig(c, "securityContext", "capabilities", "drop", 0) != "ALL" ||
		dig(d, "metadata", "labels", "app.kubernetes.io/component") != "backtest-hooks" || dig(d, "spec", "template", "metadata", "labels", "app.kubernetes.io/component") != "backtest-hooks" {
		t.Errorf("the Deployment: %v", d)
	}
	if img, _ := dig(c, "image").(string); !strings.Contains(img, "lapilli") || strings.Contains(img, "recipes") {
		t.Errorf("the image is Lapilli's own: %v", img)
	}
	var args []string
	for _, a := range dig(c, "args").([]any) {
		args = append(args, a.(string))
	}
	want := []string{"hooks", "--host=github", "--repositories=/etc/lapilli-watch/repositories.json", "--secret-file=/var/run/lapilli/hooks/webhook/secret",
		"--listen=:8085", "--wakes-listen=:8086", "--metrics-listen=:9091"}
	if !slices.Equal(args, want) {
		t.Errorf("args %v, want %v", args, want)
	}
	ports := map[string]any{}
	for _, p := range dig(c, "ports").([]any) {
		ports[dig(p, "name").(string)] = dig(p, "containerPort")
	}
	if fmt.Sprint(ports["hooks"], ports["wakes"], ports["metrics"]) != "8085 8086 9091" || len(ports) != 3 {
		t.Errorf("ports %v", ports)
	}
	if dig(c, "readinessProbe", "httpGet", "path") != "/readyz" || dig(c, "readinessProbe", "httpGet", "port") != "metrics" || dig(c, "livenessProbe", "httpGet", "path") != "/healthz" {
		t.Errorf("probes: %v", c)
	}
	// The watch's file, read-only, and the webhook's Secret in this
	// container alone.
	mounts := map[string]any{}
	for _, v := range dig(c, "volumeMounts").([]any) {
		mounts[dig(v, "mountPath").(string)] = dig(v, "readOnly")
	}
	if len(mounts) != 2 || mounts["/etc/lapilli-watch"] != true || mounts["/var/run/lapilli/hooks/webhook"] != true {
		t.Errorf("mounts %v", mounts)
	}
	if b, _ := json.Marshal(dig(pod, "volumes")); !strings.Contains(string(b), `"name":"ops-lapilli-backtest-watch"`) || !strings.Contains(string(b), `"secretName":"hook-secret"`) {
		t.Errorf("volumes %s", b)
	}
	for k, v := range m {
		if b, _ := json.Marshal(v); strings.Contains(string(b), "hook-secret") && k != "Deployment/ops-lapilli-backtest-hooks" {
			t.Errorf("%s holds the webhook's secret: %s", k, b)
		}
	}
	// The watch's pod is the doorbell's neighbour and holds nothing of it.
	if b, _ := json.Marshal(m["Deployment/ops-lapilli-backtest-watch"]); strings.Contains(string(b), "hook-secret") {
		t.Errorf("the watch holds the webhook's secret")
	}

	// Two ClusterIP Services, and no other kind of exposure.
	for name, port := range map[string]string{"ops-lapilli-backtest-hooks": "8085", "ops-lapilli-backtest-wakes": "8086"} {
		s := m["Service/"+name]
		if s == nil || dig(s, "spec", "type") != "ClusterIP" || fmt.Sprint(dig(s, "spec", "ports", 0, "port")) != port || len(dig(s, "spec", "ports").([]any)) != 1 {
			t.Errorf("Service %s: %v", name, s)
		}
		if b, _ := json.Marshal(dig(s, "spec", "selector")); !strings.Contains(string(b), `"app.kubernetes.io/component":"backtest-hooks"`) {
			t.Errorf("Service %s selects %s", name, b)
		}
	}
	// Serve's own Services don't select the doorbell's pod.
	for k, v := range m {
		if strings.HasPrefix(k, "Service/") && !strings.Contains(k, "hooks") && !strings.Contains(k, "wakes") {
			if b, _ := json.Marshal(dig(v, "spec", "selector")); strings.Contains(string(b), "backtest-hooks") {
				t.Errorf("%s selects the doorbell: %s", k, b)
			}
		}
	}
	// The Ingress: the deliveries' path alone, TLS, never /wakes.
	ing := m["Ingress/ops-lapilli-backtest-hooks"]
	if b, _ := json.Marshal(dig(ing, "spec")); !strings.Contains(string(b), `"path":"/v1/hooks"`) || strings.Contains(string(b), "/v1/chat") || strings.Contains(string(b), "wakes") ||
		!strings.Contains(string(b), `"hooks-tls"`) || !strings.Contains(string(b), `"name":"ops-lapilli-backtest-hooks"`) || !strings.Contains(string(b), `"name":"hooks"`) {
		t.Errorf("the Ingress: %s", b)
	}

	// The NetworkPolicy: in from the controller to the deliveries, from the
	// watch's pod to /wakes, from Prometheus to the metrics; out nothing.
	p := m["NetworkPolicy/ops-lapilli-backtest-hooks"]
	ingress, _ := dig(p, "spec", "ingress").([]any)
	if len(ingress) != 3 {
		t.Fatalf("the policy: %v", p)
	}
	for i, w := range []struct{ from, port string }{{`"app":"ingress"`, "hooks"}, {`"app.kubernetes.io/component":"backtest-watch"`, "wakes"}, {`"app":"prometheus"`, "metrics"}} {
		from, _ := json.Marshal(dig(ingress[i], "from"))
		if !strings.Contains(string(from), w.from) || dig(ingress[i], "ports", 0, "port") != w.port || len(dig(ingress[i], "ports").([]any)) != 1 {
			t.Errorf("rule %d: %v, want %s to %s", i, ingress[i], w.from, w.port)
		}
	}
	if types, _ := json.Marshal(dig(p, "spec", "policyTypes")); string(types) != `["Ingress","Egress"]` {
		t.Errorf("policy types %s", types)
	}
	// Egress is said, and empty: no rule at all lets anything out.
	spec, _ := dig(p, "spec").(map[string]any)
	if e, ok := spec["egress"]; !ok || e != nil && len(e.([]any)) != 0 {
		t.Errorf("egress %v, said: %v", e, ok)
	}

	// The watch is told where to ask, and polls every 15 minutes.
	env := envOf(dig(m["Deployment/ops-lapilli-backtest-watch"], "spec", "template", "spec", "containers", 0))
	if env["HOOKS_URL"] != "http://ops-lapilli-backtest-wakes.default.svc:8086" || env["POLL"] != "900" {
		t.Errorf("the watch: HOOKS_URL %v, POLL %v", env["HOOKS_URL"], env["POLL"])
	}
	if a, b := dig(d, "spec", "template", "metadata", "annotations", "checksum/repositories"), dig(m["Deployment/ops-lapilli-backtest-watch"], "spec", "template", "metadata", "annotations", "checksum/repositories"); a == nil || a != b {
		t.Errorf("the pods' checksum/repositories: %v, %v", a, b)
	}
	// poll given is kept; its egress, when on, reaches the doorbell's wakes
	// port.
	m, _ = render(t, hooksSet("--set", "serve.backtest.watch.poll=20m", "--set", "serve.backtest.watch.egress.enabled=true", "--set", "serve.backtest.watch.egress.to[0].to[0].ipBlock.cidr=192.0.2.0/24")...)
	if env := envOf(dig(m["Deployment/ops-lapilli-backtest-watch"], "spec", "template", "spec", "containers", 0)); env["POLL"] != "20m" {
		t.Errorf("poll given: %v", env["POLL"])
	}
	out2, _ := json.Marshal(dig(m["NetworkPolicy/ops-lapilli-backtest-watch"], "spec", "egress"))
	if !strings.Contains(string(out2), `"app.kubernetes.io/component":"backtest-hooks"`) || !strings.Contains(string(out2), `"port":8086`) {
		t.Errorf("the watch's egress: %s", out2)
	}
	// Serve's own policy is the doorbell's concern in no way.
	if b, _ := json.Marshal(m["NetworkPolicy/ops-lapilli"]); strings.Contains(string(b), "backtest-hooks") {
		t.Errorf("serve's policy: %s", b)
	}

	// Ports of its own.
	m, _ = render(t, hooksSet("--set", "serve.backtest.hooks.port=9000", "--set", "serve.backtest.hooks.wakesPort=9001", "--set", "serve.backtest.hooks.service.port=80")...)
	c = dig(m["Deployment/ops-lapilli-backtest-hooks"], "spec", "template", "spec", "containers", 0)
	if b, _ := json.Marshal(dig(c, "args")); !strings.Contains(string(b), `"--listen=:9000"`) || !strings.Contains(string(b), `"--wakes-listen=:9001"`) {
		t.Errorf("args %s", b)
	}
	if fmt.Sprint(dig(m["Service/ops-lapilli-backtest-hooks"], "spec", "ports", 0, "port"), dig(m["Service/ops-lapilli-backtest-wakes"], "spec", "ports", 0, "port")) != "80 9001" {
		t.Errorf("Services: %v %v", m["Service/ops-lapilli-backtest-hooks"], m["Service/ops-lapilli-backtest-wakes"])
	}
	if env := envOf(dig(m["Deployment/ops-lapilli-backtest-watch"], "spec", "template", "spec", "containers", 0)); env["HOOKS_URL"] != "http://ops-lapilli-backtest-wakes.default.svc:9001" {
		t.Errorf("HOOKS_URL %v", env["HOOKS_URL"])
	}
}

// The chat command is off unless a tool's Secret is named; with one, its
// file, the web URL, serve's external URL and the rate are the doorbell's
// flags, and the Ingress carries the chat path.
func TestChartHooksChat(t *testing.T) {
	parallel(t)
	m, _ := render(t, hooksSet("--set", "serve.externalURL=https://lapilli.example.com")...)
	if b, _ := json.Marshal(m["Deployment/ops-lapilli-backtest-hooks"]); strings.Contains(string(b), "slack") || strings.Contains(string(b), "--external-url") || strings.Contains(string(b), "--chat-rate") || strings.Contains(string(b), "--web-url") {
		t.Errorf("the chat command with no secret: %s", b)
	}
	m, _ = render(t, hooksSet("--set", "serve.externalURL=https://lapilli.example.com",
		"--set", "serve.backtest.hooks.chat.slack.signingSecret.name=slack-secret",
		"--set", "serve.backtest.hooks.chat.mattermost.tokenSecret.name=mm-secret", "--set", "serve.backtest.hooks.chat.mattermost.tokenSecret.key=tok",
		"--set", "serve.backtest.hooks.chat.teams.tokenSecret.name=teams-secret",
		"--set", "serve.backtest.hooks.chat.webURL=https://github.example.com", "--set", "serve.backtest.hooks.chat.rate=7")...)
	c := dig(m["Deployment/ops-lapilli-backtest-hooks"], "spec", "template", "spec", "containers", 0)
	args, _ := json.Marshal(dig(c, "args"))
	for _, w := range []string{"--slack-signing-secret-file=/var/run/lapilli/hooks/slack/signing-secret", "--mattermost-token-file=/var/run/lapilli/hooks/mattermost/tok",
		"--teams-token-file=/var/run/lapilli/hooks/teams/token", "--web-url=https://github.example.com", "--external-url=https://lapilli.example.com", "--chat-rate=7"} {
		if !strings.Contains(string(args), `"`+w+`"`) {
			t.Errorf("no %s in %s", w, args)
		}
	}
	mounts := map[string]bool{}
	for _, v := range dig(c, "volumeMounts").([]any) {
		mounts[dig(v, "mountPath").(string)] = dig(v, "readOnly") == true
	}
	for _, w := range []string{"slack", "mattermost", "teams", "webhook"} {
		if !mounts["/var/run/lapilli/hooks/"+w] {
			t.Errorf("%s isn't mounted: %v", w, mounts)
		}
	}
	if b, _ := json.Marshal(dig(m["Ingress/ops-lapilli-backtest-hooks"], "spec")); !strings.Contains(string(b), `"path":"/v1/chat/"`) || !strings.Contains(string(b), `"path":"/v1/hooks"`) {
		t.Errorf("the Ingress: %s", b)
	}
	// Serve's external URL worked out from its ingress's host.
	m, _ = render(t, hooksSet("--set", "serve.ingress.enabled=true", "--set", "serve.exposeWithoutSignIn=true", "--set", "serve.ingress.hosts[0]=lapilli.example.com", "--set", "serve.backtest.hooks.chat.teams.tokenSecret.name=teams-secret")...)
	if args, _ := json.Marshal(dig(m["Deployment/ops-lapilli-backtest-hooks"], "spec", "template", "spec", "containers", 0, "args")); !strings.Contains(string(args), `"--external-url=https://lapilli.example.com"`) {
		t.Errorf("args %s", args)
	}
	// Gitea's authorization header.
	m, _ = render(t, slices.Concat(serveValues, watchValues, hooksValues, []string{"--set", "serve.backtest.watch.host=gitea", "--set", "serve.backtest.watch.tokenSecret.name=watch-token",
		"--set", "serve.backtest.watch.env.GITEA_API=https://git.example.com/api/v1", "--set", "serve.backtest.hooks.authorizationSecret.name=gitea-auth"})...)
	c = dig(m["Deployment/ops-lapilli-backtest-hooks"], "spec", "template", "spec", "containers", 0)
	if args, _ := json.Marshal(dig(c, "args")); !strings.Contains(string(args), `"--host=gitea"`) || !strings.Contains(string(args), `"--authorization-file=/var/run/lapilli/hooks/authorization/authorization"`) {
		t.Errorf("args %s", args)
	}
}

func TestChartHooksRefused(t *testing.T) {
	parallel(t)
	chat := []string{"--set", "serve.backtest.hooks.chat.slack.signingSecret.name=s", "--set", "serve.externalURL=https://lapilli.example.com"}
	for name, c := range map[string]struct {
		args []string
		say  string
	}{
		"no watch":                 {slices.Concat(serveValues, watchValues[:8], hooksValues), "needs serve.backtest.watch.enabled"},
		"no webhook secret":        {hooksSet("--set", "serve.backtest.hooks.webhookSecret.name="), "webhookSecret.name"},
		"nothing let in":           {hooksSet("--set", "serve.backtest.hooks.from=null"), "serve.backtest.hooks.from"},
		"an authorization on Git":  {hooksSet("--set", "serve.backtest.hooks.authorizationSecret.name=a"), "Gitea's and Forgejo's"},
		"a chat tool, no URL":      {hooksSet("--set", "serve.backtest.hooks.chat.teams.tokenSecret.name=s"), "serve.externalURL"},
		"gitea chat, no web URL":   {slices.Concat(serveValues, watchValues, hooksValues, chat, []string{"--set", "serve.backtest.watch.host=gitea", "--set", "serve.backtest.watch.tokenSecret.name=t", "--set", "serve.backtest.watch.env.GITEA_API=https://git.example.com/api/v1"}), "chat.webURL"},
		"azure chat, no web URL":   {slices.Concat(serveValues, watchValues, hooksValues, chat, []string{"--set", "serve.backtest.watch.host=azure-devops", "--set", "serve.backtest.watch.tokenSecret.name=t", "--set", "serve.backtest.watch.env.AZURE_DEVOPS_ORG_URL=https://dev.azure.com/example"}), "chat.webURL"},
		"a web URL over http":      {hooksSet(slices.Concat(chat, []string{"--set", "serve.backtest.hooks.chat.webURL=http://github.example.com"})...), "chat.webURL"},
		"a rate of 0":              {hooksSet(slices.Concat(chat, []string{"--set", "serve.backtest.hooks.chat.rate=0"})...), "chat.rate"},
		"a rate of 51":             {hooksSet(slices.Concat(chat, []string{"--set", "serve.backtest.hooks.chat.rate=51"})...), "chat.rate"},
		"an Ingress without TLS":   {hooksSet("--set", "serve.backtest.hooks.ingress.tls=null"), "only with TLS"},
		"a key with a slash":       {hooksSet("--set", "serve.backtest.hooks.webhookSecret.key=a/b"), "a Secret's key"},
		"two ports the same":       {hooksSet("--set", "serve.backtest.hooks.wakesPort=8085"), "each its own"},
		"a port of serve's":        {hooksSet("--set", "serve.backtest.hooks.port=9091"), "each its own"},
		"HOOKS_URL in the watch":   {hooksSet("--set", "serve.backtest.watch.env.HOOKS_URL=http://x:1"), "not taken by the watch"},
		"WATCH_WAKE_ASKS in watch": {hooksSet("--set", "serve.backtest.watch.env.WATCH_WAKE_ASKS=1"), "not taken by the watch"},
	} {
		if out, err := helmTemplate(t, c.args...); err == nil || !strings.Contains(out, c.say) {
			t.Errorf("%s: %v, want %q: %s", name, err, c.say, out[:min(len(out), 600)])
		}
	}
	// TLS ended in front is allowed, said so.
	if _, err := helmTemplate(t, hooksSet("--set", "serve.backtest.hooks.ingress.tls=null", "--set", "serve.backtest.hooks.ingress.loadBalancerEndsTLS=true")...); err != nil {
		t.Errorf("loadBalancerEndsTLS: %v", err)
	}
	// The doorbell has no other way out of the cluster: no type of Service
	// to ask for.
	if out, err := helmTemplate(t, hooksSet("--set", "serve.backtest.hooks.service.type=LoadBalancer")...); err != nil || strings.Contains(out, "LoadBalancer") {
		t.Errorf("a type of Service for the doorbell: %v", err)
	}
}

// serve.logFormat is --log-format, for serve and the doorbell: json passes
// it, text, empty and a key the values lack (--reuse-values) pass nothing,
// and any other value fails the render.
func TestChartLogFormat(t *testing.T) {
	parallel(t)
	pods := func(more ...string) (serve, hooks int, err error) {
		out, err := helmTemplate(t, append(hooksSet(), more...)...)
		if err != nil {
			return 0, 0, errors.New(out)
		}
		for _, doc := range strings.Split(out, "\n---\n") {
			n := strings.Count(doc, "- --log-format=json\n")
			switch {
			case strings.Contains(doc, "kind: Deployment") && strings.Contains(doc, "component: backtest-hooks"):
				hooks += n
			case strings.Contains(doc, "kind: Deployment") && !strings.Contains(doc, "component: backtest-watch"):
				serve += n
			}
		}
		return serve, hooks, nil
	}
	for _, more := range [][]string{nil, {"--set", "serve.logFormat=text"}, {"--set", "serve.logFormat="}, {"--set", "serve.logFormat=null"}} {
		if s, h, err := pods(more...); err != nil || s != 0 || h != 0 {
			t.Errorf("%v: serve %d, hooks %d, %v", more, s, h, err)
		}
	}
	if s, h, err := pods("--set", "serve.logFormat=json"); err != nil || s != 1 || h != 1 {
		t.Errorf("json: serve %d, hooks %d, %v", s, h, err)
	}
	// Without the doorbell, serve alone.
	if out, err := helmTemplate(t, append(slices.Clone(serveValues), "--set", "serve.logFormat=json")...); err != nil || strings.Count(out, "- --log-format=json\n") != 1 {
		t.Errorf("json, no doorbell: %v\n%s", err, out)
	}
	for _, bad := range []string{"JSON", "yaml", "true"} {
		if _, _, err := pods("--set-string", "serve.logFormat="+bad); err == nil || !strings.Contains(err.Error(), `serve.logFormat: text or json, not "`+bad+`"`) {
			t.Errorf("%s: %v", bad, err)
		}
	}
}
