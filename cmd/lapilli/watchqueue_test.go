package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// GitHub's merge queue in the watch (docs/design/hooks.md, "GitHub's merge
// queue (step 4)"): the queue's entries asked by GraphQL, its refs by REST,
// and a group run by github.sh on its merge_group path as a CI job runs it.
// A stand-in answers both; rounds are counted, never timed.

// queueEntry is an entry of the stand-in's GraphQL answer.
type queueEntry struct {
	state string
	base  string
	n     any
	head  string // none: the entry has no headCommit
}

// gqlAnswer is the stand-in's answer for a repository of id with a queue
// whose check response timeout is timeout seconds, as GitHub answers it.
func gqlAnswer(id any, def string, timeout int, entries ...queueEntry) string {
	nodes := []any{}
	for _, e := range entries {
		node := map[string]any{"state": e.state, "baseCommit": map[string]any{"oid": e.base}, "pullRequest": map[string]any{"number": e.n}}
		if e.head != "" {
			node["headCommit"] = map[string]any{"oid": e.head}
		}
		nodes = append(nodes, node)
	}
	b, _ := json.Marshal(map[string]any{"data": map[string]any{"repository": map[string]any{"databaseId": id, "defaultBranchRef": map[string]any{"name": def},
		"mergeQueue": map[string]any{"configuration": map[string]any{"checkResponseTimeout": timeout}, "entries": map[string]any{"nodes": nodes}}}}})
	return string(b)
}

// refsPath is where the stand-in keeps the refs of branch's queue.
func refsPath(branch string) string {
	return "git/matching-refs/heads/gh-readonly-queue/" + branch + "/"
}

// rawRef is a ref of GitHub's list: its name, the type of its object, its sha.
func rawRef(ref, typ, sha string) string {
	b, _ := json.Marshal(map[string]any{"ref": ref, "object": map[string]any{"type": typ, "sha": sha}})
	return string(b)
}

// refsAnswer is GitHub's list of refs: each of name, a commit sha.
func refsAnswer(refs ...[2]string) string {
	list := []string{}
	for _, r := range refs {
		list = append(list, rawRef(r[0], "commit", r[1]))
	}
	return "[" + strings.Join(list, ",") + "]"
}

// groupWatch is a watch of a repository with a queue into main that holds
// one group, pull request 7's: its head (the pull request's, made on main)
// at its ref, and the entry's base main's commit.
type groupWatch struct {
	*watchSetup
	head, main, ref string
}

func newGroupWatch(t *testing.T) *groupWatch {
	t.Helper()
	w := newWatchSetup(t)
	g := &groupWatch{watchSetup: w, head: w.head, main: w.repo.git("rev-parse", "main")}
	g.ref = queueRef("main", "7", g.head)
	w.config(`{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts","SINCE":"14d","QUEUES":"main"}]}`)
	w.git.publish(w.repo, "o/r.git", "main", "pr:"+g.ref)
	w.host.set(func() { w.host.pulls = nil })
	g.setQueue(gqlAnswer(1234, "main", 7200, queueEntry{"AWAITING_CHECKS", g.main, 7, g.head}), refsAnswer([2]string{g.ref, g.head}))
	return g
}

func (g *groupWatch) setQueue(gql, refs string) {
	g.host.set(func() {
		g.host.gqlBody = gql
		g.host.refsBody = map[string]string{refsPath("main"): refs}
	})
}

// recording is a WATCH_SH that writes down the environment and the event
// file of each run of the script.
func recording(t *testing.T, w *watchSetup) (envLog, eventLog string) {
	t.Helper()
	dir := t.TempDir()
	envLog, eventLog = filepath.Join(dir, "env"), filepath.Join(dir, "event")
	sh := filepath.Join(dir, "sh")
	os.WriteFile(sh, []byte("#!/bin/sh\nenv >>'"+envLog+"'\ncat \"$GITHUB_EVENT_PATH\" >>'"+eventLog+"'\nexec "+watchShell()+" \"$@\"\n"), 0o700)
	w.env = append(w.env, "WATCH_SH="+sh)
	return
}

// A group waiting for checks is backtested by github.sh on its merge_group
// path: the event file written from the checked commits, GITHUB_REF, GITHUB_SHA
// and PR as a CI job on merge_group has them, the status on the group's head
// named as a pull request's into main, and no comment; and the same status,
// state and description a CI job's run of the same event sets. The round asks
// the pull requests, the queue (one GraphQL request) and its refs (one
// request), and a round after asks no run's statuses.
func TestWatchMergeGroup(t *testing.T) {
	parallel(t)
	g := newGroupWatch(t)
	w := g.watchSetup

	// The same group as a CI job on merge_group sees it.
	ci := serveRun(t, backtestHosts[0], w.repo, w.srv)
	w.repo.git("checkout", "--quiet", "--detach", g.head)
	event := queueEvent(t, g.head, g.main, "main", g.ref, "main")
	if out, err := ci.run(append([]string{"STATUS=true", "PATHS=alerts", "GITHUB_LOGIN=" + watchBot}, queueRun(event, g.ref, g.head)...), "--since", "14d"); err != nil {
		t.Fatalf("the CI job: %v\n%s", err, out)
	}
	w.srv.answers(nil, serveWaitsRunsDone(serveMarkdown(changedSummary)))

	envLog, eventLog := recording(t, w)
	out := w.run()
	got := w.lastStatuses()
	var ciStatuses []hostStatus
	ci.host.set(func(h *commentHost) { ciStatuses = slices.Clone(h.statuses) })
	if len(got) != 2 || len(ciStatuses) != 2 {
		t.Fatalf("statuses %v, the CI job's %v\n%s", got, ciStatuses, out)
	}
	for i, s := range got {
		c := ciStatuses[i]
		if s.sha != c.SHA || s.state != c.State || s.context != c.Context || s.text != c.Text || s.sha != g.head || s.context != "lapilli/backtest" {
			t.Errorf("status %d: %v, the CI job's %v", i, s, c)
		}
	}
	if got[1].state != "success" {
		t.Errorf("the status: %v", got[1])
	}
	if n := len(w.body(7)); n != 0 || ci.host.posts != 0 {
		t.Errorf("%d comments posted: a group has no pull request to comment on", n)
	}
	if !strings.Contains(out, "[1234#q7] ") || !strings.Contains(out, "merge group q7 at "+g.head+": backtesting") ||
		!strings.Contains(out, "a merge queue's run, of no pull request to comment on") {
		t.Errorf("the log: %s", out)
	}

	// What the script was given: a CI job's variables on merge_group, and
	// none of the pull request path's.
	given, _ := os.ReadFile(envLog)
	for _, want := range []string{"GITHUB_EVENT_NAME=merge_group\n", "GITHUB_REF=" + g.ref + "\n", "GITHUB_SHA=" + g.head + "\n", "PR=7\n", "STATUS=true\n", "GITHUB_REPO=o/r\n"} {
		if !strings.Contains(string(given), want) {
			t.Errorf("the script wasn't given %q:\n%s", want, given)
		}
	}
	for _, not := range []string{"GITHUB_BASE_REF=", "TARGET=", "TARGET_BRANCH=", "STATUS_SHA=", "GITHUB_ACTIONS=", "GITHUB_APP_", watchToken + "\n"} {
		if strings.Contains(string(given), not) {
			t.Errorf("the script was given %q:\n%s", not, given)
		}
	}
	var ev map[string]map[string]string
	b, _ := os.ReadFile(eventLog)
	if err := json.Unmarshal(b, &ev); err != nil {
		t.Fatalf("the event file: %v\n%s", err, b)
	}
	if mg := ev["merge_group"]; mg["head_sha"] != g.head || mg["base_sha"] != g.main || mg["head_ref"] != g.ref || mg["base_ref"] != "refs/heads/main" ||
		len(mg) != 4 || ev["repository"]["default_branch"] != "main" || len(ev) != 2 {
		t.Errorf("the event file: %s", b)
	}

	// What was asked: the list, one GraphQL request, one of the refs, and
	// the group's head's statuses; a round after, the group is done.
	reqs := w.requests()
	if len(reqs) < 3 || !slices.Equal(reqs[:3], []string{"GET /repos/o/r/pulls", "POST /graphql", "GET /repos/o/r/" + refsPath("main")}) {
		t.Errorf("asked %v", reqs)
	}
	w.host.mu.Lock()
	gqls := slices.Clone(w.host.gqls)
	w.host.mu.Unlock()
	var asked map[string]any
	if len(gqls) != 1 || json.Unmarshal([]byte(gqls[0]), &asked) != nil {
		t.Fatalf("GraphQL asked %d times: %v", len(gqls), gqls)
	}
	vars, _ := asked["variables"].(map[string]any)
	query, _ := asked["query"].(string)
	if len(vars) != 3 || vars["owner"] != "o" || vars["name"] != "r" || vars["branch"] != "main" || !strings.Contains(query, "mergeQueue(branch: $branch)") ||
		strings.Contains(query, "isCrossRepository") || strings.Contains(query, "mutation") {
		t.Errorf("the query: %v", asked)
	}
	out = w.run()
	reqs = w.requests()
	if want := []string{"GET /repos/o/r/pulls", "POST /graphql", "GET /repos/o/r/" + refsPath("main")}; !slices.Equal(reqs, want) {
		t.Errorf("a round after asked %v, want %v\n%s", reqs, want, out)
	}
	if posts, _, _ := w.srv.counts(); posts != 1 {
		t.Errorf("serve was sent %d", posts)
	}
}

// A repository without QUEUES is asked nothing more, whatever GitHub's queue
// holds; with QUEUES, a group of a fork's pull request is run (a fork's pull
// request itself never is), and a group whose rules changed no file is run
// under ONLY_RULES all the same.
func TestWatchMergeGroupWithoutQueuesAndFork(t *testing.T) {
	parallel(t)
	g := newGroupWatch(t)
	w := g.watchSetup
	w.config(`{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts"}]}`)
	out := w.run()
	if reqs := w.requests(); !slices.Equal(reqs, []string{"GET /repos/o/r/pulls"}) || len(w.lastStatuses()) != 0 {
		t.Errorf("no QUEUES: asked %v, statuses %v\n%s", reqs, w.lastStatuses(), out)
	}

	// A fork's pull request 7 is in the group.
	g = newGroupWatch(t)
	w = g.watchSetup
	w.host.set(func() {
		w.host.pulls = []watchPull{{number: 7, head: g.head, base: "main", headRepo: 999, baseID: watchRepoID}}
	})
	out = w.run("ONLY_RULES=true")
	if got := w.lastStatuses(); len(got) != 2 || got[1].state != "success" || got[1].sha != g.head {
		t.Errorf("a fork's pull request in a group: %v\n%s", got, out)
	}
	if strings.Contains(out, "ONLY_RULES") {
		t.Errorf("the log: %s", out)
	}

	// A group that changes no file of the rules.
	g = newGroupWatch(t)
	w = g.watchSetup
	w.repo.git("checkout", "--quiet", "-B", "docs", "main")
	w.repo.write(map[string]string{"README.md": "changed\n"})
	w.repo.git("commit", "--quiet", "-am", "docs")
	docs := w.repo.git("rev-parse", "HEAD")
	ref := queueRef("main", "7", docs)
	w.git.publish(w.repo, "o/r.git", "docs:"+ref)
	g.setQueue(gqlAnswer(1234, "main", 7200, queueEntry{"AWAITING_CHECKS", g.main, 7, docs}), refsAnswer([2]string{ref, docs}))
	out = w.run("ONLY_RULES=true")
	if got := w.lastStatuses(); len(got) != 2 || got[0].sha != docs {
		t.Errorf("ONLY_RULES left a group out: %v\n%s", got, out)
	}
}

// The group's head is what its ref names, and its base the entry's: a base
// that isn't an ancestor of the head fails the group's status, which the
// queue reads as it would a CI job's; two refs of one N at the entry's head,
// a ref with no entry waiting for checks, an entry with no ref and one whose
// refs are all at other commits run nothing.
func TestWatchMergeGroupRefused(t *testing.T) {
	parallel(t)
	g := newGroupWatch(t)
	w := g.watchSetup
	// main moved on after the group was made.
	w.repo.git("checkout", "--quiet", "main")
	w.repo.write(map[string]string{"README.md": "main moved\n"})
	w.repo.git("commit", "--quiet", "-am", "main moved")
	moved := w.repo.git("rev-parse", "HEAD")
	w.git.publish(w.repo, "o/r.git", "main")
	g.setQueue(gqlAnswer(1234, "main", 7200, queueEntry{"AWAITING_CHECKS", moved, 7, g.head}), refsAnswer([2]string{g.ref, g.head}))
	out := w.run()
	got := w.lastStatuses()
	if len(got) == 0 || got[len(got)-1].state != "failure" || got[len(got)-1].sha != g.head || !strings.Contains(got[len(got)-1].text, "isn't an ancestor") {
		t.Errorf("a base that isn't an ancestor: %v\n%s", got, out)
	}

	other := strings.Repeat("c", 40)
	otherRef := queueRef("main", "7", other)
	for _, c := range []struct {
		name string
		gql  func(g *groupWatch) string
		refs func(g *groupWatch) string
		says string
	}{
		{"two refs of one N at its head", func(g *groupWatch) string {
			return gqlAnswer(1234, "main", 7200, queueEntry{"AWAITING_CHECKS", g.main, 7, g.head})
		},
			func(g *groupWatch) string { return refsAnswer([2]string{g.ref, g.head}, [2]string{otherRef, g.head}) },
			"two refs of the merge queue of main are at the head GitHub's entry names for one pull request, neither named for its base (7 )"},
		{"a ref with no entry waiting for checks", func(g *groupWatch) string {
			return gqlAnswer(1234, "main", 7200, queueEntry{"QUEUED", g.main, 7, g.head})
		},
			func(g *groupWatch) string { return refsAnswer([2]string{g.ref, g.head}) }, ""},
		{"an entry with no ref", func(g *groupWatch) string {
			return gqlAnswer(1234, "main", 7200, queueEntry{"AWAITING_CHECKS", g.main, 7, g.head})
		},
			func(g *groupWatch) string { return refsAnswer() }, ""},
		{"a ref of another N", func(g *groupWatch) string {
			return gqlAnswer(1234, "main", 7200, queueEntry{"AWAITING_CHECKS", g.main, 8, g.head})
		},
			func(g *groupWatch) string { return refsAnswer([2]string{g.ref, g.head}) }, ""},
		{"two entries of one N", func(g *groupWatch) string {
			return gqlAnswer(1234, "main", 7200, queueEntry{"AWAITING_CHECKS", g.main, 7, g.head}, queueEntry{"AWAITING_CHECKS", g.main, 7, g.head})
		}, func(g *groupWatch) string { return refsAnswer([2]string{g.ref, g.head}) }, ""},
		// A ref somewhere else than the entry's head: pushed by someone, or
		// moved between the two answers.
		{"a ref not at the entry's head", func(g *groupWatch) string {
			return gqlAnswer(1234, "main", 7200, queueEntry{"AWAITING_CHECKS", g.main, 7, other})
		}, func(g *groupWatch) string { return refsAnswer([2]string{g.ref, g.head}) },
			"no ref of the merge queue of main is at the head GitHub's entry names (7 ): not run"},
	} {
		t.Run(c.name, func(t *testing.T) {
			parallel(t)
			g := newGroupWatch(t)
			g.setQueue(c.gql(g), c.refs(g))
			out := g.run()
			if got := g.lastStatuses(); len(got) != 0 {
				t.Errorf("run: %v\n%s", got, out)
			}
			if posts, _, _ := g.srv.counts(); posts != 0 || (c.says != "" && !strings.Contains(out, c.says)) {
				t.Errorf("serve was sent %d, the log:\n%s", posts, out)
			}
		})
	}
}

// A ref left from an earlier group of the same pull request, at another
// commit, as GitHub leaves some, is passed over: the group whose ref is at the
// entry's head runs, whichever of the two the list has first.
func TestWatchMergeGroupLeftRef(t *testing.T) {
	parallel(t)
	left := queueRef("main", "7", strings.Repeat("e", 40))
	for _, first := range []bool{true, false} {
		t.Run(fmt.Sprintf("left first %v", first), func(t *testing.T) {
			parallel(t)
			g := newGroupWatch(t)
			refs := [][2]string{{g.ref, g.head}, {left, strings.Repeat("f", 40)}}
			if first {
				refs[0], refs[1] = refs[1], refs[0]
			}
			g.setQueue(gqlAnswer(1234, "main", 7200, queueEntry{"AWAITING_CHECKS", g.main, 7, g.head}), refsAnswer(refs...))
			out := g.run()
			if got := g.lastStatuses(); len(got) != 2 || got[1].state != "success" || got[1].sha != g.head {
				t.Errorf("statuses %v\n%s", got, out)
			}
			if strings.Contains(out, "two refs") || strings.Contains(out, "no ref of the merge queue") {
				t.Errorf("the log: %s", out)
			}
		})
	}
}

// Anyone who may push can make a branch under gh-readonly-queue/, at the
// entry's head too; GitHub's own ref is named for the entry's base and can't
// be moved while queued. Of two at the head, GitHub's is the group's ref,
// whichever the list has first; of two with neither so named, none runs.
func TestWatchMergeGroupNamedRef(t *testing.T) {
	parallel(t)
	made := queueRef("main", "7", strings.Repeat("e", 40))
	for _, first := range []bool{true, false} {
		t.Run(fmt.Sprintf("made first %v", first), func(t *testing.T) {
			parallel(t)
			g := newGroupWatch(t)
			w := g.watchSetup
			github := queueRef("main", "7", g.main)
			w.git.publish(w.repo, "o/r.git", "pr:"+github)
			refs := [][2]string{{github, g.head}, {made, g.head}}
			if first {
				refs[0], refs[1] = refs[1], refs[0]
			}
			g.setQueue(gqlAnswer(1234, "main", 7200, queueEntry{"AWAITING_CHECKS", g.main, 7, g.head}), refsAnswer(refs...))
			envLog, _ := recording(t, w)
			out := w.run()
			if got := w.lastStatuses(); len(got) != 2 || got[1].state != "success" || got[1].sha != g.head {
				t.Errorf("statuses %v\n%s", got, out)
			}
			given, _ := os.ReadFile(envLog)
			if !strings.Contains(string(given), "GITHUB_REF="+github+"\n") || strings.Contains(out, "two refs") {
				t.Errorf("the ref run: %s\n%s", given, out)
			}
		})
	}
}

// What GitHub's answers say is checked field by field: an entry that fails a
// check, a ref of another form, is skipped and counted, its value never
// logged, and the group beside it is run; another repository's id ends the
// repository's round, pull requests too; an error or an answer of another
// shape runs nothing.
func TestWatchMergeGroupAnswersAreNotTrusted(t *testing.T) {
	parallel(t)
	prefix := "refs/heads/gh-readonly-queue/main/"
	sha := strings.Repeat("d", 40)
	good := func(g *groupWatch, entries ...queueEntry) string {
		return gqlAnswer(1234, "main", 7200, append([]queueEntry{{"AWAITING_CHECKS", g.main, 7, g.head}}, entries...)...)
	}
	goodRef := func(g *groupWatch, more ...string) string {
		return "[" + strings.Join(append([]string{rawRef(g.ref, "commit", g.head)}, more...), ",") + "]"
	}
	for _, c := range []struct {
		name string
		gql  func(g *groupWatch) string
		refs func(g *groupWatch) string
		hide func(g *groupWatch) string
	}{
		{"a number with letters", func(g *groupWatch) string { return good(g, queueEntry{"AWAITING_CHECKS", g.main, "8x", g.head}) }, func(g *groupWatch) string { return goodRef(g) }, func(*groupWatch) string { return "8x" }},
		{"a number of 0", func(g *groupWatch) string { return good(g, queueEntry{"AWAITING_CHECKS", g.main, 0, g.head}) }, func(g *groupWatch) string { return goodRef(g) }, nil},
		{"a number past 2^31", func(g *groupWatch) string { return good(g, queueEntry{"AWAITING_CHECKS", g.main, 2147483648, g.head}) }, func(g *groupWatch) string { return goodRef(g) }, func(*groupWatch) string { return "2147483648" }},
		{"an oid of 39 characters", func(g *groupWatch) string {
			return good(g, queueEntry{"AWAITING_CHECKS", strings.Repeat("a", 39), 8, g.head})
		}, func(g *groupWatch) string { return goodRef(g) }, func(g *groupWatch) string { return strings.Repeat("a", 39) }},
		{"an oid of capitals", func(g *groupWatch) string {
			return good(g, queueEntry{"AWAITING_CHECKS", strings.ToUpper(g.main), 8, g.head})
		}, func(g *groupWatch) string { return goodRef(g) }, func(g *groupWatch) string { return strings.ToUpper(g.main) }},
		{"an unknown state", func(g *groupWatch) string { return good(g, queueEntry{"WEIRD", g.main, 8, g.head}) }, func(g *groupWatch) string { return goodRef(g) }, func(*groupWatch) string { return "WEIRD" }},
		{"an entry with no head", func(g *groupWatch) string { return good(g, queueEntry{"AWAITING_CHECKS", g.main, 8, ""}) }, func(g *groupWatch) string { return goodRef(g) }, nil},
		{"a head of 39 characters", func(g *groupWatch) string {
			return good(g, queueEntry{"AWAITING_CHECKS", g.main, 8, strings.Repeat("b", 39)})
		}, func(g *groupWatch) string { return goodRef(g) }, func(g *groupWatch) string { return strings.Repeat("b", 39) }},
		{"a ref with a leading zero", func(g *groupWatch) string { return good(g) }, func(g *groupWatch) string { return goodRef(g, rawRef(prefix+"pr-08-"+sha, "commit", sha)) }, func(*groupWatch) string { return "pr-08" }},
		{"a ref with no sha", func(g *groupWatch) string { return good(g) }, func(g *groupWatch) string { return goodRef(g, rawRef(prefix+"pr-8-", "commit", sha)) }, func(*groupWatch) string { return "pr-8-" }},
		{"a ref with dots", func(g *groupWatch) string { return good(g) }, func(g *groupWatch) string { return goodRef(g, rawRef(prefix+"../pr-8-"+sha, "commit", sha)) }, func(*groupWatch) string { return "../pr-8" }},
		{"a ref of another branch's queue", func(g *groupWatch) string { return good(g) }, func(g *groupWatch) string {
			return goodRef(g, rawRef("refs/heads/gh-readonly-queue/main-2/pr-8-"+sha, "commit", sha))
		}, func(*groupWatch) string { return "main-2" }},
		{"a ref under a sub-branch", func(g *groupWatch) string { return good(g) }, func(g *groupWatch) string { return goodRef(g, rawRef(prefix+"x/pr-8-"+sha, "commit", sha)) }, func(*groupWatch) string { return "x/pr-8" }},
		{"an object sha of 39 characters", func(g *groupWatch) string { return good(g) }, func(g *groupWatch) string { return goodRef(g, rawRef(prefix+"pr-8-"+sha, "commit", sha[:39])) }, func(*groupWatch) string { return sha[:39] }},
		{"an object that is a tag", func(g *groupWatch) string { return good(g) }, func(g *groupWatch) string { return goodRef(g, rawRef(prefix+"pr-8-"+sha, "tag", sha)) }, func(*groupWatch) string { return "pr-8-" }},
	} {
		t.Run(c.name, func(t *testing.T) {
			parallel(t)
			g := newGroupWatch(t)
			g.setQueue(c.gql(g), c.refs(g))
			out := g.run()
			if got := g.lastStatuses(); len(got) != 2 || got[0].sha != g.head {
				t.Errorf("the group beside it: %v\n%s", got, out)
			}
			if !strings.Contains(out, "1 entries or refs of the merge queue of main aren't as GitHub's reference has them: skipped") {
				t.Errorf("not counted:\n%s", out)
			}
			if c.hide != nil && strings.Contains(out, c.hide(g)) {
				t.Errorf("%q in the log:\n%s", c.hide(g), out)
			}
		})
	}

	// An answer that runs nothing, and says why.
	g0 := newGroupWatch(t)
	for _, c := range []struct {
		name, gql, says string
		ends            bool
	}{
		{"another repository", gqlAnswer(99, "main", 120, queueEntry{"AWAITING_CHECKS", g0.main, 7, g0.head}), "of a repository of another id", true},
		{"an id of a string", gqlAnswer("1234", "main", 120, queueEntry{"AWAITING_CHECKS", g0.main, 7, g0.head}), "of a repository of another id", true},
		{"errors", `{"errors":[{"message":"boom"}],"data":null}`, "answered an error", false},
		{"no data", `{"data":null}`, "answered an error, or a shape", false},
		{"not JSON", `<html>`, "isn't as its reference has it", false},
		{"no default branch", strings.Replace(gqlAnswer(1234, "main", 7200), `"defaultBranchRef":{"name":"main"}`, `"defaultBranchRef":null`, 1), "gave no default branch", false},
		{"entries that aren't a list", `{"data":{"repository":{"databaseId":1234,"defaultBranchRef":{"name":"main"},"mergeQueue":{"entries":{"nodes":{"x":1}}}}}}`, "answered an error, or a shape", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			parallel(t)
			g := newGroupWatch(t)
			// A pull request, which the repository's round would run.
			g.host.set(func() {
				g.host.pulls = []watchPull{{number: 7, head: g.head, base: "main", headRepo: watchRepoID, baseID: watchRepoID}}
			})
			g.setQueue(c.gql, refsAnswer([2]string{g.ref, g.head}))
			_, wait := g.start("github.sh")
			out, err := wait()
			if err == nil {
				t.Errorf("a failed ask ended well:\n%s", out)
			}
			if c.ends && len(g.lastStatuses()) != 0 {
				t.Errorf("the round went on: %v\n%s", g.lastStatuses(), out)
			}
			if !c.ends && len(g.lastStatuses()) != 2 {
				t.Errorf("the pull request wasn't run: %v\n%s", g.lastStatuses(), out)
			}
			if !strings.Contains(out, c.says) {
				t.Errorf("the log lacks %q:\n%s", c.says, out)
			}
			if strings.Contains(out, "boom") {
				t.Errorf("the answer's text in the log:\n%s", out)
			}
		})
	}

	// A refused ask keeps the pull requests' round.
	t.Run("a queue that can't be asked", func(t *testing.T) {
		parallel(t)
		g := newGroupWatch(t)
		g.host.set(func() {
			g.host.gqlCode = 502
			g.host.pulls = []watchPull{{number: 7, head: g.head, base: "main", headRepo: watchRepoID, baseID: watchRepoID}}
		})
		_, wait := g.start("github.sh")
		out, err := wait()
		if err == nil || !strings.Contains(out, "didn't answer for the merge queue of main (502)") {
			t.Errorf("%v\n%s", err, out)
		}
		if got := g.lastStatuses(); len(got) != 2 || got[0].sha != g.head {
			t.Errorf("the pull request wasn't run: %v\n%s", got, out)
		}
	})
}

// A group made again (another commit for N) is cancelled, and backtested
// anew; an entry no longer waiting for checks, and a ref gone for two lists
// in a row, end the run: serve's backtest is cancelled (DELETE) and the
// status says the job ended, as a pull request's does.
func TestWatchMergeGroupSupersedes(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		name  string
		moves bool
		says  string
		after func(g *groupWatch, head2, ref2 string)
	}{
		{"made again", true, "cancelled, as its head or its base moved", func(g *groupWatch, head2, ref2 string) {
			g.setQueue(gqlAnswer(1234, "main", 7200, queueEntry{"AWAITING_CHECKS", g.main, 7, head2}), refsAnswer([2]string{ref2, head2}))
		}},
		{"made again, the old ref left", true, "cancelled, as its head or its base moved", func(g *groupWatch, head2, ref2 string) {
			g.setQueue(gqlAnswer(1234, "main", 7200, queueEntry{"AWAITING_CHECKS", g.main, 7, head2}), refsAnswer([2]string{ref2, head2}, [2]string{g.ref, g.head}))
		}},
		{"no longer waiting for checks", false, "cancelled, as it is no longer open", func(g *groupWatch, head2, ref2 string) {
			g.setQueue(gqlAnswer(1234, "main", 7200, queueEntry{"MERGEABLE", g.main, 7, g.head}), refsAnswer([2]string{g.ref, g.head}))
		}},
		{"its ref gone", false, "cancelled, as it is no longer open", func(g *groupWatch, head2, ref2 string) {
			g.setQueue(gqlAnswer(1234, "main", 7200, queueEntry{"AWAITING_CHECKS", g.main, 7, g.head}), refsAnswer())
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			parallel(t)
			g := newGroupWatch(t)
			w := g.watchSetup
			g.repo.git("checkout", "--quiet", "pr")
			g.repo.write(map[string]string{"alerts/shop.yaml": shopRules("3h")})
			g.repo.git("commit", "--quiet", "-am", "more")
			head2 := g.repo.git("rev-parse", "HEAD")
			ref2 := queueRef("main", "7", head2)
			w.git.publish(g.repo, "o/r.git", "pr:"+ref2)
			var mu sync.Mutex
			deleted, moved := false, false
			started := make(chan *os.Process, 1)
			stop := func() {
				select {
				case p := <-started:
					p.Signal(syscall.SIGTERM)
					started <- p
				default:
				}
			}
			inner := w.srv
			outer := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				if r.Method == http.MethodDelete {
					deleted = true
					if !c.moves {
						stop()
					}
				}
				if r.Method == http.MethodGet && !deleted {
					if !moved {
						moved = true
						c.after(g, head2, ref2)
					}
					rw.WriteHeader(202)
					fmt.Fprint(rw, `{"state":"waiting","position":1}`)
					return
				}
				inner.ServeHTTP(rw, r)
			}))
			t.Cleanup(outer.Close)
			inner.answers(nil, []serveAnswer{serveDone(serveMarkdown(changedSummary))})
			if c.moves {
				w.host.set(func() {
					w.host.onStatus = func(s watchStatus) {
						if s.state == "success" && s.sha == head2 {
							stop()
						}
					}
				})
			}
			cmd, wait := w.start("github.sh", "ONCE=false", "POLL=0", "WATCH_POLL_MIN=0", "SERVE_POLL=1", "LAPILLI_SERVE="+outer.URL)
			started <- cmd.Process
			out, err := wait()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			_, _, deletes := inner.counts()
			var old, last []string
			for _, s := range w.lastStatuses() {
				if s.sha == g.head {
					old = append(old, s.state+" "+s.text)
				} else {
					last = append(last, s.state)
				}
			}
			if deletes != 1 || len(old) != 2 || !strings.HasPrefix(old[1], "failure the job ended before") {
				t.Errorf("deletes %d, the old head's %v\n%s", deletes, old, out)
			}
			if c.moves != slices.Equal(last, []string{"pending", "success"}) || (!c.moves && len(last) != 0) {
				t.Errorf("the new head's %v\n%s", last, out)
			}
			if !strings.Contains(out, c.says) {
				t.Errorf("the log lacks %q:\n%s", c.says, out)
			}
		})
	}
}

// The token an App gives gains merge_queues: read with QUEUES, and only
// then; a QUEUES that isn't 1 to 10 branch names, or one past BRANCHES, is
// refused at the start.
func TestWatchMergeGroupToken(t *testing.T) {
	parallel(t)
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("no openssl")
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		queues bool
		want   map[string]any
	}{
		{"with QUEUES", true, map[string]any{"contents": "read", "pull_requests": "write", "statuses": "write", "merge_queues": "read"}},
		{"without", false, map[string]any{"contents": "read", "pull_requests": "write", "statuses": "write"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			parallel(t)
			g := newGroupWatch(t)
			w := g.watchSetup
			if !c.queues {
				w.config(`{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts"}]}`)
			}
			w.host.set(func() { w.host.key = &key.PublicKey; w.host.expires = time.Hour })
			keyFile := filepath.Join(t.TempDir(), "app.pem")
			os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0o600)
			env := slices.DeleteFunc(w.env, func(kv string) bool { return strings.HasPrefix(kv, "GITHUB_TOKEN_FILE=") })
			w.env = append(env, "GITHUB_APP_CLIENT_ID=Iv1.client", "GITHUB_APP_INSTALLATION_ID=99", "GITHUB_APP_KEY_FILE="+keyFile)
			out := w.run()
			w.host.mu.Lock()
			mints := w.host.mints
			gqls := len(w.host.gqls)
			w.host.mu.Unlock()
			if len(mints) != 1 {
				t.Fatalf("%d tokens minted\n%s", len(mints), out)
			}
			if perms, _ := mints[0]["permissions"].(map[string]any); fmt.Sprint(perms) != fmt.Sprint(c.want) {
				t.Errorf("asked %v, want %v", mints[0], c.want)
			}
			if c.queues != (gqls == 1) {
				t.Errorf("GraphQL asked %d times", gqls)
			}
		})
	}

	g := newGroupWatch(t)
	w := g.watchSetup
	var many []string
	for i := range 11 {
		many = append(many, "b"+strconv.Itoa(i))
	}
	for _, c := range []struct{ queues, branches string }{
		{"develop", "main"}, {"a..b", ""}, {"-x", ""}, {"x;y", ""}, {"x$(id)", ""}, {"/x", ""}, {"a//b", ""}, {"x/", ""}, {" ", ""},
		{strings.Join(many, " "), ""}, {strings.Repeat("a", 201), ""},
	} {
		w.config(`{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts","QUEUES":` + strconv.Quote(c.queues) + `}]}`)
		settings := []string{}
		if c.branches != "" {
			settings = append(settings, "BRANCHES="+c.branches)
		}
		_, wait := w.start("github.sh", settings...)
		if out, err := wait(); err == nil || !strings.Contains(out, "QUEUES: want 1 to 10 branch names") {
			t.Errorf("QUEUES %q was taken (%v):\n%s", c.queues, err, out)
		}
	}
	// QUEUES a number: not a name.
	w.config(`{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts","QUEUES":5}]}`)
	_, wait := w.start("github.sh")
	if out, err := wait(); err == nil || !strings.Contains(out, "QUEUES") {
		t.Errorf("QUEUES 5 was taken (%v):\n%s", err, out)
	}
	// Two branches, one among BRANCHES alone: refused; both: taken.
	w.config(`{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts","QUEUES":"main release/1"}]}`)
	_, wait = w.start("github.sh", "BRANCHES=main")
	if out, err := wait(); err == nil || !strings.Contains(out, "QUEUES: want") {
		t.Errorf("QUEUES past BRANCHES: %v\n%s", err, out)
	}
	if out := w.run("BRANCHES=main release/1"); strings.Contains(out, "QUEUES: want") {
		t.Errorf("QUEUES among BRANCHES: %s", out)
	}
}

// A server of one's own asks GraphQL at /api/graphql, and its REST below
// /api/v3.
func TestWatchMergeGroupEnterprise(t *testing.T) {
	parallel(t)
	g := newGroupWatch(t)
	w := g.watchSetup
	var mu sync.Mutex
	var paths []string
	hs := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.Method+" "+r.URL.Path)
		mu.Unlock()
		switch {
		case r.URL.Path == "/api/graphql":
		case strings.HasPrefix(r.URL.Path, "/api/v3/"):
			r.URL.Path = strings.TrimPrefix(r.URL.Path, "/api/v3")
		default:
			t.Errorf("asked %s %s", r.Method, r.URL)
		}
		w.host.ServeHTTP(rw, r)
	}))
	t.Cleanup(hs.Close)
	out := w.run("GITHUB_API="+hs.URL+"/api/v3", "GITHUB_URL="+w.git.url)
	mu.Lock()
	defer mu.Unlock()
	if !slices.Contains(paths, "POST /api/graphql") || !slices.Contains(paths, "GET /api/v3/repos/o/r/"+refsPath("main")) {
		t.Errorf("asked %v\n%s", paths, out)
	}
	if got := w.lastStatuses(); len(got) != 2 || got[1].state != "success" {
		t.Errorf("%v\n%s", got, out)
	}
}

// An answer past 1 MiB is not read; a list past 1,000 refs is read to its
// first 1,000.
func TestWatchMergeGroupBounds(t *testing.T) {
	parallel(t)
	g := newGroupWatch(t)
	w := g.watchSetup
	g.setQueue(gqlAnswer(1234, "main", 7200, queueEntry{"AWAITING_CHECKS", g.main, 7, g.head})+strings.Repeat(" ", 1<<20), refsAnswer([2]string{g.ref, g.head}))
	_, wait := w.start("github.sh")
	out, err := wait()
	if err == nil || !strings.Contains(out, "is past 1 MiB: not read") || len(w.lastStatuses()) != 0 {
		t.Errorf("a GraphQL answer past 1 MiB: %v %v\n%s", err, w.lastStatuses(), out)
	}
	pad := func(n int) [][2]string {
		list := [][2]string{{g.ref, g.head}}
		for i := range n {
			list = append(list, [2]string{queueRef("main", strconv.Itoa(1000+i), strings.Repeat("e", 40)), strings.Repeat("e", 40)})
		}
		return list
	}
	g.setQueue(gqlAnswer(1234, "main", 7200, queueEntry{"AWAITING_CHECKS", g.main, 7, g.head}), refsAnswer(pad(1100)...))
	out = w.run()
	if got := w.lastStatuses(); len(got) != 2 || !strings.Contains(out, "more than 1000 refs under the merge queue of main") {
		t.Errorf("1,100 refs: %v\n%s", got, out)
	}
	g = newGroupWatch(t)
	w = g.watchSetup
	g.setQueue(gqlAnswer(1234, "main", 7200, queueEntry{"AWAITING_CHECKS", g.main, 7, g.head}), refsAnswer(pad(12000)...))
	_, wait = w.start("github.sh")
	out, err = wait()
	if err == nil || !strings.Contains(out, "refs of the merge queue of main are past 1 MiB: not read") || len(w.lastStatuses()) != 0 {
		t.Errorf("refs past 1 MiB: %v %v\n%s", err, w.lastStatuses(), out)
	}
}

// A checkResponseTimeout (in seconds, as GitHub answers it) shorter than
// POLL and SERVE_WAIT together is said when it changes, not every round.
func TestWatchMergeGroupTimeout(t *testing.T) {
	parallel(t)
	g := newGroupWatch(t)
	w := g.watchSetup
	line := "the merge queue of main waits"
	for _, c := range []struct {
		seconds, says int
		minutes       string
	}{{600, 1, "10 minutes"}, {600, 0, ""}, {1170, 1, "20 minutes"}, {7200, 0, ""}} {
		g.setQueue(gqlAnswer(1234, "main", c.seconds, queueEntry{"AWAITING_CHECKS", g.main, 7, g.head}), refsAnswer([2]string{g.ref, g.head}))
		out := w.run()
		if strings.Count(out, line) != c.says || (c.says == 1 && !strings.Contains(out, line+" "+c.minutes)) {
			t.Errorf("%d seconds: %d lines, want %d\n%s", c.seconds, strings.Count(out, line), c.says, out)
		}
	}
}

// A merge_group delivery's wake lists the repository whose queue it is, and
// that repository's queue alone.
func TestWatchMergeGroupWake(t *testing.T) {
	parallel(t)
	k := newWakeWatch(t, `{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts","QUEUES":"main"},{"repository":"o/s","id":5678,"PATHS":"alerts"}]}`,
		wakeStep{body: "1234\n", at: 11})
	k.host.set(func() {
		k.host.gqlBody = gqlAnswer(1234, "main", 7200)
		k.host.refsBody = map[string]string{refsPath("main"): "[]"}
	})
	out := k.run()
	k.host.mu.Lock()
	gqls := len(k.host.gqls)
	k.host.mu.Unlock()
	if r, s := k.lists(); r != 2 || s != 1 || gqls != 2 {
		t.Errorf("lists of o/r %d (want 2), of o/s %d (want 1), GraphQL %d (want 2)\n%s", r, s, gqls, out)
	}
}
