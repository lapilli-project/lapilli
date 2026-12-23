package datadog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"lapilli.dev/internal/prom"
	"lapilli.dev/internal/rules"
)

// monitorsPage is how many monitors a request asks for, and maxPage the
// most of a page's answer read.
const (
	monitorsPage = 100
	maxPage      = 16 << 20
)

// listing is a list of monitors as far as it has been read: a read that ran
// out of time goes on from there, so that a low rate, which gives a page or
// two a try, reads them all in the end. at is when its last page was read.
type listing struct {
	sync.Mutex
	at    time.Time
	last  int64
	found []map[string]any
}

// listingFor is how long a list half read is gone on with.
const listingFor = time.Hour

// Monitors is every monitor the site lists, each cut down to what a replay
// reads of it (rules.MonitorDefinition): what else an answer says of a
// monitor, who made it and how it is now among it, never leaves here. A page
// that isn't a list of monitors fails the read, never read as none. Each
// page is asked for by the last ID before it: by number, a monitor deleted
// meanwhile would move another onto a page already read.
func (c *Client) Monitors(ctx context.Context) ([]map[string]any, error) {
	l := &c.listing
	l.Lock()
	defer l.Unlock()
	if c.now().Sub(l.at) > listingFor {
		l.last, l.found = 0, nil
	}
	for {
		got, err := c.monitorPage(ctx, l.last)
		if err != nil {
			return nil, err
		}
		for _, m := range got {
			l.found = append(l.found, rules.MonitorDefinition(m.doc))
			l.last = m.id
		}
		l.at = c.now()
		if len(got) == monitorsPage && len(l.found) <= rules.MaxMonitors {
			continue
		}
		out := l.found
		l.at, l.last, l.found = time.Time{}, 0, nil
		if len(out) > rules.MaxMonitors {
			return nil, fmt.Errorf("Datadog lists more than %d monitors", rules.MaxMonitors)
		}
		return out, nil
	}
}

type listed struct {
	id  int64
	doc map[string]any
}

// monitorPage is the monitors after an ID, in the order of theirs.
func (c *Client) monitorPage(ctx context.Context, after int64) ([]listed, error) {
	if err := c.wait(ctx); err != nil {
		return nil, err
	}
	b, err := c.api.Get(ctx, "/api/v1/monitor?id_offset="+strconv.FormatInt(after, 10)+"&page_size="+strconv.Itoa(monitorsPage), maxPage)
	if err != nil {
		var api *prom.APIError
		if errors.As(err, &api) && api.Status == http.StatusForbidden {
			return nil, fmt.Errorf("Datadog's monitors: the key needs the monitors_read permission: %w", err)
		}
		return nil, fmt.Errorf("Datadog's monitors: %w", err)
	}
	var got []map[string]any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	err = d.Decode(&got)
	if err != nil || got == nil || d.More() {
		return nil, errors.New("Datadog's monitors: an answer that isn't a list of them")
	}
	out := make([]listed, len(got))
	for i, m := range got {
		n, _ := m["id"].(json.Number)
		id, err := n.Int64()
		if err != nil || id <= after {
			return nil, errors.New("Datadog's monitors: an answer that isn't a list of them, each after the last by its ID")
		}
		out[i], after = listed{id, m}, id
	}
	return out, nil
}
