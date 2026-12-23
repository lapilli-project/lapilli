package main

import (
	"bytes"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// --ca-file and --prometheus-user as lapilli verdict runs with them: a
// history a private CA signed, behind Basic authentication.
func TestVerdictPrivateHistory(t *testing.T) {
	alone(t)
	var users []string
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || password != "history-password" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		users = append(users, user)
		io.WriteString(w, `{"status":"success","data":{"resultType":"matrix","result":[]}}`)
	}))
	defer s.Close()
	dir := t.TempDir()
	ca := writeFile(t, dir, "ca.crt", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})))
	token := writeFile(t, dir, "token", "history-password\n")
	incidents := writeFile(t, dir, "incidents.yaml", "incidents: []\n")
	args := []string{"verdict", "--alerts", "--prometheus", s.URL, "--prometheus-user", "shop", "--prometheus-token-file", token, "--incidents", incidents}
	var stdout, stderr bytes.Buffer
	run(args, &stdout, &stderr)
	if len(users) != 0 || strings.Count(stderr.String(), "give its CA with --ca-file") != 1 {
		t.Fatalf("without the CA: asked as %v\n%s", users, stderr.String())
	}
	stderr.Reset()
	run(append(args, "--ca-file", ca), &stdout, &stderr)
	if len(users) == 0 || users[0] != "shop" || strings.Contains(stderr.String(), "certificate") {
		t.Errorf("with the CA: asked as %v\n%s", users, stderr.String())
	}
}

func TestPrivateFlags(t *testing.T) {
	parallel(t)
	dir := t.TempDir()
	token := writeFile(t, dir, "token", "0123456789abcdefgh\n")
	other := writeFile(t, dir, "other", "hgfedcba9876543210\n")
	empty := writeFile(t, dir, "empty.crt", "")
	key := writeFile(t, dir, "key.pem", "-----BEGIN PRIVATE KEY-----\nc2VjcmV0\n-----END PRIVATE KEY-----\n")
	rulesFile := writeFile(t, dir, "rules.yaml", namedRules)
	base := []string{"--rules", rulesFile, "--prometheus", "http://prometheus.example"}
	ruler := []string{"--ruler", "http://mimir.example/prometheus/config/v1/rules", "--prometheus", "http://prometheus.example"}
	loki := []string{"--loki", "http://loki.example", "--loki-loaded-rules", "--prometheus", "http://prometheus.example"}
	signed := []string{"--changes", "--user-header", "X-User", "--admins", "ana@example.com"}
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"no token":             {append(base, "--prometheus-user", "shop"), "--prometheus-user goes with --prometheus-token-file"},
		"no loki token":        {append(loki, "--loki-user", "shop"), "--loki-user goes with --loki-token-file"},
		"no ruler token":       {append(ruler, "--ruler-user", "shop"), "--ruler-user goes with --ruler-token-file"},
		"empty":                {append(base, "--prometheus-user", ""), "want a user name"},
		"a colon":              {append(base, "--loki-user", "a:b"), "want a user name"},
		"a control":            {append(base, "--ruler-user", "a\nb"), "want a user name"},
		"auth":                 {append(base, "--prometheus-user", "shop", "--prometheus-token-file", token, "--auth", "aws"), "--auth or --google-project"},
		"google":               {[]string{"--rules", rulesFile, "--google-project", "shop", "--prometheus-user", "shop", "--prometheus-token-file", token}, "--auth or --google-project"},
		"cloud ruler":          {[]string{"--ruler", "https://management.azure.com/subscriptions/x", "--auth", "azure", "--ruler-user", "shop", "--ruler-token-file", token}, "Mimir's"},
		"userinfo":             {[]string{"--rules", rulesFile, "--prometheus", "http://a:b@prometheus.example", "--prometheus-user", "shop", "--prometheus-token-file", token}, "two ways to sign in"},
		"changes without":      {append(append(ruler, signed...), "--changes-ruler-user", "shop"), "--changes-ruler-user goes with --changes-ruler-token-file"},
		"loki changes without": {append(append(loki, signed...), "--changes-loki-user", "shop"), "--changes-loki-user goes with --changes-loki-token-file"},
		"changes off":          {append(ruler, "--changes-ruler-user", "shop"), "go with --changes"},
		"ca missing":           {append(base, "--ca-file", filepath.Join(dir, "none")), "no such file"},
		"ca empty":             {append(base, "--ca-file", empty), "no certificate"},
		"ca a key":             {append(base, "--ca-file", key), "private key"},
	} {
		_, err := readServe(c.args, false)
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "c2VjcmV0") {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	// preflight --offline, where the pod's files aren't.
	if _, err := readServe(append(base, "--ca-file", filepath.Join(dir, "none")), true); err != nil {
		t.Errorf("--offline: %v", err)
	}
	// The writes' users are the reads' unless given.
	all := slices.Concat(ruler, []string{"--loki", "http://loki.example", "--loki-loaded-rules"}, signed,
		[]string{"--ruler-user", "reader", "--ruler-token-file", token, "--loki-user", "logs", "--loki-token-file", token,
			"--changes-ruler-token-file", other, "--changes-loki-token-file", writeFile(t, dir, "third", "third-token-0123456789\n")})
	for _, c := range []struct {
		more         []string
		ruler, lokiw string
	}{{nil, "reader", "logs"}, {[]string{"--changes-ruler-user", "writer", "--changes-loki-user=logs-writer"}, "writer", "logs-writer"}} {
		st, err := readServe(append(all, c.more...), false)
		if err != nil {
			t.Fatal(err)
		}
		if g := st.cfg; g.RulerUser != "reader" || g.LokiUser != "logs" || g.ChangesRulerUser != c.ruler || g.ChangesLokiUser != c.lokiw {
			t.Errorf("%v: %q %q %q %q", c.more, g.RulerUser, g.LokiUser, g.ChangesRulerUser, g.ChangesLokiUser)
		}
	}
	// lapilli impact suggest takes them too.
	f, err := parseSuggestFlags([]string{"--prometheus", "http://p", "--prometheus-user", "shop", "--prometheus-token-file", token})
	if err != nil || f.prometheus().User != "shop" {
		t.Errorf("impact suggest: %v", err)
	}
	if _, err := parseSuggestFlags([]string{"--prometheus", "http://p", "--prometheus-user", "shop"}); err == nil {
		t.Error("impact suggest takes a user with no token")
	}
}

// Where a history's, Loki's or ruler's token is given, its user is too.
func TestTokensHaveUsers(t *testing.T) {
	parallel(t)
	given := regexp.MustCompile(`TokenFile:\s*(f\.tokenFile|f\.lokiTk|f\.rulerTk|[a-z]+\.(cfg\.)?(Loki|Ruler)Token)\b|\.TokenFile(, [^=]*)? = .*(\.rulerTk|RulerToken|LokiToken)`)
	n := 0
	for _, pattern := range []string{"*.go", "../../internal/serve/*.go", "../../internal/preflight/*.go", "../../internal/source/*.go"} {
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			b, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for _, line := range strings.Split(string(b), "\n") {
				if given.MatchString(line) {
					n++
					if !strings.Contains(line, "User") {
						t.Errorf("%s gives a token with no user: %s", file, strings.TrimSpace(line))
					}
				}
			}
		}
	}
	if n < 12 {
		t.Errorf("found %d places that give a token: the pattern has gone stale", n)
	}
}

func TestChartPrivate(t *testing.T) {
	parallel(t)
	base := []string{"--set", "mode=serve", "--set", "prometheus.url=https://prometheus:9090", "--set", "loki.url=https://loki:3100",
		"--set", "rules.ruler.url=https://mimir/prometheus/config/v1/rules", "--set", "serve.userHeader=X-User",
		"--set", "serve.networkPolicy.othersKeptOut=true", "--set", "serve.roles.admins={ana@example.com}"}
	secrets := []string{"--set", "prometheus.tokenSecret.name=p", "--set", "loki.tokenSecret.name=l", "--set", "rules.ruler.tokenSecret.name=r",
		"--set", "serve.changes.enabled=true", "--set", "rules.loki.loaded=true",
		"--set", "serve.changes.rulerTokenSecret.name=rw", "--set", "serve.changes.lokiTokenSecret.name=lw"}
	users := []string{"--set", "prometheus.user=a", "--set", "loki.user=b", "--set", "rules.ruler.user=c",
		"--set", "serve.changes.rulerUser=d", "--set", "serve.changes.lokiUser=e"}
	m, _ := render(t, slices.Concat(base, secrets, users, []string{"--set", "caBundle.secret.name=ca"})...)
	args := m.args(t)
	for _, want := range []string{"--prometheus-user=a", "--loki-user=b", "--ruler-user=c", "--changes-ruler-user=d", "--changes-loki-user=e",
		"--ca-file=/var/run/lapilli/ca/ca.crt"} {
		if !slices.Contains(args, want) {
			t.Errorf("no %s in %v", want, args)
		}
	}
	if mounts, vols := podFiles(m); mounts["ca"] != "/var/run/lapilli/ca" || vols["ca"] != "secret ca" {
		t.Errorf("the bundle: %v %v", mounts, vols)
	}
	// Not given: neither flags nor a volume.
	m, _ = render(t, slices.Concat(base, secrets)...)
	if a := strings.Join(m.args(t), " "); strings.Contains(a, "-user=") || strings.Contains(a, "--ca-file") {
		t.Errorf("by default: %s", a)
	}
	// The cronjob, with a ConfigMap's key.
	cron := []string{"--set", "prometheus.url=https://prometheus:9090", "--set", "impact=up", "--set", "rules.loaded=true"}
	out, err := helmTemplate(t, append(cron, "--set", "caBundle.configMap.name=roots", "--set", "caBundle.configMap.key=shop.pem")...)
	if err != nil || !strings.Contains(out, `- "--ca-file=/var/run/lapilli/ca/shop.pem"`) || !strings.Contains(out, "mountPath: /var/run/lapilli/ca") ||
		!strings.Contains(out, `name: "roots"`) || !strings.Contains(out, `path: "shop.pem"`) {
		t.Errorf("the cronjob: %v\n%s", err, out)
	}
	for _, c := range []struct {
		set  []string
		want string
	}{
		{[]string{"--set", "caBundle.configMap.name=a", "--set", "caBundle.secret.name=b"}, "give one of"},
		{[]string{"--set", "caBundle=roots"}, "caBundle"},
		{[]string{"--set", "caBundle.configMap=roots"}, "caBundle"},
		{[]string{"--set", "caBundle.configmap.name=roots"}, "caBundle has configMap and secret"},
		{[]string{"--set", "prometheus.user=a"}, "give prometheus.tokenSecret.name"},
		{[]string{"--set", "prometheus.user=a:b", "--set", "prometheus.tokenSecret.name=p"}, "control character"},
		{[]string{"--set", "prometheus.user=7", "--set", "prometheus.tokenSecret.name=p"}, "a string"},
		{[]string{"--set", "loki.user=a"}, "give loki.tokenSecret.name"},
		{[]string{"--set", "rules.ruler.user=a"}, "give rules.ruler.tokenSecret.name"},
	} {
		if out, err := helmTemplate(t, append(slices.Clone(cron), c.set...)...); err == nil || !strings.Contains(out, c.want) {
			t.Errorf("%v: %v, want %q\n%s", c.set, err, c.want, out)
		}
	}
	for _, c := range []struct{ set, want string }{
		{"serve.changes.rulerUser=d", "give serve.changes.rulerTokenSecret.name"},
		{"serve.changes.lokiUser=e", "give serve.changes.lokiTokenSecret.name"},
	} {
		if out, err := helmTemplate(t, slices.Concat(base, []string{"--set", c.set})...); err == nil || !strings.Contains(out, c.want) {
			t.Errorf("%s: %v\n%s", c.set, err, out)
		}
	}
}
