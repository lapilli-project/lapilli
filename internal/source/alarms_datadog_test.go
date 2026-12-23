package source

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lapilli.dev/internal/datadog"
	"lapilli.dev/internal/ledger"
)

type ddList struct{ body *string }

func (l ddList) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(*l.body))}, nil
}

func TestDatadogKind(t *testing.T) {
	for _, u := range []string{"https://api.datadoghq.com", "https://api.datadoghq.eu/", "https://api.us2.ddog-gov.com"} {
		if k, err := AlarmsKind(u); err != nil || k != AlarmsDatadog {
			t.Errorf("%s: %q %v", u, k, err)
		}
	}
	for _, u := range []string{"https://app.datadoghq.com", "https://api.datadoghq.com/api/v1/monitor", "https://api.datadoghq.com?x=1", "http://api.datadoghq.com"} {
		if k, err := AlarmsKind(u); err == nil {
			t.Errorf("%s: %q", u, k)
		}
	}
	if AlarmsCredentials(AlarmsDatadog) != "" || AlarmsRulesCloud(AlarmsDatadog) != "datadog" {
		t.Error("the kind's row")
	}
}

// Each monitor is a document of its ID: what changes by itself makes no new
// one, and one Lapilli doesn't know is passed over.
func TestDatadogMonitorsRead(t *testing.T) {
	key := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(key, []byte("test-key-0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	body := ""
	c, err := datadog.New(datadog.Options{Base: "https://api.datadoghq.com", Keys: datadog.Keys{TokenFile: key}, PerHour: 36000000, Transport: ddList{&body}})
	if err != nil {
		t.Fatal(err)
	}
	a, err := NewAlarms("datadog-prod", "https://api.datadoghq.com", "lapilli-test")
	if err != nil {
		t.Fatal(err)
	}
	var warned []string
	a.Datadog, a.Warn = c, func(s string) { warned = append(warned, s) }
	list := func(state, who string) string {
		return `[{"id":101,"name":"Latency","type":"metric alert","query":"avg(last_5m):avg:a.b{*} > 5","overall_state":"` + state +
			`","creator":{"email":"` + who + `"},"options":{"thresholds":{"critical":5},"silenced":{"` + state + `":1}}},
			{"id":102,"name":"Both","type":"composite","query":"1 && 2"},
			{"id":103,"name":"New","type":"quantum alert","query":"x"}]`
	}
	body = list("OK", "maker@example.com")
	rs, docs, err := a.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 2 || len(docs) != 2 || docs[0].Source != "101" || docs[0].Namespace != "datadog-prod" || rs[0].Unsupported != "" || rs[1].Unsupported == "" {
		t.Fatalf("rules %+v, documents %+v", rs, docs)
	}
	if len(warned) != 1 || !strings.Contains(strings.Join(warned, " "), `monitor 103, of type "quantum alert"`) {
		t.Errorf("warned %q", warned)
	}
	// Only the one not replayed is tied to its history, by its ID.
	ties, _ := ledger.TiesOf(rs, []string{"Latency", "Both"})
	if len(ties) != 1 || ties[0].ID != "102" || ties[0].Rule != "Both" || ties[0].Source != "datadog-prod" {
		t.Errorf("ties %+v", ties)
	}
	body = list("Alert", "other@example.com")
	_, again, err := a.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for i, d := range again {
		if string(d.Data) != string(docs[i].Data) || strings.Contains(string(d.Data), "example.com") {
			t.Errorf("another document for the same definition:\n%s\n%s", docs[i].Data, d.Data)
		}
	}
	body = `{"errors":["no"]}`
	if rs, _, err := a.Read(context.Background()); err == nil {
		t.Errorf("an answer that isn't a list reads as %d monitors", len(rs))
	}
}
