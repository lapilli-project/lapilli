package verdict

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/firing"
	"lapilli.dev/internal/nrql"
	"lapilli.dev/internal/rules"
)

// A New Relic condition's firings are tied to its rules by its ID and
// priority, read live or from a file, and take the priority's severity.
func TestAlarmHistoryNewRelic(t *testing.T) {
	rule := func(id, name, priority string) rules.Rule {
		return rules.Rule{Name: name, Cloud: rules.CloudNewRelic, Labels: map[string]string{"severity": priority},
			NRQL: &nrql.Condition{ID: id, Priority: priority}}
	}
	told := rule("3", "latency [policy 9]", "critical")
	told.Alert = "latency"
	planned := rule("", "not created yet", "critical")
	unsupported := rule("4", "anomaly", "critical")
	unsupported.Unsupported = "it is an anomaly condition"
	known := []rules.Rule{rule("1", "errors", "critical"), rule("1", "errors", "warning"), told, planned, unsupported}
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	fired := func(name, id, severity string) firing.Firing {
		l := map[string]string{"severity": severity}
		if id != "" {
			l[AlarmIDLabel] = id
		}
		return firing.Firing{Rule: name, Labels: l, Start: at}
	}
	var got []string
	for _, f := range AlarmHistory(known, []firing.Firing{
		fired("errors", "1", "critical"),
		fired("errors", "1", "high"),    // the warning's, as New Relic may write it
		fired("errors", "1", "warning"), // and so
		fired("errors", "1", "low"),     // neither's
		fired("renamed since", "3", "critical"),
		fired("latency", "", "critical"),
		fired("not created yet", "77", "critical"),
		fired("anomaly", "4", "critical"),
	}) {
		got = append(got, fmt.Sprintf("%s/%s%s", f.Rule, f.Labels["severity"], f.Labels[AlarmIDLabel]))
	}
	want := "errors/critical errors/warning errors/warning latency [policy 9]/critical latency [policy 9]/critical not created yet/critical"
	if strings.Join(got, " ") != want {
		t.Errorf("%q", got)
	}
}

// A New Relic report says what its replay can't see, and not that it is
// late.
func TestUnseenNewRelic(t *testing.T) {
	r := rules.Rule{Name: "errors", Cloud: rules.CloudNewRelic, KeptFrom: "2026-12-05", FacetsCut: true,
		NRQL: &nrql.Condition{Expiration: time.Minute, OpenOnExpiration: true}}
	rep := Judge([]rules.Rule{r}, nil, nil, Options{})
	var b strings.Builder
	if err := Text(&b, rep, time.UTC); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1 rules are New Relic conditions", "loss of signal", "more facets", "before 2026-12-05"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("want %q in\n%s", want, b.String())
		}
	}
	if strings.Contains(b.String(), "cloud's own metrics") {
		t.Error("late said of New Relic")
	}
	for _, u := range r.Unseen() {
		if UnseenText(u) == u {
			t.Errorf("no text for %s", u)
		}
	}
}
