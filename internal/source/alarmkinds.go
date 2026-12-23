package source

import (
	"context"

	"lapilli.dev/internal/rules"
)

// alarmsAPI is what differs by cloud in reading alarms, one implementation
// a kind, each in its file (alarms_aws.go and the others). What every kind
// is held to is in Alarms' methods: an ID is checked (owns) before its
// alarm is read, and its document hashed.
type alarmsAPI interface {
	// read reads every alarm, one document each; passed, of those it
	// passes over, why each is.
	read(ctx context.Context, a *Alarms) (docs []rules.Doc, passed []string, err error)
	// owns reports whether an ID is of the cloud's form and under the
	// URL's scope (OwnsID).
	owns(a *Alarms, id string) bool
	// name is the name an ID ends in, "" where it holds none.
	name(id string) string
	// unit reads one alarm again: all of an AlarmUnit but its Hash.
	unit(ctx context.Context, a *Alarms, id string, c Creds) (AlarmUnit, error)
	// fires is Fires: an error, never "not firing", where it can't say.
	fires(ctx context.Context, a *Alarms, id string, doc []byte) (bool, error)
}

// alarmKind is a kind of --alarms URL: its API, and what is so of it
// whatever is asked.
type alarmKind struct {
	api alarmsAPI
	// credentials is the cloud whose credentials read and write its
	// alarms, "" where they aren't a cloud's.
	credentials string
	// rulesCloud is the name package rules knows the cloud by.
	rulesCloud string
	// foldNames says it compares alarms' names in any letter case.
	foldNames bool
	// urlAsGiven keeps the URL's trailing slash: it has a query.
	urlAsGiven bool
	// onlyRead says nothing is read again to be written.
	onlyRead bool
	// canon is an ID as Lapilli keeps it; define takes out of an alarm,
	// besides its AlarmState, what isn't its definition.
	canon  func(id string) string
	define func(map[string]any)
}

// alarmKinds are the kinds --alarms reads. AlarmsKind says which a URL is.
var alarmKinds = map[string]alarmKind{
	AlarmsAWS:      {api: awsAlarms{}, credentials: "aws", rulesCloud: "cloudwatch"},
	AlarmsAzure:    {api: azureAlarms{}, credentials: "azure", rulesCloud: "azure", foldNames: true, canon: canonAlertID, define: azureDefinition},
	AlarmsGoogle:   {api: googleAlarms{}, credentials: "google", rulesCloud: "google"},
	AlarmsOCI:      {api: ociAlarms{}, credentials: "oci", rulesCloud: "oci", urlAsGiven: true},
	AlarmsNewRelic: {api: newRelicAlarms{}, rulesCloud: rules.CloudNewRelic, urlAsGiven: true, onlyRead: true},
	AlarmsDatadog:  {api: datadogAlarms{}, rulesCloud: rules.CloudDatadog, onlyRead: true},
}

// AlarmsKinds are the kinds of --alarms, in the order they were added.
var AlarmsKinds = []string{AlarmsAWS, AlarmsAzure, AlarmsGoogle, AlarmsOCI, AlarmsNewRelic, AlarmsDatadog}

// AlarmsCredentials is the cloud whose credentials read and write alarms of
// a kind: "" for New Relic's and Datadog's, read with keys, and for no kind.
func AlarmsCredentials(kind string) string { return alarmKinds[kind].credentials }

// AlarmsRulesCloud is the cloud a rule read from alarms of a kind is of,
// as rules.Rule.Cloud names it.
func AlarmsRulesCloud(kind string) string { return alarmKinds[kind].rulesCloud }

// AlarmsFoldNames reports whether alarms of a kind are named in any letter
// case.
func AlarmsFoldNames(kind string) bool { return alarmKinds[kind].foldNames }
