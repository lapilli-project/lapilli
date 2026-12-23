package response

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// RolloutLabels are --rollout-labels: the label that kube-state-metrics'
// history, and a firing, has one of rolloutNames under, by that name. A name
// not in it is under its own. nil is every label under its own name.
type RolloutLabels map[string]string

// rolloutNames are the labels of kube-state-metrics that both say which
// object a series is of and can be given another name.
var rolloutNames = []string{"namespace", "pod", "replicaset", "deployment", "statefulset", "daemonset"}

// ownLabels are read under their own names, so none of the others may be.
var ownLabels = []string{"owner_kind", "owner_name", "owner_is_controller", "revision", "scaletargetref_kind", "scaletargetref_name"}

// Add takes one NAME=LABEL entry of --rollout-labels. That LABEL is a
// label's name is the caller's to check.
func (n RolloutLabels) Add(name, label string) error {
	switch {
	case !slices.Contains(rolloutNames, name):
		return fmt.Errorf("%q isn't one of %s", name, strings.Join(rolloutNames, ", "))
	case n[name] != "":
		return fmt.Errorf("%s is named twice", name)
	case slices.Contains(ownLabels, label) || strings.HasPrefix(label, "__"):
		return fmt.Errorf("%s can't be read from %s, which is read as itself", name, label)
	}
	n[name] = label
	return nil
}

// Check refuses two names under one label, a name not given being under its
// own. It is asked once every entry is added: two names may change places.
func (n RolloutLabels) Check() error {
	by := map[string]string{}
	for _, name := range rolloutNames {
		l := n.label(name)
		if other, ok := by[l]; ok {
			return fmt.Errorf("%s and %s would both be read from %s", other, name, l)
		}
		by[l] = name
	}
	return nil
}

// Renamed are the entries that change a name, nil when none does:
// namespace=namespace says nothing.
func (n RolloutLabels) Renamed() RolloutLabels {
	var out RolloutLabels
	for name, l := range n {
		if l != name {
			if out == nil {
				out = RolloutLabels{}
			}
			out[name] = l
		}
	}
	return out
}

func (n RolloutLabels) label(name string) string {
	if l := n[name]; l != "" {
		return l
	}
	return name
}

// read is a series' labels under the names the reader knows: what was under
// a label given is under its name, and what the series had under that name
// (the scrape target's own) is dropped.
func (n RolloutLabels) read(labels map[string]string) map[string]string {
	out := maps.Clone(labels)
	for name, l := range n {
		delete(out, name)
		delete(out, l)
	}
	for name, l := range n {
		if v, ok := labels[l]; ok {
			out[name] = v
		}
	}
	return out
}

// value is what a firing has for name: under the label given where it
// carries that, else under name itself, as alerts on other metrics do.
func (n RolloutLabels) value(labels map[string]string, name string) string {
	if v := labels[n.label(name)]; v != "" {
		return v
	}
	return labels[name]
}

// Namespace is the namespace of what a firing with labels is about.
func (n RolloutLabels) Namespace(labels map[string]string) string {
	return n.value(labels, "namespace")
}

// Pod is the pod of what a firing with labels is about, "" for none. A pod
// label given another name that the firing doesn't carry leaves pod, but not
// where the firing's own namespace differs from the one it is about: that
// pod is then in that other namespace, the scrape target's.
func (n RolloutLabels) Pod(labels map[string]string) string {
	if l := n.label("pod"); l != "pod" {
		if v := labels[l]; v != "" {
			return v
		}
		if own := labels["namespace"]; own != "" && own != n.Namespace(labels) {
			return ""
		}
	}
	return labels["pod"]
}
