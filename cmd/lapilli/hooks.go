package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"lapilli.dev/internal/hooks"
	"lapilli.dev/internal/verdict"
)

const hooksUsage = `lapilli hooks is the doorbell of the watch (recipes/watch): it checks a code
host's webhook and tells the watch which repository to look at again, so that
a pull request is backtested within seconds of a push and not at the next
round. It holds the webhook's secret and nothing else: no token, no key,
nothing of serve's. It connects to nothing (run it with no route out), and it
believes nothing of a delivery but the repository's id: what is backtested is
what the host says when the watch looks (docs/design/hooks.md).

Usage:
  lapilli hooks --host HOST --repositories FILE --secret-file FILE [options]

  --host HOST         the watch's host, as serve.backtest.watch.host names
                      it: github, gitlab, gitea (Gitea and Forgejo),
                      bitbucket or azure-devops. One host a doorbell
  --repositories FILE the watch's own file of repositories (64 KiB, 1 to
                      100 entries); it reads their id, repository, project
                      and QUEUES, and the watch checks the rest. SIGHUP reads
                      it again; a file that fails its checks leaves the last
  --secret-file FILE  what proves a delivery, 32 bytes to 4 KiB, one line
                      break at its end taken off, read for each request so
                      that a rotated secret is taken at once. GitHub's,
                      Gitea's and Bitbucket's: the webhook's secret. GitLab's:
                      the signing token (whsec_ and base64) or the older
                      secret token. Azure DevOps': USER:PASSWORD, the
                      subscription's basic authentication
  --authorization-file FILE
                      gitea alone: the webhook's Authorization header, whole,
                      checked before the body is read
  --listen ADDR       deliveries, POST /v1/hooks, and the chat command's
                      POST /v1/chat/TOOL (default :8085)
  --wakes-listen ADDR GET /wakes, which only the watch may reach (default
                      127.0.0.1:8086; the chart gives :8086 behind a
                      NetworkPolicy)
  --metrics-listen ADDR
                      /healthz, /readyz and /metrics here, alone (default
                      none)

The chat command (off unless a tool's secret file is given): a pull request's
link, "backtest LINK", asks the watch to look at its repository again, and a
rule's name, "rule NAME", is answered with a link to serve's page for it. It
answers at once or not at all, to the one who asked, and reads nothing of
serve's or the host's:
  --slack-signing-secret-file FILE
                      a Slack app's slash command: POST /v1/chat/slack
  --mattermost-token-file FILE
                      a Mattermost custom slash command: POST /v1/chat/mattermost
                      (its token is 26 characters: 26 bytes to 4 KiB here, 32
                      to 4 KiB for the other secrets)
  --teams-token-file FILE
                      a Microsoft Teams outgoing webhook's security token, as
                      Teams shows it (base64): POST /v1/chat/teams
  --external-url URL  serve's, as lapilli serve --external-url takes it:
                      https, a host, no path. Needed with a chat tool
  --web-url URL       where a pull request's link points: https://github.com,
                      https://gitlab.com or https://bitbucket.org by host;
                      needed with a chat tool for gitea and azure-devops
                      (https://dev.azure.com/ORG)
  --chat-rate N       answers a second in all, 1 to 50 (default 5); a user
                      is answered once a second
  --log-format FORMAT text (the default) or json: the log, which goes to
                      stderr, as lines of text or as one JSON object a line,
                      with time, level, severity (DEBUG, INFO, WARNING or
                      ERROR), message and the rest. net/http's own errors are
                      lines of it too. A line written before the log starts
                      (a wrong flag, a failure to start) is plain text, as is
                      a crash's

A secret is read from its file, never from a flag or the environment, and is
never in a log, an error or an answer. It logs to stderr, and /metrics counts
lapilli_hooks_deliveries_total{result}, lapilli_hooks_wakes_waiting,
lapilli_hooks_wakes_asked_total, lapilli_hooks_chat_answers_total{tool,answer},
lapilli_hooks_chat_refused_total{tool} and lapilli_hooks_chat_busy_total{tool}. SIGINT and SIGTERM stop it: what
is under way gets 5 seconds.
`

type hooksConfig struct {
	host, repositories, secretFile, authFile string
	listen, wakesListen, metricsListen       string
	slackFile, mattermostFile, teamsFile     string
	webURL, externalURL                      string
	chatRate                                 int
	logFormat                                string
}

// hooksWith is what a test gives lapilli hooks that no flag says.
type hooksWith struct {
	ctx       context.Context
	now       func() time.Time
	listening func(deliveries, wakes, metrics net.Addr)
}

func runHooks(args []string, stdout, stderr io.Writer) int { return hooksOn(args, nil, stdout, stderr) }

func readHooksFlags(args []string) (cfg hooksConfig, help bool, err error) {
	cfg = hooksConfig{listen: ":8085", wakesListen: "127.0.0.1:8086", chatRate: 5, logFormat: "text"}
	for i := 0; i < len(args); i++ {
		name, val, hasVal := strings.Cut(args[i], "=")
		if name == "-h" || name == "--help" {
			return cfg, true, nil
		}
		dst := map[string]*string{
			"--host": &cfg.host, "--repositories": &cfg.repositories, "--secret-file": &cfg.secretFile,
			"--authorization-file": &cfg.authFile, "--listen": &cfg.listen, "--wakes-listen": &cfg.wakesListen,
			"--metrics-listen": &cfg.metricsListen, "--slack-signing-secret-file": &cfg.slackFile,
			"--mattermost-token-file": &cfg.mattermostFile, "--teams-token-file": &cfg.teamsFile,
			"--web-url": &cfg.webURL, "--external-url": &cfg.externalURL,
		}[name]
		if dst == nil && name != "--chat-rate" && name != "--log-format" {
			return cfg, false, fmt.Errorf("unknown option %s", safeFlag(name))
		}
		if !hasVal {
			if i+1 >= len(args) {
				return cfg, false, fmt.Errorf("%s needs a value", name)
			}
			i++
			val = args[i]
		}
		if name == "--chat-rate" {
			n, perr := strconv.Atoi(val)
			if perr != nil || n < 1 || n > 50 {
				return cfg, false, errors.New("--chat-rate: want 1 to 50")
			}
			cfg.chatRate = n
			continue
		}
		if name == "--log-format" {
			if err := checkLogFormat(val); err != nil {
				return cfg, false, err
			}
			cfg.logFormat = val
			continue
		}
		*dst = val
	}
	return cfg, false, nil
}

func safeFlag(s string) string {
	if len(s) > 40 || strings.IndexFunc(s, func(r rune) bool { return r < 0x21 || r > 0x7e }) >= 0 {
		return "(not a flag)"
	}
	return s
}

// webAddress is a URL a link may be made of: a host, and no credentials,
// query or fragment, and nothing a chat tool would read as markup.
func webAddress(flag, v string, path bool) (*url.URL, error) {
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "https" && !(path && u.Scheme == "http")) || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || strings.ContainsAny(v, "<>| \t\r\n\\") || strings.Contains(v, "?") || strings.Contains(v, "#") {
		return nil, fmt.Errorf("%s: want an https URL with a host and no credentials, query or fragment", flag)
	}
	if !path && u.Path != "" && u.Path != "/" {
		return nil, fmt.Errorf("%s: serve is at the root of its host, as its links are: give no path", flag)
	}
	return u, nil
}

// readSecretFile is a secret file's content: 32 bytes to 4 KiB (26 for a
// Mattermost token, which is 26 characters), one line break at its end
// taken off. Its error says nothing of what it held.
func readSecretFile(path string) ([]byte, error) { return readSecretOf(path, hooks.SecretLeast) }

func readSecretOf(path string, least int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("the secret file can't be read")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, hooks.SecretMost+3))
	if err != nil {
		return nil, errors.New("the secret file can't be read")
	}
	b = []byte(strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r"))
	if len(b) < least || len(b) > hooks.SecretMost {
		return nil, fmt.Errorf("the secret file holds %s, not %d bytes to 4 KiB", sizeWord(len(b)), least)
	}
	return b, nil
}

func sizeWord(n int) string {
	if n > hooks.SecretMost {
		return "more than 4 KiB"
	}
	return strconv.Itoa(n) + " bytes"
}

// checkSecretForm holds a secret to the form its host and tool take.
func checkSecretForm(host string, b []byte) error {
	switch {
	case host == "gitlab" && strings.HasPrefix(string(b), hooks.SigningPrefix):
		if k, err := base64Std(strings.TrimPrefix(string(b), hooks.SigningPrefix)); err != nil || len(k) < hooks.SecretLeast {
			return fmt.Errorf("the signing token isn't whsec_ and the base64 of a key of %d bytes at least", hooks.SecretLeast)
		}
	case host == "azure-devops":
		if user, pass, ok := strings.Cut(string(b), ":"); !ok || user == "" || pass == "" {
			return errors.New("want USER:PASSWORD, the subscription's basic authentication")
		}
	}
	return nil
}

// hooksOn is lapilli hooks; with, as a test runs it.
func hooksOn(args []string, with *hooksWith, stdout, stderr io.Writer) int {
	refuse := func(err error) int {
		fmt.Fprintf(stderr, "lapilli hooks: %s\nRun \"lapilli hooks -h\" for the options.\n", verdict.Clean(err.Error()))
		return 2
	}
	cfg, help, err := readHooksFlags(args)
	if err != nil {
		return refuse(err)
	}
	if help {
		fmt.Fprint(stdout, hooksUsage)
		return 0
	}
	if with == nil {
		with = &hooksWith{}
	}
	d, err := newDoorbell(cfg)
	if err != nil {
		return refuse(err)
	}
	level := slog.LevelInfo
	d.log = slog.New(newLogHandler(stderr, level, cfg.logFormat))
	if with.now != nil {
		d.now = with.now
	}
	parent := with.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stop()
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)

	listen := func(addr string) (net.Listener, error) {
		if addr == "" {
			return nil, nil
		}
		return net.Listen("tcp", addr)
	}
	var lns [3]net.Listener
	for i, addr := range []string{cfg.listen, cfg.wakesListen, cfg.metricsListen} {
		ln, err := listen(addr)
		if err != nil {
			for _, l := range lns {
				if l != nil {
					l.Close()
				}
			}
			fmt.Fprintf(stderr, "lapilli hooks: can't listen on %s\n", verdict.Clean(addr))
			return 1
		}
		lns[i] = ln
	}
	logger := slog.NewLogLogger(d.log.Handler(), slog.LevelWarn)
	serve := func(ln net.Listener, h http.Handler) *http.Server {
		if ln == nil {
			return nil
		}
		s := &http.Server{
			Handler: h, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 30 * time.Second,
			IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 16 << 10, ErrorLog: logger,
		}
		go func() { _ = s.Serve(ln) }()
		return s
	}
	servers := []*http.Server{serve(lns[0], d.handler()), serve(lns[1], d.wakes), serve(lns[2], d.metricsHandler())}
	var addrs [3]net.Addr
	for i, l := range lns {
		if l != nil {
			addrs[i] = l.Addr()
		}
	}
	d.log.Info("lapilli hooks listening", "host", cfg.host, "deliveries", addrOf(addrs[0]), "wakes", addrOf(addrs[1]), "metrics", addrOf(addrs[2]),
		"repositories", len(*d.repos.Load()), "chat", strings.Join(d.chatTools(), ","))
	if with.listening != nil {
		with.listening(addrs[0], addrs[1], addrs[2])
	}
	for {
		select {
		case <-hup:
			d.reload()
			continue
		case <-ctx.Done():
		}
		break
	}
	shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for _, s := range servers {
		if s != nil {
			wg.Add(1)
			go func() { defer wg.Done(); _ = s.Shutdown(shut) }()
		}
	}
	wg.Wait()
	return 0
}

func addrOf(a net.Addr) string {
	if a == nil {
		return ""
	}
	return a.String()
}

// doorbell is lapilli hooks' state.
type doorbell struct {
	cfg   hooksConfig
	check hooks.Check
	web   *url.URL
	ext   *url.URL
	repos atomic.Pointer[[]hooks.Repository]
	wakes *hooks.Wakes
	rate  *hooks.Rate
	now   func() time.Time
	log   *slog.Logger
	gate  chan struct{} // the deliveries' bodies read at once
	// chatGate is the chat command's places, apart from the deliveries': a
	// slow chat body can't make a delivery wait, nor the other way round.
	chatGate   chan struct{}
	bodyWithin time.Duration // how long a body is read, once it has a place
	m          doorbellMetrics
	said       refusals
}

// bodiesAtOnce is how many bodies are read and checked at once: that many
// deliveries' and, apart, that many chat requests'.
const bodiesAtOnce = 4

// bodyReadWithin is how long a body is read once it has a place: a place is
// held briefly, whatever the sender trickles (the request's 20 seconds,
// ReadTimeout, would hold it far longer).
const bodyReadWithin = 5 * time.Second

var chatTools = []string{"slack", "mattermost", "teams"}

// newDoorbell checks the flags against each other and the files, and reads
// the repositories.
func newDoorbell(cfg hooksConfig) (*doorbell, error) {
	if cfg.host == "" || cfg.repositories == "" || cfg.secretFile == "" {
		return nil, errors.New("--host, --repositories and --secret-file are needed")
	}
	check := hooks.CheckOf(cfg.host)
	if check == nil {
		return nil, fmt.Errorf("--host %s: want github, gitlab, gitea, bitbucket or azure-devops", safeFlag(cfg.host))
	}
	if cfg.authFile != "" && cfg.host != "gitea" {
		return nil, errors.New("--authorization-file is for --host gitea alone")
	}
	for _, a := range []struct{ flag, addr string }{{"--listen", cfg.listen}, {"--wakes-listen", cfg.wakesListen}, {"--metrics-listen", cfg.metricsListen}} {
		if a.addr == "" && a.flag == "--metrics-listen" {
			continue
		}
		if _, port, err := net.SplitHostPort(a.addr); err != nil || port == "" {
			return nil, fmt.Errorf("%s: want ADDR:PORT, such as :8085", a.flag)
		}
	}
	same := func(a, b string) bool {
		_, pa, _ := net.SplitHostPort(a)
		return a == b && pa != "0"
	}
	if same(cfg.listen, cfg.wakesListen) || (cfg.metricsListen != "" && (same(cfg.metricsListen, cfg.listen) || same(cfg.metricsListen, cfg.wakesListen))) {
		return nil, errors.New("--listen, --wakes-listen and --metrics-listen are three ports")
	}
	if err := func() error {
		b, err := readSecretFile(cfg.secretFile)
		if err != nil {
			return fmt.Errorf("--secret-file: %w", err)
		}
		if err := checkSecretForm(cfg.host, b); err != nil {
			return fmt.Errorf("--secret-file: %w", err)
		}
		if cfg.authFile != "" {
			if _, err := readSecretFile(cfg.authFile); err != nil {
				return fmt.Errorf("--authorization-file: %w", err)
			}
		}
		for _, t := range []struct{ flag, path string }{{"--slack-signing-secret-file", cfg.slackFile}, {"--mattermost-token-file", cfg.mattermostFile}, {"--teams-token-file", cfg.teamsFile}} {
			if t.path == "" {
				continue
			}
			least := hooks.SecretLeast
			if t.flag == "--mattermost-token-file" {
				least = hooks.MattermostLeast
			}
			b, err := readSecretOf(t.path, least)
			if err != nil {
				return fmt.Errorf("%s: %w", t.flag, err)
			}
			if t.flag == "--teams-token-file" {
				if k, err := base64Std(string(b)); err != nil || len(k) == 0 {
					return fmt.Errorf("%s: want the security token as Teams shows it (base64)", t.flag)
				}
			}
		}
		return nil
	}(); err != nil {
		return nil, err
	}
	d := &doorbell{cfg: cfg, check: check, wakes: hooks.NewWakes(hooks.MostWakes), rate: hooks.NewRate(cfg.chatRate),
		now: time.Now, gate: make(chan struct{}, bodiesAtOnce), chatGate: make(chan struct{}, bodiesAtOnce), bodyWithin: bodyReadWithin, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	d.said.m = map[string]*refusal{}
	d.m.start()
	repos, err := hooks.ReadRepositories(cfg.repositories, cfg.host)
	if err != nil {
		return nil, fmt.Errorf("--repositories: %w", err)
	}
	d.repos.Store(&repos)
	chat := len(d.chatTools()) > 0
	if cfg.webURL != "" || chat {
		web := cfg.webURL
		if web == "" {
			web = map[string]string{"github": "https://github.com", "gitlab": "https://gitlab.com", "bitbucket": "https://bitbucket.org"}[cfg.host]
		}
		if web == "" {
			return nil, fmt.Errorf("--web-url is needed with a chat tool for --host %s", cfg.host)
		}
		if d.web, err = webAddress("--web-url", web, true); err != nil {
			return nil, err
		}
	}
	if chat && cfg.externalURL == "" {
		return nil, errors.New("--external-url is needed with a chat tool: serve's, where a rule's link points")
	}
	if cfg.externalURL != "" {
		if d.ext, err = webAddress("--external-url", cfg.externalURL, false); err != nil {
			return nil, err
		}
	}
	return d, nil
}

func (d *doorbell) chatTools() []string {
	var on []string
	for _, t := range chatTools {
		if d.toolFile(t) != "" {
			on = append(on, t)
		}
	}
	return on
}

func (d *doorbell) toolFile(tool string) string {
	switch tool {
	case "slack":
		return d.cfg.slackFile
	case "mattermost":
		return d.cfg.mattermostFile
	case "teams":
		return d.cfg.teamsFile
	}
	return ""
}

// reload reads the repositories again; a file that fails leaves the last.
func (d *doorbell) reload() {
	repos, err := hooks.ReadRepositories(d.cfg.repositories, d.cfg.host)
	if err != nil {
		d.log.Warn("the repositories file wasn't taken: the last one stays", "error", verdict.Clean(err.Error()))
		return
	}
	d.repos.Store(&repos)
	d.log.Info("the repositories file was read again", "repositories", len(repos))
}

var errSecretFile = errors.New("secret")

func (d *doorbell) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/hooks", d.delivery)
	for _, t := range d.chatTools() {
		mux.HandleFunc("POST /v1/chat/"+t, func(w http.ResponseWriter, r *http.Request) { d.chat(t, w, r) })
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func mediaType(r *http.Request) string {
	t, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return ""
	}
	return t
}

// acquire takes one of a gate's places for a body, and gives the body's read
// a deadline of its own, bodyWithin: a place is held for that long at most,
// whatever a sender trickles. False when the places are taken.
func (d *doorbell) acquire(gate chan struct{}, w http.ResponseWriter) bool {
	select {
	case gate <- struct{}{}:
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(d.bodyWithin))
		return true
	default:
		return false
	}
}

// busyDelivery answers a delivery that found no place: 202, as any
// delivery the doorbell drops (the watch's POLL round finds what it missed,
// and a refusal counts toward a host switching the webhook off: GitLab
// disables it after four failures in a row, and GitHub doesn't redeliver).
// Azure DevOps alone is answered 503 with Retry-After: it retries a 503,
// which it counts as a transient answer, and a 202 would give up the wake
// it would have retried.
func (d *doorbell) busyDelivery(w http.ResponseWriter) {
	d.m.deliveries[resBusy].Add(1)
	d.dropped(w)
}

// dropped answers 202, a delivery the doorbell didn't use; Azure DevOps'
// answer is transient instead (503 with Retry-After: 1), as it is the one
// host that retries one and puts a subscription on probation on any other
// answer that isn't 2xx.
func (d *doorbell) dropped(w http.ResponseWriter) {
	if d.cfg.host == "azure-devops" {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "not taken", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// busyChat answers a chat request that found no place: 200 with the fixed
// busy answer in the tool's own form, which the tool shows the asker as a
// line (a 503 it shows as an error), counted in chat_busy.
func (d *doorbell) busyChat(tool string, w http.ResponseWriter) {
	d.m.chatBusy[tool].Add(1)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(chatBody(tool, hooks.Busy()))
}

// chatBody is ans in the form of tool.
func chatBody(tool string, ans hooks.Answer) []byte {
	switch tool {
	case "slack":
		return ans.Slack()
	case "mattermost":
		return ans.Mattermost()
	default:
		return ans.Teams()
	}
}

func (d *doorbell) secrets() (hooks.Secret, error) {
	key, err := readSecretFile(d.cfg.secretFile)
	if err != nil {
		return hooks.Secret{}, errSecretFile
	}
	s := hooks.Secret{Key: key}
	if d.cfg.authFile != "" {
		if s.Authorization, err = readSecretFile(d.cfg.authFile); err != nil {
			return hooks.Secret{}, errSecretFile
		}
	}
	return s, nil
}

// failed answers what a check that gave err is answered with: not a body
// past its bound, which the caller answers.
func (d *doorbell) failed(w http.ResponseWriter, route string, err error) {
	var ref *hooks.Refused
	switch {
	case errors.As(err, &ref):
		d.noteRefused(route, ref.Reason)
		w.WriteHeader(http.StatusUnauthorized)
	case errors.Is(err, errSecretFile):
		d.noteRefused(route, "secret file")
		w.WriteHeader(http.StatusUnauthorized)
	default:
		d.noteRefused(route, "unreadable")
		http.Error(w, "bad request", http.StatusBadRequest)
	}
}

// delivery is POST /v1/hooks.
func (d *doorbell) delivery(w http.ResponseWriter, r *http.Request) {
	if mediaType(r) != "application/json" {
		d.m.deliveries[resRefused].Add(1)
		http.Error(w, "want application/json", http.StatusUnsupportedMediaType)
		return
	}
	if !d.acquire(d.gate, w) {
		d.busyDelivery(w)
		return
	}
	defer func() { <-d.gate }()
	r.Body = http.MaxBytesReader(w, r.Body, hooks.MaxBody)
	sec, err := d.secrets()
	if err == nil {
		var ev hooks.Event
		if ev, err = d.check(r, sec, d.now()); err == nil {
			d.took(w, ev)
			return
		}
	}
	if hooks.TooLarge(err) {
		// Nothing of such a body is used, and it isn't known who sent it (a
		// signature is over the whole body): 202, as a delivery dropped,
		// not 413, which counts toward a host switching the webhook off (a
		// fork's author can make a GitLab merge request's updates past
		// 1 MiB by their description alone). Azure DevOps': a transient
		// answer, 503, as its other non-2xx answers put it on probation.
		d.m.deliveries[resTooLarge].Add(1)
		d.dropped(w)
		return
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		// A body the sender left unfinished past the read deadline: nothing
		// of it is known (not who sent it), and a 400 would count toward
		// GitLab switching the hook off, which anyone who reaches the port
		// could cause by a body sent slowly. A delivery dropped, counted
		// busy: it held a place for as long as the deadline.
		d.busyDelivery(w)
		return
	}
	d.failed(w, "delivery", err)
	d.m.deliveries[resRefused].Add(1)
}

func (d *doorbell) took(w http.ResponseWriter, ev hooks.Event) {
	defer w.WriteHeader(http.StatusAccepted)
	if ev.Kind == hooks.Ignored {
		d.m.deliveries[resIgnored].Add(1)
		return
	}
	named, queues := false, false
	for _, r := range *d.repos.Load() {
		if r.ID == ev.Repository {
			named = true
			queues = queues || r.Queues
		}
	}
	if !named || (ev.Kind == hooks.MergeGroup && !queues) {
		d.m.deliveries[resIgnored].Add(1)
		return
	}
	d.m.deliveries[resTaken].Add(1)
	if d.wakes.Add(ev.Repository) {
		kind := "pull_request"
		if ev.Kind == hooks.MergeGroup {
			kind = "merge_group"
		}
		d.log.Info("a wake kept", "repository", ev.Repository, "kind", kind, ev.DeliveryKey(), ev.Delivery)
	}
}

// chat is POST /v1/chat/TOOL.
func (d *doorbell) chat(tool string, w http.ResponseWriter, r *http.Request) {
	want := "application/x-www-form-urlencoded"
	if tool == "teams" {
		want = "application/json"
	}
	if mediaType(r) != want {
		d.m.chatRefused[tool].Add(1)
		http.Error(w, "unsupported media type", http.StatusUnsupportedMediaType)
		return
	}
	if !d.acquire(d.chatGate, w) {
		d.busyChat(tool, w)
		return
	}
	defer func() { <-d.chatGate }()
	r.Body = http.MaxBytesReader(w, r.Body, hooks.MaxChatBody)
	least := hooks.SecretLeast
	if tool == "mattermost" {
		least = hooks.MattermostLeast
	}
	secret, err := readSecretOf(d.toolFile(tool), least)
	if err != nil {
		err = errSecretFile
	}
	var ask hooks.Ask
	if err == nil {
		now := d.now()
		switch tool {
		case "slack":
			ask, err = hooks.Slack(r, secret, now)
		case "mattermost":
			ask, err = hooks.Mattermost(r, secret)
		default:
			ask, err = hooks.Teams(r, secret)
		}
	}
	if err != nil {
		if hooks.TooLarge(err) {
			http.Error(w, "too large", http.StatusRequestEntityTooLarge)
		} else {
			d.failed(w, "chat "+tool, err)
		}
		d.m.chatRefused[tool].Add(1)
		return
	}
	if ask.Check {
		w.WriteHeader(http.StatusOK)
		return
	}
	var ans hooks.Answer
	if d.rate.Allow(ask.User, d.now()) {
		ans = hooks.Reply(ask.Text, d.cfg.host, d.web, d.ext, *d.repos.Load())
		if ans.Wake != "" && d.wakes.Add(ans.Wake) {
			d.log.Info("a wake kept", "repository", ans.Wake, "kind", "chat", "delivery", "")
		}
	} else {
		ans = hooks.Busy()
	}
	d.m.chatAnswers[tool][ans.Kind].Add(1)
	d.log.Info("a chat answer", "tool", tool, "answer", ans.Kind, "user", ask.User)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(chatBody(tool, ans))
}

// refusal is what is counted of a kind of refusal between two lines.
type refusal struct {
	count int
	last  time.Time
}

// refusals say a refusal once a minute for each kind, with its count: anyone
// who reaches the port could otherwise fill the log.
type refusals struct {
	mu sync.Mutex
	m  map[string]*refusal
}

func (d *doorbell) noteRefused(route, reason string) {
	kind := route + ": " + reason
	now := d.now()
	d.said.mu.Lock()
	r := d.said.m[kind]
	if r == nil {
		r = &refusal{}
		d.said.m[kind] = r
	}
	r.count++
	say, n := r.last.IsZero() || now.Sub(r.last) >= time.Minute, r.count
	if say {
		r.last, r.count = now, 0
	}
	d.said.mu.Unlock()
	if say {
		d.log.Warn("not verified", "route", route, "why", reason, "count", n)
	}
}

const (
	resTaken = iota
	resIgnored
	resRefused
	resTooLarge
	resBusy
)

var resultNames = []string{"taken", "ignored", "refused", "too_large", "busy"}
var chatAnswerNames = []string{"wake", "rule", "search", "help", "busy"}

type doorbellMetrics struct {
	deliveries  [5]atomic.Uint64
	chatAnswers map[string]map[string]*atomic.Uint64
	chatRefused map[string]*atomic.Uint64
	chatBusy    map[string]*atomic.Uint64
	init        sync.Once
}

func (d *doorbell) metricsHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok\n") })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok\n") })
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		var b strings.Builder
		b.WriteString("# HELP lapilli_hooks_deliveries_total Deliveries, by what was done with each.\n# TYPE lapilli_hooks_deliveries_total counter\n")
		for i, n := range resultNames {
			fmt.Fprintf(&b, "lapilli_hooks_deliveries_total{result=%q} %d\n", n, d.m.deliveries[i].Load())
		}
		fmt.Fprintf(&b, "# HELP lapilli_hooks_wakes_waiting Repositories waiting for the watch to ask.\n# TYPE lapilli_hooks_wakes_waiting gauge\nlapilli_hooks_wakes_waiting %d\n", d.wakes.Waiting())
		fmt.Fprintf(&b, "# HELP lapilli_hooks_wakes_asked_total Times the watch asked for its wakes.\n# TYPE lapilli_hooks_wakes_asked_total counter\nlapilli_hooks_wakes_asked_total %d\n", d.wakes.Asked())
		b.WriteString("# HELP lapilli_hooks_chat_answers_total The chat command's answers.\n# TYPE lapilli_hooks_chat_answers_total counter\n")
		for _, t := range chatTools {
			for _, a := range chatAnswerNames {
				fmt.Fprintf(&b, "lapilli_hooks_chat_answers_total{tool=%q,answer=%q} %d\n", t, a, d.m.chatAnswers[t][a].Load())
			}
		}
		b.WriteString("# HELP lapilli_hooks_chat_refused_total Chat requests not verified.\n# TYPE lapilli_hooks_chat_refused_total counter\n")
		for _, t := range chatTools {
			fmt.Fprintf(&b, "lapilli_hooks_chat_refused_total{tool=%q} %d\n", t, d.m.chatRefused[t].Load())
		}
		b.WriteString("# HELP lapilli_hooks_chat_busy_total Chat requests that found no place to be read in.\n# TYPE lapilli_hooks_chat_busy_total counter\n")
		for _, t := range chatTools {
			fmt.Fprintf(&b, "lapilli_hooks_chat_busy_total{tool=%q} %d\n", t, d.m.chatBusy[t].Load())
		}
		io.WriteString(w, b.String())
	})
	return mux
}

func (m *doorbellMetrics) start() {
	m.init.Do(func() {
		m.chatAnswers, m.chatRefused, m.chatBusy = map[string]map[string]*atomic.Uint64{}, map[string]*atomic.Uint64{}, map[string]*atomic.Uint64{}
		for _, t := range chatTools {
			m.chatAnswers[t] = map[string]*atomic.Uint64{}
			for _, a := range chatAnswerNames {
				m.chatAnswers[t][a] = new(atomic.Uint64)
			}
			m.chatRefused[t] = new(atomic.Uint64)
			m.chatBusy[t] = new(atomic.Uint64)
		}
	})
}

func base64Std(s string) ([]byte, error) { return base64.StdEncoding.DecodeString(s) }
