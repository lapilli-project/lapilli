package datadog

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
)

// read is Datadog answering every query with one body, as the client reads
// it, without the requests.
type read []byte

func (b read) QueryRange(_ context.Context, _ string, start, end time.Time, step time.Duration) ([]prom.Series, error) {
	a, err := readAnswer(bytes.NewReader(b), int(end.Sub(start)/step)+1)
	if err != nil {
		return nil, err
	}
	if err := a.spaced(step); err != nil {
		return nil, err
	}
	return a.over(start, end)
}

func (read) MetricType(context.Context, string) (string, time.Duration, error) {
	return "gauge", 0, nil
}

func (read) MaxSamples() int { return 100000 }

// FuzzMonitorAnswer reads any body as a timeseries answer and replays a
// monitor on what it gives: neither stops the run.
func FuzzMonitorAnswer(f *testing.F) {
	from := now.Add(-time.Hour)
	ms := from.UnixMilli()
	wrap := func(series, times, values string) []byte {
		return []byte(`{"data":{"type":"timeseries_response","attributes":{"series":` + series + `,"times":` + times + `,"values":` + values + `}}}`)
	}
	times := fmt.Sprintf("[%d,%d,%d]", ms, ms+60000, ms+120000)
	f.Add(wrap(`[{"group_tags":["host:a"],"query_index":0}]`, times, `[[1,null,200]]`), uint8(0))
	// Two series whose tags come to one set of labels, the second shorter.
	f.Add(wrap(`[{"group_tags":["host:a"],"query_index":0},{"group_tags":["host:a","novalue"],"query_index":0}]`, times, `[[1,2,3],[1000,null,null]]`), uint8(1))
	f.Add(wrap(`[]`, `[]`, `[]`), uint8(6))
	f.Add([]byte(`{"errors":"no"}`), uint8(11))
	dir := f.TempDir()
	var monitors []rules.Rule
	for i := range 8 {
		agg := []string{"max", "min", "sum", "avg"}[i%4]
		path := filepath.Join(dir, fmt.Sprint(i, ".json"))
		doc := fmt.Sprintf(`{"id":%d,"name":"m","type":"query alert","query":"%s(last_5m):max:m{*} by {host} > 100","options":{"thresholds":{"critical":100},"require_full_window":%t}}`,
			i+1, agg, i >= 4)
		if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
			f.Fatal(err)
		}
		rs, _, _, err := rules.ReadPicked(path, rules.Picking{Monitors: true})
		if err != nil || len(rs) != 1 || rs[0].Unsupported != "" {
			f.Fatalf("%v %+v", err, rs)
		}
		monitors = append(monitors, rs[0])
	}
	f.Fuzz(func(t *testing.T, body []byte, which uint8) {
		d := read(body)
		replay.Fired(context.Background(), replay.WithDatadog(d, d), monitors[which%8], from, from.Add(10*time.Minute), time.Minute)
	})
}
