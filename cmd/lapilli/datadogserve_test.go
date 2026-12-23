package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const ddAlarm = "dd=https://api.datadoghq.com"

// lapilli serve takes --datadog with an --alarms of the same site, and
// verdict takes such an --alarms with --datadog: what doesn't agree is
// refused at the start, and so is a key file missing.
func TestDatadogServeFlags(t *testing.T) {
	alone(t)
	keys := ddKeys(t)
	with := func(a ...string) []string { return append(slices.Clone(keys), a...) }
	missing := []string{"--datadog", "https://api.datadoghq.com", "--datadog-token-file", filepath.Join(t.TempDir(), "none"), "--alarms", ddAlarm}
	for name, c := range map[string]struct {
		cmd  string
		args []string
		code int
		want string
	}{
		"alarms alone":         {"serve", []string{"--alarms", ddAlarm}, 2, "goes with --datadog"},
		"alarms alone, run":    {"verdict", []string{"--alarms", ddAlarm, "--impact", "up == 0", "--prometheus", "http://p"}, 2, "goes with --datadog"},
		"no alarms":            {"serve", with("--prometheus", "http://p", "--rules", "r.yaml"), 2, "--alarms SOURCE=URL"},
		"another site":         {"serve", with("--alarms", "dd=https://api.datadoghq.eu"), 2, "give the same URL"},
		"another site, run":    {"verdict", with("--alarms", "dd=https://api.datadoghq.eu", "--incidents", "i.yaml"), 2, "give the same URL"},
		"two sources":          {"serve", with("--alarms", ddAlarm, "--alarms", "other=https://api.datadoghq.com/"), 2, "one source"},
		"no key files":         {"serve", []string{"--datadog", "https://api.datadoghq.com", "--alarms", ddAlarm}, 2, "--datadog-api-key-file"},
		"a flag alone":         {"serve", []string{"--datadog-step", "10s", "--prometheus", "http://p", "--rules", "r.yaml"}, 2, "goes with --datadog"},
		"key file missing":     {"serve", missing, 1, "none"},
		"rules in PromQL need": {"serve", with("--alarms", ddAlarm, "--rules", "r.yaml"), 2, "--prometheus"},
	} {
		var out, errs strings.Builder
		if code := run(append([]string{c.cmd}, c.args...), &out, &errs); code != c.code || !strings.Contains(errs.String(), c.want) {
			t.Errorf("%s: %d, want %d and %q\n%s", name, code, c.code, c.want, errs.String())
		}
	}
	// Monitors alone need no history.
	st, err := readServe(with("--alarms", ddAlarm, "--datadog-step", "20s"), false)
	if err != nil {
		t.Fatal(err)
	}
	if st.cfg.DatadogStep.Seconds() != 20 || st.cfg.Datadog != nil {
		t.Errorf("the step %s; the client is made as serve starts: %v", st.cfg.DatadogStep, st.cfg.Datadog)
	}
	if err := st.f.datadogInto(&st.cfg); err != nil || st.cfg.Datadog == nil {
		t.Error(err)
	}
	// preflight --offline reads no key.
	if _, err := readServe(missing, true); err != nil {
		t.Errorf("offline: %v", err)
	}
}

// verdict reads the monitors with --alarms and replays them, with no
// --rules and no --prometheus.
func TestDatadogVerdictAlarms(t *testing.T) {
	inc := write(t, "incidents.yaml", "incidents:\n  - {id: INC-1, title: x, start: \"2026-11-01T02:10:00Z\", end: \"2026-11-01T02:50:00Z\"}\n")
	d := &ddStand{}
	code, out, errs := ddRun(t, d, append(ddKeys(t), "--alarms", ddAlarm, "--incidents", inc)...)
	if code != 0 || !strings.Contains(out, "Checkout latency") || d.posts == 0 {
		t.Errorf("exit %d, %d queries\n%s\n%s", code, d.posts, out, errs)
	}
}

// lapilli preflight reads the monitors with serve's flags, through its
// allowlist, and counts what the runs ask of Datadog.
func TestDatadogPreflight(t *testing.T) {
	alone(t)
	d := &ddStand{}
	datadogTransport = d
	t.Cleanup(func() { datadogTransport = nil })
	var out, errs strings.Builder
	run(append([]string{"preflight", "--json", "--ledger", t.TempDir(), "--alarms", ddAlarm}, ddKeys(t)...), &out, &errs)
	for _, want := range []string{`"datadog":`, `"alarms:dd": 1`, "1 can be replayed"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q:\n%s\n%s", want, out.String(), errs.String())
		}
	}
	if d.posts != 0 || d.gets != 0 {
		t.Errorf("preflight asked %d queries and %d types", d.posts, d.gets)
	}
}
