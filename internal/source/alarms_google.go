package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/rules"
)

// googleAlarms is Google Cloud Monitoring's alerting policies.
type googleAlarms struct{}

func (googleAlarms) read(ctx context.Context, a *Alarms) ([]rules.Doc, []string, error) {
	docs, err := a.readGoogle(ctx)
	return docs, nil, err
}

func (googleAlarms) owns(a *Alarms, id string) bool {
	m := googlePolicy.FindStringSubmatch(id)
	return m != nil && m[1] == a.project()
}

// name is "": a policy's ID ends in a number, not its name.
func (googleAlarms) name(string) string { return "" }

func (googleAlarms) unit(ctx context.Context, a *Alarms, id string, c Creds) (AlarmUnit, error) {
	u := AlarmUnit{ID: id}
	code, _, body, err := a.Call(ctx, http.MethodGet, a.base()+"/v3/"+id, nil, nil, c, UnitLimit)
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
		return u, fmt.Errorf("an alerting policy: %v", err)
	}
	if got, _ := m["name"].(string); got != id {
		return u, fmt.Errorf("Google answered for %s with another policy: %w", clipURL(id), ErrAlarmElsewhere)
	}
	if mr, ok := m["mutationRecord"].(map[string]any); ok {
		u.Version = fmt.Sprint(mr["mutateTime"])
	}
	if l, ok := m["userLabels"].(map[string]any); ok {
		u.Tags = flatTags(l, "")
	}
	def := Definition(AlarmsGoogle, m)
	err = a.keep(&u, def)
	return u, err
}

func (googleAlarms) fires(ctx context.Context, a *Alarms, id string, _ []byte) (bool, error) {
	return a.firesGoogle(ctx, id)
}

// project is a Google --alarms URL's project.
func (a *Alarms) project() string {
	u, _ := url.Parse(a.URL)
	if m := googlePolicies.FindStringSubmatch(u.Path); m != nil {
		return m[1]
	}
	return ""
}

// GooglePolicies is alertPolicies.list's answer.
type GooglePolicies struct {
	AlertPolicies []map[string]any `json:"alertPolicies"`
	NextPageToken string           `json:"nextPageToken"`
}

// ReadGooglePolicies reads an alertPolicies.list answer.
func ReadGooglePolicies(b []byte) (GooglePolicies, error) {
	var out GooglePolicies
	if err := decode(b, &out); err != nil {
		return out, fmt.Errorf("not alertPolicies.list's answer: %w", err)
	}
	return out, nil
}

func (a *Alarms) readGoogle(ctx context.Context) ([]rules.Doc, error) {
	var docs []rules.Doc
	seen := map[string]bool{}
	token := ""
	for pages := 0; ; pages++ {
		if pages >= 1000 {
			return nil, errors.New("alertPolicies.list gave more than a thousand pages")
		}
		q := url.Values{"pageSize": {"1000"}}
		if token != "" {
			q.Set("pageToken", token)
		}
		code, _, body, err := a.Call(ctx, http.MethodGet, a.URL+"?"+q.Encode(), nil, nil, a.Reads, ListLimit)
		if err != nil {
			return nil, err
		}
		if code != http.StatusOK {
			return nil, CloudFailed(code, body)
		}
		page, err := ReadGooglePolicies(body)
		if err != nil {
			return nil, err
		}
		for _, m := range page.AlertPolicies {
			name, _ := m["name"].(string)
			if a.OwnsID(name) != nil || seen[name] || len(rulesOf(m)) == 0 {
				continue
			}
			seen[name] = true
			d, err := a.doc(name, Definition(AlarmsGoogle, m))
			if err != nil {
				return nil, err
			}
			docs = append(docs, d)
		}
		if page.NextPageToken == "" || page.NextPageToken == token {
			break
		}
		token = page.NextPageToken
	}
	return docs, nil
}

// rulesOf are the rules a decoded alarm holds; none for one that isn't.
func rulesOf(m map[string]any) []rules.Rule {
	b, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	rs, _ := rules.Parse(b)
	return rs
}

// GoogleOpen reads a page of projects.alerts.list: whether an alert of
// the policy named id is open, and the next page's token. An alert may
// name its policy's project by number: they are compared by the policy.
func GoogleOpen(body []byte, id string) (bool, string, error) {
	var page struct {
		Alerts []struct {
			State  string `json:"state"`
			Policy struct {
				Name string `json:"name"`
			} `json:"policy"`
		} `json:"alerts"`
		NextPageToken string `json:"nextPageToken"`
	}
	if err := decode(body, &page); err != nil {
		return false, "", fmt.Errorf("not alerts.list's answer: %w", err)
	}
	for _, al := range page.Alerts {
		if al.State == "OPEN" && ledger.AlarmKey(al.Policy.Name) == ledger.AlarmKey(id) {
			return true, page.NextPageToken, nil
		}
	}
	return false, page.NextPageToken, nil
}

// firesGoogle reads the project's open alerts, and finds one of the
// policy.
func (a *Alarms) firesGoogle(ctx context.Context, id string) (bool, error) {
	token := ""
	for pages := 0; ; pages++ {
		if pages >= 1000 {
			return false, errors.New("alerts.list gave more than a thousand pages")
		}
		q := url.Values{"filter": {"state=open"}, "pageSize": {"1000"}}
		if token != "" {
			q.Set("pageToken", token)
		}
		code, _, body, err := a.Call(ctx, http.MethodGet, a.base()+"/v3/projects/"+url.PathEscape(a.project())+"/alerts?"+q.Encode(), nil, nil, a.Reads, ListLimit)
		if err != nil {
			return false, err
		}
		if code != http.StatusOK {
			return false, CloudFailed(code, body)
		}
		open, next, err := GoogleOpen(body, id)
		if err != nil || open {
			return open, err
		}
		if next == "" || next == token {
			return false, nil
		}
		token = next
	}
}
