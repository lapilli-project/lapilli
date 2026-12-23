package ledger

import (
	"context"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/response"
)

// A firing that carries --rollout-labels' names is judged by the changes of
// what they name, judged again by those a later run brings, and judged again
// when the names change.
func TestRespondRolloutLabels(t *testing.T) {
	ctx := context.Background()
	l := open(t, time.UTC)
	names := response.RolloutLabels{"namespace": "exported_namespace", "pod": "exported_pod"}
	o := opts
	o.RolloutLabels = names
	at := t0.Add(24 * time.Hour)
	cart := response.Workload{Namespace: "shop", Kind: "Deployment", Name: "cart"}
	web := response.Workload{Namespace: "shop", Kind: "Deployment", Name: "web"}
	owners := map[response.Pod]response.Workload{{Namespace: "shop", Name: "web-1"}: web}
	fs := []firing.Firing{
		firingOf("by-label", "monitoring", map[string]string{"exported_namespace": "shop", "deployment": "cart"}, at, 180),
		firingOf("by-pod", "monitoring", map[string]string{"exported_namespace": "shop", "pod": "ksm-0", "exported_pod": "web-1"}, at, 180),
	}
	read := func(from, to time.Time, changes ...response.Change) *response.Rollouts {
		span := []response.Span{{From: from, To: to}}
		return &response.Rollouts{Labels: names, Owners: owners, Changes: changes,
			Coverage: map[response.Workload][]response.Span{cart: span, web: span}}
	}
	kinds := func(want response.Type, when string) {
		t.Helper()
		if err := l.JudgePending(ctx, o); err != nil {
			t.Fatal(err)
		}
		for name, k := range respKeptOf(t, l) {
			if k.response != int(want) {
				t.Errorf("%s: %s: %+v, want %v", when, name, k, want)
			}
		}
	}
	if err := l.Record(ctx, Found{From: t0, To: at.Add(time.Hour), Firings: fs, Rollouts: read(t0, at.Add(time.Hour)),
		Run: Run{Kind: "test", Started: t0, Finished: t0, From: t0, To: at.Add(time.Hour)}}, o); err != nil {
		t.Fatal(err)
	}
	kinds(response.None, "before")
	// The next run starts after the firings did, and brings rollouts made
	// while they were on.
	rolled := func(w string) response.Change {
		return response.Change{Kind: response.Rollout, At: at.Add(2 * time.Hour), Namespace: "shop", WorkloadKind: "Deployment", Workload: w}
	}
	if err := l.Record(ctx, Found{From: at.Add(time.Hour), To: at.Add(3 * time.Hour), Rollouts: read(at.Add(time.Hour), at.Add(3*time.Hour), rolled("cart"), rolled("web")),
		Run: Run{Kind: "test", Started: t0, Finished: t0, From: at.Add(time.Hour), To: at.Add(3 * time.Hour)}}, o); err != nil {
		t.Fatal(err)
	}
	kinds(response.Changed, "after the rollouts")
	for _, x := range []struct {
		names response.RolloutLabels
		want  response.Type
	}{{nil, response.None}, {names, response.Changed}} {
		o.RolloutLabels = x.names
		if err := l.JudgeAll(ctx, o, func(float64) {}); err != nil {
			t.Fatal(err)
		}
		kinds(x.want, "judged again")
	}
}
