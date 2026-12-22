package source

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"lapilli.dev/internal/rules"
)

// azureAlarms is Azure Monitor's alert rules.
type azureAlarms struct{}

func (azureAlarms) read(ctx context.Context, a *Alarms) ([]rules.Doc, []string, error) {
	docs, err := a.readAzure(ctx)
	return docs, nil, err
}

func (azureAlarms) owns(a *Alarms, id string) bool {
	sub, rg := a.azureScope()
	m := azureAlertRes.FindStringSubmatch(id)
	return m != nil && strings.EqualFold(m[1], sub) && (rg == "" || strings.EqualFold(m[2], rg)) && nameOK(m[4], 260) == nil
}

func (azureAlarms) name(id string) string {
	if m := azureAlertRes.FindStringSubmatch(id); m != nil {
		return m[4]
	}
	return ""
}

func (azureAlarms) unit(ctx context.Context, a *Alarms, id string, c Creds) (AlarmUnit, error) {
	u := AlarmUnit{ID: id}
	at, err := a.AzureURL(id)
	if err != nil {
		return u, err
	}
	code, _, body, err := a.Call(ctx, http.MethodGet, at, nil, nil, c, UnitLimit)
	if err != nil {
		return u, err
	}
	if code == http.StatusNotFound {
		u.Gone = true
		return u, nil
	}
	if code != http.StatusOK {
		return u, CloudFailed(code, body)
	}
	var m map[string]any
	if err := decode(body, &m); err != nil || m == nil {
		return u, fmt.Errorf("an Azure alert rule: %v", err)
	}
	if got, _ := m["id"].(string); !strings.EqualFold(got, id) {
		return u, fmt.Errorf("Azure answered for %s with another alert rule: %w", clipURL(id), ErrAlarmElsewhere)
	}
	u.Etag, _ = m["etag"].(string)
	u.Version = u.Etag
	if tags, ok := m["tags"].(map[string]any); ok {
		u.Tags = flatTags(tags, "")
	}
	def := Definition(AlarmsAzure, m)
	err = a.keep(&u, def)
	return u, err
}

func (azureAlarms) fires(ctx context.Context, a *Alarms, id string, doc []byte) (bool, error) {
	return a.firesAzure(ctx, id, doc)
}

// azureDefinition is what Definition does to an Azure alert rule besides.
func azureDefinition(out map[string]any) {
	// Azure compares names in any letter case, and may give a resource
	// group's in another from one read to the next: its id is kept in
	// one, and its resource group written beside it, as the Azure CLI
	// writes one, so the rule's key doesn't change with it.
	if id, ok := out["id"].(string); ok {
		out["id"] = canonAlertID(id)
		if m := azureAlertRes.FindStringSubmatch(id); m != nil {
			out["resourceGroup"] = strings.ToLower(m[2])
		}
	}
	if p, ok := out["properties"].(map[string]any); ok {
		q := make(map[string]any, len(p))
		for k, v := range p {
			if k != "lastUpdatedTime" {
				q[k] = v
			}
		}
		out["properties"] = q
	}
}

// canonAlertID is an Azure alert rule's id as Lapilli keeps it: its
// subscription and resource group in lower case, as Azure compares them.
func canonAlertID(id string) string {
	m := azureAlertRes.FindStringSubmatch(id)
	if m == nil {
		return id
	}
	typ := m[3]
	for _, t := range AzureAlertTypes {
		if strings.EqualFold(t, m[3]) {
			typ = t
		}
	}
	return "/subscriptions/" + strings.ToLower(m[1]) + "/resourceGroups/" + strings.ToLower(m[2]) + "/providers/Microsoft.Insights/" + typ + "/" + m[4]
}

// azureScope is an Azure --alarms URL's subscription, and its resource
// group when it names one.
func (a *Alarms) azureScope() (sub, rg string) {
	u, _ := url.Parse(a.URL)
	if m := azurePath.FindStringSubmatch(u.Path); m != nil {
		return m[1], m[2]
	}
	return "", ""
}

// AzureURL is where an Azure alert rule of its id is read and written, at
// its type's API version.
func (a *Alarms) AzureURL(id string) (string, error) {
	m := azureAlertRes.FindStringSubmatch(id)
	if m == nil {
		return "", fmt.Errorf("%s isn't an Azure alert rule's id", clipURL(id))
	}
	typ := ""
	for _, t := range AzureAlertTypes {
		if strings.EqualFold(t, m[3]) {
			typ = t
		}
	}
	return a.base() + "/subscriptions/" + url.PathEscape(m[1]) + "/resourceGroups/" + url.PathEscape(m[2]) +
		"/providers/Microsoft.Insights/" + typ + "/" + url.PathEscape(m[4]) + "?api-version=" + azureAlertAPI[typ], nil
}

func (a *Alarms) readAzure(ctx context.Context) ([]rules.Doc, error) {
	sub, rg := a.azureScope()
	var docs []rules.Doc
	seen := map[string]bool{}
	for _, typ := range AzureAlertTypes {
		next := a.base() + "/subscriptions/" + url.PathEscape(sub)
		if rg != "" {
			next += "/resourceGroups/" + url.PathEscape(rg)
		}
		next += "/providers/Microsoft.Insights/" + typ + "?api-version=" + azureAlertAPI[typ]
		for pages := 0; next != ""; pages++ {
			if pages >= 1000 {
				return nil, fmt.Errorf("the list of %s gave more than a thousand pages", typ)
			}
			code, _, body, err := a.Call(ctx, http.MethodGet, next, nil, nil, a.Reads, ListLimit)
			if err != nil {
				return nil, err
			}
			if code != http.StatusOK {
				return nil, CloudFailed(code, body)
			}
			items, link, err := AzureList(body)
			if err != nil {
				return nil, err
			}
			for _, it := range items {
				var m map[string]any
				if err := decode(it, &m); err != nil || m == nil {
					return nil, fmt.Errorf("an Azure alert rule: %v", err)
				}
				id, _ := m["id"].(string)
				if a.OwnsID(id) != nil || seen[strings.ToLower(id)] {
					continue
				}
				seen[strings.ToLower(id)] = true
				d, err := a.doc(canonAlertID(id), Definition(AlarmsAzure, m))
				if err != nil {
					return nil, err
				}
				docs = append(docs, d)
			}
			if link != "" {
				u, err := url.Parse(link)
				if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, mustHost(a.URL)) || u.User != nil {
					return nil, fmt.Errorf("the list's next page is at %s, not on --alarms's host: it isn't followed", clipURL(link))
				}
			}
			next = link
		}
	}
	return docs, nil
}

// azureAlertsAPI is the API version Azure's Alerts Management is read
// with: alerts, each of a rule, Fired until its condition resolves.
const azureAlertsAPI = "2019-03-01"

// firesAzure reads the alerts of the rule whose monitor condition is
// Fired, 250 a page, and finds one that fires now.
func (a *Alarms) firesAzure(ctx context.Context, id string, doc []byte) (bool, error) {
	m := azureAlertRes.FindStringSubmatch(id)
	if m == nil {
		return false, fmt.Errorf("%s isn't an Azure alert rule's id", clipURL(id))
	}
	window := AzureStateless(doc)
	q := url.Values{"api-version": {azureAlertsAPI}, "alertRule": {id}, "monitorCondition": {"Fired"}, "timeRange": {"30d"}, "pageCount": {"250"}}
	next := a.base() + "/subscriptions/" + url.PathEscape(m[1]) + "/providers/Microsoft.AlertsManagement/alerts?" + q.Encode()
	for pages := 0; next != ""; pages++ {
		if pages >= 1000 {
			return false, errors.New("the list of alerts gave more than a thousand pages")
		}
		code, _, body, err := a.Call(ctx, http.MethodGet, next, nil, nil, a.Reads, ListLimit)
		if err != nil {
			return false, err
		}
		if code != http.StatusOK {
			return false, CloudFailed(code, body)
		}
		fired, link, err := AzureFired(body, id, window, a.now())
		if err != nil || fired {
			return fired, err
		}
		if link != "" {
			u, err := url.Parse(link)
			if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, mustHost(a.URL)) || u.User != nil {
				return false, fmt.Errorf("the list's next page is at %s, not on --alarms's host: it isn't followed", clipURL(link))
			}
		}
		next = link
	}
	return false, nil
}

// AzureStateless is how long an alert of a stateless Azure rule is taken
// to fire from its start, 0 for a rule whose alerts resolve themselves. A
// stateless rule's alerts stay Fired until someone closes them: an
// activity log alert's, fired once for an event (five minutes); a metric
// or log search alert's that doesn't resolve itself (autoMitigate, or
// resolveConfiguration's autoResolved, false), its evaluation frequency.
func AzureStateless(doc []byte) time.Duration {
	var m map[string]any
	if decode(doc, &m) != nil || m == nil {
		return 0
	}
	props, _ := m["properties"].(map[string]any)
	if t, _ := m["type"].(string); strings.EqualFold(t, "Microsoft.Insights/activityLogAlerts") {
		return 5 * time.Minute
	}
	rc, _ := props["resolveConfiguration"].(map[string]any)
	if props["autoMitigate"] != false && (rc == nil || rc["autoResolved"] != false) {
		return 0
	}
	f, _ := props["evaluationFrequency"].(string)
	if d, err := rules.ISODurationOf(f); err == nil && d > 0 {
		return d
	}
	return 5 * time.Minute
}

// AzureFired reads a page of Alerts Management's alerts: whether one of
// the rule of id fires now, and the next page's link. One fires while its
// monitor condition is Fired and no one closed it; a stateless rule's
// (window, as AzureStateless gives it) only within window of its start.
func AzureFired(body []byte, id string, window time.Duration, now time.Time) (bool, string, error) {
	items, link, err := AzureList(body)
	if err != nil {
		return false, "", err
	}
	for _, it := range items {
		var al struct {
			Properties struct {
				Essentials struct {
					AlertRule        string `json:"alertRule"`
					MonitorCondition string `json:"monitorCondition"`
					AlertState       string `json:"alertState"`
					StartDateTime    string `json:"startDateTime"`
				} `json:"essentials"`
			} `json:"properties"`
		}
		if err := decode(it, &al); err != nil {
			return false, "", fmt.Errorf("an Azure alert: %w", err)
		}
		e := al.Properties.Essentials
		if !strings.EqualFold(e.AlertRule, id) || !strings.EqualFold(e.MonitorCondition, "Fired") || strings.EqualFold(e.AlertState, "Closed") {
			continue
		}
		// A start that can't be read is taken as now: the side to err on.
		if start, err := time.Parse(time.RFC3339, e.StartDateTime); window > 0 && err == nil && now.Sub(start) > window {
			continue
		}
		return true, link, nil
	}
	return false, link, nil
}
