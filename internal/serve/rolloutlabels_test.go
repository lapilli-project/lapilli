package serve

import (
	"context"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/verdict"
)

type kubeAsked struct {
	history
	asked []string
}

func (h *kubeAsked) QueryRange(_ context.Context, expr string, _, _ time.Time, _ time.Duration) ([]prom.Series, error) {
	h.asked = append(h.asked, expr)
	return nil, nil
}

// serve reads kube-state-metrics by --rollout-labels, for the namespaces and
// pods the firings carry under them, and judges by them.
func TestServeRolloutLabels(t *testing.T) {
	parallel(t)
	h := &kubeAsked{}
	s, _ := serverWith(t, h, func(c *Config) {
		c.RolloutLabels = map[string]string{"namespace": "exported_namespace", "pod": "exported_pod"}
	})
	ctx := context.Background()
	if o, err := s.options(ctx); err != nil || o.RolloutLabels["pod"] != "exported_pod" {
		t.Errorf("options: %v %v", o.RolloutLabels, err)
	}
	h.asked = nil
	f := firing.Firing{Rule: "R", Start: now.Add(-time.Hour), End: now, Labels: map[string]string{
		"namespace": "monitoring", "pod": "ksm-0", "exported_namespace": "shop", "exported_pod": "web-1"}}
	if _, err := s.rolloutsFor(ctx, now.Add(-2*time.Hour), now, []firing.Firing{f}); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(h.asked, "\n")
	if !strings.Contains(all, `kube_pod_owner{exported_namespace=~"shop",exported_pod=~"web-1"}`) || strings.Contains(all, "monitoring") {
		t.Errorf("asked:\n%s", all)
	}
}

// The names judge every firing again when they change, whatever the order of
// the map, and add nothing to the key when there are none.
func TestRolloutLabelsKey(t *testing.T) {
	two := map[string]string{"namespace": "exported_namespace", "pod": "exported_pod"}
	match := verdict.Options{RolloutMatch: []string{"service"}}
	// As it was before there were names.
	if k := responsesKey(match); k != "RHGDAFCLH" {
		t.Errorf("the key without names: %q", k)
	}
	with := match
	with.RolloutLabels = two
	k := responsesKey(with)
	if k == responsesKey(match) || responsesKey(verdict.Options{RolloutLabels: two}) == "" || strings.ContainsAny(k, "1m") {
		t.Errorf("the key with names: %q", k)
	}
	for range 50 {
		if got := responsesKey(with); got != k {
			t.Fatalf("the map's order changed the key: %q %q", got, k)
		}
	}
	with.RolloutLabels = map[string]string{"namespace": "exported_namespace"}
	if responsesKey(with) == k {
		t.Error("other names, the same key")
	}
}
