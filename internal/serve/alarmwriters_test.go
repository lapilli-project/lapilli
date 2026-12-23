package serve

import (
	"context"
	"errors"
	"testing"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/source"
)

// Every kind --alarms reads is written, or says here why it isn't.
func TestAlarmWriters(t *testing.T) {
	readOnly := map[string]string{source.AlarmsNewRelic: "its conditions are read with a key that only reads",
		source.AlarmsDatadog: "its monitors are read with keys, and nothing is written to Datadog"}
	for _, kind := range source.AlarmsKinds {
		w, why := alarmWriters[kind], readOnly[kind]
		if (w == nil) == (why == "") {
			t.Errorf("%s: a writer %v, read only because %q: want one of the two", kind, w != nil, why)
		}
	}
	for kind := range alarmWriters {
		if source.AlarmsCredentials(kind) == "" {
			t.Errorf("%s: written, with no cloud's credentials", kind)
		}
	}
}

func TestAlarmKindWithoutWriter(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{source.AlarmsNewRelic, source.AlarmsDatadog, "unheard-of"} {
		s := &Server{alarms: []*source.Alarms{{Source: "x", Kind: kind}}}
		s.cfg.ChangesIn = []string{"x:*"}
		tg := alarmTarget{s}
		send, err := tg.request(ctx, ledger.Proposal{}, apiUnit{ns: "x"}, nil)
		if r := (refusal{}); send != nil || !errors.As(err, &r) {
			t.Errorf("%s: request: %v", kind, err)
		}
		if why, err := tg.offered(ctx, apiUnit{ns: "x", Raw: []byte("{}")}, rules.Rule{}, ledger.KindDisable); why == "" || err != nil {
			t.Errorf("%s: offered: %q %v", kind, why, err)
		}
		if got := alarmTells(kind, []byte("{}")); got != nil || s.writeAs(kind) != "" || len(keptTags([]byte("{}"), kind)) != 0 {
			t.Errorf("%s: tells, an identity or tags", kind)
		}
	}
}
