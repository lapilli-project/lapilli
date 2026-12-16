package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// The doorbell and the watch together: the doorbell's own handlers (what
// `lapilli hooks` serves, in this process, on loopback) and the watch
// (recipes/watch with github.sh against the GitHub stand-in) at once, with
// nothing between them but the wake the watch asks for. A signed delivery
// wakes the watch, which lists that repository on its next ask; one with a
// byte changed wakes nothing; a merge_group delivery wakes a repository with
// QUEUES and no other. Asks and rounds are counted, never timed: the watch's
// clock is the test's, moved as each ask is made.

// askProxy stands before the doorbell's /wakes port, passes each ask and its
// answer on as they are, and calls onAsk(n) before the nth is passed on.
type askProxy struct {
	*httptest.Server
	mu      sync.Mutex
	answers []string
	codes   []int
	headers []http.Header
}

func newAskProxy(t *testing.T, wakes string, onAsk func(n int)) *askProxy {
	t.Helper()
	p := &askProxy{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		n := len(p.answers) + 1
		p.answers = append(p.answers, "")
		p.codes = append(p.codes, 0)
		p.headers = append(p.headers, nil)
		p.mu.Unlock()
		if onAsk != nil {
			onAsk(n)
		}
		resp, err := http.Get("http://" + wakes + r.URL.RequestURI())
		if err != nil {
			t.Errorf("the doorbell's wakes: %v", err)
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		p.mu.Lock()
		p.answers[n-1], p.codes[n-1], p.headers[n-1] = string(body), resp.StatusCode, resp.Header.Clone()
		p.mu.Unlock()
		for k, v := range resp.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(resp.StatusCode)
		w.Write(body)
	}))
	t.Cleanup(p.Close)
	return p
}

// startDoorbell runs lapilli hooks as the command does, on loopback, on the
// repositories file given; it returns the deliveries' and the wakes'
// addresses.
func startDoorbell(t *testing.T, repositories string) (deliveries, wakes string) {
	t.Helper()
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	type addrs struct{ d, w net.Addr }
	got := make(chan addrs, 1)
	exit := make(chan int, 1)
	args := []string{"--host", "github", "--repositories", repositories, "--secret-file", writeFile(t, dir, "secret", whSecret),
		"--listen", "127.0.0.1:0", "--wakes-listen", "127.0.0.1:0", "--metrics-listen", "127.0.0.1:0"}
	go func() {
		exit <- hooksOn(args, &hooksWith{ctx: ctx, listening: func(d, w, _ net.Addr) { got <- addrs{d, w} }}, io.Discard, &logBuf{})
	}()
	t.Cleanup(func() {
		cancel()
		<-exit
	})
	a := <-got
	return a.d.String(), a.w.String()
}

// deliver sends a GitHub delivery of event, signed with the webhook's
// secret; flip changes one byte of the body after it was signed.
func deliver(t *testing.T, addr, event, action string, repository int, flip bool) int {
	t.Helper()
	body := fmt.Sprintf(`{"action":%q,"repository":{"id":%d},"pull_request":{"head":{"repo":{"id":%d}}}}`, action, repository, repository)
	sig := hexHMAC(whSecret, body)
	if flip {
		body = strings.Replace(body, `"opened"`, `"opened "`, 1)
		body = strings.Replace(body, `"checks_requested"`, `"checks_requested "`, 1)
	}
	req, err := http.NewRequest("POST", "http://"+addr+"/v1/hooks", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Event", event)
	req.Header.Set("X-GitHub-Delivery", "d-1")
	req.Header.Set("X-Hub-Signature-256", "sha256="+sig)
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestTheDoorbellAndTheWatchTogether(t *testing.T) {
	parallel(t)
	k := newWakeWatch(t, `{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts","QUEUES":"main"},{"repository":"o/s","id":5678,"PATHS":"alerts"}]}`)
	k.host.set(func() {
		k.host.gqlBody = gqlAnswer(1234, "main", 7200)
		k.host.refsBody = map[string]string{refsPath("main"): "[]"}
	})
	deliveries, wakes := startDoorbell(t, k.configFile)

	// What is done before each ask, in the order the watch makes them; the
	// clock is moved 11 seconds on each, past the 10 a repository's list
	// is kept from being asked again.
	codes := map[int]int{}
	steps := map[int]func(){
		1: func() { codes[1] = deliver(t, deliveries, "pull_request", "opened", 1234, false) },
		2: func() { codes[2] = deliver(t, deliveries, "pull_request", "opened", 5678, true) },
		3: func() { codes[3] = deliver(t, deliveries, "merge_group", "checks_requested", 1234, false) },
		4: func() { codes[4] = deliver(t, deliveries, "merge_group", "checks_requested", 5678, false) },
	}
	proxy := newAskProxy(t, wakes, func(n int) {
		k.wakes.setClock(k.wakes.t0 + int64(11*n))
		if f := steps[n]; f != nil {
			f()
		}
	})
	out := k.run("HOOKS_URL="+proxy.URL, "WATCH_WAKE_ASKS=5")

	proxy.mu.Lock()
	answers, answerCodes, headers := append([]string{}, proxy.answers...), append([]int{}, proxy.codes...), proxy.headers
	proxy.mu.Unlock()
	if want := []string{"1234\n", "", "1234\n", "", ""}; strings.Join(answers, "|") != strings.Join(want, "|") {
		t.Errorf("the doorbell answered %q, want %q\n%s", answers, want, out)
	}
	for i, c := range answerCodes {
		if c != 200 || headers[i].Get("Content-Type") != "text/plain; charset=utf-8" || headers[i].Get("Cache-Control") != "no-store" {
			t.Errorf("ask %d: %d %v", i+1, c, headers[i])
		}
	}
	if codes[1] != 202 || codes[2] != 401 || codes[3] != 202 || codes[4] != 202 {
		t.Errorf("the deliveries were answered %v", codes)
	}
	// o/r: the round's list and one for each of its two wakes; o/s: the
	// round's alone, its changed delivery and its merge group (no QUEUES)
	// waking nothing.
	if r, s := k.lists(); r != 3 || s != 1 {
		t.Errorf("lists of o/r %d (want 3), of o/s %d (want 1)\n%s", r, s, out)
	}
	k.host.mu.Lock()
	gqls := len(k.host.gqls)
	k.host.mu.Unlock()
	if gqls != 3 {
		t.Errorf("the queue was asked %d times, want 3 (the round's, and each wake's)", gqls)
	}
	if strings.Count(out, "repository 1234: woken by the doorbell") != 2 || strings.Contains(out, "repository 5678: woken") || strings.Contains(out, "were not taken") ||
		strings.Contains(out, "no repository's id here") {
		t.Errorf("the log:\n%s", out)
	}
}
