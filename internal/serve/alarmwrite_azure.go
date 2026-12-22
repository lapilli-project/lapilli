package serve

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"reflect"
	"strings"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/source"
)

// azureWriter writes Azure Monitor's alert rules.
type azureWriter struct{}

func (azureWriter) identity(c *Config) string { return c.ChangesAzureClientID }

func (azureWriter) keptTags(m map[string]any) map[string]string {
	out := map[string]string{}
	flatInto(out, m["tags"], "")
	return out
}

func (azureWriter) offered(_ context.Context, _ *source.Alarms, m map[string]any, _ apiUnit, kind string) (string, error) {
	if kind == ledger.KindSays && strings.EqualFold(str(m["type"]), "Microsoft.Insights/activityLogAlerts") &&
		unknownField(m, activityLogKnown) != "" {
		return noPathAzureFields, nil
	}
	return "", nil
}

func (azureWriter) saysFiring() bool { return false }

func (azureWriter) request(ctx context.Context, _ alarmTarget, a *source.Alarms, _ ledger.Proposal, u apiUnit, doc []byte, writes source.Creds) (alarmSend, error) {
	id := u.alarm.ID
	ok := []int{http.StatusOK}
	at, err := a.AzureURL(id)
	if err != nil {
		return alarmSend{}, refusal{err.Error()}
	}
	method, body, err := azureRequest(u, doc)
	if err != nil {
		return alarmSend{}, err
	}
	h := http.Header{}
	if u.alarm.Etag != "" && strings.Contains(strings.ToLower(id), "/scheduledqueryrules/") {
		h.Set("If-Match", u.alarm.Etag)
	}
	switch method {
	case http.MethodPut:
		ok = []int{http.StatusOK, http.StatusCreated}
	case http.MethodDelete:
		ok = []int{http.StatusOK, http.StatusNoContent}
	}
	send := func(ctx context.Context) (int, []byte, error) {
		code, _, out, err := a.Call(ctx, method, at, body, h, writes, source.UnitLimit)
		return code, out, err
	}
	return alarmSend{send: send, ok: ok}, nil
}

func (azureWriter) tells(map[string]any) []string { return nil }

// activityLogKnown are the fields of an activity log alert, at any depth,
// in the REST specification (activityLogAlerts_API 2026-01-01): its
// description is written as a PUT of the whole resource, which would lose
// any other. Its webhook and action properties are maps of any keys, not
// read below.
var activityLogKnown = setOf("id", "name", "type", "location", "tags", "properties", "tenantScope", "scopes", "condition",
	"resourceGroup", // Lapilli's own, written beside the id as it reads one, never sent
	"actions", "enabled", "description", "allOf", "anyOf", "field", "equals", "containsAny", "actionGroups", "actionGroupId",
	"webhookProperties", "actionProperties")

// azureRequest is the request that makes an Azure alert rule read as doc:
// a DELETE; a PUT of the whole rule, made again, or for an activity log
// alert's description, whose PATCH takes enabled alone; otherwise a PATCH
// of the properties changed alone, a description taken out sent empty.
func azureRequest(u apiUnit, doc []byte) (string, []byte, error) {
	if len(doc) == 0 {
		return http.MethodDelete, nil, nil
	}
	after, err := decodeTree(doc)
	if err != nil {
		return "", nil, refusal{"the alert rule as it is to be isn't JSON"}
	}
	whole := func() (string, []byte, error) {
		m := maps.Clone(after)
		for _, k := range []string{"id", "name", "type", "systemData", "etag", "resourceGroup"} {
			delete(m, k)
		}
		b, err := json.Marshal(m)
		return http.MethodPut, b, err
	}
	if u.Gone {
		return whole()
	}
	before, err := decodeTree(u.Raw)
	if err != nil {
		return "", nil, refusal{"the alert rule as read isn't JSON"}
	}
	bp, _ := before["properties"].(map[string]any)
	ap, _ := after["properties"].(map[string]any)
	changed := map[string]any{}
	for k, v := range ap {
		if !reflect.DeepEqual(bp[k], v) {
			changed[k] = v
		}
	}
	for k := range bp {
		if _, ok := ap[k]; ok {
			continue
		}
		if k != "description" {
			return "", nil, refusal{"the change takes a property out of the alert rule, which Lapilli doesn't write"}
		}
		// A description added where there was none, undone: a PATCH
		// merges, so leaving it out would leave it.
		changed[k] = ""
	}
	switch {
	case len(changed) == 0:
		return "", nil, refusal{"the change writes nothing to the alert rule"}
	case strings.EqualFold(str(after["type"]), "Microsoft.Insights/activityLogAlerts") && (len(changed) > 1 || changed["enabled"] == nil):
		if f := unknownField(after, activityLogKnown); f != "" {
			return "", nil, refusal{noPathAzureFields + ": " + f}
		}
		return whole()
	}
	b, err := json.Marshal(map[string]any{"properties": changed})
	return http.MethodPatch, b, err
}
