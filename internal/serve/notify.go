package serve

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/report"
)

// The notifier sends what the outbox holds: to a webhook, as JSON with a
// link to the page; to Slack, as a line of text. It runs apart from the
// worker, so a slow receiver holds up neither runs nor pages.

// dests are where what happens may be told: the webhook and Slack, as
// before routes, and with --config, each place a route may send to, which
// the routes pick among as each event is written (route). What asks
// whether to tell at all asks toldTo.
func (s *Server) dests() []string {
	return append(s.beforeRoutes(), s.routedDests()...)
}

// sendsTo are the places the outbox has anything for: where what happens is
// told, teams, whom only their digests go to, and the destinations reports
// are sent to by name.
func (s *Server) sendsTo() []string {
	out := s.dests()
	if len(s.cfg.TeamDigests) > 0 {
		out = append(out, teamDest)
	}
	if len(s.cfg.ReportDests) > 0 || s.cfg.Slack != "" || len(s.cfg.TeamDigests) > 0 {
		out = append(out, reportDest)
	}
	return out
}

// teamDest is a team's own digest, in the outbox.
const teamDest = "team"

// notify sends what the outbox holds, a loop for each place it goes, so a
// receiver that is down doesn't hold up the others.
func (s *Server) notify(ctx context.Context) {
	var wg sync.WaitGroup
	for _, dest := range s.sendsTo() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				if err := s.sendDue(ctx, dest, time.Now()); err != nil {
					s.fail("notifying", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(5 * time.Second):
				}
			}
		}()
	}
	wg.Wait()
}

// gonePlaces are the outbox's places of a destination a route named that
// this replica's flags no longer give, with a notice unsent: no sender
// starts for them (sendsTo).
func (s *Server) gonePlaces(ctx context.Context) ([]string, error) {
	places, err := s.l.UnsentPlaces(ctx, routedPrefix)
	if err != nil {
		return nil, err
	}
	senders := s.sendsTo()
	return slices.DeleteFunc(places, func(d string) bool { return slices.Contains(senders, d) }), nil
}

// sweepGone tries, as the leader, what waits for a destination no flag of
// this replica's gives any more (gonePlaces): each notice fails, posting
// nothing (sendRouted), and is tried again later and given up on as any,
// so that the pages count it, rather than wait unsent and unsaid. A
// replica that gives it, leading later, sends what is still waiting.
func (s *Server) sweepGone(ctx context.Context, now time.Time) error {
	gone, err := s.gonePlaces(ctx)
	if err != nil {
		return err
	}
	for _, d := range gone {
		if err := s.sendDue(ctx, d, now); err != nil {
			return err
		}
	}
	return nil
}

// watchGone sweeps what waits for a destination gone (sweepGone) every
// minute, until ctx is done.
func (s *Server) watchGone(ctx context.Context) {
	for {
		if err := s.sweepGone(ctx, time.Now()); err != nil && ctx.Err() == nil {
			s.fail("notifying", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

// sendDue sends the notices due to dest at now, the oldest first: the
// outbox keeps the wall clock's time, not the runs'. At the first that
// fails, the rest wait for the next round, rather than each wait out a
// receiver that is down; except teams' and reports', each its own
// receiver, and a destination gone, which none is waited out for.
func (s *Server) sendDue(ctx context.Context, dest string, now time.Time) error {
	each := dest == teamDest || dest == reportDest || !slices.Contains(s.sendsTo(), dest)
	var due []ledger.Notice
	if !s.l.Shared() {
		var err error
		if due, err = s.l.Due(ctx, dest, now, 50); err != nil {
			return err
		}
	}
	var last int64
	round := time.Now()
	for i := 0; i < 50; i++ {
		// Read through a reader, or claimed: sent only while this process
		// still holds the ledger, and leads, or a process that took it
		// over sends it too.
		if err := s.l.Hold(ctx); err != nil {
			return err
		}
		within := 10 * time.Second
		var n ledger.Notice
		if s.l.Shared() {
			// Claimed for this sender alone, one at a time: another, a
			// leader for a moment beside this one, takes another or none.
			// Sent well within the claim, or not at all.
			// Now, as of the round's now: a claim lasts from when it is
			// taken, however long the round has run.
			claimed := time.Now()
			x, ok, err := s.l.Claim(ctx, dest, now.Add(claimed.Sub(round)), last)
			if err != nil || !ok {
				return err
			}
			n, within, last = x, min(within, ledger.ClaimFor()/2-time.Since(claimed)), x.ID
		} else {
			if i >= len(due) {
				return nil
			}
			n = due[i]
		}
		sctx, cancel := context.WithTimeout(ctx, within)
		err := s.send(sctx, n)
		cancel()
		if ctx.Err() != nil {
			return nil
		}
		result := "sent"
		if err != nil {
			result = "failed"
		}
		s.status.Lock()
		s.status.notices[n.Dest+" "+result]++
		s.status.Unlock()
		if err != nil {
			// The first try that fails is what a webhook that blinked does;
			// the last is the one after which the notice is let go.
			tries := n.Attempts + 1
			switch {
			case tries >= ledger.GiveUpAfter:
				s.log.Warn("a notice wasn't sent, and isn't tried again", "event", n.Event, "to", n.Dest, "attempts", tries, "err", err)
			case tries == 1:
				s.log.Info("a notice wasn't sent; it is tried again later", "event", n.Event, "to", n.Dest, "attempts", tries, "err", err)
			default:
				s.log.Warn("a notice wasn't sent; it is tried again later", "event", n.Event, "to", n.Dest, "attempts", tries, "err", err)
			}
			pctx, pcancel := s.posted(ctx)
			err := s.l.Failed(pctx, n.ID, err.Error())
			pcancel()
			if err != nil || !each {
				return err
			}
			continue
		}
		pctx, pcancel := s.posted(ctx)
		err = s.l.Sent(pctx, n.ID)
		pcancel()
		if err != nil {
			return err
		}
		if n.Attempts > 0 {
			s.log.Info("a notice was sent, after tries that failed", "event", n.Event, "to", n.Dest, "attempts", n.Attempts+1)
		}
	}
	return nil
}

// notice is what a notice says, read back from the outbox.
type notice struct {
	Event    string           `json:"event"`
	At       time.Time        `json:"at"`
	By       string           `json:"by,omitempty"`
	Was      string           `json:"was,omitempty"`
	Task     *ledger.Task     `json:"task,omitempty"`
	Incident *json.RawMessage `json:"incident,omitempty"`
	Window   *ledger.Window   `json:"window,omitempty"`
	// A marked window kept in the UI (docs/design/marked.md).
	Marked  *ledger.Marked  `json:"marked,omitempty"`
	Comment *ledger.Comment `json:"comment,omitempty"`
	// A source firings are copied in from, gone quiet.
	Source *ledger.Source `json:"source,omitempty"`
	// A source serve reads, down or back (sourcelist.go).
	SourceRead *sourceNotice `json:"source_read,omitempty"`
	// A digest: the team it is for, when it is for one, and the report.
	Team string `json:"team,omitempty"`
	Text string `json:"text,omitempty"`
	// A report people scheduled, and for its text, the destination it goes
	// to by name.
	ReportID int64  `json:"report_id,omitempty"`
	To       string `json:"to,omitempty"`
	// A proposal to change a rule, and what became of it.
	Proposal *proposalNotice `json:"proposal,omitempty"`
	// A goal missed in a week (docs/design/goals.md).
	Goal *goalNotice `json:"goal,omitempty"`
	// An expectation of a rule broken (docs/design/expectations.md).
	Expectation *expectNotice `json:"expectation,omitempty"`
	// A draft of what a rule is held to, and what became of it (step 3):
	// never its text, its test files or its reason.
	Draft *draftNotice `json:"draft,omitempty"`
}

// draftNotice is what a notice says of a draft of expectations.
type draftNotice struct {
	ID     int64  `json:"id"`
	Rule   string `json:"rule"`
	Origin string `json:"origin"`
	MadeBy string `json:"made_by"`
	Agent  bool   `json:"agent"`
	State  string `json:"state"`
	PR     string `json:"pull_request"`
	Link   string `json:"link"`
}

// proposalNotice is what a notice says of a proposal.
type proposalNotice struct {
	ID     int64  `json:"id"`
	Rule   string `json:"rule"`
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	State  string `json:"state"`
	Link   string `json:"link"`
	Reason string `json:"reason"`
	MadeBy string `json:"made_by"`
	Agent  bool   `json:"agent"`
	// Of one backtested again: whether an agent asked for it, for By, and
	// whose approvals were withdrawn.
	ByAgent   bool     `json:"by_agent"`
	Withdrawn []string `json:"approvals_withdrawn"`
	// Of an undo Lapilli made: the change it takes back, and the incident
	// that change missed.
	TookBack *struct {
		Change   int64  `json:"change"`
		Incident string `json:"incident"`
	} `json:"took_back"`
}

// page is the page a notice is about, under --external-url.
func (s *Server) pageOf(n notice) string {
	path := "/"
	switch {
	case n.Event == "replay.differs":
		// The rules whose replay differs, this one among them.
		path = "/rules?trust=differs"
	case n.Expectation != nil:
		path = "/rules/" + url.PathEscape(n.Expectation.Rule) + "?tab=expectations"
	case n.Draft != nil:
		path = "/rules/" + url.PathEscape(n.Draft.Rule) + "?tab=expectations#draft-" + strconv.FormatInt(n.Draft.ID, 10)
	case n.Goal != nil:
		path = "/goals"
		if n.Goal.Team != "" && n.Goal.Team != "*" {
			path += "?team=" + url.QueryEscape(n.Goal.Team)
		}
		path += "#goal-" + n.Goal.Name
	case n.ReportID != 0:
		path = fmt.Sprintf("/reports/%d", n.ReportID)
	case n.Team != "":
		path = "/?team=" + url.QueryEscape(n.Team)
	case n.Source != nil:
		path = "/runs"
	case n.SourceRead != nil:
		path = "/sources"
	case n.Proposal != nil:
		path = fmt.Sprintf("/proposals/%d", n.Proposal.ID)
	case n.Task != nil:
		path = fmt.Sprintf("/tasks/%d", n.Task.ID)
	case n.Window != nil:
		path = fmt.Sprintf("/windows/%d", n.Window.ID)
	case n.Marked != nil:
		path = fmt.Sprintf("/marked/%d", n.Marked.ID)
	case n.Comment != nil && n.Comment.On == "task":
		path = "/tasks/" + url.PathEscape(n.Comment.Key)
	case n.Comment != nil && n.Comment.On == "rule":
		// A rule's comments are on its activity tab.
		path = "/rules/" + url.PathEscape(n.Comment.Key) + "?tab=activity#comments"
	case n.Comment != nil:
		path = "/" + n.Comment.On + "s/" + url.PathEscape(n.Comment.Key)
	case n.Incident != nil:
		var in struct {
			ID string `json:"id"`
		}
		json.Unmarshal(*n.Incident, &in)
		path = "/incidents/" + url.PathEscape(in.ID)
	}
	if s.cfg.ExternalURL == "" {
		return ""
	}
	return strings.TrimRight(s.cfg.ExternalURL, "/") + path
}

func (s *Server) send(ctx context.Context, x ledger.Notice) error {
	var n notice
	if err := json.Unmarshal(x.Body, &n); err != nil {
		return err
	}
	link := s.pageOf(n)
	if s.sendsRouted(x) {
		return s.sendRouted(ctx, x, n, link)
	}
	switch x.Dest {
	case "webhook":
		var body map[string]any
		if err := json.Unmarshal(x.Body, &body); err != nil {
			return err
		}
		if link != "" {
			body["url"] = link
		}
		// The same each time it is tried: sent twice (a receiver that took
		// it, but answered too late), it can be told apart.
		body["id"] = fmt.Sprintf("lapilli-%d", x.ID)
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		// Signed, with NotifyWebhookSecret, at the time of each try.
		return report.Webhook(ctx, s.cfg.NotifyWebhook, b, body["id"].(string), s.cfg.NotifyWebhookSecret, s.wall())
	case "slack":
		return s.chat("slack", s.cfg.Slack, "--slack-webhook-file").Line(ctx, s.line(n), link)
	case teamDest:
		file, ok := s.cfg.TeamDigests[n.Team]
		if !ok {
			return fmt.Errorf("no --team-digest for %q any more", n.Team)
		}
		return s.chat("team:"+n.Team, file, "--team-digest "+n.Team).Report(ctx, n.Text)
	case reportDest:
		file, flag, ok := s.destFile(n.To)
		if !ok {
			return fmt.Errorf("no destination called %q any more", n.To)
		}
		return s.chat(n.To, file, flag).Report(ctx, n.Text)
	}
	return fmt.Errorf("nowhere called %q to send to", x.Dest)
}

// chat is a Slack-style destination by its name (slack, team:NAME or a
// --report-dest name), in the format --chat-format gives it.
func (s *Server) chat(name, file, flag string) report.Chat {
	return report.Chat{File: file, Flag: flag, Format: s.cfg.ChatFormats[name]}
}

// line is a notice in a sentence, in --lang's language.
func (s *Server) line(n notice) string {
	l := s.cfg.Lang
	who := n.By
	if who == "" || who == "anonymous" {
		who = tr(l, "anonymous")
	}
	switch {
	case n.Task != nil:
		t := n.Task
		switch n.Event {
		case "task.created":
			return tr(l, "lapilli: %s made task #%d, %q", who, t.ID, t.Title)
		case "task.assigned":
			return tr(l, "lapilli: task #%d, %q, is now %q's", t.ID, t.Title, t.Assignee)
		case "task.status":
			return tr(l, "lapilli: %s marked task #%d, %q, %s", who, t.ID, t.Title, tr(l, t.Status))
		case "task.overdue":
			return tr(l, "lapilli: task #%d, %q, was due %s", t.ID, t.Title, t.Due.In(s.cfg.Loc).Format("2006-01-02"))
		}
	case n.Expectation != nil:
		return "lapilli: " + s.expectSentence(l, n.Expectation.check(s), s.expectThis(n.Expectation))
	case n.Draft != nil:
		d := n.Draft
		switch {
		case n.Event == "expectation.drafted" && d.Agent:
			return tr(l, "lapilli: an agent, for %s, drafted what %s is held to, draft #%d", who, d.Rule, d.ID)
		case n.Event == "expectation.drafted":
			return tr(l, "lapilli: %s kept the history's draft of what %s is held to, draft #%d", who, d.Rule, d.ID)
		case n.Event == "expectation.accepted":
			return tr(l, "lapilli: %s accepted draft #%d of what %s is held to", who, d.ID, d.Rule)
		case n.Event == "expectation.dropped":
			return tr(l, "lapilli: %s dropped draft #%d of what %s is held to", who, d.ID, d.Rule)
		case d.PR == ledger.DraftOpened:
			return tr(l, "lapilli: a pull request is open for draft #%d of what %s is held to: %s", d.ID, d.Rule, d.Link)
		}
		return tr(l, "lapilli: the pull request of draft #%d of what %s is held to is %s", d.ID, d.Rule, tr(l, d.PR))
	case n.Goal != nil:
		g := ledger.Goal{Name: n.Goal.Name, Measure: n.Goal.Measure}
		switch {
		case n.Goal.AtLeast != nil:
			g.AtLeast = strconv.FormatFloat(*n.Goal.AtLeast, 'f', -1, 64)
		case n.Goal.AtMost != nil:
			g.AtMost = strconv.FormatFloat(*n.Goal.AtMost, 'f', -1, 64)
		}
		if n.Goal.Each != "" {
			// A goal over a period, missed during an occurrence.
			g.Each, g.NoWorseThan = n.Goal.Each, n.Goal.NoWorseThan
			if n.Goal.By != nil {
				g.By = strconv.FormatFloat(*n.Goal.By, 'f', -1, 64)
			}
			from, to := n.Goal.From, n.Goal.To
			w := summaryGoal{Measure: g.Measure, Each: g.Each, Title: n.Goal.Title, Start: &from, End: &to, Value: n.Goal.Value, Before: n.Goal.Before,
				NoWorseThan: g.NoWorseThan}
			if n.Goal.Team == "*" {
				return "lapilli: " + periodMissedTeamsText(l, g, w, n.Goal.Teams, n.Goal.More, s.cfg.Loc)
			}
			return "lapilli: " + periodMissedText(l, g, n.Goal.Team, w, s.cfg.Loc)
		}
		if n.Goal.Team == "*" {
			return "lapilli: " + goalMissedTeamsText(l, g, n.Goal.From, n.Goal.Teams, n.Goal.More, s.cfg.Loc)
		}
		return "lapilli: " + goalMissedText(l, g, n.Goal.Team, n.Goal.From, n.Goal.Value, s.cfg.Loc)
	case n.Window != nil:
		return tr(l, "lapilli: %s kept a quiet window, %q, from %s", who, n.Window.Title, n.Window.Start.In(s.cfg.Loc).Format("2006-01-02 15:04"))
	case n.Marked != nil:
		return tr(l, "lapilli: %s kept a marked window of %s, %q, from %s", who, n.Marked.Kind, n.Marked.Title, n.Marked.Start.In(s.cfg.Loc).Format("2006-01-02 15:04"))
	case n.SourceRead != nil:
		return s.sourceLine(l, n.Event, n.SourceRead)
	case n.Source != nil:
		return tr(l, "lapilli: nothing has been copied in from %s since %s; the job copying its firings may have stopped", n.Source.Name, n.Source.Written.In(s.cfg.Loc).Format("2006-01-02 15:04"))
	case n.Comment != nil:
		return tr(l, "lapilli: %s commented on %s %q", who, tr(l, n.Comment.On), n.Comment.Key)
	case n.Proposal != nil:
		p := n.Proposal
		kind := tr(l, kindText(p.Kind))
		switch n.Event {
		case "proposal.made":
			if p.Agent {
				return tr(l, "lapilli: an agent, for %s, proposed #%d, %s for %s", who, p.ID, kind, p.Rule)
			}
			return tr(l, "lapilli: %s proposed #%d, %s for %s", who, p.ID, kind, p.Rule)
		case "proposal.approved":
			if x := p.TookBack; x != nil {
				return tr(l, "lapilli: takes back #%d on %s, which missed %s where the rule as it was would have caught it: #%d puts the rule back", x.Change, p.Rule, x.Incident, p.ID)
			}
			return tr(l, "lapilli: %s approved #%d, %s for %s", who, p.ID, kind, p.Rule)
		case "proposal.backtested":
			withdrawn := strings.Join(p.Withdrawn, ", ")
			switch {
			case p.ByAgent && withdrawn != "":
				return tr(l, "lapilli: an agent, for %s, backtested #%d, %s for %s, again, and withdrew the approvals of %s", who, p.ID, kind, p.Rule, withdrawn)
			case p.ByAgent:
				return tr(l, "lapilli: an agent, for %s, backtested #%d, %s for %s, again", who, p.ID, kind, p.Rule)
			case withdrawn != "":
				return tr(l, "lapilli: %s backtested #%d, %s for %s, again, and withdrew the approvals of %s", who, p.ID, kind, p.Rule, withdrawn)
			}
			return tr(l, "lapilli: %s backtested #%d, %s for %s, again", who, p.ID, kind, p.Rule)
		case "change.opened":
			return tr(l, "lapilli: a pull request is open for #%d, %s for %s: %s", p.ID, kind, p.Rule, p.Link)
		case "change.applied":
			return tr(l, "lapilli: #%d, %s for %s, is applied", p.ID, kind, p.Rule)
		case "change.refused":
			return tr(l, "lapilli: #%d, %s for %s, was refused when checked again: %s", p.ID, kind, p.Rule, p.Reason)
		case "change.failed":
			return tr(l, "lapilli: #%d, %s for %s, failed: %s", p.ID, kind, p.Rule, p.Reason)
		case "change.undone":
			return tr(l, "lapilli: #%d, %s for %s, is undone", p.ID, kind, p.Rule)
		case "change.amended":
			return tr(l, "lapilli: #%d, %s for %s, was merged changed in review: the rule is neither as it was nor as proposed", p.ID, kind, p.Rule)
		}
	case n.Incident != nil:
		var in struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		}
		json.Unmarshal(*n.Incident, &in)
		return tr(l, "lapilli: %s wrote down incident %s, %q", who, in.ID, in.Title)
	}
	return "lapilli: " + n.Event
}
