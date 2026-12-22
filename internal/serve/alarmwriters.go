package serve

import (
	"context"
	"fmt"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/source"
)

// alarmWriter is what differs by cloud in writing an alarm, one a kind of
// --alarms that is written, each in its file (alarmwrite_cloudwatch.go and
// the others). What differs in reading one is package source's.
type alarmWriter interface {
	// identity is what its alarms are written as, "" for the pod's own.
	identity(c *Config) string
	// keptTags are the tags or labels an alarm's document kept.
	keptTags(m map[string]any) map[string]string
	// offered says why a change of a kind isn't offered for an alarm, ""
	// when it is; m is u's document.
	offered(ctx context.Context, a *source.Alarms, m map[string]any, u apiUnit, kind string) (string, error)
	// saysFiring reports whether the alarm as read says it fires; if not,
	// it is asked apart (source.Alarms.Fires).
	saysFiring() bool
	// request is what is sent to make the alarm read as u be as doc.
	request(ctx context.Context, t alarmTarget, a *source.Alarms, p ledger.Proposal, u apiUnit, doc []byte, writes source.Creds) (alarmSend, error)
	// tells are whom an alarm tells, as a rule added may.
	tells(m map[string]any) []string
}

// alarmSend is a request worked out: what sends it, the statuses that say
// it was taken, and, where the alarm has no version a write can be made
// over, that it is read once more just before.
type alarmSend struct {
	send      func(context.Context) (int, []byte, error)
	ok        []int
	readAgain bool
}

// alarmAdder is a writer that also adds a rule.
type alarmAdder interface {
	// offer completes the place offered from the alarms read there, and
	// says whether a rule may be added to it.
	offer(o *placeOffer, docs []rules.Doc) bool
	// readsByName reports whether an alarm made would have a name it can
	// be read by before it is made.
	readsByName() bool
	// says are the annotations an alarm added may carry.
	says() []string
	// takesFor refuses a for or keep_firing_for the cloud doesn't take.
	takesFor(a rules.Added) error
	// document is the alarm that is made for the rule; it sets b.source.
	document(ctx context.Context, a *source.Alarms, b *addBuilt) (map[string]any, error)
}

// alarmRemaking is a writer that can't make every deleted alarm again.
type alarmRemaking interface {
	// notRemade says why one kept as m isn't, "" when it is.
	notRemade(m map[string]any) string
}

// alarmConditions is a writer whose alarms fire by named conditions.
type alarmConditions interface {
	// conditionName is the name of the condition r is in a unit.
	conditionName(unit []byte, r rules.Rule) string
}

// alarmReadBack is a writer whose alarm sent to isn't always the one of
// the proposal's source.
type alarmReadBack interface {
	readBack(ctx context.Context, t alarmTarget, a *source.Alarms, p ledger.Proposal, e rules.Edit) (apiUnit, error)
}

// alarmWriters are the kinds of --alarms that are written. New Relic's
// conditions are read alone.
var alarmWriters = map[string]alarmWriter{
	source.AlarmsAWS:    cloudWatchWriter{},
	source.AlarmsAzure:  azureWriter{},
	source.AlarmsGoogle: googleWriter{},
	source.AlarmsOCI:    ociWriter{},
}

// flatInto puts a map of tags into out, its keys after prefix.
func flatInto(out map[string]string, v any, prefix string) {
	if tm, ok := v.(map[string]any); ok {
		for k, x := range tm {
			out[prefix+k] = fmt.Sprint(x)
		}
	}
}
