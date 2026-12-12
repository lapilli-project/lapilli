package rules

import (
	"context"
	"testing"
)

func grafanaRecordings(t *testing.T, model string) []Recording {
	t.Helper()
	var rec []Recording
	_, err := FromDocsRecorded(context.Background(), []Doc{{Source: "g.yaml", Data: []byte(`apiVersion: 1
groups:
  - orgId: 1
    name: rec
    folder: f
    interval: 1m
    rules:
      - uid: r1
        title: rec1
        record: {metric: errors, from: A, targetDatasourceUid: prom}
        data:
          - refId: A
            datasourceUid: prom
            relativeTimeRange: {from: 600, to: 0}
            model: ` + model + `
`)}}, &rec)
	if err != nil || len(rec) != 1 {
		t.Fatalf("%v %d", err, len(rec))
	}
	return rec[0:1]
}

// A Grafana recording rule written differently, where fmt prints the same
// (true and "true"), is a changed one; the same export read twice is not.
func TestGrafanaRecordingRuleChangeIsSeenByHowItIsWritten(t *testing.T) {
	a := grafanaRecordings(t, `{expr: "sum(rate(x[5m]))", instant: true}`)
	again := grafanaRecordings(t, `{expr: "sum(rate(x[5m]))", instant: true}`)
	b := grafanaRecordings(t, `{expr: "sum(rate(x[5m]))", instant: "true"}`)
	if a[0].Key() != b[0].Key() {
		t.Fatalf("test premise: fmt tells them apart, %q", a[0].Key())
	}
	if a[0].Exactly() != again[0].Exactly() {
		t.Errorf("the same export read twice differs: %q %q", a[0].Exactly(), again[0].Exactly())
	}
	if a[0].Exactly() == b[0].Exactly() {
		t.Errorf("true and \"true\" are the same recording rule")
	}
	if !(Inlining{}).differing(a, b).differ["errors"] {
		t.Errorf("inlining does not see the recording rule changed")
	}
	if (Inlining{}).differing(a, again).differ["errors"] {
		t.Errorf("inlining sees the same recording rule changed")
	}
}

func exactlyPromRule(t *testing.T, labels string) Rule {
	t.Helper()
	got, err := Parse([]byte("groups:\n  - name: shop\n    rules:\n      - alert: CheckoutErrors\n        expr: errors > 5\n        for: 5m\n        labels: " + labels + "\n"))
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %d", err, len(got))
	}
	return got[0]
}

// Labels that LabelKey writes alike are not the same labels.
func TestExactlyTellsLabelsLabelKeyWritesAlike(t *testing.T) {
	for _, c := range [][2]string{
		{`{severity: "page=no"}`, `{"severity=page": "no"}`},
	} {
		x, y := exactlyPromRule(t, c[0]), exactlyPromRule(t, c[1])
		if x.Key() != y.Key() {
			t.Fatalf("test premise: Key tells %s and %s apart", c[0], c[1])
		}
		if x.Exactly() == y.Exactly() {
			t.Errorf("%s and %s are the same rule", c[0], c[1])
		}
	}
	// A NUL does it too, however it came to be in a value.
	x := Rule{Name: "r", Labels: map[string]string{"a": "x", "severity": "page"}}
	y := Rule{Name: "r", Labels: map[string]string{"a": "x\x00severity=page"}}
	if x.Key() != y.Key() || x.Exactly() == y.Exactly() {
		t.Errorf("NUL in a value: %q %q", x.Exactly(), y.Exactly())
	}
	// Ordinary labels keep what they had.
	r := exactlyPromRule(t, `{severity: page}`)
	if r.Exactly() != r.Whole() {
		t.Errorf("an ordinary rule's Exactly changed: %q", r.Exactly())
	}
}

func TestRecordingExactlyTellsLabelsLabelKeyWritesAlike(t *testing.T) {
	x := Recording{Record: "r", Labels: map[string]string{"severity": "page=no"}}
	y := Recording{Record: "r", Labels: map[string]string{"severity=page": "no"}}
	if x.Key() != y.Key() {
		t.Fatal("test premise")
	}
	if x.Exactly() == y.Exactly() {
		t.Errorf("recording rules with other labels are the same")
	}
}
