package serve

// lapilli serve as several replicas on one Postgres ledger
// (docs/design/replicas.md): one leads, and runs what must run once; every
// replica serves the pages, the API, MCP, sign-in and the intake ports,
// and writes what people and jobs send it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"lapilli.dev/internal/ledger"
)

// elected is what Elect is told of this replica.
func (s *Server) elected() ledger.Elected {
	return ledger.Elected{Version: s.cfg.Version, Status: s.publishedStatus, Stuck: s.stuck, Begins: s.beginTerm}
}

// beginTerm takes the sources' reads of the term before as this replica
// starts to lead term, told by Elect before the term's first heartbeat may
// say them: what this replica read of the sources is of a term it led
// before, kept while another led, which may have read them well all
// along. They are the leader's as it last said them, or this replica's
// own where it led that term itself, or else none (takeReads); what the
// first beat says is what was taken.
func (s *Server) beginTerm(term int64) {
	prev, ok := s.l.Led()
	s.takeReads(term, prev, ok)
}

// lead runs what must run once among the replicas, while this one leads,
// until ctx is done (it no longer leads, or serve stops): the runs and the
// backfill, the jobs (judging again, the incidents and deploys files, the
// check of the replay, the digest, near misses, proposals, changes carried
// out, reports, pruning), the rules watched and their versions, the
// outbox, and the on-call feeds. Each loop stops with ctx; lead returns
// once they all have. A SQLite ledger's process, or a Postgres one's with
// a single replica, leads from its start. failed is told of what makes
// serve stop: the rules' history that can't be added.
func (s *Server) lead(ctx context.Context, failed chan<- error) {
	// The data floors, worked out again in this term's first round.
	s.floorsReworked.Store(false)
	// The sources' reads are those of the term before, taken as the term
	// began (beginTerm).
	if s.l.Shared() {
		p, _ := s.l.Leader()
		s.log.Info("leading: this replica runs what is run once", "replica", s.l.ReplicaID(), "term", p.Term)
		defer s.log.Info("no longer leading", "replica", s.l.ReplicaID())
		// Another replica may have judged by another --linked-only since.
		s.logLinked(ctx)
		// The rules' history and the on-call turns, as a process does at
		// start, by the one that leads.
		if err := s.history(ctx); err != nil {
			if !steppingDown(ctx, err) {
				failed <- err
			}
			return
		}
		if err := s.onCallKept(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("reading the on-call turns kept", "err", err)
		}
	}
	// What is kept of the goals: another replica may have led since this
	// one last did. Let go again as the term ends.
	s.goalsTerm(ctx, false)
	defer s.goalsTerm(ctx, true)
	// --config read before anything else, whatever an earlier term kept the
	// ledger to: kept to at the next read, once it is read the same twice
	// in a row (reconcileConfig), and then as the file changes.
	if err := s.configTerm(ctx); err != nil && !steppingDown(ctx, err) {
		s.fail("keeping the ledger to --config", err)
	}
	// The rules are read before the first run, which replays them.
	raw := ""
	if s.replaying() {
		if err := s.look(ctx, &raw); err != nil {
			s.fail("reading the rules", err)
		}
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		s.work(ctx)
	}()
	go func() {
		defer wg.Done()
		s.watchConfig(ctx)
	}()
	if s.replaying() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.watch(ctx, raw)
		}()
	}
	if len(s.sendsTo()) > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.notify(ctx)
		}()
	}
	// What waits for a destination a route named that no flag here gives
	// any more: no sender above is started for it.
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.watchGone(ctx)
	}()
	if s.btPort != nil {
		// Pull request backtests, beside the worker: neither waits for
		// the other.
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.lane(ctx)
		}()
	}
	if s.cfg.OnCall != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.readOnCall(ctx)
		}()
	}
	wg.Wait()
}

// steppingDown says an error of the leader's work is its lease ending, not
// a failure: the replica follows again, and goes on serving.
func steppingDown(ctx context.Context, err error) bool {
	return ctx.Err() != nil || !ledger.Leads(ctx) || errors.Is(err, ledger.ErrNotLeading) || errors.Is(err, context.Canceled)
}

// still says whether the leader's work may go on with ctx: not done, and
// this replica still leads by its lease's clock. Looked at before each of
// the jobs, so one that no longer leads starts none of them; and each is a
// step of the work, which the lease is renewed only while one comes
// (stuck).
func (s *Server) still(ctx context.Context) bool {
	s.stepped()
	return ctx.Err() == nil && ledger.Leads(ctx)
}

// stepped notes that the leader's work made a step: a job begun, a run's
// piece.
func (s *Server) stepped() { s.stepAt.Store(time.Now().UnixNano()) }

// idle notes that the leader's work waits for its next round, done with
// this one.
func (s *Server) idle() {
	s.stepAt.Store(0)
	s.rounded.Store(time.Now().Unix())
}

// stuck says the leader's work, in a round, has made no progress for
// longer than stepWithin: no job begun, no run's piece, no request asked
// of a history, no rule replayed. Its lease is then given up, for a
// replica whose work isn't.
func (s *Server) stuck() bool {
	b := s.stepAt.Load()
	if b == 0 {
		return false
	}
	if n := s.asked.Requests.Load() + s.asked.Retries.Load() + s.replayed.Done.Load(); n != s.moved.Load() {
		s.moved.Store(n)
		s.stepAt.CompareAndSwap(b, time.Now().UnixNano())
		return false
	}
	return time.Since(time.Unix(0, b)) > stepWithin
}

// stepWithin is how long the leader's work may make no progress: three
// times the longest any one step takes, a request (each answer within 5
// min; a wait before asking again, 2 min at most) or a write (writeWithin,
// 5 min). Replaced in tests.
var stepWithin = 15 * time.Minute

// keepUp keeps what a follower shows that the leader's loops keep in
// theirs, until ctx is done: what the rules say, and Grafana's data
// sources and a Loki's places they are replayed with, read as the leader
// reads them (no version is recorded); and the on-call rotas, from the
// turns the leader keeps in the ledger. Nothing for a replica that leads.
func (s *Server) keepUp(ctx context.Context) {
	raw := ""
	var rota time.Time
	every := s.cfg.Watch
	if every <= 0 {
		every = time.Minute
	}
	for {
		if !s.l.Leading() {
			if s.replaying() {
				if err := s.peek(ctx, &raw); err != nil && ctx.Err() == nil {
					s.log.Warn("reading the rules, for what they say", "err", err)
				}
			}
			if s.cfg.OnCall != nil && time.Since(rota) >= min(s.cfg.OnCall.Every, time.Minute) {
				if err := s.onCallKept(ctx); err != nil && ctx.Err() == nil {
					s.log.Warn("reading the on-call turns kept", "err", err)
				}
				rota = time.Now()
			}
		} else {
			// What the leader read; read afresh when this one follows again.
			raw = ""
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// peek reads the rules as look does, for what pages show of them alone:
// no version is recorded, nothing is written.
func (s *Server) peek(ctx context.Context, raw *string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	rs, docs, err := s.readRules(ctx)
	if err != nil {
		return err
	}
	s.askScrape(ctx)
	s.askNotify(ctx)
	s.askAlertmanager(ctx)
	s.askSends(ctx)
	s.askJobs(ctx, s.matching(rs))
	if sum := docsSum(docs); sum != *raw {
		s.said(s.matching(rs))
		*raw = sum
	}
	return nil
}

// sharedStatus is what the leader says of what it is doing, for the
// followers' pages: what the status banner, the runs page and the pages'
// versions are made of.
type sharedStatus struct {
	Doing   string   `json:"doing,omitempty"`
	Args    []string `json:"args,omitempty"`
	ErrWhat string   `json:"err_what,omitempty"`
	Err     string   `json:"err,omitempty"`
	// ErrKind, ErrAt, ErrFlag and ErrCode are what the failure was, when
	// it was a history source's read (errClass).
	ErrKind    string         `json:"err_kind,omitempty"`
	ErrAt      string         `json:"err_at,omitempty"`
	ErrFlag    string         `json:"err_flag,omitempty"`
	ErrCode    int            `json:"err_code,omitempty"`
	Judged     float64        `json:"judged,omitempty"`
	Took       time.Duration  `json:"took,omitempty"`
	Runs       map[string]int `json:"runs,omitempty"`
	CheckEmpty []string       `json:"check_empty,omitempty"`
	CheckDay   time.Time      `json:"check_day,omitzero"`
	// CheckHistory and CheckHistoryOff are status.checkHistory and
	// status.historyOff.
	CheckHistory    string                `json:"check_history,omitempty"`
	CheckHistoryOff string                `json:"check_history_off,omitempty"`
	OnCall          map[string]onCallRead `json:"on_call,omitempty"`
	// Config is what the leader last made of --config.
	Config *configShown `json:"config,omitempty"`
	// Sources is what the leader saw of where incidents come from.
	Sources *sourcesSeen `json:"sources,omitempty"`
	// Goals is what the leader worked out of the goals after its last
	// round (docs/design/goals.md), in brief: the rest is in the ledger.
	Goals *goalsBrief `json:"goals,omitempty"`
	// Reads are how the leader's reads of each source went (sourcelist.go).
	Reads map[string]sourceRead `json:"reads,omitempty"`
	// Failing is when each source whose reads aren't counted first failed
	// to read, since it last read well, as the leader noted (noteFailing).
	Failing map[string]time.Time `json:"failing,omitempty"`
}

// ownStatus is this replica's status, as it would say it.
func (s *Server) ownStatus() sharedStatus {
	s.status.Lock()
	st := sharedStatus{Doing: s.status.doing, ErrWhat: s.status.errWhat, Err: s.status.err, Judged: s.status.judged, Took: s.status.took,
		Runs: maps.Clone(s.status.runs), CheckEmpty: slices.Clone(s.status.checkEmpty), CheckDay: s.status.checkDay,
		CheckHistory: s.status.checkHistory, CheckHistoryOff: s.status.historyOff}
	for _, a := range s.status.args {
		st.Args = append(st.Args, fmt.Sprint(a))
	}
	if c := s.status.errClass; c.err != "" && c.err == s.status.err {
		st.ErrKind, st.ErrAt, st.ErrFlag, st.ErrCode = c.kind, c.at, c.flag, c.code
	}
	s.status.Unlock()
	if s.cfg.OnCall != nil {
		st.OnCall = map[string]onCallRead{}
		for _, v := range s.onCallView() {
			st.OnCall[v.Name] = v
		}
	}
	st.Config = s.configShown()
	st.Sources = s.sourcesNow()
	st.Goals = s.goalsBriefNow()
	st.Reads = s.readsNow()
	st.Failing = s.failingNow()
	return st
}

// publishedStatus is what this replica says of itself while it leads.
func (s *Server) publishedStatus() []byte {
	b, _ := json.Marshal(s.ownStatus())
	return b
}

// shownStatus is the status pages show: this replica's own while it leads,
// with no replicas, or with no other known to lead; else the leader's, as
// it last said, a few seconds late at most.
func (s *Server) shownStatus() sharedStatus {
	if !s.follows() {
		return s.ownStatus()
	}
	p, _ := s.l.Leader()
	if len(p.Status) == 0 {
		return sharedStatus{}
	}
	s.leaderSaid.Lock()
	defer s.leaderSaid.Unlock()
	if string(p.Status) != s.leaderSaid.text {
		var st sharedStatus
		if json.Unmarshal(p.Status, &st) == nil {
			s.leaderSaid.text, s.leaderSaid.st = string(p.Status), st
		}
	}
	return s.leaderSaid.st
}

// follows says another replica leads, as last read: this one shows what
// that one says. One that knows of none, as before the first heartbeat is
// read, shows its own.
func (s *Server) follows() bool {
	if s.l.Leading() {
		return false
	}
	p, ok := s.l.Leader()
	return ok && !p.Self
}

// args are a status's arguments as tr takes them.
func (st sharedStatus) args() []any {
	out := make([]any, len(st.Args))
	for i, a := range st.Args {
		out[i] = a
	}
	return out
}

// posted is the context what was sent is noted with, once sent: with
// replicas, noted even when the lease ended meanwhile, or serve stops, as
// a notice sent is, so that the leader that follows doesn't send it again.
// Within postedWithin all the same: a database that stopped answering holds
// it no longer.
func (s *Server) posted(ctx context.Context) (context.Context, context.CancelFunc) {
	if !s.l.Shared() {
		return ctx, func() {}
	}
	return context.WithTimeout(ledger.WithoutLease(context.WithoutCancel(ctx)), postedWithin)
}

// postedWithin is how long noting what was sent waits at most.
const postedWithin = 30 * time.Second

// leadership says which replica leads, for /readyz.
func (s *Server) leadership() string {
	p, ok := s.l.Leader()
	var line string
	switch {
	case !ok:
		line = fmt.Sprintf("replica %s follows; no replica leads now (%d live)", s.l.ReplicaID(), s.l.Replicas())
	case p.Self:
		line = fmt.Sprintf("replica %s leads, term %d, since %s (%d live)", s.l.ReplicaID(), p.Term, p.Since.UTC().Format(time.RFC3339), s.l.Replicas())
	default:
		line = fmt.Sprintf("replica %s follows %s (%s), term %d, since %s (%d live)", s.l.ReplicaID(), p.ID, p.Version, p.Term,
			p.Since.UTC().Format(time.RFC3339), s.l.Replicas())
	}
	if s.l.WritesWaited() {
		line += "; writes wait on the ledger's writers' turn, which another session holds"
	}
	if n := s.l.SessionKeys(); n > 1 {
		line += fmt.Sprintf("; the live replicas sign sessions with %d keys", n)
	}
	return line
}

// askRejudge asks the leader, this replica or another, to judge every
// firing again, and to look at its jobs now: with replicas, through the
// ledger alone, which says whether it was done (rejudged), and not in this
// replica, which may lead later, when it has been.
func (s *Server) askRejudge(ctx context.Context) {
	if !s.l.Shared() {
		s.rejudge.Store(true)
	} else if err := s.l.AskRejudge(ctx); err != nil {
		s.log.Error("asking the replica that leads to judge again", "err", err)
	}
	s.poke()
}

// rejudgeAsked says whether another replica asked the leader to judge
// again since it last did: the count asked (Rejudges) past the one kept
// once judged.
func (s *Server) rejudgeAsked(ctx context.Context) (int64, bool) {
	if !s.l.Shared() {
		return 0, false
	}
	if err := s.l.Refresh(ctx); err != nil {
		return 0, false
	}
	n := s.l.Rejudges()
	done, err := s.l.Meta(ctx, "rejudged")
	if err != nil {
		return n, false
	}
	if done == "" {
		done = "0" // none asked, none done
	}
	return n, done != fmt.Sprint(n)
}

// shareLimits has the rate limits that guard the ledger's writes taken
// from buckets every replica shares, so that several replicas let through
// what one would: the tokens' writes, the notifications port's sources,
// the changes token's. What guards a process's own memory and time (one
// heavy request at a time, one write a token, the events' bytes) stays
// each replica's.
func (s *Server) shareLimits() {
	if !s.l.Shared() {
		return
	}
	for name, lim := range map[string]*limiter{"incidents-token": s.tokenRate, "firings-token": s.firingsRate, "tasks-token": s.tasksRate,
		"changes-token": s.changes.rate} {
		lim.share(s, name)
	}
	for src, lim := range s.responsesRate {
		lim.share(s, "responses-token:"+src)
	}
	for src, lim := range s.port.rates {
		lim.share(s, "notify:"+src)
	}
}

// joinable says this replica lives, before it serves, with the
// fingerprint of the key it signs sessions with. A session one key signs
// is none to another, and a sign-in begun on one replica fails on another
// that signs with another key. Live replicas with another key are taken
// for a rollout of a new key when this one's is the newest: it joins,
// saying so, and the replicas say how many keys sign sessions until the
// older go. One whose key is older than another live is refused: the
// rollout replaces it. Without --session-key-file each process makes a key
// of its own, never a new one for every replica: a second is refused, and
// the first warns.
func (s *Server) joinable(ctx context.Context) error {
	if !s.l.Shared() {
		return nil
	}
	signs := ""
	if s.in != nil && s.in.oidc != nil {
		signs = s.in.signs
	}
	others, newer, err := s.l.Join(ctx, signs)
	switch {
	case err != nil:
		return err
	case others > 0 && s.cfg.SessionKey == "":
		return fmt.Errorf("--session-key-file: %d other replicas of lapilli serve sharing this ledger sign sessions with another key: without --session-key-file, each process makes a key of its own: give them all the same one", others)
	case newer > 0:
		return fmt.Errorf("--session-key-file: replicas of lapilli serve sharing this ledger sign sessions with a key newer than this one's: give this one theirs (docs/design/signin.md, changing the session key)")
	case others > 0:
		s.log.Warn("other replicas sharing this ledger sign sessions with an older key: taken for the key changed, and this one joins. A session one key signs is none to the other until those replicas are replaced",
			"replicas", others)
	case signs != "" && s.cfg.SessionKey == "":
		s.log.Warn("sessions are signed with a key made for this process: a second replica sharing the ledger is refused until each has the same --session-key-file")
	}
	return nil
}
