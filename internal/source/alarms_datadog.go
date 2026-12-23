package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"lapilli.dev/internal/rules"
)

var errDatadogOnlyRead = errors.New("Datadog's monitors are only read")

// datadogAlarms is Datadog's monitors, which are read and never written.
type datadogAlarms struct{}

func (datadogAlarms) read(ctx context.Context, a *Alarms) ([]rules.Doc, []string, error) {
	if a.Datadog == nil {
		return nil, nil, errors.New("Datadog's monitors are read with --datadog")
	}
	list, err := a.Datadog.Monitors(ctx)
	if err != nil {
		return nil, nil, err
	}
	var docs []rules.Doc
	var passed []string
	for _, m := range list {
		id, _ := m["id"].(json.Number) // Monitors gives none without one
		if !rules.IsMonitor(m) {
			typ, _ := m["type"].(string)
			passed = append(passed, fmt.Sprintf("--alarms %s: monitor %s, of type %.60q, isn't one Lapilli knows, and is passed over", a.Source, id, typ))
			continue
		}
		d, err := a.doc(id.String(), m)
		if err != nil {
			return nil, nil, err
		}
		docs = append(docs, d)
	}
	return docs, passed, nil
}

func (datadogAlarms) owns(*Alarms, string) bool { return false }

func (datadogAlarms) name(string) string { return "" }

func (datadogAlarms) unit(_ context.Context, _ *Alarms, id string, _ Creds) (AlarmUnit, error) {
	return AlarmUnit{ID: id}, errDatadogOnlyRead
}

func (datadogAlarms) fires(context.Context, *Alarms, string, []byte) (bool, error) {
	return false, errDatadogOnlyRead
}

// datadogHost reports whether a URL's host is meant as one of Datadog's, so
// that one written wrongly is told what Datadog's sites are.
func datadogHost(host string) bool {
	for _, domain := range []string{"datadoghq.com", "datadoghq.eu", "ddog-gov.com"} {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}
