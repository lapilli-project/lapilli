package main

import (
	"slices"
	"strings"
	"testing"
)

// The chart renders --ledger-copies, right after --ledger, for a SQLite
// ledger on a claim, as many as serve.ledger.copiesBeforeUpgrade says, 1 by
// default, left out too (a values file kept from before, as --reuse-values
// keeps it, has no such key); with an emptyDir or Postgres it renders
// nothing, and a number below 0 is refused.
func TestChartLedgerCopies(t *testing.T) {
	parallel(t)
	copies := func(args []string) []string {
		var out []string
		for _, a := range args {
			if strings.HasPrefix(a, "--ledger-copies") {
				out = append(out, a)
			}
		}
		return out
	}
	for _, c := range []struct {
		name   string
		values []string
		want   []string
	}{
		{"by default", nil, []string{"--ledger-copies=1"}},
		{"left out", []string{"--set", "serve.ledger.copiesBeforeUpgrade=null"}, []string{"--ledger-copies=1"}},
		{"none", []string{"--set", "serve.ledger.copiesBeforeUpgrade=0"}, []string{"--ledger-copies=0"}},
		{"left out as an empty string", []string{"--set-string", "serve.ledger.copiesBeforeUpgrade="}, []string{"--ledger-copies=1"}},
		{"three, as a string", []string{"--set-string", "serve.ledger.copiesBeforeUpgrade=3"}, []string{"--ledger-copies=3"}},
		{"none, as a string", []string{"--set-string", "serve.ledger.copiesBeforeUpgrade=0"}, []string{"--ledger-copies=0"}},
		{"three", []string{"--set", "serve.ledger.copiesBeforeUpgrade=3"}, []string{"--ledger-copies=3"}},
		{"a claim of its own", []string{"--set", "serve.ledger.existingClaim=ledger"}, []string{"--ledger-copies=1"}},
		{"an emptyDir", []string{"--set", "serve.ledger.persistence=false"}, nil},
		{"an emptyDir, copies given", []string{"--set", "serve.ledger.persistence=false", "--set", "serve.ledger.copiesBeforeUpgrade=2"}, nil},
		{"Postgres", []string{"--set", "serve.ledger.postgres.secret.name=ledger-db"}, nil},
		{"Postgres, copies given", []string{"--set", "serve.ledger.postgres.secret.name=ledger-db", "--set", "serve.ledger.copiesBeforeUpgrade=2"}, nil},
	} {
		m, _ := render(t, append(slices.Clone(serveValues), c.values...)...)
		args := m.args(t)
		if got := copies(args); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
		if c.want != nil {
			i := slices.Index(args, "--ledger=/var/lib/lapilli")
			if i < 0 || args[i+1] != c.want[0] {
				t.Errorf("%s: --ledger-copies isn't right after --ledger: %v", c.name, args)
			}
		}
	}
	out, err := helmTemplate(t, append(slices.Clone(serveValues), "--set", "serve.ledger.copiesBeforeUpgrade=-1")...)
	if err == nil || !strings.Contains(out, "0 or more") {
		t.Errorf("-1: %v\n%s", err, out)
	}
	for _, v := range []string{"abc", "1.5", "-1", "1e3", "99999999999"} {
		out, err = helmTemplate(t, append(slices.Clone(serveValues), "--set-string", "serve.ledger.copiesBeforeUpgrade="+v)...)
		if err == nil || !strings.Contains(out, "how many copies to keep") || strings.Contains(out, "--ledger-copies=") {
			t.Errorf("%q: want a refusal: %v\n%s", v, err, out)
		}
	}
}

// Going back to a copy (docs/upgrading.md, the chart's README) is
// extraArgs: ["--ledger=/var/lib/lapilli/before-schema-NNN"], which stands
// on two facts that release after release has to keep, and this pins: the
// chart renders extraArgs after its own --ledger, and serve takes the last
// --ledger it is given.
func TestChartGoingBackToACopy(t *testing.T) {
	parallel(t)
	const back = "--ledger=/var/lib/lapilli/before-schema-035"
	m, _ := render(t, append(slices.Clone(serveValues), "--set", "extraArgs={"+back+"}")...)
	args := m.args(t)
	first := slices.Index(args, "--ledger=/var/lib/lapilli")
	last := slices.Index(args, back)
	if first < 0 || last < 0 || last <= first {
		t.Fatalf("extraArgs isn't after --ledger: %v", args)
	}
	if args[len(args)-1] != back {
		t.Errorf("extraArgs aren't the last: %v", args)
	}
	st, err := readServe(args[1:], true)
	if err != nil {
		t.Fatal(err)
	}
	if st.cfg.Ledger != "/var/lib/lapilli/before-schema-035" {
		t.Errorf("the ledger serve opens is %q", st.cfg.Ledger)
	}
}

// serve takes the last --ledger it is given, in either form: the one that
// going back to a copy relies on.
func TestServeLastLedgerWins(t *testing.T) {
	parallel(t)
	base := []string{"--rules", "rules.yaml", "--prometheus", "http://x"}
	for _, args := range [][]string{
		{"--ledger=/a", "--ledger=/b"},
		{"--ledger", "/a", "--ledger", "/b"},
		{"--ledger=/a", "--ledger", "/b"},
	} {
		st, err := readServe(append(slices.Clone(base), args...), true)
		if err != nil || st.cfg.Ledger != "/b" {
			t.Errorf("%v: %q %v, want /b", args, st.cfg.Ledger, err)
		}
	}
}

// serve's pod has a startup probe on /healthz, so that the liveness probe
// doesn't kill a pod that is copying and upgrading a ledger: 180 failures
// of 10 seconds by default, serve.startupProbe.failureThreshold otherwise.
func TestChartStartupProbe(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		values []string
		want   int
	}{
		{nil, 180},
		{[]string{"--set", "serve.startupProbe.failureThreshold=600"}, 600},
	} {
		m, _ := render(t, append(slices.Clone(serveValues), c.values...)...)
		probe := func(which string, key string) any {
			return dig(m["Deployment/ops-lapilli"], "spec", "template", "spec", "containers", 0, which, key)
		}
		if probe("startupProbe", "failureThreshold") != c.want || probe("startupProbe", "periodSeconds") != 10 ||
			dig(probe("startupProbe", "httpGet"), "path") != "/healthz" || dig(probe("startupProbe", "httpGet"), "port") != "metrics" {
			t.Errorf("%v: the startup probe is %v", c.values, probe("startupProbe", "failureThreshold"))
		}
		if dig(probe("livenessProbe", "httpGet"), "path") != "/healthz" {
			t.Errorf("the liveness probe: %v", probe("livenessProbe", "httpGet"))
		}
	}
}
