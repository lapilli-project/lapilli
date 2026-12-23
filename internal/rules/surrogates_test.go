package rules

import (
	"context"
	"reflect"
	"testing"
)

// JSON that escapes an emoji, as Python and Datadog's API write it, is read.
func TestJSONSurrogates(t *testing.T) {
	const prom = `{"groups":[{"name":"g","rules":[{"alert":"A \ud83d\udea8","expr":"up == 0","annotations":{"summary":"down \ud83d\udea8"}}]}]}`
	rs, err := FromDocsContext(context.Background(), []Doc{{Source: "r.json", Data: []byte(prom)}})
	if err != nil || len(rs) != 1 || rs[0].Name != "A 🚨" {
		t.Errorf("%+v %v", rs, err)
	}
	const dd = `[{"id":1,"name":"Up \ud83d\udea8","type":"metric alert","query":"avg(last_5m):avg:a.b{*} > 5","message":"m \ud83d\udea8","options":{"thresholds":{"critical":5}}}]`
	rs, err = readMonitors(t, "m.json", dd, true)
	if err != nil || len(rs) != 1 || rs[0].Name != "Up 🚨" || rs[0].Unsupported != "" {
		t.Errorf("%+v %v", rs, err)
	}
	want := map[string]any{"a": "🚨"}
	if v, err := UnmarshalYAML([]byte(`{"a":"\ud83d\udea8"}`)); err != nil || !reflect.DeepEqual(v, want) {
		t.Errorf("%v %v", v, err)
	}
	if v, err := DecodeYAML(context.Background(), []byte(`{"a":"\ud83d\udea8"}`)); err != nil || !reflect.DeepEqual(v, []any{want}) {
		t.Errorf("%v %v", v, err)
	}
	if v, err := decodeRules(context.Background(), []byte(`{"a":"\ud83d\udea8"}`)); err != nil || !reflect.DeepEqual(v, []any{want}) {
		t.Errorf("%v %v", v, err)
	}
}
