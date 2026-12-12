package verdict

import (
	"context"
	"testing"

	"lapilli.dev/internal/rules"
)

func grafanaRecording(t *testing.T, instant string) []rules.Recording {
	t.Helper()
	var rec []rules.Recording
	_, err := rules.FromDocsRecorded(context.Background(), []rules.Doc{{Source: "g.yaml", Data: []byte(`apiVersion: 1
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
          - {refId: A, datasourceUid: prom, relativeTimeRange: {from: 600, to: 0}, model: {expr: "sum(rate(x[5m]))", instant: ` + instant + `}}
`)}}, &rec)
	if err != nil || len(rec) != 1 {
		t.Fatalf("%v %d", err, len(rec))
	}
	return rec
}

// A Grafana recording rule whose instant is "true" and not true is changed.
func TestRecordingChangesSeesHowAGrafanaRuleIsWritten(t *testing.T) {
	if got := RecordingChanges(grafanaRecording(t, "true"), grafanaRecording(t, `"true"`)); len(got) != 1 || got[0].Change != "changed" {
		t.Errorf("%+v", got)
	}
	if got := RecordingChanges(grafanaRecording(t, "true"), grafanaRecording(t, "true")); len(got) != 0 {
		t.Errorf("the same rule read twice: %+v", got)
	}
}
