package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
)

// A Loki rule read from the ruler, placed to a fraction of a second by Apply,
// whose own expression can't be moved back is asked at the second, and
// lapilli verdict says so.
func TestVerdictSaysALokiRulerRuleAskedAtTheSecond(t *testing.T) {
	f := &verdictFlags{loki: "http://loki.example"}
	rs := []rules.Rule{{Name: "R", Group: "g", Namespace: "ns", Logs: rules.LokiRuler, Expr: `rate({app="x"}[1m] offset 1.5s) > 5`, Interval: time.Minute}}
	f.places = map[rules.Place]time.Duration{{Namespace: "ns", Group: "g"}: 2500 * time.Millisecond}
	f.replaying().Apply(rs)
	var stderr bytes.Buffer
	f.placeFromAPI(context.Background(), nil, &stderr, []replay.Version{{Rules: rs}})
	if got := stderr.String(); !strings.Contains(got, `"g"`) || !strings.Contains(got, "placed to the second only") {
		t.Errorf("stderr %q", got)
	}
}
