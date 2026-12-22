package source

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"lapilli.dev/internal/rules"
)

// ociAlarms is OCI Monitoring's alarms.
type ociAlarms struct{}

func (ociAlarms) read(ctx context.Context, a *Alarms) ([]rules.Doc, []string, error) {
	docs, err := a.readOCI(ctx)
	return docs, nil, err
}

func (ociAlarms) owns(_ *Alarms, id string) bool {
	m := ociOCID.FindStringSubmatch(id)
	return m != nil && m[1] == "alarm" && len(id) <= 255
}

// name is "": an alarm's OCID doesn't hold its name.
func (ociAlarms) name(string) string { return "" }

func (ociAlarms) unit(ctx context.Context, a *Alarms, id string, c Creds) (AlarmUnit, error) {
	u := AlarmUnit{ID: id}
	m, gone, etag, err := a.getOCI(ctx, id, c)
	if err != nil {
		return u, err
	}
	if gone {
		u.Gone = true
		return u, nil
	}
	u.Etag, u.Version = etag, etag
	u.Tags = map[string]string{}
	if t, ok := m["freeformTags"].(map[string]any); ok {
		u.Tags = flatTags(t, "")
	}
	if d, ok := m["definedTags"].(map[string]any); ok {
		for ns, v := range d {
			if kv, ok := v.(map[string]any); ok {
				for k, x := range flatTags(kv, ns+".") {
					u.Tags[k] = x
				}
			}
		}
	}
	def := map[string]any{"data": []any{ociDefinition(m)}}
	err = a.keep(&u, def)
	return u, err
}

func (ociAlarms) fires(ctx context.Context, a *Alarms, id string, _ []byte) (bool, error) {
	return a.firesOCI(ctx, id)
}

// ociScope is an OCI --alarms URL's compartment, and whether every
// compartment under it is read (the tenancy's, with
// compartmentIdInSubtree=true).
func ociScope(u *url.URL) (string, bool, error) {
	q := u.Query()
	c, sub := q.Get("compartmentId"), q.Get("compartmentIdInSubtree")
	m := ociOCID.FindStringSubmatch(c)
	switch {
	case strings.TrimRight(u.Path, "/") != "/20180401/alarms":
		return "", false, errors.New("want OCI Monitoring's alarms, https://telemetry.REGION.oraclecloud.com/20180401/alarms?compartmentId=OCID")
	case m == nil || (m[1] != "compartment" && m[1] != "tenancy") || len(q["compartmentId"]) != 1:
		return "", false, errors.New("want compartmentId=OCID, a compartment's or the tenancy's")
	case sub != "" && (sub != "true" || m[1] != "tenancy"):
		return "", false, errors.New("compartmentIdInSubtree=true reads every compartment of the tenancy: give the tenancy's OCID with it")
	}
	for k := range q {
		if k != "compartmentId" && k != "compartmentIdInSubtree" {
			return "", false, fmt.Errorf("%s isn't asked for: give compartmentId, and compartmentIdInSubtree=true with the tenancy", k)
		}
	}
	return c, sub == "true", nil
}

func (a *Alarms) readOCI(ctx context.Context) ([]rules.Doc, error) {
	u, _ := url.Parse(a.URL)
	var all []map[string]any
	page := ""
	for pages := 0; ; pages++ {
		if pages >= 1000 {
			return nil, errors.New("ListAlarms gave more than a thousand pages")
		}
		q := u.Query()
		q.Set("limit", "1000")
		if page != "" {
			q.Set("page", page)
		}
		code, h, body, err := a.Call(ctx, http.MethodGet, a.base()+u.Path+"?"+q.Encode(), nil, nil, a.Reads, ListLimit)
		if err != nil {
			return nil, err
		}
		if code != http.StatusOK {
			return nil, CloudFailed(code, body)
		}
		var l []map[string]any
		if err := decode(body, &l); err != nil {
			return nil, fmt.Errorf("not ListAlarms's answer: %w", err)
		}
		all = append(all, l...)
		next := h.Get("opc-next-page")
		if next == "" || next == page {
			break
		}
		page = next
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.oci == nil {
		a.oci = map[string]ociSeen{}
	}
	everyOne := a.now().Sub(a.ociAll) >= time.Hour
	listed := map[string]bool{}
	var docs []rules.Doc
	for _, m := range all {
		id, _ := m["id"].(string)
		if a.ownsOCI(id, m) != nil || listed[id] {
			continue
		}
		listed[id] = true
		b, _ := json.Marshal(m)
		sum := sha256.Sum256(b)
		fp := hex.EncodeToString(sum[:])
		was, ok := a.oci[id]
		if !ok || was.listed != fp || everyOne {
			// The list has no body and no time of update: what changed is
			// told by what the list has, and every alarm is got again once
			// an hour.
			got, gone, _, err := a.getOCI(ctx, id, a.Reads)
			if err != nil {
				return nil, err
			}
			if gone {
				continue // deleted since it was listed
			}
			d, err := a.doc(id, map[string]any{"data": []any{ociDefinition(got)}})
			if err != nil {
				return nil, err
			}
			was = ociSeen{listed: fp, doc: d.Data}
			a.oci[id] = was
		}
		docs = append(docs, rules.Doc{Source: id, Namespace: a.Source, Data: was.doc})
	}
	for id := range a.oci {
		if !listed[id] {
			delete(a.oci, id)
		}
	}
	if everyOne {
		a.ociAll = a.now()
	}
	return docs, nil
}

// ociDefinition is an OCI alarm as GetAlarm gives it, but for its state,
// with its body there even when it has none: read so, what it says is
// known.
func ociDefinition(m map[string]any) map[string]any {
	d := Definition(AlarmsOCI, m)
	if _, ok := d["body"]; !ok || d["body"] == nil {
		d["body"] = ""
	}
	return d
}

// OCIURL is where an OCI alarm is read and written.
func (a *Alarms) OCIURL(id string) string {
	return a.base() + "/20180401/alarms/" + url.PathEscape(id)
}

// getOCI is GetAlarm's answer, and its etag; gone for an alarm OCI hasn't.
func (a *Alarms) getOCI(ctx context.Context, id string, c Creds) (map[string]any, bool, string, error) {
	code, h, body, err := a.Call(ctx, http.MethodGet, a.OCIURL(id), nil, nil, c, UnitLimit)
	if err != nil {
		return nil, false, "", err
	}
	if code == http.StatusNotFound {
		return nil, true, "", nil
	}
	if code != http.StatusOK {
		return nil, false, "", CloudFailed(code, body)
	}
	var m map[string]any
	if err := decode(body, &m); err != nil || m == nil {
		return nil, false, "", fmt.Errorf("not GetAlarm's answer: %v", err)
	}
	if got, _ := m["id"].(string); got != id {
		return nil, false, "", fmt.Errorf("GetAlarm answered for %s with another alarm", clipURL(id))
	}
	if err := a.ownsOCI(id, m); err != nil {
		return nil, false, "", err
	}
	if st, _ := m["lifecycleState"].(string); st == "DELETED" || st == "DELETING" {
		return nil, true, "", nil
	}
	return m, false, h.Get("etag"), nil
}

// ownsOCI checks an OCI alarm read is of the URL's compartment, or, read
// with the subtree, any under the tenancy.
func (a *Alarms) ownsOCI(id string, m map[string]any) error {
	if err := a.OwnsID(id); err != nil {
		return err
	}
	u, _ := url.Parse(a.URL)
	c, sub, _ := ociScope(u)
	if got, _ := m["compartmentId"].(string); got != c && !sub {
		return ErrAlarmElsewhere
	}
	return nil
}

// OCIFiring reads a page of ListAlarmsStatus: whether the alarm of id is
// FIRING.
func OCIFiring(body []byte, id string) (bool, error) {
	var l []struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := decode(body, &l); err != nil {
		return false, fmt.Errorf("not ListAlarmsStatus's answer: %w", err)
	}
	for _, s := range l {
		if s.ID == id && s.Status == "FIRING" {
			return true, nil
		}
	}
	return false, nil
}

// firesOCI reads the compartment's alarms whose status is FIRING, and
// finds the alarm.
func (a *Alarms) firesOCI(ctx context.Context, id string) (bool, error) {
	u, _ := url.Parse(a.URL)
	page := ""
	for pages := 0; ; pages++ {
		if pages >= 1000 {
			return false, errors.New("ListAlarmsStatus gave more than a thousand pages")
		}
		q := u.Query()
		q.Set("status", "FIRING")
		q.Set("limit", "1000")
		if page != "" {
			q.Set("page", page)
		}
		code, h, body, err := a.Call(ctx, http.MethodGet, a.base()+"/20180401/alarms/status?"+q.Encode(), nil, nil, a.Reads, ListLimit)
		if err != nil {
			return false, err
		}
		if code != http.StatusOK {
			return false, CloudFailed(code, body)
		}
		if firing, err := OCIFiring(body, id); err != nil || firing {
			return firing, err
		}
		next := h.Get("opc-next-page")
		if next == "" || next == page {
			return false, nil
		}
		page = next
	}
}
