package source

import (
	"context"
	"errors"

	"lapilli.dev/internal/rules"
)

// errOnlyRead is what New Relic's conditions say to what only a kind that
// is written takes.
var errOnlyRead = errors.New("New Relic's conditions are only read")

// newRelicAlarms is New Relic's NRQL alert conditions, which are read (newrelic.go) and not written.
type newRelicAlarms struct{}

func (newRelicAlarms) read(ctx context.Context, a *Alarms) ([]rules.Doc, []string, error) {
	return a.readNewRelic(ctx)
}

func (newRelicAlarms) owns(*Alarms, string) bool { return false }

func (newRelicAlarms) name(string) string { return "" }

func (newRelicAlarms) unit(_ context.Context, _ *Alarms, id string, _ Creds) (AlarmUnit, error) {
	return AlarmUnit{ID: id}, errOnlyRead
}

func (newRelicAlarms) fires(context.Context, *Alarms, string, []byte) (bool, error) {
	return false, errOnlyRead
}
