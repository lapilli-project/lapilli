package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/source"
)

// ociWriter writes OCI Monitoring's alarms.
type ociWriter struct{}

func (ociWriter) identity(c *Config) string { return c.ChangesOCIConfig }

func (ociWriter) keptTags(m map[string]any) map[string]string {
	out := map[string]string{}
	if l := list(m["data"]); len(l) == 1 {
		a, _ := l[0].(map[string]any)
		flatInto(out, a["freeformTags"], "")
		if d, ok := a["definedTags"].(map[string]any); ok {
			for ns, v := range d {
				flatInto(out, v, ns+".")
			}
		}
	}
	return out
}

func (ociWriter) offered(context.Context, *source.Alarms, map[string]any, apiUnit, string) (string, error) {
	return "", nil
}

func (ociWriter) saysFiring() bool { return false }

func (ociWriter) request(ctx context.Context, _ alarmTarget, a *source.Alarms, _ ledger.Proposal, u apiUnit, doc []byte, writes source.Creds) (alarmSend, error) {
	id := u.alarm.ID
	ok := []int{http.StatusOK}
	method, body, err := ociRequest(u, doc)
	if err != nil {
		return alarmSend{}, err
	}
	h := http.Header{}
	if u.alarm.Etag != "" {
		h.Set("If-Match", u.alarm.Etag)
	}
	if method == http.MethodDelete {
		ok = []int{http.StatusNoContent, http.StatusOK}
	}
	send := func(ctx context.Context) (int, []byte, error) {
		code, _, out, err := a.Call(ctx, method, a.OCIURL(id), body, h, writes, source.UnitLimit)
		return code, out, err
	}
	return alarmSend{send: send, ok: ok}, nil
}

func (ociWriter) tells(map[string]any) []string { return nil }

// ociFields are the fields of an alarm a change writes, sent alone in
// UpdateAlarm.
var ociFields = []string{"body", "isEnabled"}

// ociRequest is UpdateAlarm with the fields changed alone, or DeleteAlarm,
// each with the etag the alarm was read with, so a write made over a
// change Lapilli didn't see is refused (412).
func ociRequest(u apiUnit, doc []byte) (string, []byte, error) {
	if len(doc) == 0 {
		return http.MethodDelete, nil, nil
	}
	if u.Gone {
		return "", nil, refusal{"an OCI alarm is never made again here"}
	}
	after, err1 := decodeTree(doc)
	before, err2 := decodeTree(u.Raw)
	if err1 != nil || err2 != nil {
		return "", nil, refusal{"the alarm isn't JSON"}
	}
	a, _ := list(after["data"])[0].(map[string]any)
	b, _ := list(before["data"])[0].(map[string]any)
	body := map[string]any{}
	for _, f := range ociFields {
		if !reflect.DeepEqual(a[f], b[f]) {
			body[f] = a[f]
		}
	}
	for k := range a {
		if !slices.Contains(ociFields, k) && !reflect.DeepEqual(a[k], b[k]) {
			return "", nil, refusal{"the change writes a field of the alarm Lapilli doesn't change: " + k}
		}
	}
	if len(body) == 0 {
		return "", nil, refusal{"the change writes nothing to the alarm"}
	}
	out, err := json.Marshal(body)
	return http.MethodPut, out, err
}
