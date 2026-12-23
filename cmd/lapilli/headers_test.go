package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"lapilli.dev/internal/egress"
)

// --header-file and the client certificate as lapilli verdict and preflight
// run with them: a history behind a gateway that asks for both.
func TestVerdictBehindGateway(t *testing.T) {
	alone(t)
	t.Cleanup(func() { egress.SetHeaders(nil) })
	const value = "s3cret-gateway-value"
	var sent []string
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent = append(sent, r.Header.Get("X-Client-Id"))
		if r.Header.Get("X-Client-Id") != value || len(r.TLS.PeerCertificates) == 0 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		io.WriteString(w, `{"status":"success","data":{"resultType":"matrix","result":[]}}`)
	}))
	s.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert}
	s.StartTLS()
	defer s.Close()
	dir := t.TempDir()
	cert := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw}))
	der, err := x509.MarshalPKCS8PrivateKey(s.TLS.Certificates[0].PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	ca := writeFile(t, dir, "ca.crt", cert)
	key := writeFile(t, dir, "tls.key", string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})))
	id := writeFile(t, dir, "id", value+"\n")
	incidents := writeFile(t, dir, "incidents.yaml", "incidents: []\n")
	args := []string{"--prometheus", s.URL, "--ca-file", ca, "--client-cert-file", ca, "--client-key-file", key, "--header-file", s.URL + "/ignored=X-Client-Id=" + id}
	var stdout, stderr bytes.Buffer
	run(append([]string{"verdict", "--alerts", "--incidents", incidents}, args...), &stdout, &stderr)
	if len(sent) == 0 || sent[0] != value || strings.Contains(stderr.String(), "403") {
		t.Errorf("verdict: sent %v\n%s", sent, stderr.String())
	}
	rules := writeFile(t, dir, "rules.yaml", namedRules)
	pf := append([]string{"--rules", rules}, args...)
	rep, _, out := pfReport(t, pf...)
	items := pfItems(rep)
	files := items["secrets.files"]
	if files == nil || files["state"] != "ok" || !strings.Contains(files["what"].(string), "--header-file X-Client-Id for [--prometheus]") ||
		!strings.Contains(files["what"].(string), "--client-key-file") || strings.Contains(out, value) {
		t.Errorf("preflight: %v\n%s", files, out)
	}
	if h := items["history.reach"]; h == nil || h["state"] != "ok" {
		t.Errorf("preflight's history: %v", h)
	}
	// --offline reads none of the files.
	sent = nil
	none := filepath.Join(dir, "none")
	rep, _, out = pfReport(t, "--offline", "--rules", rules, "--prometheus", s.URL, "--client-cert-file", none, "--client-key-file", none,
		"--header-file", s.URL+"=X-Client-Id="+none)
	if len(sent) != 0 || pfItems(rep)["secrets.files"]["state"] != "unknown" {
		t.Errorf("offline: %v\n%s", sent, out)
	}
}

func TestHeaderFlags(t *testing.T) {
	parallel(t)
	dir := t.TempDir()
	id := writeFile(t, dir, "id", "s3cret-value\n")
	empty := writeFile(t, dir, "empty", "\n")
	lines := writeFile(t, dir, "lines", "s3cret\nvalue\n")
	none := filepath.Join(dir, "none")
	rules := writeFile(t, dir, "rules.yaml", namedRules)
	const prom = "http://prometheus.example"
	base := []string{"--rules", rules, "--prometheus", prom}
	h := func(spec string) []string { return append(slices.Clone(base), "--header-file", spec) }
	named := func(name string) []string { return h(prom + "=" + name + "=" + id) }
	refused := map[string]struct {
		args []string
		want string
	}{
		"a certificate alone": {append(slices.Clone(base), "--client-cert-file", id), "go together"},
		"a key alone":         {append(slices.Clone(base), "--client-key-file", id), "go together"},
		"no pair's files":     {append(slices.Clone(base), "--client-cert-file", none, "--client-key-file", none), "no such file"},
		"not a pair":          {append(slices.Clone(base), "--client-cert-file", id, "--client-key-file", id), "--client-cert-file and --client-key-file: tls: "},
		"one =":               {h(prom + "=X-Id"), "want URL=NAME=FILE"},
		"no file":             {h(prom + "=X-Id="), "want URL=NAME=FILE"},
		"a query":             {h(prom + "?token=s3cret=X-Id=" + id), "with no query"},
		"not http":            {h("ftp://prometheus.example=X-Id=" + id), "want URL=NAME=FILE"},
		"userinfo":            {h("http://u:s3cret@prometheus.example=X-Id=" + id), "no user nor password"},
		"a bad name":          {h(prom + "=X Id=" + id), "isn't a header's name"},
		"another host":        {h("http://promtheus.example/s3cret=X-Id=" + id), "no flag names a server at http://promtheus.example,"},
		"another port":        {h(prom + ":9090=X-Id=" + id), "no flag names a server"},
		"another scheme":      {h("https://prometheus.example=X-Id=" + id), "no flag names a server"},
		"twice":               {append(named("X-Id"), "--header-file", "http://PROMETHEUS.example:80=x-id="+id), "given twice"},
		"empty":               {h(prom + "=X-Id=" + empty), "the file is empty"},
		"two lines":           {h(prom + "=X-Id=" + lines), "line break"},
		"missing":             {h(prom + "=X-Id=" + none), "--header-file: X-Id from " + none},
	}
	for _, name := range []string{"Authorization", "x-scope-orgid", "Host", "Content-Length", "Content-Type", "Content-Encoding", "Accept", "Accept-Encoding",
		"User-Agent", "Transfer-Encoding", "Connection", "Upgrade", "TE", "Trailer", "Proxy-Authorization", "X-Amz-Date", "DD-API-KEY", "DD-APPLICATION-KEY", "API-Key"} {
		refused[name] = struct {
			args []string
			want string
		}{named(name), "can't be set"}
	}
	for name, c := range refused {
		_, verr := parseVerdictFlags(c.args)
		_, serr := readServe(c.args, false)
		for who, err := range map[string]error{"verdict": verr, "serve": serr} {
			if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "s3cret") {
				t.Errorf("%s, %s: %v, want %q", who, name, err, c.want)
			}
		}
	}
	// preflight --offline reads no file, and checks the rest.
	for _, args := range [][]string{named("X-Id"), h(prom + "=X-Id=" + none), append(slices.Clone(base), "--client-cert-file", none, "--client-key-file", none)} {
		if _, err := readServe(args, true); err != nil {
			t.Errorf("offline %v: %v", args, err)
		}
	}
	if _, err := readServe(append(slices.Clone(base), "--client-cert-file", none), true); err == nil {
		t.Error("offline takes a certificate alone")
	}
	// Every URL flag's server takes a header.
	for _, args := range [][]string{
		{"--loki", "http://s.example:3100", "--prometheus", prom, "--loki-loaded-rules"},
		{"--ruler", "http://s.example:3100/prometheus/config/v1/rules", "--prometheus", prom},
		{"--grafana", "http://s.example:3100", "--prometheus", prom},
		{"--rules", rules, "--prometheus", prom, "--check-grafana", "http://s.example:3100"},
		{"--rules", rules, "--prometheus", prom, "--alertmanager-config", "http://s.example:3100/api/v1/alerts"},
		{"--rules", rules, "--prometheus", prom, "--oidc-issuer", "https://s.example:3100", "--oidc-client-id", "shop", "--external-url", "http://localhost:8080", "--admins", "ana@example.com"},
	} {
		origin := "http://s.example:3100"
		if slices.Contains(args, "--oidc-issuer") {
			origin = "https://s.example:3100"
		}
		if _, err := readServe(append(args, "--header-file", origin+"=X-Id="+id), false); err != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
	sf := []string{"--prometheus", prom, "--header-file", prom + "=X-Id=" + id}
	if f, err := parseSuggestFlags(sf); err != nil || len(f.headers) != 1 {
		t.Errorf("impact suggest: %v", err)
	}
	if _, err := parseSuggestFlags([]string{"--prometheus", prom, "--header-file", "http://o.example=X-Id=" + id}); err == nil {
		t.Error("impact suggest takes a header for another server")
	}
}

func TestChartHeaders(t *testing.T) {
	parallel(t)
	base := []string{"--set", "mode=serve", "--set", "prometheus.url=https://prometheus:9090", "--set", "rules.loaded=true"}
	one := []string{"--set", "requestHeaders[0].url=https://prometheus:9090", "--set", "requestHeaders[0].name=X-Client-Id",
		"--set", "requestHeaders[0].secret.name=gw", "--set", "requestHeaders[0].secret.key=id"}
	m, _ := render(t, slices.Concat(base, one, []string{"--set", "clientCertSecret.name=cc"})...)
	args := m.args(t)
	for _, want := range []string{"--client-cert-file=/var/run/lapilli/client-cert/tls.crt", "--client-key-file=/var/run/lapilli/client-cert/tls.key",
		"--header-file=https://prometheus:9090=X-Client-Id=/var/run/lapilli/header/0/value"} {
		if !slices.Contains(args, want) {
			t.Errorf("no %s in %v", want, args)
		}
	}
	if mounts, vols := podFiles(m); mounts["client-cert"] != "/var/run/lapilli/client-cert" || vols["client-cert"] != "secret cc" ||
		mounts["header-0"] != "/var/run/lapilli/header/0" || vols["header-0"] != "secret gw" {
		t.Errorf("volumes: %v %v", mounts, vols)
	}
	m, _ = render(t, base...)
	if a := strings.Join(m.args(t), " "); strings.Contains(a, "--client-") || strings.Contains(a, "--header-file") {
		t.Errorf("by default: %s", a)
	}
	cron := []string{"--set", "prometheus.url=https://prometheus:9090", "--set", "impact=up", "--set", "rules.loaded=true"}
	out, err := helmTemplate(t, slices.Concat(cron, one, []string{"--set", "clientCertSecret.name=cc", "--set", "clientCertSecret.certKey=c.pem", "--set", "clientCertSecret.keyKey=k.pem"})...)
	for _, want := range []string{`--client-cert-file=/var/run/lapilli/client-cert/c.pem`, `--client-key-file=/var/run/lapilli/client-cert/k.pem`,
		`--header-file=https://prometheus:9090=X-Client-Id=/var/run/lapilli/header/0/value`, `- key: "k.pem"`, `secretName: "gw"`} {
		if err != nil || !strings.Contains(out, want) {
			t.Errorf("the cronjob: %v, no %s", err, want)
		}
	}
	if strings.Contains(out, "subPath") {
		t.Error("a subPath, which a rotated Secret never reaches")
	}
	set := func(kv ...string) []string {
		var out []string
		for _, x := range kv {
			out = append(out, "--set", x)
		}
		return out
	}
	for _, c := range []struct {
		set  []string
		want string
	}{
		{set("clientCertSecret=cc"), "clientCertSecret is"},
		{set("clientCertSecret.secretName=cc"), "has name, certKey and keyKey"},
		{set("clientCertSecret.name=7"), "is a string"},
		{set("clientCertSecret.name=cc", "clientCertSecret.certKey=a", "clientCertSecret.keyKey=a"), "two keys"},
		{set("requestHeaders=gw"), "requestHeaders is a list"},
		{set("requestHeaders.url=x"), "requestHeaders is a list"},
		{set("requestHeaders={gw}"), "requestHeaders[0] is"},
		{append(slices.Clone(one), set("requestHeaders[0].value=v")...), "a header has url, name and secret"},
		{append(slices.Clone(one), set("requestHeaders[0].url=https://p/a?x")...), "requestHeaders[0].url"},
		{append(slices.Clone(one), set("requestHeaders[0].url=https://u@p")...), "requestHeaders[0].url"},
		{append(slices.Clone(one), set("requestHeaders[0].name=X Id")...), "requestHeaders[0].name"},
		{append(slices.Clone(one), set("requestHeaders[0].secret=gw")...), "requestHeaders[0].secret is"},
		{append(slices.Clone(one), set("requestHeaders[0].secret.path=v")...), "secret has name and key"},
		{set("requestHeaders[0].url=https://p", "requestHeaders[0].name=X"), "requestHeaders[0].secret is"},
	} {
		if out, err := helmTemplate(t, slices.Concat(cron, c.set)...); err == nil || !strings.Contains(out, c.want) {
			t.Errorf("%v: %v, want %q\n%s", c.set, err, c.want, out)
		}
	}
}
