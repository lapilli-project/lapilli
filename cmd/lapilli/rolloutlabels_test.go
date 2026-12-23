package main

import (
	"context"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/prom"
)

type rolloutHistory struct{ asked []string }

func (h *rolloutHistory) QueryRange(_ context.Context, expr string, start, end time.Time, _ time.Duration) ([]prom.Series, error) {
	h.asked = append(h.asked, expr)
	if expr == `kube_deployment_spec_replicas{exported_namespace=~"shop"}` {
		return []prom.Series{{Labels: map[string]string{"namespace": "monitoring", "exported_namespace": "shop", "deployment": "web"},
			Samples: []prom.Sample{{T: start, V: 1}, {T: start.Add(time.Minute), V: 2}}}}, nil
	}
	return nil, nil
}

// --rollout-labels reaches verdict's reading of kube-state-metrics and the
// tie of a firing to what was read.
func TestVerdictRolloutLabels(t *testing.T) {
	parallel(t)
	f, err := parseVerdictFlags([]string{"--firings", "f.jsonl", "--rollouts", "--prometheus", "http://p",
		"--rollout-labels", "namespace=exported_namespace, pod=exported_pod", "--rollout-labels=deployment=deployment"})
	if err != nil {
		t.Fatal(err)
	}
	f.opts.From, f.opts.To, f.step = t0, t0.Add(time.Hour), time.Minute
	h := &rolloutHistory{}
	fs := []firing.Firing{{Rule: "R", Start: t0, End: t0.Add(30 * time.Minute), Labels: map[string]string{
		"namespace": "monitoring", "pod": "ksm-0", "exported_namespace": "shop", "exported_pod": "web-1", "deployment": "web"}}}
	if err := f.readResponses(context.Background(), h, fs); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(h.asked, `last_over_time(kube_pod_owner{exported_namespace=~"shop",exported_pod=~"web-1"}[3660s])`) {
		t.Errorf("asked %q", h.asked)
	}
	// With no ReplicaSet series the Deployment's changes aren't known over
	// the firing, but the scale found is on it.
	got := f.opts.Responder.Respond(fs[0], time.Minute, f.opts.To, false, true, "")
	if got.Change == nil || !maps.Equal(got.Change.Labels, map[string]string{"namespace": "shop", "deployment": "web"}) {
		t.Errorf("response: %+v", got)
	}
}

func TestRolloutLabelsFlags(t *testing.T) {
	parallel(t)
	on := []string{"--firings", "f.jsonl", "--rollouts", "--prometheus", "http://p"}
	for _, c := range []struct {
		args []string
		want string // "" for accepted
	}{
		{[]string{"--rollout-labels", "namespace=namespace"}, ""},
		{[]string{"--rollout-labels", "namespace=pod,pod=namespace"}, ""},
		{[]string{"--rollout-labels", " , "}, "want NAME=LABEL"},
		{[]string{"--rollout-labels", "namespace"}, "want NAME=LABEL"},
		{[]string{"--rollout-labels", "namespace=a-b"}, "want NAME=LABEL"},
		{[]string{"--rollout-labels", "owner_name=x"}, `"owner_name" isn't one of namespace, pod`},
		{[]string{"--rollout-labels", "namespace=owner_kind"}, "which is read as itself"},
		{[]string{"--rollout-labels", "namespace=a", "--rollout-labels", "namespace=b"}, "named twice"},
		{[]string{"--rollout-labels", "namespace=a,pod=a"}, "both be read from a"},
		{[]string{"--rollout-labels", "namespace=pod"}, "both be read from pod"},
	} {
		_, err := parseVerdictFlags(append(slices.Clone(on), c.args...))
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%v: %v", c.args, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%v: %v, want %q", c.args, err, c.want)
		}
	}
	if _, err := parseVerdictFlags([]string{"--firings", "f.jsonl", "--deploys", "d.yaml", "--rollout-labels", "pod=p"}); err == nil || !strings.Contains(err.Error(), "goes with --rollouts") {
		t.Errorf("without --rollouts: %v", err)
	}

	rulesFile := write(t, "rules.yaml", "groups: []\n")
	base := []string{"--rules", rulesFile, "--prometheus", "http://127.0.0.1:1"}
	for args, says := range map[string]string{
		"--rollout-labels=pod=p":                             "goes with --rollouts",
		"--rollouts --rollout-labels=namespace=pod":          "both be read from pod",
		"--rollouts --rollout-labels=namespace=exported_one": "",
	} {
		_, err := readServe(append(slices.Clone(base), strings.Fields(args)...), true)
		if says == "" && err != nil || says != "" && (err == nil || !strings.Contains(err.Error(), says)) {
			t.Errorf("serve %s: %v, want %q", args, err, says)
		}
	}
	st, err := readServe(append(base, "--rollouts", "--rollout-labels", "namespace=exported_namespace,pod=pod"), true)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"namespace": "exported_namespace"}
	if !maps.Equal(st.cfg.RolloutLabels, want) || !maps.Equal(st.cfg.Options.RolloutLabels, want) {
		t.Errorf("serve's: %v %v", st.cfg.RolloutLabels, st.cfg.Options.RolloutLabels)
	}
	// preflight takes serve's flags.
	var errs strings.Builder
	if code := run(append([]string{"preflight", "--offline", "--rollout-labels=pod=p"}, base...), io.Discard, &errs); code != 2 || !strings.Contains(errs.String(), "goes with --rollouts") {
		t.Errorf("preflight: exit %d: %s", code, errs.String())
	}
}

// rolloutLabels is --rollout-labels in both modes, a map, passed only when
// set.
func TestChartRolloutLabels(t *testing.T) {
	cron := []string{"--set", "prometheus.url=http://prometheus:9090", "--set", "rules.configMaps={rules}", "--set", "impact=up == 0"}
	for _, mode := range [][]string{serveValues, cron} {
		out, err := helmTemplate(t, mode...)
		if err != nil || strings.Contains(out, "--rollout-labels") {
			t.Errorf("by default: %v\n%s", err, out)
		}
		out, err = helmTemplate(t, append(slices.Clone(mode), "--set", "rollouts=true", "--set", "rolloutLabels.pod=exported_pod", "--set", "rolloutLabels.namespace=exported_namespace")...)
		if err != nil || !strings.Contains(out, `- "--rollout-labels=namespace=exported_namespace,pod=exported_pod"`) {
			t.Errorf("rolloutLabels: %v\n%s", err, out)
		}
	}
	for value, says := range map[string]string{
		"rolloutLabels=namespace":  "rolloutLabels is a map",
		"rolloutLabels={pod}":      "rolloutLabels is a map",
		"rolloutLabels.pod=1":      "rolloutLabels.pod is a label's name",
		"rolloutLabels.pod={a}":    "rolloutLabels.pod is a label's name",
		"rolloutLabels.pod.name=a": "rolloutLabels.pod is a label's name",
	} {
		out, err := helmTemplate(t, append(slices.Clone(serveValues), "--set", value)...)
		if err == nil || !strings.Contains(out, says) {
			t.Errorf("%s: want a refusal: %v\n%s", value, err, out)
		}
	}
}
