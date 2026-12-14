package rules

import (
	"strings"
	"testing"
	"time"
)

// A List of PrometheusRules, as kubectl get -o yaml writes it and as
// kube-prometheus-stack's additionalPrometheusRules renders, is edited in
// the one item that holds the rule.
func TestEditDocList(t *testing.T) {
	const list = `apiVersion: v1
kind: List
items:
  - apiVersion: monitoring.coreos.com/v1
    kind: PrometheusRule
    metadata: {name: a}
    spec:
      groups:
        - name: checkout
          rules:
            - alert: Refunds
              expr: refunds > 5
              for: 2m
  - apiVersion: monitoring.coreos.com/v1
    kind: PrometheusRule
    metadata: {name: b}
    spec:
      groups:
        - name: shop
          rules:
            - alert: Errors
              expr: errors > 5
              for: 2m
`
	after := 15 * time.Minute
	got, err := EditDoc([]byte(list), Edit{Name: "Errors", Group: "shop", For: &after})
	want := strings.TrimSuffix(list, "for: 2m\n") + "for: 15m\n"
	if err != nil || string(got) != want {
		t.Errorf("%v\n%s", err, got)
	}
	// The same rule in two items: which to change is not known.
	two := list + "  - apiVersion: monitoring.coreos.com/v1\n    kind: PrometheusRule\n    spec:\n      groups:\n        - name: shop\n          rules:\n            - alert: Errors\n              expr: errors > 5\n              for: 2m\n"
	if _, err := EditDoc([]byte(two), Edit{Name: "Errors", Group: "shop", For: &after}); err == nil {
		t.Error("edited one of two alike")
	}
}
