# The pull request watch

Backtests the open pull requests of the repositories it is given, with no CI
job: it runs beside `lapilli serve`, lists them, and for each head it hasn't
backtested runs the host's script of [../backtest](../backtest), unchanged,
through serve's backtest port. That script writes the comment and the commit
status, as in a CI job.
[docs/pr-backtests.md](../../docs/pr-backtests.md#without-a-ci-job) says when
to use it and how to set it up with the chart;
[docs/design/hooks.md](../../docs/design/hooks.md) says why it is built this
way.

It compares a pull request's head with its merge-base on the branch it goes
into, never the host's merge commit. For a merge's backtest, use the CI
recipe.

## Running it

It needs `sh`, `git`, `curl`, `jq`, and for a GitHub App `openssl`, and
this directory beside `recipes/backtest` of the same release.

```sh
LAPILLI_SERVE=http://lapilli-backtest.monitoring.svc:8084 \
LAPILLI_SERVE_TOKEN_FILE=/run/secrets/serve-token \
WATCH_CONFIG=/etc/lapilli-watch/repositories.json \
GITHUB_APP_CLIENT_ID=Iv23liEXAMPLE GITHUB_APP_INSTALLATION_ID=12345678 \
GITHUB_APP_KEY_FILE=/run/secrets/app.pem GITHUB_LOGIN='lapilli-watch[bot]' \
sh recipes/watch/github.sh
```

It runs until stopped. Stopped (`TERM`), it cancels the backtests under way,
whose statuses then say the job ended before the backtest did. `ONCE=true`
is one round, for a CronJob: give it a `WORK_DIR` that lasts, or every round
asks the host for every open head's statuses again.

## The repositories

`WATCH_CONFIG` is a JSON file of 64 KiB and 100 repositories at most:

```json
{"repositories": [
  {"repository": "example/monitoring", "id": 123456789, "PATHS": "alerts", "FAIL_MISSED": true},
  {"repository": "example/monitoring", "id": 123456789, "PATHS": "loki", "LOKI_PATHS": "loki", "KEY": "logs"}
]}
```

- `repository` and `id` are required. The id is the repository's numeric id
  (`GET /repos/OWNER/REPO`, `id`): a repository deleted and made again under
  its name is another, and isn't watched until the file says so.
- `PATHS` is required. `LOKI_PATHS`, `EXPECT`, `KEY`, `FAIL_ON_ERROR`,
  `FAIL_ON_RECORDING`, `FAIL_ON_EXPECTATIONS`, `FAIL_NO_EXPECTATION`,
  `FAIL_MISSED`, `FAIL_ROOM`, `BY_WEEK`, `INTERVALS`, `ROOM`, `SWEEP`,
  `ALERTMANAGER_CONFIG`, `MAX_TREE_FILES` and `MAX_TREE_BYTES` are the
  backtest script's ([its README](../backtest/README.md)); `SINCE`, `TZ` and
  `RULES_SELECT` are its `--since`, `--tz` and `--rules-select`. Gates are
  `true` or `false`. `EXPECT_REQUIRED`, the name `FAIL_NO_EXPECTATION` had
  before 0.77.0, is taken as it until the next major release: the watch
  says once, as it starts, how many repositories give it, and both keys
  with different values are refused.
- A key that isn't known is refused, so that a gate misspelt isn't dropped.
  `RENDER`, `RENDER_PREPARE` and `PROMTOOL` are refused: the watch runs
  nothing a commit holds.

The file is read as the watch starts. Restart it after a change.

## Settings

| Variable | | Default |
|---|---|---|
| `LAPILLI_SERVE` | serve's backtest port | required |
| `LAPILLI_SERVE_TOKEN_FILE` | the watch's own plain token | required |
| `WATCH_CONFIG` | the repositories | required |
| `WORK_DIR` | clones, and what was started | a temporary directory |
| `POLL` | between lists, 30s to 1h | `60s`; `300s` on Bitbucket |
| `PARALLEL` | runs at once, 1 to 3 | `2` |
| `MAX_PAGES` | pages of a repository's list read a round at most ([below](#the-list)) | 20 |
| `MAX_BYTES` | what is read of a repository's list in a round, and of one head's statuses, in all; past it the list isn't complete, and a head's statuses judge nothing that round ([below](#the-list)) | 256 MiB |
| `MAX_PULLS` | the repository's own open pull requests taken, the newest updated, 1 to 1000 | `300` |
| `STALE` | a `pending` older than this is run again, and the time between retries; longer than `SERVE_WAIT` | `45m` |
| `RETRIES` | runs again of a head that judged nothing, 0 to 5 | `2` |
| `MAX_FETCH_MEMORY` | a fetch's virtual memory, where `ulimit -v` can bound it ([below](#a-large-push)) | 1 GiB |
| `MAX_CLONE_BYTES` | what each repository's clone may take; a head that doesn't fit is left until a new push ([below](#a-large-push)) | 1 GiB |
| `BRANCHES` | only pull requests into these, space-separated | every branch |
| `DRAFTS` | `false` leaves drafts out | `true` |
| `ONLY_RULES` | `true` leaves out, with no status, a head that changes nothing under `PATHS`, `LOKI_PATHS`, `EXPECT` or `ALERTMANAGER_CONFIG` (a merge queue's group is run all the same) | `false` |
| `ONCE` | one round, then exit; 1 when a list failed | `false` |
| `STATUS_URL` | the statuses' link | none |
| `HOOKS_URL` | the doorbell's wakes ([below](#the-doorbell)): `http://` or `https://`, a host and a port, no path, query or credentials | none: nothing is asked |
| `SERVE_WAIT`, `SERVE_POLL` | as the backtest script's | `30m`, `10` |

A required status and `ONLY_RULES=true` don't go together: a pull request
left out never gets the status.

## The doorbell

With `HOOKS_URL` set to where `lapilli hooks` answers (the chart gives
`http://FULLNAME-backtest-wakes.NAMESPACE.svc:8086`), the watch asks
`HOOKS_URL/wakes` every 2 seconds while it waits between rounds, and lists
and reconciles the repositories the answer names at once, as a round does for
each, and then starts what that found. Nothing is sent: no token goes to the
doorbell, which is why plain `http` inside the cluster is allowed. The rounds
go on every `POLL`: with the doorbell, set it long (the chart gives 15
minutes), as a safety net for a delivery that was lost.

What the doorbell answers is untrusted. It is asked with `curl` as the
watch asks the host (no `.curlrc`, no redirect followed), 5 seconds at most,
the answer 64 KiB at most, and only a `200` is taken; a failing ask is logged when the state changes, not
every 2 seconds. Each line is compared byte for byte with the ids the watch
keeps for its repositories (the `id` of each entry) and with nothing else:
an id it doesn't watch, a line past 64 bytes, a last line with no line feed
(it may be an id cut short) and any other line are dropped, counted in a log
line (`the doorbell's answers held N line(s) ...`), and never evaluated,
put in a command or a URL, or logged. An entry named is listed once in 10
seconds at most, counting its last list by a round or a wake; a wake
within them is kept and taken when they have passed, never dropped, and
none is taken while the host's rate limit has the watch paused. A
repository named twice in the file with two `KEY`s wakes both.

For tests alone: `WATCH_WAKE_EVERY` (the seconds between asks, 0 to 2,
default 2; 0 asks in every pass of the loop, with no wait) and
`WATCH_WAKE_ASKS` (stop after so many asks, once `ONCE` or `ROUNDS` has
ended the rounds, as `ROUNDS` stops after so many rounds). The chart's
`env` refuses both, and `HOOKS_URL`, as it refuses each `WATCH_` name.

## GitHub

`repository` is `OWNER/REPO`. Give a GitHub App, or a token:

- `GITHUB_APP_CLIENT_ID`, `GITHUB_APP_INSTALLATION_ID` and
  `GITHUB_APP_KEY_FILE` (its private key, PEM). The watch signs a JWT with
  `openssl` and asks for an installation token of the configured
  repositories alone, with Contents (read), Pull requests (write) and Commit
  statuses (write), kept in a file and made again before it expires. The key
  mints tokens with whatever permissions the App has on every repository it
  is installed on: keep both narrow.
- or `GITHUB_TOKEN_FILE`, a token with those permissions.

Add Merge queues (read) to the App only for a watch with `QUEUES`: the token
is asked for it then, and not otherwise.

### GitHub's merge queue

A repository entry with `QUEUES`, branch names separated by spaces (1 to 10,
each a name as `BRANCHES` takes one, and among `BRANCHES` when that is set;
none by default), has each branch's merge queue asked every round: one
GraphQL request (`POST GITHUB_API/graphql`; a server of one's own's
`https://HOST/api/graphql`) for its entries and one REST request for the refs
under `gh-readonly-queue/BRANCH/`, each answer 1 MiB at most. For each group
whose `AWAITING_CHECKS` entry has a ref of its pull request at the entry's
`headCommit` (a ref left from an earlier group, at another commit, is passed
over; of two at that commit, GitHub's, named for the entry's base, is taken,
and with neither so named, neither runs), the watch fetches the group by that
ref and runs `github.sh` as a CI job on `merge_group` runs it: the head is the
entry's `headCommit`, the base the entry's `baseCommit`, and the status goes on the head,
named as a pull request's, with no comment. A wake by a `merge_group` delivery
lists the repository (and its queue) at once. A fork's pull request in a group
is backtested, and `ONLY_RULES` leaves no group out. Groups are started
before pull requests; a pull request whose head is a listed group's head is
left out (logged by number); a refs answer with a page after the first
(`Link` with `rel="next"`) is a failed ask. `QUEUES` is refused together
with `FAIL_ON_ERROR: false`. In the log a group is
`qN`, N its pull request's number: `[ID#q7]`. The queue's "Status check
timeout" should be longer than `POLL` and `SERVE_WAIT` together: the watch says
when it isn't. See
[pr-backtests.md](../../docs/pr-backtests.md#a-merge-queue).

`GITHUB_LOGIN` is the account the token is (an App's `SLUG[bot]`): the watch
finds its comment and reads its statuses by it, and a status another account
set counts for nothing. `GITHUB_API` (`https://HOST/api/v3`) and
`GITHUB_URL` are for GitHub Enterprise Server.

## Gitea and Forgejo

`GITEA_API` (`https://HOST/api/v1`), `GITEA_TOKEN_FILE` and `GITEA_LOGIN`,
the account's name. The token is a bot account's, with `write:issue`,
`write:repository` and `read:user`, the account able to write to each
repository, as a commit status needs; the watch pushes nothing. `repository`
is `OWNER/REPO`.

**Only a branch's tip is backtested.** Gitea and Forgejo let a user who
can't write to a repository open a pull request by pushing to
`refs/for/BRANCH` (AGit), and name the repository itself as its head's. Such
a pull request is left out as a fork's is (`flow`, or a head's ref under
`refs/`), and before any head is fetched the watch asks for the branch of its
name and goes on only when the branch is at that commit, which only someone
who may push can bring about. `GITEA_URL` is where git fetches from, when it isn't the
API's address. The status of a pull request into a branch other than the
default is `lapilli/backtest (into BRANCH)`, as in Actions.

## GitLab

`GITLAB_TOKEN_FILE`, a group or project access token with the scopes `api`
and `read_repository` and the Developer role (on GitLab.com a project access
token needs Premium or Ultimate). `repository` is the project's path,
`group/project`, and `id` its numeric id. `GITLAB_API` (default
`https://gitlab.com/api/v4`) and `GITLAB_URL` are for a GitLab of your own.
The watch runs the script as a merge request pipeline's job would, never a
merged results or a merge train's: for those, use the CI recipe.

## Bitbucket Cloud

`BITBUCKET_TOKEN_FILE`, a repository or workspace access token that may
read the repository and write pull requests, and `BITBUCKET_USER_UUID`, its
account as `{UUID}`: the backtest script finds its comment by it, and
without it posts a new one each run. The first run's log says it (`posted as
{...}`). `repository` is `WORKSPACE/REPO`, and `id` its UUID in braces
(`GET /2.0/repositories/WORKSPACE/REPO`, `uuid`). `POLL` is `300` by
default.

The list abbreviates each head to 12 digits, which two commits can share, so
the watch takes each head from its source branch. What it resolved it keeps
by the pull request, its short hash and when it was last updated
(`updated_on`), and asks for the branch again when one of these changes, a
commit of the same 12 digits pushed over updating the pull request, and every
`STALE` all the same, so that a head can't stay another's for longer. So a
round costs the list's requests and one for each pull request updated since
or resolved `STALE` ago,
and the first one a request a pull request. Bitbucket allows about 1,000
requests an hour; what a round resolved before the limit stopped it is kept.

**The watch never reads a status of Bitbucket's.** A Bitbucket commit status
names no one who set it, so the watch can't tell its own from another's. What
became of a head is what the watch's own run of it said, kept in `WORK_DIR`:

- When that record is lost, every open head is backtested once more, and
  the same comment edited, within the bounds serve sets the watch's entry.
  A `WORK_DIR` that isn't given is lost at each restart. The chart keeps the
  record on the pod's `emptyDir`: a container restarted in the pod keeps it,
  a new pod (an upgrade, an eviction) doesn't.
- `ONCE=true` needs a `WORK_DIR` that lasts from one run to the next, or
  each run backtests every open head.
- As with the CI recipe, anyone with write access can set a status of the
  key `lapilli-backtest` on a head. The watch's run of that head sets its
  own status over it.

## Azure DevOps

`AZURE_DEVOPS_ORG_URL` (`https://dev.azure.com/ORGANIZATION`) and
`AZURE_DEVOPS_TOKEN_FILE`, a personal access token with Code (read), Code
(status) and Contribute to pull requests. Each repository is named by
`project`, `repository` and `id`, its GUID:

```json
{"repositories": [{"project": "Monitoring", "repository": "rules",
  "id": "0a0a0a0a-0000-4000-8000-000000000000", "PATHS": "alerts"}]}
```

The head is the pull request's `lastMergeSourceCommit`, fetched from its
source branch. Only a status of the pull request's current iteration says a
head is done, so a head pushed back gets a status of its own. Azure DevOps
keeps a status on the pull request, named the
same whatever branch it goes into: a pull request whose target is changed is
backtested again while the watch runs, but one changed while it was down is
taken as done.

## The key the watch holds

The watch holds a host credential and reads pull requests it can't trust.
Install the App on the repositories watched alone, and give a token no more
than it needs. A stolen GitHub App key mints installation tokens on every
repository the App is installed on, with the App's permissions, until the
key is revoked; a stolen token does what it was made to do. In the chart,
`serve.backtest.watch.egress` is off by default, as serve's own egress
policy is: set `enabled`, and name the code host's addresses in `to`, so
that the pod connects to DNS, serve's backtest port and the host alone.

## A backtest that fails

**`FAIL_ON_ERROR` is `true` for the watch** unless a repository says
`false`, unlike the CI recipe: a backtest serve refused or couldn't end, or
a rule that differs that couldn't be replayed, fails the status, and is run
again `RETRIES` times. So where you require the status, a change nothing
judged doesn't pass it. One entry of serve's port is shared by the watch's
repositories (30 backtests an hour): someone who can push to one of them can
use it up, and the others' backtests fail until the hour passes. With
`FAIL_ON_ERROR: false` they would be a success instead. A repository with
`QUEUES` (GitHub's merge queue) can't say `false`: the queue merges on the
first success a group's head gets, so a group whose backtest failed would
be merged unjudged; the watch refuses such a file when it reads it, and
gives a group's run `FAIL_ON_ERROR=true` whatever the file says.

## A head pushed back

The comment is one, written over by each run, so the watch keeps the head it
last ran for each open pull request and runs another again, one backtested
before included: a head pushed back to an earlier one gets its report anew.
What is recorded of a pull request goes when two complete lists have left it
out, as one updated while a list is read can be missed once.
The record is in `WORK_DIR`; where it is lost, the comment's last line names
the commit it is of.

## The list

Each round reads a repository's open pull requests, the newest updated
first (Azure DevOps' list takes no order and its reference states none; the
watch expects the newest made first, not checked against an account), and
backtests the oldest updated first. `MAX_PULLS` counts the repository's
own pull requests alone, so forks can't push them out. Titles and
descriptions come with the list: a page past 16 MiB is asked for again at
half the size, down to 5 a page (10 on Bitbucket), and one still past it is
skipped, which the log says. REST alone is used, not GraphQL.

Of an answer the watch keeps the fields it reads and no more, so that what a
fork's author writes fills no disk. A round reads `MAX_PAGES` pages of a
repository's list at most (20: 2000 pull requests at 100 a page, fewer when
pages are asked for in halves), forks' among them, and `MAX_BYTES` of them
together (256 MiB: a page may be 16 MiB); past either the list isn't
complete, which the log says, and the repository's own pull requests not
read, the least lately updated, are not backtested until one is updated.

One limit is left. Where a few pull requests newer than one of the
repository's own make its page past 16 MiB even at the smallest size, that
page is skipped, and the one of your own with it, until they are closed or
it is updated. `MAX_PAGES` doesn't change this, and neither does `BRANCHES`,
which filters what was listed, not what is asked: close the pull requests
whose descriptions are megabytes.

## A large push

Each fetch is bounded while it runs: what comes in is kept as one pack,
which `ulimit -f` holds to what is left of `MAX_CLONE_BYTES`, so git is
stopped before the disk is filled. A git that the system kills meanwhile,
out of memory, is taken the same way. A head that doesn't fit, after the clone
was pruned and fetched afresh, is left, that head alone, and the
repository's other pull requests go on. That is kept in `WORK_DIR` with the
head: a restart of the watch's process or container finds it (the chart's
`emptyDir`), a new pod doesn't and fetches the head once more, within the
same bound. A new push, or a greater `MAX_CLONE_BYTES`, takes it again.

`ulimit -f` bounds each file alone, and the pack's index (`.idx`, `.rev`) is
a file of its own, so a fetch's peak is about twice the room left.

A head of very many tiny objects costs memory, not disk: git's index of a
pack takes some hundred bytes an object. Each process of a fetch is held to
`MAX_FETCH_MEMORY` of virtual memory with `ulimit -v`, which `dash`, BusyBox
`ash` and `bash` take on Linux (macOS takes none). The watch tries the bound
at its start, and says so when the shell takes none or takes one that bounds
nothing; a file's bound (`MAX_CLONE_BYTES`) holds either way. Set the
container's memory limit above it.

`MAX_FETCH_MEMORY` counts address space, what git maps as well as what it
holds, so its 1 GiB may refuse a large fetch that is legitimate. It fails
closed: the head is left, not backtested, the log saying the fetch is past
`MAX_CLONE_BYTES` or `MAX_FETCH_MEMORY`, and a required status is not passed.
Raise it (in the chart, `serve.backtest.watch.env`), with the container's
memory limit, and the head is fetched again.

Where the watch is killed while it fetches, the container running out of
memory among the causes, the head it was fetching is left when the watch
starts again, as one that doesn't fit, so that it can't stop the watch twice.
The locks git left in the
clone are removed with it, so that later fetches can write its refs. A stop
it is asked for (`TERM`) ends the fetch and leaves no such mark. The
clone's repacking (`git gc`) is held to the same bounds, on one thread; a
watch killed while it repacked removes the clone when it starts, and fetches
it again, and no head is left for it. A head that doesn't fit while a run of
its repository reads the clone is fetched again once none is busy.

The bound is each repository's: give the volume (`tmpSizeLimit`) room for
`MAX_CLONE_BYTES` times the repositories, and as much again for one being
repacked.

## What it does with a pull request

- Reads of it the number, the head commit, the branch it goes into, the
  repository's default branch, whether it is a draft, and the ids of the
  source and target repositories, each checked to its form. No title, body,
  label or head branch name.
- Leaves a **fork's** alone, before anything is fetched: no comment, no
  status.
- Fetches the head and the target branch as git's objects, with no working
  tree, hook or submodule, over https only, following no redirect.
- Runs the backtest script with `env -i` and only what it reads. The App's
  key isn't among it.
- Cancels a run whose pull request moved to another head or branch, or that
  is gone from two lists, and backtests the new head.

A head is done when the status of the watch's account says a verdict. It is
run again, `RETRIES` times at most, `STALE` apart, when the status says the
run judged nothing (the job ended before the backtest did, the backtest
failed, a gate couldn't be judged, the comment couldn't be posted), when a
`pending` is older than `STALE`, and when a run left no status at all.

The log has a line a run, by the repository's id and the pull request's
number, and each line of the run's own output prefixed with them.

## Not checked

Each host's answers are the documented ones, served by a stand-in in the
tests; Gitea's is also run against a real Gitea in CI. GitHub's was run on
2026-12-16 with a person's token against a repository made for it, its pull
requests and its merge queue (docs/limits.md). None has been run against a
real account of GitLab, Bitbucket or Azure DevOps, or with a GitHub App. To be confirmed
there: whether a GitHub App's status names its bot as `creator`, and whether
a ruleset's "expected app" counts a commit status; how GitLab lists a status
it set again in place; that Azure DevOps lets a personal access token of
those scopes fetch, and names `forkSource` on a fork's pull request; that a
Bitbucket access token fetches as `x-token-auth`, and the list names a
draft as `draft`.
