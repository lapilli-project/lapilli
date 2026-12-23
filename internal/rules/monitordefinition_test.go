package rules

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// A monitor cut down to its definition is read as the whole answer is, and
// holds nothing personal nor anything that changes by itself.
func TestMonitorDefinition(t *testing.T) {
	const full = `{"id":101,"name":"Checkout latency","type":"metric alert","multi":true,"priority":2,"draft_status":"published",
		"query":"avg(last_5m):avg:checkout.latency{*} by {host} > 5","message":"Slow.","tags":["team:shop"],
		"creator":{"email":"maker@example.com","name":"A Maker"},"modified":"2026-01-02","created":"2026-01-01","overall_state":"Alert",
		"matching_downtimes":[{"id":1}],"restricted_roles":["r"],"org_id":7,"deleted":null,
		"options":{"thresholds":{"critical":5,"warning":4,"critical_recovery":3,"warning_recovery":2,"ok":1},
			"silenced":{"*":null},"notify_no_data":true,"no_data_timeframe":20,"on_missing_data":"default","require_full_window":true,"evaluation_delay":60,
			"new_host_delay":120,"timeout_h":2,"notify_by":["host"],"renotify_interval":30,"include_tags":true,
			"scheduling_options":{"evaluation_window":{},"other":1}}}`
	var doc map[string]any
	d := json.NewDecoder(strings.NewReader(full))
	d.UseNumber()
	if err := d.Decode(&doc); err != nil {
		t.Fatal(err)
	}
	cut, err := json.Marshal(MonitorDefinition(doc))
	if err != nil {
		t.Fatal(err)
	}
	for _, no := range []string{"creator", "maker@example.com", "modified", "created", "overall_state", "matching_downtimes",
		"restricted_roles", "org_id", "deleted", "silenced", "renotify", "include_tags", `"ok"`, `"other"`} {
		if strings.Contains(string(cut), no) {
			t.Errorf("holds %s: %s", no, cut)
		}
	}
	// Read with no context saying monitors are read, as a version kept is.
	read := func(b []byte) []Rule {
		rs, err := FromDocsContext(context.Background(), []Doc{{Source: "101", Namespace: "datadog-prod", Data: b}})
		if err != nil {
			t.Fatal(err)
		}
		return rs
	}
	was, is := read([]byte(full)), read(cut)
	if len(is) != 1 || is[0].Monitor == nil || is[0].Unsupported != "" || is[0].Source != "101" || !reflect.DeepEqual(was, is) {
		t.Errorf("read as %+v, the whole answer as %+v", is, was)
	}
}
