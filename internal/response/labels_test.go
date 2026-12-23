package response

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"
)

// changing is a history with a rollout, a rollback, a scale, a StatefulSet's
// and a DaemonSet's rollout, and pods, under kube-state-metrics' own names.
func changing() []fake {
	owner := func(rs string) fake {
		return fake{metric: "kube_replicaset_owner", labels: lb("namespace", "shop", "replicaset", rs, "owner_kind", "Deployment", "owner_name", "web", "owner_is_controller", "true"), vals: []float64{1}}
	}
	rs := func(metric, name string, vals ...float64) fake {
		return fake{metric: metric, labels: lb("namespace", "shop", "replicaset", name), vals: vals}
	}
	pod := func(name, kind, of string) fake {
		return fake{metric: "kube_pod_owner", labels: lb("namespace", "shop", "pod", name, "owner_kind", kind, "owner_name", of, "owner_is_controller", "true"), vals: []float64{1}}
	}
	return []fake{
		owner("web-7d4"), owner("web-6c1"),
		rs("kube_replicaset_created", "web-7d4", unix(stepAt(120))),
		rs("kube_replicaset_created", "web-6c1", unix(t0.Add(-24*time.Hour))),
		rs("kube_replicaset_spec_replicas", "web-6c1", append(zeros(181), 3)...),
		rs("kube_replicaset_spec_replicas", "web-7d4", append(zeros(121), 3)...),
		{metric: "kube_deployment_spec_replicas", labels: lb("namespace", "shop", "deployment", "web"), vals: append(repeat(2, 60), 4)},
		{metric: "kube_statefulset_replicas", labels: lb("namespace", "shop", "statefulset", "db"), vals: append(repeat(3, 90), 5)},
		{metric: "kube_statefulset_status_update_revision", labels: lb("namespace", "shop", "statefulset", "db", "revision", "db-aaa"), vals: repeat(1, 150), stop: true},
		{metric: "kube_statefulset_status_update_revision", labels: lb("namespace", "shop", "statefulset", "db", "revision", "db-bbb"), vals: []float64{1}, from: 150},
		{metric: "kube_daemonset_metadata_generation", labels: lb("namespace", "shop", "daemonset", "agent"), vals: append(repeat(1, 200), 2)},
		pod("web-7d4-abc", "ReplicaSet", "web-7d4"), pod("db-0", "StatefulSet", "db"),
	}
}

// scraped is series under the names n gives, with the scrape target's own
// labels under the names they took the place of.
func scraped(series []fake, n RolloutLabels, target map[string]string) []fake {
	out := slices.Clone(series)
	for i, f := range out {
		l := map[string]string{}
		maps.Copy(l, target)
		for k, v := range f.labels {
			l[n.label(k)] = v
		}
		out[i].labels = l
	}
	return out
}

var exported = RolloutLabels{"namespace": "exported_namespace", "pod": "exported_pod"}

var everyName = RolloutLabels{"namespace": "k8s_ns", "pod": "k8s_pod", "replicaset": "rs_name", "deployment": "dep", "statefulset": "sts", "daemonset": "ds"}

func TestReadRolloutsLabels(t *testing.T) {
	to := t0.Add(6 * time.Hour)
	pods := []Pod{{"shop", "web-7d4-abc"}, {"shop", "db-0"}}
	read := func(n RolloutLabels, series []fake) *Rollouts {
		s := &standIn{t: t, series: series}
		r, err := n.ReadRollouts(context.Background(), s.client(), t0, to, time.Minute, []string{"shop"}, pods)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	want := read(nil, changing())
	kinds := map[Kind]int{}
	for _, c := range want.Changes {
		kinds[c.Kind]++
	}
	if kinds[Rollout] != 3 || kinds[Rollback] != 1 || kinds[Scale] != 2 || len(want.Owners) != 2 {
		t.Fatalf("under its own names: %v %v", kinds, want.Owners)
	}
	for name, c := range map[string]struct {
		n      RolloutLabels
		target map[string]string
	}{
		"not honor_labels": {exported, lb("namespace", "monitoring", "pod", "kube-state-metrics-0")},
		"every name":       {everyName, lb("namespace", "monitoring", "pod", "kube-state-metrics-0")},
		"changed places":   {RolloutLabels{"namespace": "pod", "pod": "namespace"}, nil},
	} {
		series := scraped(changing(), c.n, c.target)
		got := read(c.n, series)
		if !reflect.DeepEqual(got.Changes, want.Changes) || !reflect.DeepEqual(got.Coverage, want.Coverage) || !reflect.DeepEqual(got.Owners, want.Owners) || got.Refused != 0 {
			t.Errorf("%s:\n got %+v %v %v\nwant %+v %v %v", name, got.Changes, got.Coverage, got.Owners, want.Changes, want.Coverage, want.Owners)
		}
		if got := read(nil, series); len(got.Changes) != 0 || len(got.Owners) != 0 {
			t.Errorf("%s, without the names: %+v %v", name, got.Changes, got.Owners)
		}
	}
}

// The queries, byte for byte, without the names and with them.
func TestReadRolloutsQueries(t *testing.T) {
	for _, c := range []struct {
		n    RolloutLabels
		want []string
	}{
		{nil, plainQueries},
		{exported, exportedQueries},
	} {
		s := &standIn{t: t, series: scraped(changing(), c.n, nil)}
		if _, err := c.n.ReadRollouts(context.Background(), s.client(), t0, t0.Add(6*time.Hour), time.Minute, []string{"shop"}, []Pod{{"shop", "db-0"}}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(s.asked, c.want) {
			t.Errorf("%v asked:\n%q", c.n, s.asked)
		}
	}
}

var plainQueries = []string{
	`last_over_time(kube_replicaset_owner{namespace=~"shop",owner_kind="Deployment"}[21660s])`,
	`last_over_time(kube_replicaset_created{namespace=~"shop"}[21660s])`,
	`max by (namespace, owner_name) (kube_replicaset_owner{namespace=~"shop",owner_kind="Deployment",owner_is_controller!="false"} and on (namespace, replicaset) kube_replicaset_spec_replicas{namespace=~"shop"})`,
	`(max_over_time(kube_replicaset_spec_replicas{namespace=~"shop"}[21660s]) > 0) and (min_over_time(kube_replicaset_spec_replicas{namespace=~"shop"}[21660s]) == 0)`,
	`count by (namespace, replicaset) (last_over_time(kube_replicaset_spec_replicas{namespace=~"shop"}[21660s]))`,
	`kube_replicaset_spec_replicas{namespace="shop",replicaset=~"web-6c1|web-7d4"}`,
	`last_over_time(kube_horizontalpodautoscaler_info{namespace=~"shop"}[21660s])`,
	`count(last_over_time(kube_horizontalpodautoscaler_info{}[21660s]))`,
	`kube_deployment_spec_replicas{namespace=~"shop"}`,
	`kube_statefulset_replicas{namespace=~"shop"}`,
	`kube_statefulset_status_update_revision{namespace=~"shop"}`,
	`kube_daemonset_metadata_generation{namespace=~"shop"}`,
	`last_over_time(kube_pod_owner{namespace=~"shop",pod=~"db-0"}[21660s])`,
}

var exportedQueries = []string{
	`last_over_time(kube_replicaset_owner{exported_namespace=~"shop",owner_kind="Deployment"}[21660s])`,
	`last_over_time(kube_replicaset_created{exported_namespace=~"shop"}[21660s])`,
	`max by (exported_namespace, owner_name) (kube_replicaset_owner{exported_namespace=~"shop",owner_kind="Deployment",owner_is_controller!="false"} and on (exported_namespace, replicaset) kube_replicaset_spec_replicas{exported_namespace=~"shop"})`,
	`(max_over_time(kube_replicaset_spec_replicas{exported_namespace=~"shop"}[21660s]) > 0) and (min_over_time(kube_replicaset_spec_replicas{exported_namespace=~"shop"}[21660s]) == 0)`,
	`count by (exported_namespace, replicaset) (last_over_time(kube_replicaset_spec_replicas{exported_namespace=~"shop"}[21660s]))`,
	`kube_replicaset_spec_replicas{exported_namespace="shop",replicaset=~"web-6c1|web-7d4"}`,
	`last_over_time(kube_horizontalpodautoscaler_info{exported_namespace=~"shop"}[21660s])`,
	`count(last_over_time(kube_horizontalpodautoscaler_info{}[21660s]))`,
	`kube_deployment_spec_replicas{exported_namespace=~"shop"}`,
	`kube_statefulset_replicas{exported_namespace=~"shop"}`,
	`kube_statefulset_status_update_revision{exported_namespace=~"shop"}`,
	`kube_daemonset_metadata_generation{exported_namespace=~"shop"}`,
	`last_over_time(kube_pod_owner{exported_namespace=~"shop",exported_pod=~"db-0"}[21660s])`,
}

// What a firing is about is told by the names given where it carries them,
// else by the plain ones, as alerts on other metrics do.
func TestRolloutLabelsFiring(t *testing.T) {
	web, db := Workload{"shop", KindDeployment, "web"}, Workload{"shop", KindStatefulSet, "db"}
	cs := NewChangeSet(t0, t0.Add(time.Hour))
	cs.Labels = exported
	cs.AddRollouts(&Rollouts{
		Owners:   map[Pod]Workload{{"shop", "web-1"}: web, {"monitoring", "ksm-0"}: db, {"shop", "ksm-0"}: db},
		Coverage: map[Workload][]Span{web: {{From: t0, To: t0.Add(time.Hour)}}},
		Changes:  []Change{{Kind: Rollout, At: t0.Add(time.Minute), Namespace: "shop", WorkloadKind: KindDeployment, Workload: "web"}},
	})
	for name, c := range map[string]struct {
		labels map[string]string
		want   []Workload
	}{
		"both renamed":        {lb("namespace", "monitoring", "pod", "ksm-0", "exported_namespace", "shop", "exported_pod", "web-1"), []Workload{web}},
		"plain":               {lb("namespace", "shop", "pod", "web-1"), []Workload{web}},
		"a workload's label":  {lb("namespace", "monitoring", "exported_namespace", "shop", "deployment", "web"), []Workload{web}},
		"the scraper's pod":   {lb("namespace", "monitoring", "pod", "ksm-0", "exported_namespace", "shop"), nil},
		"pod renamed alone":   {lb("namespace", "shop", "pod", "ksm-0", "exported_pod", "web-1"), []Workload{web}},
		"no plain namespace":  {lb("exported_namespace", "shop", "pod", "web-1"), []Workload{web}},
		"the same namespaces": {lb("exported_namespace", "shop", "namespace", "shop", "pod", "web-1"), []Workload{web}},
	} {
		if got := cs.workloads(c.labels, nil); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	f := lb("namespace", "monitoring", "exported_namespace", "shop", "exported_pod", "web-1")
	if len(cs.Matching(f, nil, t0, t0.Add(time.Hour))) != 1 || !cs.Known(f, nil, t0, t0.Add(time.Hour)) {
		t.Error("the firing's change isn't found, or isn't known")
	}
	// A deploy is tied by the labels as they are.
	if p := cs.Labels.Pod(lb("exported_pod", "a")); p != "a" {
		t.Errorf("pod %q", p)
	}
}

func TestRolloutLabelsChecks(t *testing.T) {
	n := RolloutLabels{}
	for _, c := range [][2]string{{"owner_name", "x"}, {"job", "x"}, {"namespace", "owner_name"}, {"pod", "__name__"}, {"replicaset", "revision"}} {
		if err := n.Add(c[0], c[1]); err == nil {
			t.Errorf("%v was taken", c)
		}
	}
	if err := n.Add("namespace", "namespace"); err != nil || n.Check() != nil || n.Renamed() != nil {
		t.Errorf("a name as itself: %v %v %v", err, n.Check(), n.Renamed())
	}
	if n.Add("namespace", "other") == nil {
		t.Error("a name named twice was taken")
	}
	for _, two := range []RolloutLabels{{"namespace": "a", "pod": "a"}, {"namespace": "pod"}, {"deployment": "statefulset"}} {
		if two.Check() == nil {
			t.Errorf("%v: two names under one label", two)
		}
	}
}
