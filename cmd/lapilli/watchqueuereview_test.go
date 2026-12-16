package main

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// What a second attacker's review of step 4 found (docs/design/hooks.md,
// "And a second review, of step 4 and the fixes"): each decides by what the
// watch ran, said and left out, never by how long anything took.

// A repository with QUEUES and FAIL_ON_ERROR false is refused when the file is
// read: a group's head is given success by a backtest that failed without
// failing the job, and the queue merges on the first success.
func TestWatchQueuesWithFailOnErrorFalseIsRefused(t *testing.T) {
	parallel(t)
	g := newGroupWatch(t)
	w := g.watchSetup
	w.config(`{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts","SINCE":"14d","QUEUES":"main","FAIL_ON_ERROR":false}]}`)
	w.srv.answers([]serveAnswer{{500, nil, `{"error":"boom"}`}}, nil)
	_, wait := w.start("github.sh")
	out, err := wait()
	if err == nil || !strings.Contains(out, "QUEUES together with FAIL_ON_ERROR false") || len(w.lastStatuses()) != 0 {
		t.Errorf("QUEUES with FAIL_ON_ERROR false: %v, statuses %v\n%s", err, w.lastStatuses(), out)
	}
	// Either alone is taken, and a group whose backtest failed fails.
	for _, c := range []string{`"FAIL_ON_ERROR":true,`, ``} {
		g = newGroupWatch(t)
		w = g.watchSetup
		w.config(`{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts","SINCE":"14d","QUEUES":"main",` + c + `"KEY":"default"}]}`)
		w.srv.answers([]serveAnswer{{500, nil, `{"error":"boom"}`}}, nil)
		out = w.run()
		got := w.lastStatuses()
		if len(got) == 0 || got[len(got)-1].sha != g.head || got[len(got)-1].state != "failure" {
			t.Errorf("a group whose backtest failed (%s): %v\n%s", c, got, out)
		}
	}
	// And a repository without QUEUES keeps FAIL_ON_ERROR false.
	w.config(`{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts","FAIL_ON_ERROR":false}]}`)
	if _, wait := w.start("github.sh"); true {
		if out, err := wait(); err != nil {
			t.Errorf("FAIL_ON_ERROR false without QUEUES: %v\n%s", err, out)
		}
	}
}

// The group's run is given FAIL_ON_ERROR=true whatever the entry's file says
// (drive_queue puts it last).
func TestWatchMergeGroupRunIsGivenFailOnErrorTrue(t *testing.T) {
	parallel(t)
	g := newGroupWatch(t)
	envLog, _ := recording(t, g.watchSetup)
	g.run()
	b, err := os.ReadFile(envLog)
	given := string(b)
	if err != nil || !strings.Contains(given, "FAIL_ON_ERROR=true\n") || strings.Contains(given, "FAIL_ON_ERROR=false") {
		t.Errorf("the group's run was given:\n%s", given)
	}
}

// Groups are listed before pull requests, so that the first runnable line
// fill reads is a group's: pull requests PARALLEL or more a round would
// otherwise keep every group from starting before the queue's timeout.
func TestWatchMergeGroupsStartBeforePullRequests(t *testing.T) {
	parallel(t)
	g := newGroupWatch(t)
	w := g.watchSetup
	var pulls []watchPull
	refs := []string{"main"}
	for n := 8; n <= 10; n++ {
		pulls = append(pulls, watchPull{number: n, head: g.main, base: "main", headRepo: watchRepoID, baseID: watchRepoID})
		refs = append(refs, "main:refs/pull/"+strconv.Itoa(n)+"/head")
	}
	w.git.publish(w.repo, "o/r.git", refs...)
	w.host.set(func() { w.host.pulls = pulls })
	out := w.run("PARALLEL=1")
	var starts []string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, ": backtesting") {
			starts = append(starts, l)
		}
	}
	if len(starts) == 0 || !strings.Contains(starts[0], "merge group q7") {
		t.Errorf("the first run started: %v\n%s", starts, out)
	}
}

// A pull request whose head is the head of a group listed is not backtested
// as one (its run would share the group's status name against a wider base
// and race the group's own): counted and logged by number only; the group,
// never the pull request, is the one run, so that a pusher can't stall the
// queue.
func TestWatchPullRequestAtAGroupsHeadIsLeftOut(t *testing.T) {
	parallel(t)
	g := newGroupWatch(t)
	w := g.watchSetup
	w.git.publish(w.repo, "o/r.git", g.head+":refs/pull/9/head")
	w.host.set(func() {
		w.host.pulls = []watchPull{{number: 9, head: g.head, base: "main", headRepo: watchRepoID, baseID: watchRepoID}}
	})
	out := w.run()
	got := w.lastStatuses()
	if len(got) != 2 || got[0].sha != g.head || got[1].state != "success" || strings.Contains(out, "pull request 9 at") ||
		!strings.Contains(out, "pull requests 9 have a merge group's head") || !strings.Contains(out, "merge group q7 at "+g.head+": backtesting") {
		t.Errorf("a pull request at a group's head: %v\n%s", got, out)
	}
	// Said once, not every round.
	if out = w.run(); strings.Contains(out, "have a merge group's head") {
		t.Errorf("said again:\n%s", out)
	}
}

// A number GitHub writes as a float (7200.0, 7.2e3) is taken as the integer it
// is: the watch no longer exits on arithmetic on it. A number that isn't an
// integer is refused, as before.
func TestWatchMergeGroupFloatNumbers(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		name, from, to string
		runs           bool
	}{
		{"7200.0", `"checkResponseTimeout":7200`, `"checkResponseTimeout":7200.0`, true},
		{"7.2e3", `"checkResponseTimeout":7200`, `"checkResponseTimeout":7.2e3`, true},
		{"1.5", `"checkResponseTimeout":7200`, `"checkResponseTimeout":1.5`, true},
		{"pull request 7.0", `"number":7`, `"number":7.0`, true},
		{"pull request 7.5", `"number":7`, `"number":7.5`, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			parallel(t)
			g := newGroupWatch(t)
			w := g.watchSetup
			gql := strings.Replace(gqlAnswer(1234, "main", 7200, queueEntry{"AWAITING_CHECKS", g.main, 7, g.head}), c.from, c.to, 1)
			if !strings.Contains(gql, c.to) {
				t.Fatalf("not replaced: %s", gql)
			}
			g.setQueue(gql, refsAnswer([2]string{g.ref, g.head}))
			_, wait := w.start("github.sh")
			out, err := wait()
			if err != nil {
				t.Errorf("the watch exited: %v\n%s", err, out)
			}
			if strings.Contains(out, "syntax error") || strings.Contains(out, "arithmetic") {
				t.Errorf("arithmetic on a float:\n%s", out)
			}
			if got := w.lastStatuses(); (len(got) == 2) != c.runs {
				t.Errorf("statuses %v\n%s", got, out)
			}
		})
	}
}

// Refs answered with a page after the first (a Link header with rel="next")
// are a failed ask: the code reads the first answer only, and a ref past it
// is never silently missed.
func TestWatchMergeGroupRefsWithAnotherPageAreAFailedAsk(t *testing.T) {
	parallel(t)
	g := newGroupWatch(t)
	w := g.watchSetup
	w.host.set(func() {
		w.host.refsLink = `<https://api.github.example.com/repos/o/r/git/matching-refs/heads/gh-readonly-queue/main/?page=2>; rel="next", <https://api.github.example.com/repos/o/r/git/matching-refs/heads/gh-readonly-queue/main/?page=3>; rel="last"`
	})
	_, wait := w.start("github.sh")
	out, err := wait()
	if err == nil || len(w.lastStatuses()) != 0 || !strings.Contains(out, "refs of the merge queue of main have a page after the first: not read") {
		t.Errorf("refs with a next page: %v %v\n%s", err, w.lastStatuses(), out)
	}
	// A Link header of another rel is taken.
	w.host.set(func() { w.host.refsLink = `<https://api.github.example.com/x?page=1>; rel="prev"` })
	if out = w.run(); len(w.lastStatuses()) != 2 {
		t.Errorf("rel=prev: %v\n%s", w.lastStatuses(), out)
	}
}

// Groups go first across repositories: repository A (an entry of its own)
// has more pull requests needing a run than PARALLEL and is first in turn,
// repository B has a group; B's group is the first run started, counted by
// starts, not time.
func TestWatchMergeGroupsStartBeforeAnotherRepositorysPullRequests(t *testing.T) {
	parallel(t)
	g := newGroupWatch(t)
	w := g.watchSetup
	w.config(`{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts","SINCE":"14d","KEY":"a"},{"repository":"o/r","id":1234,"PATHS":"alerts","SINCE":"14d","KEY":"b","QUEUES":"main"}]}`)
	var pulls []watchPull
	refs := []string{"main"}
	for n := 8; n <= 10; n++ {
		pulls = append(pulls, watchPull{number: n, head: g.main, base: "main", headRepo: watchRepoID, baseID: watchRepoID})
		refs = append(refs, "main:refs/pull/"+strconv.Itoa(n)+"/head")
	}
	w.git.publish(w.repo, "o/r.git", refs...)
	w.host.set(func() { w.host.pulls = pulls })
	out := w.run("PARALLEL=1")
	var starts []string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, ": backtesting") {
			starts = append(starts, l)
		}
	}
	if len(starts) < 1 || !strings.Contains(starts[0], "merge group q7") {
		t.Errorf("the first run started: %v\n%s", starts, out)
	}
}

// A repository with QUEUES whose queue holds no group, its usual state, still
// has its pull requests backtested: an empty list of groups once made every
// pull request read as a group's head (awk's NR == FNR is true for every line
// of the second file when the first is empty), and none was run.
func TestWatchAnEmptyQueueLeavesThePullRequestsToRun(t *testing.T) {
	parallel(t)
	w := newWatchSetup(t)
	w.config(`{"repositories":[{"repository":"o/r","id":1234,"PATHS":"alerts","SINCE":"14d","QUEUES":"main"}]}`)
	w.host.set(func() {
		w.host.gqlBody = gqlAnswer(1234, "main", 7200)
		w.host.refsBody = map[string]string{refsPath("main"): "[]"}
	})
	out := w.run()
	got := w.lastStatuses()
	if len(got) == 0 || got[len(got)-1].state != "success" || !strings.Contains(out, "pull request 7 at") ||
		strings.Contains(out, "have a merge group's head") {
		t.Errorf("an empty queue: statuses %v\n%s", got, out)
	}
}
