package replay

import (
	"context"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// A history of its own type, so that which one is asked can be told.
type named struct{ name string }

func (*named) QueryRange(context.Context, string, time.Time, time.Time, time.Duration) ([]prom.Series, error) {
	return nil, nil
}
func (*named) MetricType(context.Context, string) (string, error) { return "gauge", nil }
func (*named) MaxSamples() int                                    { return 0 }

// promOnly is a history that isn't a Datadog.
type promOnly struct{ History }

func TestHistoriesBesideInEitherOrder(t *testing.T) {
	base := &promOnly{&named{"prometheus"}}
	loki, dd := &named{"loki"}, &named{"datadog"}
	logs := Logs(func(rules.Rule) (History, error) { return loki, nil })
	logql, monitor := rules.Rule{Logs: "loki"}, rules.Rule{Monitor: &rules.Monitor{}}
	for name, h := range map[string]History{
		"logs first":    WithDatadog(WithLogs(base, logs), dd),
		"datadog first": WithLogs(WithDatadog(base, dd), logs),
	} {
		if Base(h) != History(base) {
			t.Errorf("%s: Base is %v", name, Base(h))
		}
		if LogsOf(h) == nil {
			t.Errorf("%s: no Logs", name)
		}
		if got, ok := datadogOf(h); !ok || got != Datadog(dd) {
			t.Errorf("%s: Datadog is %v", name, got)
		}
		for r, want := range map[*rules.Rule]History{&logql: loki, &monitor: dd, {}: base} {
			if got, err := historyFor(h, *r); err != nil || got != want {
				t.Errorf("%s: historyFor(%+v) is %v, %v", name, r, got, err)
			}
		}
		if got, err := asideFor(h, rules.Rule{}, "loki"); err != nil || got != History(loki) {
			t.Errorf("%s: asideFor is %v, %v", name, got, err)
		}
	}
}

func TestHistoriesBesideWithoutOne(t *testing.T) {
	base := &promOnly{&named{"prometheus"}}
	logql, monitor := rules.Rule{Logs: "loki"}, rules.Rule{Monitor: &rules.Monitor{}}
	if Base(base) != History(base) || WithLogs(base, nil) != History(base) || WithDatadog(base, nil) != History(base) {
		t.Error("a bare history isn't itself")
	}
	onlyDatadog := WithDatadog(base, &named{"datadog"})
	onlyLogs := WithLogs(base, func(rules.Rule) (History, error) { return base, nil })
	for _, h := range []History{base, onlyDatadog} {
		if _, err := historyFor(h, logql); err == nil || err.Error() != "it is LogQL, and there is no Loki to ask" {
			t.Errorf("without a Loki: %v", err)
		}
		if _, err := asideFor(h, rules.Rule{}, "loki"); err == nil || err.Error() != "its Loki query beside the condition has no Loki to ask" {
			t.Errorf("beside, without a Loki: %v", err)
		}
	}
	for _, h := range []History{base, onlyLogs} {
		if _, err := historyFor(h, monitor); err != errNoDatadog {
			t.Errorf("without Datadog: %v", err)
		}
	}
}

// New Relic is held by the same wrapper, whichever is put there first, and
// takes nothing from the others.
func TestNewRelicBesideTheOthers(t *testing.T) {
	base := &promOnly{&named{"prometheus"}}
	loki, dd, nr := &named{"loki"}, &named{"datadog"}, &madeNewRelic{}
	logs := Logs(func(rules.Rule) (History, error) { return loki, nil })
	for name, h := range map[string]History{
		"first":  WithDatadog(WithLogs(WithNewRelic(base, nr), logs), dd),
		"second": WithDatadog(WithNewRelic(WithLogs(base, logs), nr), dd),
		"last":   WithNewRelic(WithDatadog(WithLogs(base, logs), dd), nr),
	} {
		got, ok := datadogOf(h)
		if newRelicOf(h) != NewRelic(nr) || !ok || got != Datadog(dd) || LogsOf(h) == nil || Base(h) != History(base) {
			t.Errorf("%s: %+v", name, h)
		}
	}
	if WithNewRelic(base, nil) != History(base) || newRelicOf(base) != nil || newRelicOf(nil) != nil {
		t.Error("without a New Relic")
	}
}
