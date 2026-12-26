package serve

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"text/template/parse"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"lapilli.dev/internal/content"
	"lapilli.dev/internal/ledger"
	"lapilli.dev/internal/replay"
	"lapilli.dev/internal/rules"
	"lapilli.dev/internal/source"
	"lapilli.dev/internal/sse"
	"lapilli.dev/internal/verdict"
)

// Changes to the rules, with a person's approval (docs/design/changes.md).
// Lapilli proposes a change to one rule, with the evidence for it; a person
// with the role for it approves it, in the UI; and only then, with
// --changes, is it checked again and carried out: handed to a recipe that
// opens a pull request where the rule is kept (the git path), or applied
// through Grafana's API with the rule as it was kept for undo.

// Limits are how many changes are carried out at most: deletions a day,
// and changes of every kind an hour.
type Limits struct{ Deletions, Changes int }

// DefaultLimits are --changes-limits' default.
var DefaultLimits = Limits{Deletions: 5, Changes: 20}

// ParseLimits reads DELETIONS,CHANGES: 5,20.
func ParseLimits(v string) (Limits, error) {
	a, b, ok := strings.Cut(v, ",")
	d, err1 := strconv.Atoi(strings.TrimSpace(a))
	c, err2 := strconv.Atoi(strings.TrimSpace(b))
	if !ok || err1 != nil || err2 != nil || d < 0 || c < 1 || d > 1000 || c > 1000 {
		return Limits{}, fmt.Errorf("%q: want deletions a day and changes an hour, such as 5,20", v)
	}
	return Limits{d, c}, nil
}

// retireAfter is how long a rule stays off before it may be deleted.
const retireAfter = 4 * weekLen

// changesState is what changes keep while serve runs.
type changesState struct {
	// key signs the approval forms: a form is good for one proposal, as it
	// stood, for one person.
	key []byte
	// paused is the admin's switch, as last kept: with replicas, as last
	// read from the ledger, at pausedAt, the ledger's generation then.
	paused   atomic.Bool
	pausedAt atomic.Int64
	// The changes token's: see token.
	warned atomic.Bool
	rate   *limiter
	busy   chan struct{}
	// mu is held while proposals are carried out: one at a time.
	mu sync.Mutex
}

func newChanges(ctx context.Context, l *ledger.Ledger) *changesState {
	c := &changesState{key: make([]byte, 32), rate: &limiter{rate: 1, burst: 30}, busy: make(chan struct{}, 1)}
	rand.Read(c.key)
	if l.Shared() {
		// A form one replica shows is good on another: the key is the
		// ledger's, made by whichever replica first needed it. It signs
		// nothing that lets anyone in; the session key isn't kept so.
		if k, err := l.MetaOnce(ctx, "changes-form-key", hex.EncodeToString(c.key)); err == nil {
			if b, err := hex.DecodeString(k); err == nil && len(b) == 32 {
				c.key = b
			}
		}
		c.pausedAt.Store(-1)
	}
	if v, err := l.Meta(ctx, pausedKey); err == nil && v == "1" {
		c.paused.Store(true)
	}
	return c
}

// pausedKey is where the admin's switch is kept.
const pausedKey = "changes_paused"

// changesPaused reports whether changes are stopped: by an admin, or by
// --changes-pause-file's file being there.
func (s *Server) changesPaused() bool {
	if s.l.Shared() {
		// The switch as the ledger keeps it, read again whenever the
		// ledger moved: an admin may have turned it on another replica.
		if g := s.l.Gen(); s.changes.pausedAt.Load() != g {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			v, err := s.l.Meta(ctx, pausedKey)
			cancel()
			switch {
			case err == nil:
				s.changes.paused.Store(v == "1")
				s.changes.pausedAt.Store(g)
			default:
				// Unread: taken for paused, until it is read.
				return true
			}
		}
	}
	if s.changes.paused.Load() {
		return true
	}
	if s.cfg.ChangesPaused != "" {
		if _, err := os.Stat(s.cfg.ChangesPaused); err == nil {
			return true
		}
	}
	return false
}

// limits are --changes-limits, or their default.
func (s *Server) limits() Limits {
	if s.cfg.ChangesLimits == (Limits{}) {
		return DefaultLimits
	}
	return s.cfg.ChangesLimits
}

// approvals is how many people approve a proposal: --approvals.
func (s *Server) approvals() int { return max(1, min(2, s.cfg.Approvals)) }

// noRecipe reports whether an approved change that goes by pull request
// waits with nothing to take it: changes are on, and no recipe has a token
// to read them with (changesTokenRoutes).
func (s *Server) noRecipe() bool { return s.cfg.Changes && s.cfg.ChangesToken == "" }

// forRecipe reports whether a proposal goes by pull request and is at, or
// before, the point a recipe takes it.
func forRecipe(p ledger.Proposal) bool {
	return p.Path == ledger.PathGit && slices.Contains([]string{ledger.StateProposed, ledger.StateApproved, ledger.StateReady}, p.State)
}

// approver reports whether the reader may approve a change: one named in
// --approvers, or, when it isn't given, an admin. Without a list of either,
// no one may: approving is a person's, and someone must say who.
func (s *Server) approver(r *http.Request) bool {
	switch {
	case s.cfg.ReadOnly, !s.cfg.Changes, s.user(r) == "anonymous":
		return false
	case len(s.cfg.Approvers) > 0:
		return s.listed(r, s.cfg.Approvers)
	case len(s.cfg.Admins) > 0:
		return s.role(r) == admin
	}
	return false
}

// ruleHash is what a rule hashes to: all of it that decides when it fires.
func ruleHash(r rules.Rule) string { return rules.Hash([]byte(r.Key())) }

// saysHash is what a rule hashes to with what it says: a change to what it
// says is stale when either changed.
func saysHash(r rules.Rule) string {
	b, _ := json.Marshal(r.Says)
	return rules.Hash([]byte(r.Key() + "\x00" + string(b)))
}

// saysChange reports whether a proposal changes what a rule says: one of
// kind says, or the undo of one.
func saysChange(p ledger.Proposal) bool {
	if p.Kind == ledger.KindSays {
		return true
	}
	ev := proposalEvidence(p)
	return p.Kind == ledger.KindUndo && ev.Edit != nil && ev.Edit.Annotation != ""
}

// hashOf is what a proposal's rule hashes to, as the proposal hashed it.
func hashOf(p ledger.Proposal, r rules.Rule) string {
	if saysChange(p) {
		return saysHash(r)
	}
	return ruleHash(r)
}

// saysKeys are the annotations a proposal may set or take out: what the
// content check reads. Grafana's links to a dashboard and a panel aren't
// among them.
var saysKeys = []string{"summary", "description", "runbook_url", "runbook"}

// maxSaid is how long a summary or a description may be, in bytes.
const maxSaid = 4 << 10

// saidOK checks a value a person or an agent gave for an annotation: text
// of maxSaid bytes at most with no control characters (a description may
// have line breaks and tabs), or, for a runbook, an https URL; and, as every
// annotation is a template where the rule is kept, one that parses in the
// rule's template language (lang), calling only the functions it has, so
// Prometheus doesn't refuse the whole file for it, and calls no query, which
// would run PromQL each time the alert fires.
func saidOK(key, v, lang string) error {
	if strings.TrimSpace(v) == "" {
		return bad("give what it is to say, or take it out")
	}
	for _, c := range v {
		if (unicode.IsControl(c) && !(key == "description" && (c == '\n' || c == '\t'))) || unicode.Is(unicode.Cf, c) || c == utf8.RuneError {
			return bad("its alert text has a control character in it")
		}
	}
	switch key {
	case "runbook_url", "runbook":
		u, err := url.Parse(v)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(v) > 2048 || strings.ContainsAny(v, " \t\n") {
			return bad("a runbook is an https URL of 2,048 characters at most")
		}
	default:
		if len(v) > maxSaid {
			return bad("a summary or a description is 4 KB at most")
		}
	}
	return templateOK(v, lang)
}

// templateOK checks a text Lapilli writes as an annotation: a template
// that parses in its language, calling only functions it has, and no query.
func templateOK(v, lang string) error {
	if err := content.TemplateStrict(lang, v); err != nil {
		return bad("its alert text isn't a template that parses, and the rule's file would be refused for it: %s", clip(err.Error(), 200))
	}
	if lang == rules.TemplatePrometheus || lang == rules.TemplateGrafana {
		if callsQuery(v) {
			return bad("its alert text calls query, which would run PromQL each time the alert fires: Lapilli doesn't write one")
		}
		return templateShape(v)
	}
	return nil
}

// boundedFuncs are the functions a text Lapilli writes may call anywhere:
// none makes what it is given grow more than a little, so however they are
// nested, what the text says when the alert fires stays near its own size
// and the labels'.
var boundedFuncs = map[string]bool{
	"and": true, "or": true, "not": true, "eq": true, "ne": true, "lt": true, "le": true, "gt": true, "ge": true,
	"len": true, "index": true, "slice": true, "print": true, "printf": true, "println": true,
	"humanize": true, "humanize1024": true, "humanizeDuration": true, "humanizePercentage": true, "humanizeTimestamp": true,
	"title": true, "toUpper": true, "toLower": true, "trimSpace": true, "stripPort": true, "stripDomain": true,
	"toTime": true, "toDuration": true, "parseDuration": true, "now": true, "match": true, "safeHtml": true,
	"externalURL": true, "pathPrefix": true,
	// Grafana's own, which take labels away or join their values.
	"filterLabels": true, "filterLabelsRe": true, "removeLabels": true, "removeLabelsRe": true, "mergeLabelValues": true,
}

// growingFuncs grow what they are given by a factor (an escape for each
// character, a replacement for each match): a text may apply one only to
// a label, a value or a text written in it, never to what another
// function gave, so it can't grow again and again.
var growingFuncs = map[string]bool{
	"reReplaceAll": true, "graphLink": true, "tableLink": true, "urlQueryEscape": true,
	"html": true, "js": true, "urlquery": true,
}

// leaf reports whether a template's argument is a value as it is: a label,
// a variable, dot or a field of one, or a constant.
func leaf(n parse.Node) bool {
	switch n.(type) {
	case *parse.VariableNode, *parse.FieldNode, *parse.DotNode, *parse.StringNode, *parse.NumberNode, *parse.BoolNode, *parse.NilNode:
		return true
	}
	return false
}

// templateShape checks a Go template Lapilli writes as an annotation can't
// grow without bound where the rule is kept, which works it out each time
// the alert fires: no range, no templates defined or called, no variables
// set (a variable doubled again and again), boundedFuncs anywhere,
// growingFuncs only on values as they are, and printf only with a format
// written in the text, its widths 99 at most.
func templateShape(text string) error {
	if !strings.Contains(text, "{{") {
		return nil
	}
	t := parse.New("t")
	t.Mode = parse.SkipFuncCheck
	trees := map[string]*parse.Tree{}
	if _, err := t.Parse(queryPreamble+text, "{{", "}}", trees); err != nil {
		return bad("its alert text isn't a template that parses, and the rule's file would be refused for it: %s", clip(err.Error(), 200))
	}
	if len(trees) != 1 || trees["t"] == nil {
		return errRepeats
	}
	var err error
	var walk func(n parse.Node)
	walk = func(n parse.Node) {
		if err != nil {
			return
		}
		switch n := n.(type) {
		case *parse.ListNode:
			if n != nil {
				for _, x := range n.Nodes {
					walk(x)
				}
			}
		case *parse.ActionNode:
			walk(n.Pipe)
		case *parse.PipeNode:
			if n == nil {
				return
			}
			if len(n.Decl) > 0 || n.IsAssign {
				err = bad("its alert text sets a variable: Lapilli writes only labels, values, if, with and functions that don't make it grow")
				return
			}
			for i, c := range n.Cmds {
				// What a growing function is given down the pipe is the
				// command before it, which must be a value as it is.
				if id, ok := c.Args[0].(*parse.IdentifierNode); ok && growingFuncs[id.Ident] && i > 0 &&
					(len(n.Cmds[i-1].Args) != 1 || !leaf(n.Cmds[i-1].Args[0])) {
					err = bad("its alert text applies %s to what another function gave: Lapilli writes it only on a label, a value or a text, so it can't grow again and again", id.Ident)
					return
				}
				walk(c)
			}
		case *parse.CommandNode:
			if id, ok := n.Args[0].(*parse.IdentifierNode); ok && growingFuncs[id.Ident] {
				for _, a := range n.Args[1:] {
					if !leaf(a) {
						err = bad("its alert text applies %s to what another function gave: Lapilli writes it only on a label, a value or a text, so it can't grow again and again", id.Ident)
						return
					}
				}
			}
			if id, ok := n.Args[0].(*parse.IdentifierNode); ok && id.Ident == "printf" {
				if f, ok := argAt(n.Args, 1).(*parse.StringNode); !ok || !boundedFormat(f.Text) {
					err = bad("its alert text formats with printf other than by a format written in it, with widths of 99 at most: Lapilli doesn't write one")
					return
				}
			}
			for _, a := range n.Args {
				walk(a)
			}
		case *parse.IdentifierNode:
			if !boundedFuncs[n.Ident] && !growingFuncs[n.Ident] {
				err = bad("its alert text calls %s: Lapilli writes only labels, values, if, with and functions that don't make it grow", n.Ident)
			}
		case *parse.ChainNode:
			walk(n.Node)
		case *parse.IfNode:
			walk(n.Pipe)
			walk(n.List)
			walk(n.ElseList)
		case *parse.WithNode:
			walk(n.Pipe)
			walk(n.List)
			walk(n.ElseList)
		case *parse.RangeNode, *parse.TemplateNode, *parse.BreakNode, *parse.ContinueNode:
			err = errRepeats
		}
	}
	root := trees["t"].Root
	walk(&parse.ListNode{NodeType: parse.NodeList, Nodes: root.Nodes[preambleNodes():]})
	return err
}

// errRepeats is a text that repeats or calls a template.
var errRepeats = bad("its alert text repeats or calls a template (range, define, block, template), which can make it grow without bound each time the alert fires: Lapilli doesn't write one")

// preambleNodes is how many of a parsed text's nodes queryPreamble is.
func preambleNodes() int {
	t := parse.New("p")
	t.Mode = parse.SkipFuncCheck
	if _, err := t.Parse(queryPreamble, "{{", "}}", map[string]*parse.Tree{}); err != nil {
		panic(err)
	}
	return len(t.Root.Nodes)
}

func argAt(args []parse.Node, i int) parse.Node {
	if i < len(args) {
		return args[i]
	}
	return nil
}

// boundedFormat reports whether a printf format gives each verb a width
// and a precision of 99 at most, written in it: no * and no [n], which
// would take them from what is formatted.
func boundedFormat(f string) bool {
	for i := 0; i < len(f); i++ {
		if f[i] != '%' {
			continue
		}
		i++
		for i < len(f) && strings.IndexByte("+-# 0", f[i]) >= 0 {
			i++
		}
		for _, part := range []bool{true, false} { // the width, then the precision
			if !part {
				if i >= len(f) || f[i] != '.' {
					break
				}
				i++
			}
			n := 0
			for i < len(f) && f[i] >= '0' && f[i] <= '9' {
				i, n = i+1, n+1
			}
			if n > 2 || (i < len(f) && (f[i] == '*' || f[i] == '[')) {
				return false
			}
		}
	}
	return true
}

// queryPreamble declares the variables Prometheus's and Grafana's templates
// begin with, so that a text naming them parses.
const queryPreamble = "{{$labels := 0}}{{$externalLabels := 0}}{{$externalURL := 0}}{{$value := 0}}{{$values := 0}}"

// callsQuery reports whether a template calls query, as a function or in a
// pipeline, in it or a template it defines; a text that can't be parsed is
// taken to.
func callsQuery(text string) bool {
	if !strings.Contains(text, "{{") {
		return false
	}
	t := parse.New("t")
	t.Mode = parse.SkipFuncCheck
	trees := map[string]*parse.Tree{}
	if _, err := t.Parse(queryPreamble+text, "{{", "}}", trees); err != nil {
		return true
	}
	var walk func(n parse.Node) bool
	walk = func(n parse.Node) bool {
		switch n := n.(type) {
		case nil:
			return false
		case *parse.IdentifierNode:
			return n.Ident == "query"
		case *parse.ListNode:
			if n == nil {
				return false
			}
			return slices.ContainsFunc(n.Nodes, walk)
		case *parse.ActionNode:
			return walk(n.Pipe)
		case *parse.PipeNode:
			if n == nil {
				return false
			}
			return slices.ContainsFunc(n.Cmds, func(c *parse.CommandNode) bool { return walk(c) })
		case *parse.CommandNode:
			return slices.ContainsFunc(n.Args, walk)
		case *parse.ChainNode:
			return walk(n.Node)
		case *parse.IfNode:
			return walk(n.Pipe) || walk(n.List) || walk(n.ElseList)
		case *parse.RangeNode:
			return walk(n.Pipe) || walk(n.List) || walk(n.ElseList)
		case *parse.WithNode:
			return walk(n.Pipe) || walk(n.List) || walk(n.ElseList)
		case *parse.TemplateNode:
			return walk(n.Pipe)
		}
		return false
	}
	for _, tr := range trees {
		if tr != nil && walk(tr.Root) {
			return true
		}
	}
	return false
}

// saysAfter is what a rule says with an annotation set or taken out, as
// annotations are read: a runbook_url before a runbook. Where the other
// runbook key is, it can't be told; the rule read back says.
func saysAfter(says rules.Says, key, v string, unset bool) rules.Says {
	if unset {
		v = ""
	}
	switch key {
	case "summary":
		says.Summary = v
	case "description":
		says.Description = v
	case "runbook_url":
		says.Runbook = v
	case "runbook":
		if says.Runbook == "" || unset {
			says.Runbook = v
		}
	}
	return says
}

// saysFor is what a rule says with an annotation set or taken out, as
// where it is kept writes it: a cloud's alarm as its cloud keeps its text
// (rules.AlarmSaysAfter), any other rule as its annotations read.
func saysFor(r rules.Rule, key, v string, unset bool) rules.Says {
	if r.Cloud != "" {
		if says, err := rules.AlarmSaysAfter(r.Cloud, r.Says, key, v, unset); err == nil {
			return says
		}
	}
	return saysAfter(r.Says, key, v, unset)
}

// evidence is what a proposal carries for the person who approves it.
type evidence struct {
	// From is what it was made from: suggestion, near miss, spare, silent,
	// person or agent; Incident the near miss's incident.
	From     string `json:"from"`
	Incident string `json:"incident,omitempty"`
	// Reason is what whoever proposed it said of it: an agent's words are
	// data, shown as such.
	Reason string `json:"reason,omitempty"`
	// Edit is the change as it is written into the rule's document; Bound
	// and Value a threshold's, For a for's.
	Edit  *rules.Edit   `json:"edit,omitempty"`
	Bound *int          `json:"bound,omitempty"`
	Value *float64      `json:"value,omitempty"`
	For   time.Duration `json:"for_ns,omitempty"`
	// Outlasts says the for proposed is as long as the range the rule's
	// condition counts events over, or longer: one event alone could never
	// fire it. Not refused: a person may want a rule for events that keep
	// coming; said, on its page and to whoever approves it.
	Outlasts *verdict.Outlast `json:"for_outlasts,omitempty"`
	// Backtest is the change replayed: a for or a threshold.
	Backtest *backtest `json:"backtest,omitempty"`
	// EarlierLost are the incidents a backtest it had before it was
	// backtested again said it misses as proposed, each kept for good: the
	// twelve weeks to now can leave one out as they move on, and it is
	// still one the change would have missed (EarlierMissed).
	EarlierLost []string `json:"earlier_lost,omitempty"`
	// Finding is the content check's finding a change to what a rule says
	// answers, when it answers one.
	Finding *contentFinding `json:"finding,omitempty"`
	// Record is what the rule did, for retiring it.
	Record *ruleRecord `json:"record,omitempty"`
	// NoPath is why a rule read from a ruler, or a cloud's alarm, is for a
	// person to change, when it is: one of noPaths's texts.
	NoPath string `json:"no_path,omitempty"`
	// Cloud is, for a cloud's own alarm, the cloud's, as rules.Parse
	// names it; OffOnly says retiring it stops at off, as Lapilli
	// doesn't replay it.
	Cloud   string `json:"cloud,omitempty"`
	OffOnly bool   `json:"off_only,omitempty"`
	// Semantics is how its backtest was replayed and judged
	// (verdict.Semantics): one under another number, or none, as before it
	// was kept, is stale while it waits for approval (proposalsNow).
	// Version is the lapilli that made it, or last backtested it again
	// (versionOf), shown beside it, and nothing more.
	Semantics int    `json:"semantics,omitempty"`
	Version   string `json:"version,omitempty"`
	// Impact is the impact criterion whose windows its backtest was judged
	// against (ledger.ImpactKept.Criterion), "" for none: read again with
	// another since, it is stale (staleImpact).
	Impact string `json:"impact_criterion,omitempty"`
	// Add is, of a rule added, where it goes, the rule as Lapilli wrote it
	// and what holding it to its expectations found (docs/design/
	// expectations.md, step 5).
	Add *addEvidence `json:"add,omitempty"`
	// Rendered says a for or a threshold here is one of a Prometheus rule,
	// or a for of a Grafana rule, that a recipe may find rendered from a template; Written is where it then
	// says it wrote it (changesrendered.go).
	Rendered bool         `json:"rendered,omitempty"`
	Written  *writtenInto `json:"written,omitempty"`
	// Back is, of an undo, the for or the threshold it puts back.
	Back *putBack `json:"back,omitempty"`
	// TakenBack is, of an undo Lapilli made, what it was made for and who
	// approved it in advance (takeback.go).
	TakenBack *takenBack `json:"taken_back,omitempty"`
	// ownedBy is who owned its rule as it was proposed (bounds.go).
	ownedBy
}

// backtest is a change replayed, as it is and as proposed.
type backtest struct {
	From       time.Time `json:"from"`
	To         time.Time `json:"to"`
	Before     side      `json:"before"`
	After      side      `json:"after"`
	Lost       []string  `json:"lost"`   // caught as it is, missed as proposed
	Gained     []string  `json:"gained"` // missed as it is, caught as proposed
	Later      []string  `json:"later"`  // caught later as proposed
	Unfinished bool      `json:"unfinished,omitempty"`
	// NoRecord says no week of its period had its record kept
	// (ledger.RecordKept): its firings were counted, not judged, so fewer
	// of them is no better, nor more worse. nil for a backtest made before
	// it was kept, worked out from the ledger when it is read.
	NoRecord *bool `json:"no_record,omitempty"`
	// At is when it was backtested: a person's "unrelated" said of a
	// firing of its rule in its period since makes it stale
	// (docs/design/judging.md, "Through judging again"). Zero for one made
	// before it was kept.
	At time.Time `json:"at,omitzero"`
	// Weeks is the rule's backtest cut by week, as --by-week cuts one: kept
	// with it, counts alone. nil for a backtest made before it was kept,
	// which the page shows no weeks for, and for a rule added, which has
	// no rule before it to set week by week beside.
	Weeks *btWeeks `json:"weeks,omitempty"`
	// Searched is given of a rule replayed by searching (searched.go).
	Searched *verdict.Searched `json:"searched,omitempty"`
	// Rooms is how much room the incidents the rule catches as proposed
	// have, as the change leaves it and as it was: kept with the backtest, and
	// nil for one made before they were kept and when --rooms=false.
	Rooms *btRooms `json:"rooms,omitempty"`
}

// btRooms is the room of the catches of the rule a change touches that are
// still caught as proposed (source.CompareRooms of that rule alone, as
// lapilli verdict --compare --room works it out): the rows of "Still caught,
// with little room now" as the text writes them, with every value, how many
// were left out, and what was looked at. A backtest made before they were
// kept has none.
type btRooms struct {
	Rows []verdict.RoomRow `json:"rows"`
	// More is how many rows there were past those kept.
	More  int               `json:"more,omitempty"`
	Tally verdict.RoomTally `json:"tally"`
}

// btRoomsMost is the most rows of rooms a backtest keeps.
const btRoomsMost = 50

// minProposalRoomTime is the least time left of a backtest's that room is
// looked at in.
const minProposalRoomTime = 10 * time.Second

// proposalRooms looks at the room of the catches of the rule a backtest
// replayed (cmp, as Summarize made it) before and after the change, within
// left of its time; nil when there is none to tell: nothing was looked at
// and it wasn't for want of time.
func (s *Server) proposalRooms(ctx context.Context, cmp *verdict.Comparison, before, after []rules.Rule, judged verdict.Options, left time.Duration) *btRooms {
	if left < minProposalRoomTime {
		cmp.SetRooms(nil, nil, true, true)
	} else {
		rctx, cancel := context.WithTimeout(s.askedFor(ctx), left)
		defer cancel()
		if _, err := source.CompareRooms(rctx, s.withOthers(s.h), []replay.Version{{Rules: before}}, []replay.Version{{Rules: after}}, cmp, judged, judged, s.cfg.Step, s.cfg.Parallel); err != nil && rctx.Err() == nil {
			s.log.Warn("looking at room in a proposal's catches", "err", err)
		}
	}
	t := cmp.RoomCounts
	if t == nil || t.Looked == 0 && !t.Cut {
		return nil
	}
	r := &btRooms{Rows: cmp.RoomRows(), Tally: *t}
	if len(r.Rows) > btRoomsMost {
		r.More, r.Rows = len(r.Rows)-btRoomsMost, r.Rows[:btRoomsMost]
	}
	return r
}

// btWeeks is a change's weekly cut (verdict.Comparison.ByWeeks) of the one
// rule it changes: each week's firings, black stones and incidents lost or
// gained, before and after, and the tally over the whole weeks.
type btWeeks struct {
	Rows  []verdict.Week    `json:"rows"`
	Tally verdict.WeekTally `json:"tally"`
	// Counted says nothing was judged (the period had no record, or no
	// incident): the weeks are compared by how many fired.
	Counted bool `json:"counted,omitempty"`
}

type side struct {
	Firings int `json:"firings"`
	White   int `json:"white"`
	// Judged is the firings that could be judged: those in a day or week
	// of the span with a record. A pointer, so a backtest kept before it
	// was (which has none) is told apart from one with none judged.
	Judged *int `json:"judged,omitempty"`
}

// ruleRecord is what a rule did over the weeks shown, for retiring it.
type ruleRecord struct {
	Weeks     int  `json:"weeks"`
	Firings   int  `json:"firings"`
	White     int  `json:"white"`
	Incidents int  `json:"incidents"`
	First     int  `json:"first"`
	Alone     int  `json:"alone"`
	Spare     bool `json:"spare"`
	// Would are the incidents a rule turned off would have caught since,
	// that nothing caught: a deletion after a rule was off.
	Would []string `json:"would,omitempty"`
}

// kindRetire is a proposal asked for as retiring a rule: propose makes it
// turning it off where it is kept so that it can be, and not off already,
// and deleting it otherwise, from the rule as it reads it, after it has
// checked that the reader may propose. Never kept as a kind.
const kindRetire = "retire"

// ask is what a proposal is asked for.
type ask struct {
	Rule string
	// Kind is a proposal's kind, or kindRetire.
	Kind string
	For  time.Duration // a for's
	// Bound is which of the condition's numbers, as rules.Bounds counts
	// them, and Value its new number: a threshold's.
	Bound int
	Value float64
	// From, Incident and Reason are as evidence has them.
	From, Incident, Reason string
	// Follows is a deletion's disable.
	Follows int64
	// Annotation is the one a change to what the rule says sets to Text,
	// or, with Unset, takes out; Check the content check's finding it
	// answers.
	Annotation, Text, Check string
	Unset                   bool
}

// found is a rule as it is in effect now.
type found struct {
	rule rules.Rule // under its own name, as written
	name string     // the name the ledger judges it under
	doc  rules.Doc
}

// current is the rule in effect a ledger name names, and the document it
// was read from. fresh reads the rules again, for what the latest version
// doesn't have: a change to what a rule says makes no version.
func (s *Server) current(ctx context.Context, name string, fresh bool) (found, error) {
	latest, ok, err := s.l.Latest(ctx)
	if err != nil {
		return found{}, err
	}
	if !ok {
		return found{}, bad("the rules haven't been read yet: try again in a minute")
	}
	full, err := s.l.VersionByID(ctx, latest.ID)
	if err != nil {
		return found{}, err
	}
	all, names, err := s.named(ctx, latest.ID)
	if err != nil {
		return found{}, err
	}
	i := slices.Index(names, name)
	if i < 0 || name == "" {
		return found{}, bad("no rule in effect is called %q", name)
	}
	if slices.Contains(names[i+1:], name) {
		// Rules alike in group and labels, counted together: which one a
		// change is for would be a guess.
		return found{}, bad("more than one rule in effect is called %q, alike in group and labels: change them where they are kept", name)
	}
	f := found{rule: all[i], name: name}
	if fresh {
		return s.reread(ctx, f)
	}
	f.doc = docOf(f.rule, full.Docs)
	return f, nil
}

// reread is a rule in effect, f, as the rules read again from where they
// are kept have it, and the document it was read from now: the live read,
// of Grafana, a ruler, a cloud's alarms or the files.
func (s *Server) reread(ctx context.Context, f found) (found, error) {
	rs, now, err := s.readRules(ctx)
	if err != nil {
		return found{}, err
	}
	j := slices.IndexFunc(rs, func(r rules.Rule) bool { return identity(r) == identity(f.rule) && r.Source == f.rule.Source })
	if j < 0 {
		return found{}, bad("the rule changed since it was read: try again in a minute")
	}
	f.rule = rs[j]
	f.doc = docOf(f.rule, now)
	return f, nil
}

// docOf is the document a rule was read from, of docs: of its source, and
// a Loki ruler's for a Loki ruler's rule, as one file can be read both ways
// (--rules and --loki-rules over one directory).
func docOf(r rules.Rule, docs []rules.Doc) rules.Doc {
	loki := r.Logs != "" && r.Graph == nil
	for _, d := range docs {
		if d.Source == r.Source && (d.Logs != "") == loki {
			return d
		}
	}
	return rules.Doc{}
}

// grafanaKept reports whether a rule was read from Grafana's API: kept
// nowhere else, so changed through it.
func (s *Server) grafanaKept(f found) bool {
	return s.cfg.Grafana != "" && f.doc.Source == s.cfg.Grafana
}

// rulerKept reports whether a rule was read from --ruler: changed through
// its API, where --changes-in lets it be.
func (s *Server) rulerKept(f found) bool {
	// A Loki ruler's rule has a namespace too, and isn't --ruler's.
	return s.ruler != nil && f.rule.Cloud == "" && f.doc.Logs == "" && f.doc.Namespace != "" && f.rule.Namespace == f.doc.Namespace
}

// lokiKept reports whether a rule was read from --loki's ruler, with
// --loki-loaded-rules: changed through its configuration API, where
// --changes-in lets it be (loki:NAMESPACE). A rule read from a Loki's rule
// files (--loki-rules) isn't.
func (s *Server) lokiKept(f found) bool {
	return s.loki != nil && f.rule.Cloud == "" && f.doc.Logs == rules.LokiRuler && f.rule.Logs == rules.LokiRuler &&
		f.doc.Namespace != "" && f.rule.Namespace == f.doc.Namespace
}

// apiPath reports whether a proposal's path is applied through an API, and
// read back from it: Grafana's, a ruler's, Loki's ruler's, a cloud's.
func apiPath(path string) bool {
	return path == ledger.PathGrafana || path == ledger.PathRuler || path == ledger.PathLoki || path == ledger.PathAlarm
}

// offable reports whether where a rule is kept can turn it off: Grafana,
// Azure's rule groups, and every cloud's own alarms. A rule file, and so a
// Mimir's, a Cortex's or an Amazon ruler's, has no off: retiring it is
// deleting it.
func (s *Server) offable(f found) bool {
	// Nothing is written to Datadog, so a monitor isn't turned off.
	return f.rule.UID != "" || f.rule.Cloud != "" && f.rule.Monitor == nil || (s.rulerKept(f) && s.ruler.Kind == source.RulerAzure)
}

// isOff reports whether a rule is off: paused in Grafana, or disabled.
func isOff(r rules.Rule) bool {
	return r.Unsupported == rules.Paused || r.Unsupported == rules.Disabled
}

// propose makes a proposal: the change written as where the rule is kept
// expects it, read back, and backtested.
func (s *Server) propose(ctx context.Context, q ask, by string, agent bool, wait bool) (int64, error) {
	if !s.replaying() {
		return 0, bad("this lapilli serve reads no rules of its own: there is nothing to change")
	}
	if err := s.incidentNamed(ctx, q.Incident); err != nil {
		return 0, err
	}
	// Before the rules are read again and the backtest runs: a proposal
	// the ledger would refuse costs nothing, nor one of a rule not in
	// effect as the rules read last have it.
	if err := s.mayPropose(ctx, q.Rule, by, agent); err != nil {
		return 0, err
	}
	f, err := s.current(ctx, q.Rule, false)
	if err != nil {
		return 0, err
	}
	if f.rule.Monitor != nil {
		return 0, bad("Not yet for Datadog's monitors: a change to one is made in Datadog, and its backtest isn't run.")
	}
	// Reading the rules again, from where they are kept, costs whatever a
	// proposal is refused for after it: each read is a try, a reader's
	// triesAnHour at most, made or refused, their agents' apart from
	// theirs. Lapilli's own are bounded apart.
	if by != ledger.Proposer && !s.tries.take(by, agent, time.Now()) {
		return 0, errTooManyTries
	}
	if f, err = s.reread(ctx, f); err != nil {
		return 0, err
	}
	r := f.rule
	if r.NRQL != nil {
		return 0, bad("Not yet for New Relic's conditions: a change to one is made in New Relic, and its backtest isn't run.")
	}
	if q.Kind == kindRetire {
		q.Kind = ledger.KindDelete
		if s.offable(f) && !isOff(r) {
			q.Kind = ledger.KindDisable // off first; deleted once off four weeks
		}
	}
	e := rules.Edit{Name: r.Name, Group: r.Group, UID: r.UID, Namespace: r.Namespace}
	// A new "for" or threshold is made to the rule as it can be
	// backtested; what Lapilli proposes of its own accord searches nothing.
	can := r
	if (q.Kind == ledger.KindFor || q.Kind == ledger.KindThreshold) && by != ledger.Proposer {
		if can, err = s.asBacktested(ctx, r); err != nil {
			return 0, err
		}
	}
	want := r
	if searched(can) {
		want = can
	}
	ev := evidence{From: q.From, Incident: q.Incident, Reason: q.Reason, Version: s.versionOf()}
	if q.Kind == ledger.KindFor || q.Kind == ledger.KindThreshold {
		ev.Semantics = semantics
		if ev.Impact, err = s.impactHeld(ctx); err != nil {
			return 0, err
		}
	}
	var b rules.Bound
	switch q.Kind {
	case ledger.KindFor:
		switch {
		case q.For <= 0 || q.For > compareFor:
			return 0, bad("a \"for\" of more than nothing and %s at most", verdict.Duration(compareFor))
		case q.For == r.For:
			return 0, bad("that is its \"for\" already")
		case can.Unsupported != "":
			return 0, bad("it isn't backtested (%s): no backtest could check a change to it", can.Unsupported)
		}
		want.For, e.For, ev.For = q.For, &q.For, q.For
		if h, ok := want.ForOutlasts(); ok {
			ev.Outlasts = &verdict.Outlast{For: q.For, Window: h.Longest, Query: h.Queried}
		}
	case ledger.KindThreshold:
		if math.IsNaN(q.Value) || math.IsInf(q.Value, 0) {
			return 0, bad("threshold %q: want a number", strconv.FormatFloat(q.Value, 'g', -1, 64))
		}
		i := slices.IndexFunc(can.Bounds(), func(x rules.Bound) bool { return x.At == q.Bound })
		if i < 0 || can.Unsupported != "" {
			return 0, bad("its condition has no such number to change")
		}
		b = can.Bounds()[i]
		if want = can.WithBound(b, q.Value); want.Key() == can.Key() {
			return 0, bad("that is its threshold already")
		}
		ev.Bound, ev.Value = &q.Bound, &q.Value
	case ledger.KindDisable:
		switch {
		case !s.offable(f):
			return 0, bad("a rule file has no off: retire it by deleting it")
		case isOff(r):
			return 0, bad("it is off already")
		}
		if err := s.recordFor(ctx, f.name, r); err != nil {
			return 0, err
		}
		want.Unsupported, want.Graph, e.Pause = rules.Paused, nil, true
		if r.UID == "" {
			want.Unsupported = rules.Disabled // Azure's enabled: false
		}
	case ledger.KindDelete:
		e.Delete = true
		if !replayed(r) && r.Cloud != "" {
			return 0, bad("Lapilli doesn't backtest it, so it turns it off and goes no further: delete it in the console once it has been off a while")
		}
		if !isOff(r) {
			if err := s.recordFor(ctx, f.name, r); err != nil {
				return 0, err
			}
		}
		if s.offable(f) {
			// A Grafana rule, or an Azure one, is turned off first, and
			// deleted four weeks later: the deletion follows the disable
			// that turned it off, and the rule is off still.
			off, err := s.turnedOff(ctx, f.name, q.Follows, r.UID != "")
			if err != nil {
				var b badRequest
				switch {
				case errors.As(err, &b) && isOff(r) && r.UID != "":
					return 0, bad("it was turned off by hand, not by a proposal approved here: delete it in Grafana")
				case errors.As(err, &b) && isOff(r):
					return 0, bad("it was turned off by hand, not by a proposal approved here: delete it where it is kept")
				}
				return 0, err
			}
			q.Follows = off.ID
			if !isOff(r) {
				return 0, bad("it was turned on again since it was turned off: it isn't deleted")
			}
			// Refused now rather than once approved, when it is carried
			// out and the four weeks are checked again.
			if s.now().Sub(off.Updated) < retireAfter {
				return 0, bad("it has been off since %s: four weeks aren't up", off.Updated.In(s.cfg.Loc).Format("2006-01-02"))
			}
		}
	case ledger.KindSays:
		switch {
		case q.Annotation == "__dashboardUid__" || q.Annotation == "__panelId__":
			return 0, bad("a Grafana rule's dashboard and panel are changed in Grafana")
		case !slices.Contains(saysKeys, q.Annotation):
			return 0, bad("what a rule says is changed in its summary, description, runbook_url or runbook")
		case !q.Unset:
			if err := saidOK(q.Annotation, q.Text, r.Says.Template); err != nil {
				return 0, err
			}
		}
		was := saysAfter(r.Says, q.Annotation, "", true) // as it would say with it taken out
		switch now := saysAfter(r.Says, q.Annotation, q.Text, q.Unset); {
		case q.Unset && now.Equal(r.Says) && was.Equal(r.Says):
			return 0, bad("it says nothing there to take out")
		case !q.Unset && now.Equal(r.Says):
			return 0, bad("it says that already")
		}
		want.Says = saysFor(r, q.Annotation, q.Text, q.Unset)
		e.Annotation, e.Value, e.Unset = q.Annotation, q.Text, q.Unset
		if q.Unset {
			e.Value = ""
		}
		if q.Check != "" {
			fs, err := s.contentFindings(ctx)
			if err != nil {
				return 0, err
			}
			i := slices.IndexFunc(fs[f.name], func(x contentFinding) bool { return x.Kind == q.Check })
			if i < 0 {
				return 0, bad("the content check finds no %q for this rule", q.Check)
			}
			ev.Finding = &fs[f.name][i]
		}
	default:
		return 0, bad("a proposal's kind is for, threshold, disable, delete or says")
	}
	ev.Edit = &e
	// Who owns it, as it is and as proposed: a team's editor proposes for
	// their team's rules alone (bounds.go).
	if ev.ownedBy, err = s.proposedOwners(ctx, f, r, want); err != nil {
		return 0, err
	}
	says := q.Kind == ledger.KindSays
	hash := ruleHash
	if says {
		hash = saysHash
	}
	p := ledger.Proposal{Rule: f.name, Kind: q.Kind, Path: ledger.PathNone, MadeBy: by, Agent: agent, Via: tokenMaker(ctx), Source: f.doc.Source,
		Before: ruleText(r), BeforeHash: hash(r), Follows: q.Follows}
	if searched(can) {
		// The history's rule has no expression to show: its condition as it
		// is searched.
		p.Before = ruleText(can)
	}
	if q.Kind != ledger.KindDelete {
		p.After, p.AfterHash = ruleText(want), hash(want)
	}
	if r.Cloud != "" && q.Kind == ledger.KindDisable && !replayed(r) {
		ev.OffOnly = true
	}
	switch {
	case s.alarmKept(f):
		ev.Cloud = r.Cloud
		if err := s.apiPropose(ctx, alarmTarget{s}, &p, &ev, f, want, e, b, q.Value); err != nil {
			return 0, err
		}
	case r.Cloud != "":
		ev.Cloud, ev.NoPath = r.Cloud, noPathAlarmFile
	case s.lokiKept(f):
		// A Loki ruler's rule, from its API: written there as a Mimir's is,
		// on a path of its own, never taken for --ruler's, in the tenant it
		// was read in.
		tg := rulerTarget{s: s, loki: true}
		e = tg.tenanted(e)
		if err := s.apiPropose(ctx, tg, &p, &ev, f, want, e, b, q.Value); err != nil {
			return 0, err
		}
	case f.doc.Logs != "" && f.doc.Logs != rules.LokiFile:
		// A Loki ruler's rule from its API that isn't changed through it
		// (no namespace to name): for a person (docs/design/loki.md).
		ev.NoPath = noPathLoki
	case s.grafanaKept(f):
		if q.Kind != ledger.KindThreshold {
			p.Path = ledger.PathGrafana
			p.AfterHash = "" // Grafana says, once it is applied
		}
	case s.rulerKept(f):
		tg := rulerTarget{s: s}
		e = tg.tenanted(e)
		if err := s.apiPropose(ctx, tg, &p, &ev, f, want, e, b, q.Value); err != nil {
			return 0, err
		}
	case !f.doc.API && len(f.doc.Data) > 0:
		var out []byte
		var err error
		if q.Kind == ledger.KindThreshold {
			out, err = rules.EditThreshold(f.doc.Data, r, e, b, q.Value)
		} else {
			out, err = rules.EditDoc(f.doc.Data, e)
		}
		if err == nil {
			// A Loki ruler's rule file is read as its rules are, LogQL: its
			// change is a pull request as a Prometheus rule file's is.
			parse := s.parserOf(f.doc.Logs)
			after, ok := readsAsBy(parse, f.doc.Data, out, r, want, q.Kind == ledger.KindDelete)
			if says {
				after, ok = readsSayingBy(parse, f.doc.Data, out, r, want)
			}
			if ok {
				p.Path, p.Document, p.DocHash = ledger.PathGit, string(out), rules.Hash(f.doc.Data)
				// A Grafana rule's for may be written in a template; its
				// threshold is a step's, which no recipe traces.
				ev.Rendered = (q.Kind == ledger.KindFor || q.Kind == ledger.KindThreshold && r.Graph == nil) && f.doc.Logs == "" && r.Cloud == ""
				p.Diff = rules.Diff(s.docName(f.doc.Source), f.doc.Data, out)
				if after != nil {
					p.AfterHash = hash(*after)
				}
			}
		}
	}
	if p.Diff == "" {
		p.Diff = rules.Diff(f.name, []byte(p.Before), []byte(p.After))
	}
	switch q.Kind {
	case ledger.KindSays:
		// It doesn't change when the rule fires: nothing to backtest.
	case ledger.KindFor, ledger.KindThreshold:
		if ev.Backtest, err = s.backtest(ctx, f.name, can, want, wait); err != nil {
			return 0, err
		}
	default:
		if ev.Record, err = s.recordOf(ctx, f.name); err != nil {
			return 0, err
		}
	}
	if p.Evidence, err = json.Marshal(ev); err != nil {
		return 0, err
	}
	id, err := s.l.Propose(ctx, p)
	switch {
	case errors.Is(err, ledger.ErrProposed):
		return 0, bad("this rule has a proposal not yet finished with: one at a time, so that each is seen applied")
	case errors.Is(err, ledger.ErrTooManyProposals):
		// Made by another request meanwhile: 429, as MayPropose's.
		return 0, ledger.ErrTooManyProposals
	}
	return id, err
}

// recordFor refuses retiring a rule with no record of twelve weeks: one
// Lapilli doesn't replay, with no history of so long tied to it.
func (s *Server) recordFor(ctx context.Context, name string, r rules.Rule) error {
	ok, why, since, err := s.recordOK(ctx, name, r, nil)
	switch {
	case err != nil:
		return err
	case ok:
		return nil
	case why == shortRecord:
		return bad("its history is copied in without a gap only from %s, less than twelve weeks: retiring it rests on twelve, so copy in what is missing", since.In(s.cfg.Loc).Format("2006-01-02 15:04"))
	case why == apartRecord:
		return bad("it fired at another severity on %s, within twelve weeks, and that history is held apart from its own: retiring it rests on twelve weeks at the severity it has now", since.In(s.cfg.Loc).Format("2006-01-02"))
	case why == staleRecord:
		return bad("its history is copied in only up to %s: retiring it rests on twelve weeks up to now, so copy its source's in again", since.In(s.cfg.Loc).Format("2006-01-02 15:04"))
	}
	return bad("it isn't backtested and no history is tied to it: what it would catch is unknown, so retiring it isn't proposed")
}

// maxIncidentID is how long an incident's ID a proposal names may be.
const maxIncidentID = 128

// incidentNamed checks the incident a proposal is made for: one the
// ledger has, named by its ID, plain and short, since it goes into a pull
// request's description and a commit.
func (s *Server) incidentNamed(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	if len(id) > maxIncidentID || !ledger.Plain(id) || strings.ContainsAny(id, "`\n") {
		return bad("a proposal names an incident by its ID, as the ledger has it")
	}
	if _, err := s.l.IncidentByID(ctx, id); errors.Is(err, ledger.ErrNotFound) {
		return bad("the ledger has no incident %q", id)
	} else if err != nil {
		return err
	}
	return nil
}

// turnedOff is the applied disable a deletion of a rule that can be turned
// off follows: the one given, or else the latest for the rule. grafana
// says it is a Grafana rule, for what the refusal says.
func (s *Server) turnedOff(ctx context.Context, rule string, follows int64, grafana bool) (ledger.Proposal, error) {
	no := bad("a rule kept where it can be turned off is turned off first, and deleted no sooner than four weeks later: propose turning it off")
	if grafana {
		no = bad("a Grafana rule is turned off first, and deleted no sooner than four weeks later: propose turning it off")
	}
	if follows == 0 {
		ps, err := s.l.Proposals(ctx, ledger.ProposalQuery{Rule: rule, States: []string{ledger.StateApplied}, Limit: 100})
		if err != nil {
			return ledger.Proposal{}, err
		}
		for _, p := range ps {
			if p.Kind == ledger.KindDisable {
				return p, nil
			}
		}
		return ledger.Proposal{}, no
	}
	off, err := s.l.ProposalByID(ctx, follows)
	if errors.Is(err, ledger.ErrNotFound) || err == nil && (off.Rule != rule || off.Kind != ledger.KindDisable || off.State != ledger.StateApplied) {
		return ledger.Proposal{}, no
	}
	return off, err
}

// docName is a document's name in a diff: its path under --rules, or the
// file's own name.
func (s *Server) docName(source string) string {
	for _, root := range []string{s.cfg.RulesPath, s.cfg.LokiRules} {
		if rel, err := filepath.Rel(root, source); root != "" && err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.Base(source)
}

// parserOf reads a document as a rule file: Prometheus's, or, with logs, a
// Loki ruler's, whose queries are LogQL, as the rules read from it are, and
// with --grafana-promql-types, as readRules has them.
func (s *Server) parserOf(logs string) func([]byte) ([]rules.Rule, error) {
	return func(b []byte) ([]rules.Rule, error) {
		rs, err := rules.FromDocs([]rules.Doc{{Data: b, Logs: logs}})
		s.takePromQL(rs)
		return rs, err
	}
}

// readsAsBy reports whether a document edited reads as the rules before
// with want in place of r (none, for a deletion), the documents read by
// parse, and gives the rule as read.
func readsAsBy(parse func([]byte) ([]rules.Rule, error), before, after []byte, r, want rules.Rule, gone bool) (*rules.Rule, bool) {
	a, err := parse(before)
	if err != nil {
		return nil, false
	}
	b, err := parse(after)
	if err != nil {
		return nil, false
	}
	left := map[string]int{}
	for _, x := range a {
		left[x.Key()]++
	}
	left[r.Key()]--
	var got *rules.Rule
	for i, x := range b {
		if left[x.Key()] > 0 {
			left[x.Key()]--
			continue
		}
		if got != nil {
			return nil, false
		}
		got = &b[i]
	}
	for _, n := range left {
		if n != 0 {
			return nil, false
		}
	}
	if gone {
		return nil, got == nil
	}
	return got, got != nil && shape(*got) == shape(want)
}

// readsSayingBy reports whether a document edited reads as the rules before,
// every one firing as it did and saying what it said, but for r, which
// fires as it did and says what want says; and gives r as read. r is
// compared but for its digest: a Grafana rule's covers what it says, and
// rules.Check has compared the rest of its tree whole. What it says now is
// read back as a template, as saidOK reads it. The documents are read by
// parse.
func readsSayingBy(parse func([]byte) ([]rules.Rule, error), before, after []byte, r, want rules.Rule) (*rules.Rule, bool) {
	a, err := parse(before)
	if err != nil {
		return nil, false
	}
	b, err := parse(after)
	if err != nil || len(a) != len(b) {
		return nil, false
	}
	var got *rules.Rule
	for i := range a {
		if a[i].Key() == r.Key() && a[i].Says.Equal(r.Says) && got == nil {
			if keyBut(a[i]) != keyBut(b[i]) {
				return nil, false
			}
			got = &b[i]
			continue
		}
		if a[i].Key() != b[i].Key() || !a[i].Says.Equal(b[i].Says) {
			return nil, false
		}
	}
	if got == nil || got.Says.Summary != want.Says.Summary || got.Says.Description != want.Says.Description {
		return nil, false
	}
	for _, x := range [][2]string{{got.Says.Summary, r.Says.Summary}, {got.Says.Description, r.Says.Description}, {got.Says.Runbook, r.Says.Runbook}} {
		if x[0] != x[1] && templateOK(x[0], got.Says.Template) != nil {
			return nil, false
		}
	}
	return got, true
}

// keyBut is a rule's key but for its digest.
func keyBut(r rules.Rule) string {
	r.Digest = ""
	return r.Key()
}

// shape is a rule but for its digest, which a Grafana rule's whole text
// decides: what a change to it is checked by.
func shape(r rules.Rule) string {
	c := describe(r, time.Time{})
	return fmt.Sprintf("%q %q %q %d %d %d %q %q %q %q", r.Name, r.Group, r.Expr, r.For, r.KeepFiringFor, r.Interval,
		sse.LabelKey(r.Labels), r.UID, r.Unsupported, c.Expr)
}

// ruleText is a rule as a proposal shows it.
func ruleText(r rules.Rule) string {
	c := describe(r, time.Time{})
	var b strings.Builder
	group := r.Group
	switch {
	case r.Namespace != "" && r.Group == "":
		group = r.Namespace
	case r.Namespace != "":
		group = r.Namespace + "/" + r.Group
	}
	if group == "" {
		fmt.Fprintf(&b, "%s\n", r.Name)
	} else {
		fmt.Fprintf(&b, "%s (%s)\n", r.Name, group)
	}
	switch r.Unsupported {
	case rules.Paused:
		b.WriteString("paused\n")
	case rules.Disabled:
		b.WriteString("disabled\n")
	}
	if c.Expr != "" {
		fmt.Fprintf(&b, "expr: %s\n", strings.ReplaceAll(c.Expr, "\n", "\n  "))
	}
	fmt.Fprintf(&b, "for: %s\n", c.For)
	if c.Keep != "" {
		fmt.Fprintf(&b, "keep_firing_for: %s\n", c.Keep)
	}
	if c.Labels != "" {
		fmt.Fprintf(&b, "labels: %s\n", c.Labels)
	}
	for _, x := range []struct{ k, v string }{{"summary", r.Says.Summary}, {"description", r.Says.Description}, {"runbook", r.Says.Runbook}} {
		if x.v != "" {
			fmt.Fprintf(&b, "%s: %s\n", x.k, strings.ReplaceAll(x.v, "\n", "\n  "))
		}
	}
	return b.String()
}

// backtest replays a change over the twelve weeks to now, or since the
// runs began when that is later. wait says to wait for a comparison
// running, as a job does; a person asking is told to try again.
func (s *Server) backtest(ctx context.Context, name string, before, after rules.Rule, wait bool) (*backtest, error) {
	return s.backtestWithin(ctx, name, before, after, wait, s.cfg.Timeout, nil)
}

// comparingBusy is a backtest asked for while another comparison runs, by
// one that doesn't wait for it: the text backtestWithin refuses it with,
// written there too, as the bulk proposal reads each refusal's text
// (TestComparingBusyText holds them alike).
const comparingBusy = "another comparison is running: try again in a minute"

// backtestSpan is the period a backtest, and a sweep, takes: the twelve
// weeks to now less --settle, or since the runs began when that is later.
// It is empty (from isn't before to) before the runs began.
func (s *Server) backtestSpan(ctx context.Context) (from, to time.Time, err error) {
	to = s.now().Add(-s.cfg.Settle).Truncate(s.cfg.Step).UTC()
	from = to.Add(-weeks * weekLen)
	began, err := s.l.RunsFrom(ctx)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if began.After(from) {
		from = began
	}
	return from, to, nil
}

// backtestWithin is backtest, its replay given within at most; begun,
// when given, is told just before it replays, the one comparison taken,
// and stops it with its error.
func (s *Server) backtestWithin(ctx context.Context, name string, before, after rules.Rule, wait bool, within time.Duration, begun func() error) (*backtest, error) {
	from, to, err := s.backtestSpan(ctx)
	if err != nil {
		return nil, err
	}
	if !from.Before(to) {
		return nil, bad("no backtest has run yet to check it against: try again after the first run")
	}
	if wait {
		s.comparing.Lock()
	} else if !s.comparing.TryLock() {
		return nil, bad("another comparison is running: try again in a minute")
	}
	defer s.comparing.Unlock()
	o, err := s.options(ctx)
	if err != nil {
		return nil, err
	}
	// Replayed as the runs replay the rules in effect: --late and
	// --scrape-interval too, whichever way the rule was read.
	both := []rules.Rule{before, after}
	both[0].Name, both[1].Name = name, name
	s.replayedAs().Apply(both)
	s.askedInOnePlace().AskInOnePlace(both[:1], both[1:])
	// A searched rule's period is what the caps let be searched.
	bySearch := searched(both[0]) || searched(both[1])
	h, days, flag := s.h, 0, ""
	if bySearch {
		if to, err = s.searchedEnd(ctx, name, from, to); err != nil {
			return nil, err
		}
		if from, days, flag, err = s.fitSearched([][]rules.Rule{both[:1], both[1:]}, from, to); err != nil {
			return nil, err
		}
		if ctx, err = s.searching(ctx, both...); err != nil {
			return nil, err
		}
		if h == nil {
			h = noHistory{}
		}
	}
	if begun != nil {
		if err := begun(); err != nil {
			return nil, err
		}
	}
	started := s.now()
	cmp, judged, err := s.replayComparedBy(ctx, h, s.cfg.Parallel, both[:1], both[1:], 0, from, to, within, o)
	if err != nil {
		return nil, err
	}
	if bySearch {
		// A comparison that left the rule out is no evidence.
		for _, rc := range cmp.Rules {
			for _, x := range []*verdict.RuleResult{rc.Before, rc.After} {
				if rc.Rule == name && x != nil && x.Unsupported != "" && x.Unsupported != rules.Paused {
					// Stopped with what asked for it, it was not left out.
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					return nil, cantSearch{bad("it couldn't be backtested: %s", verdict.Clean(clip(x.Unsupported, 300)))}
				}
			}
		}
	}
	// The weeks are counted from the firings, which a proposal doesn't keep.
	cmp.Summarize(true)
	// How much room the catches it keeps have, within what is left of its
	// time, when rooms are looked at.
	var rooms *btRooms
	// Looking at room would search for longer "for"s past what was fitted.
	if !s.cfg.NoRooms && !bySearch {
		rooms = s.proposalRooms(ctx, cmp, both[:1], both[1:], judged, within-s.now().Sub(started))
	}
	cmp.ByWeeks()
	weeksOf := cmp.ByWeek
	var tally verdict.WeekTally
	if cmp.Summary.Weeks != nil {
		tally = *cmp.Summary.Weeks
	}
	cmp.Before.Firings, cmp.After.Firings = nil, nil
	// Whether the period had its record, as the ledger says, which is what
	// it is told by when it is read again (proposalsNow).
	kept, err := s.l.RecordKept(ctx, from, to, o)
	if err != nil {
		return nil, err
	}
	no := !kept
	bt := &backtest{From: from, To: to, Lost: []string{}, Gained: []string{}, Later: []string{}, NoRecord: &no, At: s.now().UTC().Truncate(time.Second), Rooms: rooms}
	if weeksOf != nil {
		bt.Weeks = &btWeeks{Rows: weeksOf, Tally: tally, Counted: cmp.Before.NoRecord}
	}
	for _, rc := range cmp.Rules {
		if rc.Rule != name {
			continue
		}
		for _, x := range []struct {
			r  *verdict.RuleResult
			to *side
		}{{rc.Before, &bt.Before}, {rc.After, &bt.After}} {
			if x.r != nil {
				j := x.r.Judged()
				*x.to = side{Firings: x.r.Firings, White: x.r.White, Judged: &j}
				bt.Unfinished = bt.Unfinished || x.r.Unsupported == replay.Unfinished
			}
		}
	}
	for _, ic := range cmp.Incidents {
		switch {
		case len(ic.Before) > 0 && len(ic.After) == 0:
			bt.Lost = append(bt.Lost, ic.ID)
		case len(ic.Before) == 0 && len(ic.After) > 0:
			bt.Gained = append(bt.Gained, ic.ID)
		case len(ic.Before) > 0 && ic.After[0].Delay > ic.Before[0].Delay:
			bt.Later = append(bt.Later, ic.ID)
		}
	}
	if bySearch {
		if bt.Searched, err = s.searchedNote(ctx, name, from, to, days, flag, bt.Before.Firings); err != nil {
			return nil, err
		}
	}
	if bt.Weeks != nil {
		bt.Weeks.Rows, bt.Weeks.Tally.LostIn = weeksAsTable(bt.Weeks.Rows, cmp.Incidents, bt.Lost, bt.Gained)
	}
	return bt, nil
}

// weeksAsTable is a proposal's weeks with the incidents lost and gained its
// table says (lost, gained), each in the week it starts in, and the weeks
// that lost one: a catch counted as the table counts it, through the
// service graph too, so that the weeks add up to it.
func weeksAsTable(rows []verdict.Week, incs []verdict.IncidentChange, lost, gained []string) ([]verdict.Week, []time.Time) {
	rows = slices.Clone(rows)
	starts := map[string]time.Time{}
	for _, ic := range incs {
		starts[ic.ID] = ic.Start
	}
	at := func(id string) int {
		t, ok := starts[id]
		for i, w := range rows {
			if ok && !t.Before(w.From) && t.Before(w.To) {
				return i
			}
		}
		return -1
	}
	for i := range rows {
		rows[i].IncidentsLost, rows[i].IncidentsGained = 0, 0
	}
	for _, id := range lost {
		if i := at(id); i >= 0 {
			rows[i].IncidentsLost++
		}
	}
	for _, id := range gained {
		if i := at(id); i >= 0 {
			rows[i].IncidentsGained++
		}
	}
	in := []time.Time{}
	for _, w := range rows {
		if w.IncidentsLost > 0 {
			in = append(in, w.From)
		}
	}
	return rows, in
}

// recordOf is what a rule did over the twelve weeks shown.
func (s *Server) recordOf(ctx context.Context, name string) (*ruleRecord, error) {
	t, err := s.tallies(ctx, weeks)
	if err != nil {
		return nil, err
	}
	lines, _, err := s.ruleLines(ctx, "en", t, weeks)
	if err != nil {
		return nil, err
	}
	rec := &ruleRecord{Weeks: weeks}
	if i := slices.IndexFunc(lines, func(l ruleLine) bool { return l.Name == name }); i >= 0 {
		l := lines[i]
		rec.Firings, rec.White, rec.Incidents, rec.First, rec.Alone, rec.Spare = l.Firings, l.White, l.Incidents, l.First, l.Alone, l.Spare
	}
	return rec, nil
}

// worse says how what a proposal does now is worse than what was approved:
// an incident it would miss that it didn't, or one more caught by the rule
// being retired; "" when it isn't.
func worse(was, now evidence) string {
	if was.Backtest != nil && now.Backtest != nil {
		if now.Backtest.Unfinished {
			return "the backtest didn't finish within --timeout, so the change couldn't be checked again"
		}
		for _, id := range now.Backtest.Lost {
			// What was approved said it misses those its backtest named,
			// and those an earlier one did.
			if !slices.Contains(was.Backtest.Lost, id) && !slices.Contains(was.EarlierLost, id) {
				return fmt.Sprintf("the backtest now says it would miss %s, which the rule catches as it is", id)
			}
		}
	}
	if was.Record != nil && now.Record != nil {
		switch {
		case now.Record.Alone > was.Record.Alone:
			return fmt.Sprintf("it has caught %d incidents no other rule caught since it was proposed", now.Record.Alone-was.Record.Alone)
		case len(now.Record.Would) > 0:
			return fmt.Sprintf("while it was off it would have caught %s, which nothing caught", strings.Join(now.Record.Would, ", "))
		}
	}
	return ""
}

// proposalEvidence is a proposal's evidence as kept.
func proposalEvidence(p ledger.Proposal) evidence {
	var ev evidence
	json.Unmarshal(p.Evidence, &ev)
	return ev
}

// undoEvidence is what an undo keeps of the change it undoes: the change as
// written into the rule's document, which says where it was written and
// what of the rule it touched, and nothing of why it was made. Its words,
// whoever's, aren't the asker's, and its backtest says what the change
// did, not what undoing it does: its page reads them from the change.
// Where a recipe wrote the undo is its own.
func undoEvidence(ev evidence) evidence {
	return evidence{Edit: ev.Edit, Rendered: ev.Rendered, Back: ev.Back, Written: ev.Written, TakenBack: ev.TakenBack}
}

// formKey is what an approval form carries: good for one proposal as it
// stood when the page was shown, for one person, for one thing to do.
func (s *Server) formKey(p ledger.Proposal, user, what string) string {
	m := hmac.New(sha256.New, s.changes.key)
	fmt.Fprintf(m, "%s\x00%d\x00%s\x00%d\x00%d\x00%s", what, p.ID, p.State, p.Updated.Unix(), len(p.Approvals), user)
	return hex.EncodeToString(m.Sum(nil))
}

func (s *Server) formKeyOK(p ledger.Proposal, user, what, got string) bool {
	return got != "" && hmac.Equal([]byte(got), []byte(s.formKey(p, user, what)))
}

// overLimit reports whether a proposal of a kind would go past the limits,
// and waits.
func (s *Server) overLimit(ctx context.Context, kind string) (bool, error) {
	lim, now := s.limits(), s.now()
	n, err := s.l.Carried(ctx, now.Add(-time.Hour), "")
	if err != nil || n >= lim.Changes {
		return true, err
	}
	if kind == ledger.KindDelete {
		n, err := s.l.Carried(ctx, now.Add(-24*time.Hour), ledger.KindDelete)
		if err != nil || n >= lim.Deletions {
			return true, err
		}
	}
	return false, nil
}

// carryOut carries out the approved proposals, oldest first, as far as the
// limits let it: each checked again first. Nothing is, without --changes,
// or while changes are paused. Those with the approvals --approvals now
// asks for are approved first, those with fewer wait for approval again,
// and changes sent to Grafana and not yet read back read again, paused or
// not: they are never sent again.
func (s *Server) carryOut(ctx context.Context) error {
	if !s.cfg.Changes {
		return nil
	}
	s.changes.mu.Lock()
	defer s.changes.mu.Unlock()
	// What another replica wrote, a pause above all, read first.
	if err := s.l.Refresh(ctx); err != nil {
		return err
	}
	// Approved before --approvals was lowered: moved on, unless it waits
	// to be backtested again (held); before it was raised, and not yet
	// carried out or taken by a recipe: approved again.
	// Which wait to be backtested again is read for what it shows, of the
	// rules in effect and the record: if that can't be read, none is
	// approved so this round, and the rest goes on.
	if held, err := s.heldPromotable(ctx); err != nil {
		s.log.Warn("no proposal approved as fewer approvals are needed this round: which are stale couldn't be read", "err", err)
	} else if held, err = s.alsoFrozen(ctx, held); err != nil {
		s.log.Warn("no proposal approved as fewer approvals are needed this round: which a change freeze holds couldn't be read", "err", err)
	} else if _, err := s.l.Promote(ctx, s.approvals(), held); err != nil {
		return err
	}
	if _, err := s.l.Demote(ctx, s.approvals()); err != nil {
		return err
	}
	if err := s.settleApplying(ctx); err != nil {
		return err
	}
	if s.changesPaused() {
		return nil
	}
	if err := s.addedExpectations(ctx); err != nil {
		return err
	}
	ps, err := s.l.Proposals(ctx, ledger.ProposalQuery{States: []string{ledger.StateApproved}, Limit: 100})
	if err != nil {
		return err
	}
	slices.Reverse(ps)
	for _, p := range ps {
		// The stop is looked at before each: pausing stops what is left,
		// on whichever replica it was turned.
		if err := s.l.Refresh(ctx); err != nil {
			return err
		}
		if s.changesPaused() {
			return nil
		}
		p, fires, err := s.waitsWhileFiring(ctx, p, false)
		if err != nil {
			return err
		} else if fires {
			continue
		}
		// Its team's boundaries, asked again now (bounds.go): refused, or
		// waiting while a freeze holds it.
		if held, err := s.heldByBounds(ctx, p); err != nil {
			return err
		} else if held {
			continue
		}
		wait, err := s.overLimit(ctx, p.Kind)
		if err != nil {
			return err
		}
		if wait {
			continue
		}
		if err := s.carry(ctx, p); err != nil {
			switch {
			case errors.Is(err, errPaused):
				return nil // paused while it was checked again: it waits, approved
			case errors.Is(err, errBoundsHold):
				continue // its team's boundaries hold it now: it waits, approved, or was refused
			case errors.Is(err, errFires):
				if _, _, err := s.waitsWhileFiring(ctx, p, true); err != nil {
					return err
				}
				continue // the cloud says the alarm fires: it waits, approved, uncounted
			case errors.Is(err, errWaits):
				// Grafana, or where it is written, couldn't be read, which
				// its page says, or its namespace is being written: it
				// waits, approved, uncounted.
				note := ""
				switch {
				case errors.As(err, new(notRead)):
					note = unreadNote
				case errors.As(err, new(notSent)):
					note = unreachedNote
				}
				if err := s.waitsUnread(ctx, p, note); err != nil {
					return err
				}
				continue
			case errors.Is(err, context.Canceled):
				return err
			}
			s.log.Warn("a change failed", "proposal", p.ID, "err", err)
			if _, err := s.l.Move(ctx, p.ID, []string{ledger.StateApproved}, ledger.StateFailed, ledger.Proposer, ledger.Step{Reason: clip(err.Error(), 500)}); err != nil && !errors.Is(err, ledger.ErrMoved) {
				return err
			}
		}
	}
	return nil
}

// errPaused is a change stopped by the pause just before it was sent or
// handed out: it waits, approved, until changes are resumed.
var errPaused = errors.New("changes are paused")

// errWaits is a change to a unit of a ruler that is being written: an
// Amazon namespace being made, updated or deleted, or a unit another change
// was sent to and isn't read back yet. It waits, approved and uncounted, to
// the next round. So does one Grafana couldn't be read to backtest again,
// which wraps notRead too, and one whose rule couldn't be read just before
// it was to be written (notSent).
var errWaits = errors.New("the unit is being written: the change waits")

// errFires is a rule turned off or deleted while the cloud says it fires:
// it waits, approved and uncounted, to the next round.
var errFires = errors.New("it fires now: the change waits")

// firesNote is why an approved change waits while its rule fires, and
// firedNote what it says once it was carried out after.
const (
	firesNote = "it fires now: turning it off or deleting it waits, approved, until it stops"
	firedNote = "it stopped firing, and was carried out then"
)

// unreadNote is why an approved change waits when Grafana couldn't be read
// to backtest it again (notRead), and readNote what it says once it was
// carried out after. Why it couldn't be read is in the log alone: an error
// can hold a URL.
const (
	unreadNote = "Grafana couldn't be read to backtest it again: it waits, approved, and is tried again each round"
	readNote   = "Grafana could be read again, and it was carried out then"
)

// unreachedNote is why an approved change waits when Grafana, a ruler or a
// cloud failed for a while (source.Passing) as the rule was read again to
// write it: nothing was sent. reachedNote is what it says once it was
// carried out after.
const (
	unreachedNote = "where it is written couldn't be read just before, so nothing was sent: it waits, approved, and is tried again each round"
	reachedNote   = "where it is written could be read again, and it was carried out then"
)

// notSent is a change not sent, as where it is written couldn't be read.
type notSent struct{ err error }

func (e notSent) Error() string { return e.err.Error() }
func (e notSent) Unwrap() error { return e.err }

// saidCarried reports whether a reason is what carry says of an approved
// change that had waited, as it is carried out: true of it still once it is
// applied, so reading it back isn't said over it.
func saidCarried(reason string) bool {
	return reason == firedNote || reason == thawedNote || reason == readNote || reason == reachedNote
}

// waitsUnread says of an approved change, once, that it waits for Grafana,
// or where it is written, to be read: note is unreadNote or unreachedNote,
// or empty, to say nothing. One of them isn't said over the other, or a
// server that comes and goes would add a step each round.
func (s *Server) waitsUnread(ctx context.Context, p ledger.Proposal, note string) error {
	if note == "" || p.Reason == unreadNote || p.Reason == unreachedNote {
		return nil
	}
	_, err := s.l.Move(ctx, p.ID, []string{ledger.StateApproved}, ledger.StateApproved, ledger.Proposer, ledger.Step{Reason: note})
	if errors.Is(err, ledger.ErrMoved) {
		return nil
	}
	return err
}

// waitsWhileFiring says whether turning a rule off, or deleting it, waits
// because it fires: taking an alert down during an incident is what
// changes.md fears most, approved or not. It fires while the ledger has an
// alert of it still on, replayed or copied in (a cloud's alarm's, by its
// ID), or, sure, when the cloud's own state says so (errFires). Each path
// waits alike. The proposal says why, once, and that it stopped once it is
// carried out (carry): not before, as the cloud may say it fires still.
func (s *Server) waitsWhileFiring(ctx context.Context, p ledger.Proposal, sure bool) (ledger.Proposal, bool, error) {
	if p.Kind != ledger.KindDisable && p.Kind != ledger.KindDelete {
		return p, false, nil
	}
	fires := sure
	if !fires {
		var err error
		if fires, err = s.l.Firing(ctx, p.Rule); err != nil {
			return p, false, err
		}
		// A cloud's alarm fires too while its history, copied in, has an
		// alert of its ID on, whatever the history's rule is named.
		if ev := proposalEvidence(p); !fires && p.Path == ledger.PathAlarm && ev.Edit != nil {
			if fires, err = s.l.FiringAlarm(ctx, ev.Edit.Namespace, p.Source, ev.Cloud == "azure"); err != nil {
				return p, false, err
			}
		}
	}
	if !fires || p.Reason == firesNote {
		return p, fires, nil
	}
	q, err := s.l.Move(ctx, p.ID, []string{ledger.StateApproved}, ledger.StateApproved, ledger.Proposer, ledger.Step{Reason: firesNote})
	switch {
	case errors.Is(err, ledger.ErrMoved):
		return p, true, nil
	case err != nil:
		return p, true, err
	}
	return q, true, nil
}

// refusal is a proposal refused when it was checked again, and why.
type refusal struct{ why string }

func (r refusal) Error() string { return r.why }

// carry checks a proposal again and carries it out: handed to a recipe, or
// sent to Grafana. The pause, and its team's boundaries (boundsAgain), are
// looked at again just before either, since checking again can take as
// long as a backtest.
func (s *Server) carry(ctx context.Context, p ledger.Proposal) error {
	step, to, err := s.checkAgain(ctx, p)
	if err == nil && p.Reason == firesNote {
		step.Reason = firedNote // said once it is sent or handed out
	}
	if err == nil && frozeNote(p.Reason) {
		step.Reason = thawedNote
	}
	if err == nil && p.Reason == unreadNote {
		step.Reason = readNote
	}
	if err == nil && p.Reason == unreachedNote {
		step.Reason = reachedNote
	}
	again := err == nil // checked again, and still to be carried out
	if again {
		switch p.Path {
		case ledger.PathGrafana:
			err = s.grafanaApply(ctx, p, step)
		case ledger.PathRuler:
			if tg := s.targetOf(p.Path); tg != nil {
				err = s.apiApply(ctx, tg, p, step)
			} else {
				err = refusal{"the proposal names no rule in a ruler, or lapilli serve no longer reads one (--ruler)"}
			}
		case ledger.PathLoki:
			if tg := s.targetOf(p.Path); tg != nil {
				err = s.apiApply(ctx, tg, p, step)
			} else {
				err = refusal{"the proposal names a rule in Loki's ruler, and lapilli serve no longer reads it (--loki with --loki-loaded-rules)"}
			}
		case ledger.PathAlarm:
			if s.targetOf(p.Path) != nil {
				err = s.alarmApply(ctx, p, step)
			} else {
				err = refusal{"the proposal names a cloud's alarm, and lapilli serve no longer reads any (--alarms)"}
			}
		}
	}
	if apiPath(p.Path) && again && source.Passing(err) {
		// Before anything was sent: what a write came to is read back, not
		// said by an error (grafanaSettle, apiSettle).
		s.log.Warn("an approved change waits: where it is written couldn't be read", "proposal", p.ID, "err", err)
		return fmt.Errorf("%w: %w", errWaits, notSent{err})
	}
	var no refusal
	if errors.As(err, &no) {
		_, err := s.l.Move(ctx, p.ID, []string{ledger.StateApproved}, ledger.StateRefused, ledger.Proposer, ledger.Step{Reason: no.why})
		return err
	}
	if err != nil || apiPath(p.Path) {
		return err
	}
	if s.changesPaused() {
		return errPaused
	}
	if err := s.boundsAgain(ctx, p); err != nil {
		return err
	}
	step.Applied = true
	_, err = s.l.Move(ctx, p.ID, []string{ledger.StateApproved}, to, ledger.Proposer, step)
	return err
}

// checkAgain checks an approved proposal against the rule as it is now:
// read again from where it is kept, and the backtest run again. It gives
// what the step to it sets, and the state it goes to: ready for a recipe;
// Grafana's are sent by grafanaApply, and a ruler's by rulerApply. A
// refusal says why it can't go on.
func (s *Server) checkAgain(ctx context.Context, p ledger.Proposal) (ledger.Step, string, error) {
	var step ledger.Step
	ev := proposalEvidence(p)
	if p.Kind == ledger.KindAdd {
		return s.checkAddAgain(ctx, p, ev)
	}
	if apiPath(p.Path) {
		// Grafana's own copy, the ruler's or the cloud's, is read again
		// where it is applied.
		return step, ledger.StateApplying, s.checkEvidence(ctx, p, ev, nil)
	}
	if p.Path != ledger.PathGit {
		return step, "", refusal{"this one is for a person to make where the rule is written"}
	}
	rs, docs, err := s.readRules(ctx)
	if err != nil {
		return step, "", err
	}
	var now *rules.Rule
	for i, r := range rs {
		if hashOf(p, r) == p.BeforeHash {
			now = &rs[i]
			break
		}
	}
	if p.BeforeHash != "" && now == nil {
		return step, "", refusal{"the rule changed since it was proposed, or is gone: propose it again"}
	}
	// The document of the kind the rule is: a file read as a Loki ruler's
	// and as a Prometheus's both (--rules and --loki-rules over one
	// directory) is two.
	doc := rules.Doc{}
	if now != nil {
		doc = docOf(*now, docs)
	}
	if doc.Source != p.Source {
		i := slices.IndexFunc(docs, func(d rules.Doc) bool {
			return d.Source == p.Source && (now == nil || (d.Logs != "") == (doc.Logs != ""))
		})
		if i < 0 {
			return step, "", refusal{"the file the rule was read from is gone"}
		}
		doc = docs[i]
	}
	parse := s.parserOf(doc.Logs)
	step.Backup = string(doc.Data)
	if rules.Hash(doc.Data) != p.DocHash {
		// The rest of the file changed: the change is made afresh in it,
		// and read back again. So is the undo of a for or a threshold, the
		// one value put back; any other undo writes back the file as it
		// was, so a file changed since is reverted in the repository
		// instead.
		if ev.Edit == nil || now == nil || p.Kind == ledger.KindUndo && ev.Back == nil {
			return step, "", refusal{"the file changed since: revert the change in the repository"}
		}
		e := *ev.Edit
		var out []byte
		want := *now
		if p.Kind == ledger.KindUndo {
			if want, out, err = ev.Back.in(doc.Data, *now, e); err == nil && hashOf(p, want) != p.AfterHash {
				err = rules.ErrNotEditable
			}
		} else if p.Kind == ledger.KindThreshold {
			b, v := rules.Bound{}, 0.0
			if ev.Bound != nil && ev.Value != nil {
				if j := slices.IndexFunc(now.Bounds(), func(x rules.Bound) bool { return x.At == *ev.Bound }); j >= 0 {
					b, v = now.Bounds()[j], *ev.Value
				}
			}
			want = now.WithBound(b, v)
			out, err = rules.EditThreshold(doc.Data, *now, e, b, v)
		} else {
			if e.For != nil {
				want.For = *e.For
			}
			out, err = rules.EditDoc(doc.Data, e)
		}
		if err != nil {
			return step, "", refusal{"the change can't be written into the file as it is now: propose it again"}
		}
		ok := false
		if e.Annotation != "" {
			want.Says = saysAfter(now.Says, e.Annotation, e.Value, e.Unset)
			_, ok = readsSayingBy(parse, doc.Data, out, *now, want)
		} else {
			_, ok = readsAsBy(parse, doc.Data, out, *now, want, e.Delete)
		}
		if !ok {
			return step, "", refusal{"the change can't be written into the file as it is now: propose it again"}
		}
		step.Document, step.DocHash, step.Diff = string(out), rules.Hash(doc.Data), rules.Diff(s.docName(p.Source), doc.Data, out)
	}
	if err := s.checkEvidence(ctx, p, ev, now); err != nil {
		return step, "", err
	}
	return step, ledger.StateReady, nil
}

// checkAddAgain checks an approved proposal adding a rule against the
// rules and the history as they are now (addAgain): refused when its
// place is gone, a rule of its name is in effect, its group's labels read
// back give it another team than owned it as it was proposed, or, held to
// its expectations again, it breaks one, isn't replayed to the end, or
// one it met as it was approved isn't known now. On the git path, a file
// whose other lines changed since gets the rule written afresh in it, and
// the file as it was is kept for undo; through an API, the rule is
// written where it goes as it is read there just before.
func (s *Server) checkAddAgain(ctx context.Context, p ledger.Proposal, ev evidence) (ledger.Step, string, error) {
	var step ledger.Step
	if p.Path == ledger.PathNone {
		return step, "", refusal{"this one is for a person to make where the rule is written"}
	}
	again, b, err := s.addAgain(ctx, p, ev, true)
	if err != nil {
		return step, "", err
	}
	if why, err := s.addMoved(ctx, p, ev, again.Add.Labels); err != nil {
		return step, "", err
	} else if why != "" {
		return step, "", refusal{why}
	}
	if why := addWorse(ev, again); why != "" {
		return step, "", refusal{why}
	}
	if p.Path != ledger.PathGit {
		return step, ledger.StateApplying, nil
	}
	if b.source != p.Source {
		return step, "", refusal{"the file the rule goes in is gone"}
	}
	step.Backup = string(b.before)
	if b.docHash != p.DocHash {
		// The rest of the file changed: the rule is added afresh in it.
		step.Document, step.DocHash, step.Diff = string(b.doc), b.docHash, b.diff
		if h := ruleHash(b.rule); h != p.AfterHash {
			return step, "", refusal{"the rule can't be added to the file as it is now as it was proposed: propose it again"}
		}
	}
	return step, ledger.StateReady, nil
}

// checkEvidence runs a proposal's backtest, or looks at its rule's record,
// again, and refuses it if what it says is worse than what was approved.
// now is the rule as read again, when it was.
func (s *Server) checkEvidence(ctx context.Context, p ledger.Proposal, ev evidence, now *rules.Rule) error {
	if p.Kind == ledger.KindUndo {
		return nil
	}
	again := evidence{}
	switch {
	case ev.Backtest != nil:
		f, err := s.current(ctx, p.Rule, false)
		if err != nil {
			return refusal{"the rule is no longer in effect"}
		}
		r := f.rule
		if now != nil {
			r = *now
		}
		// What asking again won't change refuses the change; a Grafana
		// that couldn't be read, when nothing was searched, leaves it
		// approved for the next round.
		refused := func(err error) error {
			var no cantSearch
			var unread notRead
			switch {
			case errors.As(err, &no):
				return refusal{no.Error()}
			case errors.As(err, &unread):
				s.log.Warn("an approved change waits: it couldn't be backtested again", "proposal", p.ID, "err", err)
				return fmt.Errorf("%w: %w", errWaits, err)
			}
			return err
		}
		// As proposed: a new "for" or threshold alone searches.
		if p.Kind == ledger.KindFor || p.Kind == ledger.KindThreshold {
			can, err := s.asBacktested(ctx, r)
			if err != nil {
				return refused(err)
			}
			if ev.Backtest.Searched != nil && !searched(can) {
				return refusal{"it was backtested by searching its data source, and can't be now: propose it again"}
			}
			r = can
		}
		want, err := proposedRule(p, ev, r)
		if err != nil {
			return err
		}
		bt, err := s.backtest(ctx, p.Rule, r, want, true)
		if err != nil {
			return refused(err)
		}
		again.Backtest = bt
	case ev.Record != nil:
		rec, err := s.recordOf(ctx, p.Rule)
		if err != nil {
			return err
		}
		switch {
		case p.Kind == ledger.KindDelete && p.Follows != 0:
			if err := s.offLongEnough(ctx, p, rec); err != nil {
				return err
			}
		case p.Kind == ledger.KindDelete && ev.Edit != nil && ev.Edit.UID != "":
			return refusal{"a Grafana rule is turned off first, and deleted no sooner than four weeks later"}
		case p.Kind == ledger.KindDelete && p.Path == ledger.PathRuler && s.ruler != nil && s.ruler.Kind == source.RulerAzure:
			return refusal{"an Azure rule is turned off first, and deleted no sooner than four weeks later"}
		case p.Kind == ledger.KindDelete && p.Path == ledger.PathAlarm:
			return refusal{"a cloud's alarm is turned off first, and deleted no sooner than four weeks later"}
		}
		again.Record = rec
	}
	if why := worse(ev, again); why != "" {
		return refusal{why}
	}
	return nil
}

// offLongEnough checks a deletion after a rule was turned off: off four
// weeks at least, since it took effect (its proposal's last move, to
// applied), and nothing missed meanwhile that it would have caught.
func (s *Server) offLongEnough(ctx context.Context, p ledger.Proposal, rec *ruleRecord) error {
	off, err := s.l.ProposalByID(ctx, p.Follows)
	if err != nil {
		return err
	}
	if off.State != ledger.StateApplied || off.Kind != ledger.KindDisable || off.Rule != p.Rule {
		return refusal{"the rule wasn't turned off by the proposal this one follows"}
	}
	// Turned on again by hand since: it isn't retired. A cloud's alarm
	// Lapilli doesn't replay goes no further than off: what it would have
	// caught while off is unknown.
	f, err := s.current(ctx, p.Rule, false)
	if err != nil || !isOff(f.rule) {
		return refusal{"the rule was turned on again since it was turned off"}
	}
	if f.rule.Cloud != "" && !replayed(f.rule) {
		return refusal{"Lapilli doesn't replay it, so it turns it off and goes no further: delete it in the console"}
	}
	if s.now().Sub(off.Updated) < retireAfter {
		return refusal{fmt.Sprintf("it has been off since %s: four weeks aren't up", off.Updated.In(s.cfg.Loc).Format("2006-01-02"))}
	}
	// The rule as it was before it was turned off, replayed since.
	vs, err := s.versions(ctx, off.Made, off.Made)
	if err != nil {
		return err
	}
	var was *rules.Rule
	for _, v := range vs {
		if i := slices.IndexFunc(v.Rules, func(r rules.Rule) bool { return r.Name == p.Rule && r.Unsupported == "" }); i >= 0 {
			was = &v.Rules[i]
		}
	}
	if was == nil {
		return nil // nothing to replay: it wasn't replayed before either
	}
	from, to := off.Updated, s.now().Add(-s.cfg.Settle).Truncate(s.cfg.Step)
	o, err := s.options(ctx)
	if err != nil {
		return err
	}
	s.comparing.Lock()
	cmp, err := s.replayChange(ctx, nil, []rules.Rule{*was}, 0, from, to, s.cfg.Timeout, o)
	s.comparing.Unlock()
	if err != nil {
		return err
	}
	incs, err := s.l.Incidents(ctx, from, to, false)
	if err != nil {
		return err
	}
	missed := map[string]bool{}
	for _, in := range incs {
		if in.Counts && len(in.CaughtBy) == 0 && !in.Unreplayed {
			missed[in.ID] = true
		}
	}
	for _, ic := range cmp.Incidents {
		if len(ic.After) > 0 && missed[ic.ID] {
			rec.Would = append(rec.Would, ic.ID)
		}
	}
	return nil
}

// seen marks the proposals a version of the rules carries out applied: a
// pull request merged and read back, or a change a person made by hand.
// Taking effect isn't being carried out: the limits counted a pull request
// when it was handed out, and count a person's change never.
func (s *Server) seen(ctx context.Context, version int64) error {
	ps, err := s.l.Proposals(ctx, ledger.ProposalQuery{States: ledger.Unfinished(), Limit: 500})
	if err != nil || len(ps) == 0 {
		return err
	}
	all, _, err := s.named(ctx, version)
	if err != nil {
		return err
	}
	has := map[string]bool{}
	for _, r := range all {
		has[ruleHash(r)] = true
	}
	for _, p := range ps {
		if apiPath(p.Path) || saysChange(p) {
			continue // applied when Grafana, the ruler or the cloud takes it; what a rule says, by seenSays
		}
		if err := s.amendedInReview(ctx, p, all); err != nil {
			if errors.Is(err, errAmended) {
				continue
			}
			return err
		}
		var done bool
		switch {
		case p.AfterHash != "":
			done = has[p.AfterHash]
		case p.Kind == ledger.KindDelete || p.Kind == ledger.KindUndo:
			// Gone is applied only once it was merged, or for a person to
			// make: a rule can go for other reasons.
			done = !has[p.BeforeHash] && (p.State == ledger.StateMerged || p.Path == ledger.PathNone)
		}
		if !done {
			continue
		}
		if _, err := s.l.Move(ctx, p.ID, []string{p.State}, ledger.StateApplied, ledger.Proposer, ledger.Step{}); err != nil && !errors.Is(err, ledger.ErrMoved) {
			return err
		}
		if p.Kind == ledger.KindUndo {
			if _, err := s.l.Move(ctx, p.Follows, []string{ledger.StateApplied}, ledger.StateUndone, ledger.Proposer, ledger.Step{}); err != nil && !errors.Is(err, ledger.ErrMoved) {
				return err
			}
		}
	}
	return nil
}

// errAmended is a merged proposal seen changed in review.
var errAmended = errors.New("changed in review")

// amendedInReview settles a merged pull request whose rule reads now as
// neither it was nor as proposed: changed in review, 15m made 20m, it would
// otherwise wait for ever to be seen applied, and hold up its rule. The
// rule is the one the proposal was made for, by its document, group and
// name; one gone, or moved, isn't told apart from one not yet read, and
// waits, for an admin to close. errAmended says it was settled.
func (s *Server) amendedInReview(ctx context.Context, p ledger.Proposal, rs []rules.Rule) error {
	if p.State != ledger.StateMerged || p.Path != ledger.PathGit {
		return nil
	}
	ev := proposalEvidence(p)
	if ev.Edit == nil {
		return nil
	}
	i := slices.IndexFunc(rs, func(r rules.Rule) bool {
		return r.Source == p.Source && r.Group == ev.Edit.Group && r.Name == ev.Edit.Name && r.UID == ev.Edit.UID
	})
	if i < 0 {
		return nil
	}
	if h := hashOf(p, rs[i]); h == p.BeforeHash || h == p.AfterHash {
		return nil
	}
	_, err := s.l.Move(ctx, p.ID, []string{ledger.StateMerged}, ledger.StateAmended, ledger.Proposer,
		ledger.Step{Reason: "merged, but the rule reads as neither it was nor as proposed: the pull request was changed in review"})
	if err != nil && !errors.Is(err, ledger.ErrMoved) {
		return err
	}
	return errAmended
}

// seenLatest is seen for the latest version of the rules read.
func (s *Server) seenLatest(ctx context.Context) error {
	latest, ok, err := s.l.Latest(ctx)
	if err != nil || !ok {
		return err
	}
	return s.seen(ctx, latest.ID)
}

// seenSays marks the changes to what rules say that the rules read now
// carry out applied: they make no new version, so seen doesn't see them.
func (s *Server) seenSays(ctx context.Context, rs []rules.Rule) error {
	ps, err := s.l.Proposals(ctx, ledger.ProposalQuery{States: ledger.Unfinished(), Limit: 500})
	if err != nil || len(ps) == 0 {
		return err
	}
	has := map[string]bool{}
	for _, r := range rs {
		has[saysHash(r)] = true
	}
	for _, p := range ps {
		if apiPath(p.Path) || !saysChange(p) {
			continue
		}
		if err := s.amendedInReview(ctx, p, rs); err != nil {
			if errors.Is(err, errAmended) {
				continue
			}
			return err
		}
		if !has[p.AfterHash] {
			continue
		}
		if _, err := s.l.Move(ctx, p.ID, []string{p.State}, ledger.StateApplied, ledger.Proposer, ledger.Step{}); err != nil && !errors.Is(err, ledger.ErrMoved) {
			return err
		}
		if p.Kind == ledger.KindUndo {
			if _, err := s.l.Move(ctx, p.Follows, []string{ledger.StateApplied}, ledger.StateUndone, ledger.Proposer, ledger.Step{}); err != nil && !errors.Is(err, ledger.ErrMoved) {
				return err
			}
		}
	}
	return nil
}

// proposeWeekly makes the week's proposals once, after the digest.
func (s *Server) proposeWeekly(ctx context.Context) error {
	if !s.cfg.Changes {
		return nil
	}
	key := "none"
	rs, err := s.l.Results(ctx, "suggestions", 1)
	if err != nil {
		return err
	}
	if len(rs) > 0 {
		key = strconv.FormatInt(rs[0].From.Unix(), 10)
	}
	if have, err := s.l.Meta(ctx, foundKey); err != nil || have == key {
		return err
	}
	if err := s.proposeFound(ctx); err != nil {
		return err
	}
	return s.l.SetMeta(ctx, foundKey, key)
}

// foundKey is where the week proposals were last made for is kept.
const foundKey = "changes_found"

// proposeMost is how many proposals Lapilli makes of itself in a week, at
// most: each is backtested over twelve weeks.
const proposeMost = 10

// proposeFound makes proposals from what Lapilli found: longer fors for
// noisy rules, thresholds and fors for near misses, retiring spare rules
// and those that never fired, and deleting a rule four weeks off. Only with
// --changes: without it, people propose from a rule's page. A rule that
// never fired is proposed only with an incident written down to have missed
// (incidentWritten), and never a critical one: a rule on a certificate's
// expiry or a site being down is silent while all is well.
func (s *Server) proposeFound(ctx context.Context) error {
	if !s.cfg.Changes || !s.replaying() {
		return nil
	}
	have, err := s.l.Proposals(ctx, ledger.ProposalQuery{Limit: 1000})
	if err != nil {
		return err
	}
	// Not again what is waiting, or what people turned down.
	asked := map[string]bool{}
	for _, p := range have {
		if p.Open() || p.State == ledger.StateRefused || p.State == ledger.StateDropped || p.State == ledger.StateFailed || p.State == ledger.StateAmended ||
			p.State == ledger.StateExpired {
			asked[p.Rule+"\x00"+p.Kind] = true
		}
	}
	var asks []ask
	// None once the week they were worked out for has no record.
	ss, _, err := s.suggestionsNow(ctx, nil)
	if err != nil {
		return err
	}
	for _, x := range ss {
		asks = append(asks, ask{Rule: x.Rule, Kind: ledger.KindFor, For: x.NewFor, From: "suggestion"})
	}
	near, err := s.nearMisses(ctx)
	if err != nil {
		return err
	}
	for _, id := range slices.Sorted(maps.Keys(near)) {
		for _, nm := range near[id] {
			a := ask{Rule: nm.Rule, From: "near miss", Incident: nm.Incident}
			switch {
			case nm.Value != nil:
				f, err := s.current(ctx, nm.Rule, false)
				if err != nil {
					continue
				}
				i := slices.IndexFunc(f.rule.Bounds(), func(b rules.Bound) bool {
					return b.Op == nm.Value.Op && b.Value == nm.Value.Bound && b.Of == nm.Value.Of && b.Unless == nm.Value.Unless
				})
				if i < 0 {
					continue
				}
				a.Kind, a.Bound, a.Value = ledger.KindThreshold, f.rule.Bounds()[i].At, nm.Value.New
			case nm.NewFor > 0 && nm.NewFor < nm.For:
				a.Kind, a.For = ledger.KindFor, nm.NewFor
			default:
				continue
			}
			asks = append(asks, a)
		}
	}
	spare, err := s.spareRules(ctx)
	if err != nil {
		return err
	}
	silent, err := s.silentRules(ctx)
	if err != nil {
		return err
	}
	// With no incident written down, a rule that never fired may as well be
	// one that nothing has happened to yet.
	if len(silent) > 0 {
		if written, err := s.incidentWritten(ctx); err != nil {
			return err
		} else if !written {
			silent = nil
		}
	}
	for _, x := range []struct {
		names []string
		from  string
	}{{spare, "spare"}, {silent, "silent"}} {
		for _, name := range x.names {
			f, err := s.current(ctx, name, false)
			if err != nil || isOff(f.rule) {
				continue // off already: deleted four weeks after, below
			}
			if x.from == "silent" && slices.Contains(s.l.Critical(), rules.SeverityOf(f.rule.Labels, s.cfg.Options.SeverityLabels)) {
				continue // a person may propose it, from its page
			}
			if ok, _, _, err := s.recordOK(ctx, name, f.rule, nil); err != nil {
				return err
			} else if !ok {
				continue // not replayed, and no history of twelve weeks tied to it: what it would catch is unknown
			}
			kind := ledger.KindDelete
			if s.offable(f) {
				kind = ledger.KindDisable
			}
			asks = append(asks, ask{Rule: name, Kind: kind, From: x.from})
		}
	}
	// A rule off for four weeks, and off still, deleted, approved again;
	// one Lapilli doesn't replay goes no further than off.
	for _, p := range have {
		if p.Kind == ledger.KindDisable && p.State == ledger.StateApplied && s.now().Sub(p.Updated) >= retireAfter {
			if f, err := s.current(ctx, p.Rule, false); err != nil || !isOff(f.rule) || !replayed(f.rule) {
				continue // turned on again by hand, or not replayed
			}
			asks = append(asks, ask{Rule: p.Rule, Kind: ledger.KindDelete, From: "off four weeks", Follows: p.ID})
		}
	}
	made := 0
	for _, a := range asks {
		if made >= proposeMost {
			break
		}
		if asked[a.Rule+"\x00"+a.Kind] {
			continue
		}
		asked[a.Rule+"\x00"+a.Kind] = true
		if _, err := s.propose(ctx, a, ledger.Proposer, false, true); err != nil {
			var b badRequest
			var u unasked
			switch {
			case errors.As(err, &b) || errors.Is(err, ledger.ErrProposed):
				continue // nothing to propose for it, or a proposal waits for it
			case errors.As(err, &u) && ctx.Err() == nil:
				// Its API couldn't be asked of it: the rest are proposed.
				s.log.Warn("a rule's proposal isn't made this time: its API couldn't be asked", "rule", a.Rule, "err", err)
				continue
			}
			return err
		}
		made++
	}
	// Nothing of what a rule says: Lapilli doesn't write the text. A
	// finding the text can fix is offered, on the rule's page, as a form to
	// propose it (ruleChanges.SaysForms).
	return nil
}

// incidentWritten reports whether an incident was written down that began
// in the last twelve weeks: one the judging counts, and no impact window
// still to be decided.
func (s *Server) incidentWritten(ctx context.Context) (bool, error) {
	incs, err := s.l.Incidents(ctx, s.now().Add(-weeks*weekLen), s.now(), false)
	return slices.ContainsFunc(incs, func(in ledger.Incident) bool { return in.Origin != "impact" }), err
}

// silentRules are the rules in effect that never fired over the twelve
// weeks, once the ledger has twelve weeks: before, a rule is silent only
// for want of time.
func (s *Server) silentRules(ctx context.Context) ([]string, error) {
	began, err := s.l.RunsFrom(ctx)
	if err != nil || began.IsZero() || s.now().Sub(began) < weeks*weekLen {
		return nil, err
	}
	t, err := s.tallies(ctx, weeks)
	if err != nil {
		return nil, err
	}
	_, silent, err := s.ruleLines(ctx, "en", t, weeks)
	return silent, err
}

// clip cuts a text to n bytes at most, at a rune.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func utf8RuneStart(b byte) bool { return b&0xC0 != 0x80 }

type proposeIn struct {
	Rule   string   `json:"rule" jsonschema:"the rule's name, as rules gives it"`
	Kind   string   `json:"kind" jsonschema:"for, threshold, retire, says or add"`
	For    string   `json:"for,omitempty" jsonschema:"the new for, such as 15m: kind for"`
	Bound  int      `json:"bound,omitempty" jsonschema:"which number of its condition, from 0, as written: kind threshold"`
	Value  *float64 `json:"value,omitempty" jsonschema:"the threshold's new number: kind threshold"`
	Reason string   `json:"reason,omitempty" jsonschema:"why, in a few sentences: shown as your words"`
	// What it says.
	Annotation string `json:"annotation,omitempty" jsonschema:"summary, description, runbook_url or runbook: kind says"`
	Text       string `json:"text,omitempty" jsonschema:"what the annotation is to say, as you wrote it (a summary or description of 4 KB at most; a runbook an https URL): kind says"`
	Unset      bool   `json:"unset,omitempty" jsonschema:"take the annotation out instead: kind says"`
	Check      string `json:"check,omitempty" jsonschema:"the content check's finding it answers, as the rule tool gives it, such as no_runbook: kind says"`
	// A new rule: kind add.
	Added        string            `json:"added,omitempty" jsonschema:"kind add: the new rule, one Prometheus alerting rule in YAML (alert, expr, for, keep_firing_for, labels, annotations), its expr LogQL for a Loki place: its alert is its name, apart from every rule's, and rule names it too"`
	Path         string            `json:"path,omitempty" jsonschema:"kind add: where it goes, as places gives one: git, grafana, ruler, loki or alarm"`
	File         string            `json:"file,omitempty" jsonschema:"kind add, git: the rule file, as places names it"`
	Loki         bool              `json:"loki,omitempty" jsonschema:"kind add, git: the file is a Loki ruler's rule file, as places says; the rule is LogQL, here and for path loki"`
	Folder       string            `json:"folder,omitempty" jsonschema:"kind add, grafana: the folder's title"`
	Namespace    string            `json:"namespace,omitempty" jsonschema:"kind add, ruler and loki: the namespace"`
	Alarms       string            `json:"alarms,omitempty" jsonschema:"kind add, alarm: the --alarms source"`
	Group        string            `json:"group,omitempty" jsonschema:"kind add: the group, as places gives it, or a new group's name with new_group"`
	NewGroup     bool              `json:"new_group,omitempty" jsonschema:"kind add: a new group of that name, where places offers one"`
	Interval     string            `json:"interval,omitempty" jsonschema:"kind add: a new group's interval, such as 1m, an hour at most"`
	DataSource   string            `json:"data_source,omitempty" jsonschema:"kind add, grafana: the data source its query reads, one of those places gives"`
	Tells        []string          `json:"tells,omitempty" jsonschema:"kind add, grafana and alarm: whom it tells, each one of those places gives for the place"`
	Expectations string            `json:"expectations,omitempty" jsonschema:"kind add: what it is held to, an expectations file holding it by rule: NAME alone, one expectation at least (budget with week, asleep, refires; catches with incident and within; scenarios, their test files in tests)"`
	Tests        map[string]string `json:"tests,omitempty" jsonschema:"kind add: promtool's test files its scenarios name, by path: 20 at most, 256 KiB in all"`
}

type proposeOut struct {
	ID   int64  `json:"id"`
	Path string `json:"path" jsonschema:"git, a pull request once approved; grafana, Grafana's API once approved; ruler, a managed Prometheus ruler's API once approved; loki, a Loki ruler's API once approved; alarm, a cloud's own alarm through its API once approved; none, for a person to make"`
	Page string `json:"page,omitempty" jsonschema:"its page, where a person approves it"`
	// Outlasts warns of a for proposed that one event can't outlast.
	Outlasts string `json:"for_outlasts,omitempty" jsonschema:"for a for as long as the range the rule's condition counts events over, or longer: one event alone could never fire it, only events that keep coming for all of it. Proposed all the same, and said on its page"`
	// Held is, of a rule added, why it isn't approved as it is.
	Held string `json:"held,omitempty" jsonschema:"kind add: why no one may approve it as it is (an expectation it breaks, a backtest that didn't replay it): kept all the same, and said on its page"`
}

// toolPropose is an agent proposing a change, for the person it acts for:
// kept as an agent's, under their name, which that person can't approve,
// and counted against their own proposals an hour. An agent can't approve
// or apply one.
func (s *Server) toolPropose(ctx context.Context, req *mcp.CallToolRequest, in proposeIn) (*mcp.CallToolResult, proposeOut, error) {
	var out proposeOut
	// Who from the request to /mcp itself, its context and all: a sign-in
	// of lapilli's own, or one in front, keeps who in the context, not in
	// a header.
	by, ok := actsFor(ctx)
	switch {
	case !ok:
		return nil, out, errors.New("who this agent acts for isn't known: nothing is proposed")
	case by == "anonymous" && s.in != nil:
		// With a sign-in, every request names someone: no one's proposal
		// would be one that whoever the agent acts for could approve.
		return nil, out, errors.New("who this agent acts for isn't known: nothing is proposed")
	}
	reason := strings.TrimSpace(strings.Map(func(c rune) rune {
		if c != '\n' && (unicode.IsControl(c) || unicode.Is(unicode.Cf, c)) {
			return -1
		}
		return c
	}, in.Reason))
	if len(reason) > 2000 {
		return nil, out, errors.New("reason is 2,000 characters at most")
	}
	q := ask{Rule: in.Rule, From: "agent", Reason: reason}
	switch in.Kind {
	case "for":
		d, err := ParseDuration(in.For)
		if err != nil {
			return nil, out, fmt.Errorf("for %q: want a duration such as 15m", in.For)
		}
		q.Kind, q.For = ledger.KindFor, d
	case "threshold":
		if in.Value == nil {
			return nil, out, errors.New("a threshold is given its new number in value")
		}
		q.Kind, q.Bound, q.Value = ledger.KindThreshold, in.Bound, *in.Value
	case "retire":
		q.Kind = kindRetire // turned off or deleted, as propose finds the rule
	case "says":
		q.Kind, q.Annotation, q.Text, q.Unset, q.Check = ledger.KindSays, in.Annotation, in.Text, in.Unset, in.Check
	case "add":
		add, err := in.addOf(reason)
		if err != nil {
			return nil, out, err
		}
		id, err := s.proposeAdd(ctx, add, by, true)
		if err != nil {
			return nil, out, err
		}
		p, err := s.l.ProposalByID(ctx, id)
		if err != nil {
			return nil, out, err
		}
		out.ID, out.Path, out.Held = id, p.Path, addHeldWhy(proposalEvidence(p))
		if s.cfg.ExternalURL != "" {
			out.Page = fmt.Sprintf("%s/proposals/%d", strings.TrimRight(s.cfg.ExternalURL, "/"), id)
		}
		return nil, out, nil
	default:
		return nil, out, errors.New("kind is for, threshold, retire, says or add")
	}
	id, err := s.propose(ctx, q, by, true, false)
	if err != nil {
		return nil, out, err
	}
	p, err := s.l.ProposalByID(ctx, id)
	if err != nil {
		return nil, out, err
	}
	out.ID, out.Path = id, p.Path
	if s.cfg.ExternalURL != "" {
		out.Page = fmt.Sprintf("%s/proposals/%d", strings.TrimRight(s.cfg.ExternalURL, "/"), id)
	}
	if o := proposalEvidence(p).Outlasts; o != nil {
		out.Outlasts = o.Proposed()
	}
	return nil, out, nil
}
