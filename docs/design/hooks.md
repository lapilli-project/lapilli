# Backtests no CI job starts: a pull request watched, a webhook that wakes the watch, and a chat command weighed

Status: accepted (2026-12-14); steps 1 to 4 and the narrowed chat command
built (2026-12-15). Steps 3 (the doorbell) and 4 (GitHub's merge queue) and
the narrowed chat command were accepted on 2026-12-15, as written. On 2026-12-15 the maintainer reopened question 8
and asked for the chat command to be built next, and decided questions 11
to 20 as proposed. Under [GOVERNANCE.md](../../GOVERNANCE.md) this adds a
recipe that holds a code host's credentials beside `lapilli serve` and
acts on every pull request of the repositories it is given, and, in a
later step, a command with a port that takes input from outside (a code
host's webhook, and a chat tool's command), so it is designed first, as a
pull request, and reviewed as an attacker would
([CONTRIBUTING.md](../../CONTRIBUTING.md); "Security: as an attacker
reviews it" below, for each entry point). It builds on
[backtests.md](backtests.md) (serve's backtest port, which it uses as it
is), [recipes/backtest](../../recipes/backtest) (whose host scripts write
the comment and the status, and still do), and
[changes.md](changes.md) (a recipe beside serve holds the repository's
credentials, never serve). Its questions are at the end, each with a
proposed answer and what was decided.

What it says of GitHub, GitLab, Gitea, Forgejo, Bitbucket Cloud, Bitbucket
Data Center, Azure DevOps, Slack, Mattermost and Microsoft Teams was read
from their public documentation on 2026-12-14, and, for steps 3 and 4 and
the chat command, again on 2026-12-15 ("Sources"). None of it was run
against an account. Where a page didn't say, or only a model's summary of
a long page did, it is said so here, and marked as what a real account
would have to confirm.

In short:

- **Entry point 1, a code host's events: accepted, narrowed.** Serve
  receiving the webhook and holding the host's key is rejected. A
  `lapilli` command holding the key and talking to five hosts' APIs is
  rejected too: it would write the comment and the status a second time,
  apart from `recipes/backtest/lib.sh`, in an image the project keeps
  without git or a host's token. What is accepted is a recipe, run beside
  serve, that lists the open pull requests of the repositories it is
  given and runs the host's backtest script, unchanged, for each head it
  hasn't backtested, through serve's backtest port, unchanged. A webhook
  is accepted only as a doorbell for it: it says which repository to look
  at again, and nothing it carries is believed. Step 3 makes the doorbell
  buildable (`lapilli hooks`); step 4 takes GitHub's merge queue, whose
  groups the watch finds by asking GitHub with its own token, a
  `merge_group` delivery being only a wake.
- **Entry point 2, a chat command: rejected in full on 2026-12-14; a
  narrowed form proposed and decided on 2026-12-15.** The full form (a
  backtest asked and answered in a channel) stays rejected, for every
  reason given: it would take a chat tool's word for who a person is, and
  put what serve shows only to its roles in a channel anyone in it reads.
  The narrowed form lives in `lapilli hooks`, in a pod with no route out,
  off unless a tool's secret is given, and answers at once or not at all.
  It does two things: a pull request's link wakes the watch for its
  repository, as a delivery does; and a rule's name is answered with a
  link to serve's page for it, behind serve's sign-in. It reads nothing of
  serve's or the host's, so it has nothing of theirs to show, and it maps
  no chat user to serve's roles.

## Why

Today a pull request is backtested only by a CI job that runs a recipe:

- **In CI.** `recipes/backtest/github.sh`, `gitlab.sh`, `bitbucket.sh`,
  `azure-devops.sh` and `gitea.sh` (with `action.yml` on GitHub) read the
  rules of the pull request's commit and of the commit it goes into from
  git (`files`, `commits` in `lib.sh`), run `lapilli verdict --compare
  --changed-only --markdown` (`run_lapilli`), post or edit one comment
  found again by its first line (`post`, `find_comment`), and with
  `STATUS` set a commit status (`status_start`, `status`,
  `status_died`). The job needs a metric credential
  ([pr-backtests.md](../pr-backtests.md)).
- **In CI, through serve.** With `LAPILLI_SERVE` the same scripts send
  both sides to serve's backtest port (`through_serve`, `request`,
  `serve_report`), which replays them with serve's access and judges them
  by serve's record (`postBacktest`, `backtestlane.go`); the job holds no
  metric credential, only the CI's ID token or a plain token
  ([backtests.md](backtests.md)).
- **In serve.** A proposal's backtest (`replayChange` in
  `internal/serve/work.go`), a rule's "Number and for" tab
  ([servequestions.md](servequestions.md)), one incident on its page.
- **From an agent.** MCP's `compare` (a sweep among its asks), `incident`
  and `test_expectation`, behind `--mcp-compare` and the person's sign-in
  ([mcp.md](../mcp.md)).

A team that keeps alert rules in a repository must write a CI job to get
a backtest on its pull requests: a workflow file in each repository, an ID
token's trust entry or a plain token for each, a runner that reaches serve.
Many teams keep their rules in a repository with no CI of its own (a
GitOps repository a controller applies), or on a host whose CI they don't
run. This note designs two entry points that need no CI job, and says,
for each, whether it is worth having.

## What must hold

Whatever starts a backtest, these stay as Lapilli has them:

1. **Serve holds no repository credential.** [data.md](../data.md), "What
   it can change in your systems": a change to a rule kept in git goes
   to "a pull request, opened by a recipe that runs where the
   repository's credentials are (Lapilli holds none)".
   [changes.md](changes.md), "A pull request, first": "Lapilli has no git
   in its image and no git library, and keeping repository credentials in
   it would make a stolen Lapilli a way to push to repositories".
   [backtests.md](backtests.md), "What it is": "Serve holds no git host's
   token for this, and sends nothing to the host"; its Alternatives
   reject "Serve posts the comment itself".
2. **The same comment and status as a recipe's**, from the same code: the
   marker line, the author check before an edit, the line-by-line filter
   of what serve answers (`report_of_serve`), the status pending from
   when the commits are found, its name (`lapilli/backtest`,
   `/KEY`, `(into BRANCH)`), failure when the job dies. `lib.sh` is 3,233
   lines, hardened by the reviews and security releases backtests.md
   records; a second writer of the comment would have to be hardened
   again, and would drift.
3. **A fork's pull request is never backtested.** Decided on 2026-11-18
   for serve's port (backtests.md, open question 1): "A fork's pull
   request is not backtested through serve". A contributor from outside
   is backtested once a maintainer pushes the branch into the repository.
4. **Nothing a pull request holds is run, but its PromQL**, by serve, in
   the lane, within the port's bounds (backtests.md, "What the pull
   request's PromQL can do"). `RENDER`, `RENDER_PREPARE` and `PROMTOOL`
   run what a commit holds or names; through serve, `PROMTOOL` is refused
   already.
5. **Nothing for one host that the others could have but don't**
   (ROADMAP, "Not planned"). Each piece is said for the five hosts the
   recipes take, each built against its documentation as the recipes are,
   and the ones a host can't have are said.
6. **Never approve or apply a change.** A person approves, in a form on
   a proposal's page (data.md; changes.md, "Never from outside").

## Entry point 1: a code host's events

### The options, weighed

**(a) Serve receives the webhook itself and holds the app's key.
Rejected.**

- It breaks 1 above, for every reason those notes give, and one more:
  the key mints tokens that set commit statuses (GitHub's `statuses:
  write`, GitLab's Developer role, Gitea's `write:repository`). A branch
  rule that requires `lapilli/backtest` is passed by whoever can set it,
  so a stolen serve would pass every required backtest of every
  repository the app is installed on, and comment on each.
- Serve would need git (to read a commit's tree as `git archive` gives
  it, the way the recipes read rules) or each host's tree API, and a
  client for five hosts' comments and statuses. Lapilli's image has no
  shell and no git (the chart's values: "Lapilli's own image has no
  shell"), which keeps a stolen serve from much.
- Serve would send to hosts no flag named, and the port that receives
  would be serve's, on the internet beside its UI.

**(b) A small separate process holds the key, receives the webhook,
fetches the two commits' files and sends them through serve's backtest
port. Accepted, narrowed: the process is a recipe, and the webhook only
wakes it.**

Two forms were weighed:

- *A `lapilli` subcommand* (`lapilli watch`, in Lapilli's image) that
  verifies the webhook, mints the host's token, reads both trees through
  the host's API, sends them to the port, and posts the comment and the
  status in Go. **Rejected.** It is the alternative changes.md turned down
  ("Lapilli would hold a token that can push to the repositories, and a
  client for five hosts' APIs"), and it breaks 2: the comment, the marker,
  the author check, `report_of_serve`'s filter, the status's name and its
  pending and failure would be written again in Go, beside `lib.sh`, and
  tested twice. The `lapilli` binary would hold a code host's key.
- *A recipe deployed beside serve*, as `serve.changes.pullRequests` runs
  `recipes/changes` (a CronJob in an image of the user's with sh, git,
  curl and jq; the host's token in a Secret mounted there alone; the
  NetworkPolicy letting it reach serve's port and nothing of serve's
  else). **Accepted.** It runs the host's backtest script as it is, so the
  comment and the status are byte for byte a recipe's; it holds the key
  where changes.md already keeps the repository's credentials; serve is
  unchanged. A recipe can't receive a webhook (POSIX sh has no server, and
  one built of `nc` would be a parser of untrusted HTTP in sh), so it
  finds the pull requests by asking the host: (c) below.

**(c) Something else: the recipe lists the pull requests, and a webhook
only wakes it. Accepted: listing is step 1, the doorbell step 3.**

The recipe, `recipes/watch` (a name to settle, question 9), lists each
repository's open pull requests every `POLL` seconds and backtests each
head it hasn't. That alone is useful, and it is the safer half:

- **No port.** Nothing listens. No signature to check, no body read
  before its sender is known, nothing exposed to the internet for
  github.com, gitlab.com, bitbucket.org or dev.azure.com to reach, where
  serve usually sits in a private network (backtests.md, "Reaching it").
- **Nothing missed.** GitHub doesn't redeliver a failed delivery by
  itself, and keeps them for redelivery three days; GitLab disables a
  webhook after four failures in a row; Azure DevOps puts a subscription
  on probation, where it loses new events, and disables it after seven
  failed retries (Sources). A list is the state as
  it is now; a missed delivery is caught at the next round.
- **Nothing believed of an event.** What is backtested is what the host's
  API says the pull request is at the time, read with the recipe's own
  token.

A webhook then makes it sooner, not different: a small command,
`lapilli hooks` (step 3), checks a delivery's signature, takes from it
only the repository's id, and, if the recipe is given that repository,
wakes it for that repository. It holds the webhook's secret alone: no
host token, no key, nothing of serve's; and it reads no field that
decides what is backtested. The round it wakes reads the host as any
round does.

### What a round does (step 1, GitHub)

The recipe runs as a loop (a Deployment of one replica, in the chart), or
once (`ONCE=true`, for a CronJob or a test). A round:

1. **Gets its token**, when the one it holds has less than ten minutes
   left: a GitHub App's installation token (below), or the file it is
   given. Every token, the App's JWT among them, goes to `curl` as a
   header on its stdin, as `host_auth` in `github.sh` gives the host's.
2. **Lists each repository's open pull requests**: `GET
   /repos/{owner}/{repo}/pulls?state=open&per_page=100`, page by page by
   number, `MAX_PULLS` (300) at most, with the `If-None-Match` of the round
   before: a conditional request answered `304` doesn't count against the
   primary rate limit (GitHub's REST best practices). The configuration
   names each repository by `OWNER/REPO` and by its id, and a pull request
   whose `base.repo.id` isn't that id ends the repository's round, said in
   the log: a repository deleted and made again under its name is another,
   as serve's trust entries pin ids (backtests.md, "An ID token"). A
   repository renamed answers at its old name with a redirect, which the
   recipe doesn't follow (no recipe does): the log says so, and the
   configuration is put right.
3. **Takes of each pull request** only these fields, each checked before it
   is used, and skips one that fails a check, counting it in the log:
   `number` (digits, 1 to 2^31−1, as serve's `asker.pullRequest` takes
   one); `head.sha` (40 or 64 lowercase hex, `full_hash` in `lib.sh`);
   `head.repo.id` and `base.repo.id` (digits); `base.ref` (a branch's name
   as `lib.sh` takes one for a status's name: letters, digits and `. _ /
   -`, 200 at most, not starting `-`; and, as it goes into a fetch's
   refspec, no `..`, `//` or `/` at its end); `base.repo.default_branch`
   (the same); `draft` (a boolean). No title, body, label, branch name of
   the head, user or URL is read.
4. **Keeps out** a pull request whose `head.repo.id` isn't its
   `base.repo.id`: a fork's ("Forks" below). The pulls reference lists
   `head.repo` as required and doesn't say it can be null; one that is
   null, or isn't an object, is taken as a fork's, so that nothing the
   reference doesn't describe fails open. And one into a branch
   `BRANCHES` doesn't name, when given; a draft, with `DRAFTS=false`; and
   one into a branch whose name a status can't hold (above), which would
   get no status and so be tried every round.
5. **Finds what it hasn't backtested.** The key is the repository's id, the
   pull request's number, its head and the branch it goes into: a pull
   request whose base was changed is backtested again (its status's name
   changes with it, `(into BRANCH)`). What the recipe started is kept in a
   file in its work directory. A key it has no record of (a first round, a
   restart) is looked up on the host: `GET /repos/{owner}/{repo}
   /commits/{sha}/statuses`, for the status the backtest script would set
   (its name worked out by the function `lib.sh` uses, moved into a file
   both source, `recipes/backtest/status-words.sh`), set by the recipe's
   own account (the status's `creator`, as the reference's schema has it:
   to confirm that an App's status names its bot there). A status of that
   name set by another account doesn't count: anyone with push access to
   the repository can set one (GitHub's statuses reference). The head is
   done when its status says a verdict: `success` or `failure`, but for the
   descriptions of a run that judged nothing, which `lib.sh` writes and
   `status-words.sh` names for both to read: `status_died`'s ("the job
   ended before the backtest did: its log says why") and those that start
   "the backtest failed" (a backtest serve refused, or couldn't end, which
   without `FAIL_ON_ERROR` is a `success` that judged nothing: `main` in
   `lib.sh`). Those are run again, `RETRIES` (2) times at most a key,
   `STALE` apart; and so is a `pending` older than `STALE` (45 minutes:
   `SERVE_WAIT`'s 30 and a margin), as a run killed outright leaves its
   status pending (`status_start`). A head done stays done: a person asks
   again by pushing a commit, as a CI job is asked again by its run's
   button, which the watch has none of (question 10).
6. **Fetches the two commits** into a clone of its own, one a repository,
   kept in its work directory between rounds: `git fetch --no-tags
   --no-recurse-submodules origin +refs/pull/N/head:refs/watch/head
   +refs/heads/BASE:refs/remotes/origin/BASE` (GitHub names a pull
   request's head `pull/ID/head`, "Checking out pull requests locally"; the
   branch's name is the one checked in 3), with `transfer.fsckObjects`,
   `core.hooksPath=/dev/null`, `protocol.allow=never` but https (and http
   to the machine itself, for tests), and the token given by a credential
   helper of the recipe's that reads its file, never in a URL, argv or the
   environment (`recipes/changes` refuses a `CLONE` with credentials in it
   too, and the chart gives it a git-credentials file; the watch's token
   changes every hour, so a helper reads the current one). The fetched head
   must be `head.sha`, or the pull request moved since the list, and it
   waits for the next round. A fetch is bounded while it runs by what is
   left of `MAX_CLONE_BYTES` (1 GiB, `ulimit -f` on the one pack it keeps),
   and a head that doesn't fit is said and left, that head alone, until a
   new push. HEAD is set to the head (`git
   update-ref --no-deref HEAD`), with no work tree written: the script
   reads commits with `git archive` (`files`, `expect_tree` in `lib.sh`),
   and nothing of the pull request is on disk but git's objects. Step 1's
   tests hold that the script runs so; where it reads a work tree after
   all, the step writes the head's out, which nothing runs.
7. **Runs the host's backtest script** for it, `recipes/backtest/github.sh`
   from the same release, in a fresh directory, with `env -i` and only
   what the script reads (below, "Driving the backtest script"),
   `LAPILLI_SERVE` and `LAPILLI_SERVE_TOKEN_FILE` among them, and
   `STATUS=true` always: the status is how a round knows the head is done.
   `PARALLEL` (2) at once, at most 3, the waiting backtests serve takes of
   one entry (`backtestsOfEntry` in `internal/serve/backtest.go`), oldest
   updated first, one repository after another so that one repository's
   burst doesn't hold the others.
8. **Supersedes.** While runs are under way the loop keeps listing, every
   `POLL`; a run whose pull request moved to another head, closed, or
   changed its base is sent `TERM`. The script then cancels its backtest
   (`serve_cancel`, `DELETE /v1/backtests/{id}`: "when the job ends first,
   the backtest is cancelled") and sets its status `failure`, the job
   ended before the backtest did, on the head no one reads now; the new
   head is backtested in turn. Serve itself supersedes none of a plain
   token's (backtests.md, "As built (step 1)": "Only a number the token
   names ... supersedes the backtest waiting for it; one the job said
   (GitLab, a plain token, a `push`) supersedes none"), so the recipe
   does it. The script is a shell: a `TERM` is taken once what it waits on
   ends, a `curl` or a poll's sleep (`SERVE_POLL`), so a run ends within
   that much of it.
9. **Ends a run's record** when its script exits, and says in its log, a
   line a run: the repository's id, the number, the head, how it ended.

### Which commit is head and which is target

As a CI job does that checks out the pull request's own head commit with
the whole history (`ref: pull_request.head.sha`, `fetch-depth: 0`), the
case [recipes/backtest/README.md](../../recipes/backtest/README.md) names
under `TARGET`: "Of the pull request's own commit ... the branch the CI
says the pull request goes into is taken (GitHub's `GITHUB_BASE_REF`, with
`fetch-depth: 0`)".

- **HEAD** is the pull request's head, `head.sha` as the host's list
  said it, fetched and checked to be that commit. Never the host's merge
  (`refs/pull/N/merge`): GitHub makes it in the background
  (`mergeable` "null" while it does, the pulls reference), and one
  checked out by its name after the base moved is another merge, which
  the README refuses with a gate or a status.
- **TARGET** is the branch it goes into, `base.ref`, as fetched in the
  same round; the rules compared against are those of the last commit the
  two share (`git merge-base`, `commits` in `lib.sh`), so the comparison is
  what the pull request itself changes. `INCIDENTS` isn't read (through
  serve, serve's incidents judge, and the script refuses it with
  `LAPILLI_SERVE`); the expectations of the rules in place are read from
  that shared commit, the pull request's from its head.
- What follows, as the README says of a CI job so checked out: "a budget
  the target changed since it branched isn't its until it is rebased". A
  base that moves after the backtest doesn't start another, as no
  `pull_request` event starts a CI job on a push to the base.

### Driving the backtest script

The script is run as a CI would run it, from what the host's API said,
not from what a pull request wrote. `github.sh` already reads its event
from `GITHUB_EVENT_PATH` and the branch from `GITHUB_BASE_REF` outside
GitHub Actions too, and sets `ci_head`, `status_commit`, `ci_branch`,
`ci_into` and `ci_default` from them. With `LAPILLI_SERVE_TOKEN_FILE` it
asks for no ID token; it masks only with `GITHUB_ACTIONS=true`, writes a
step's summary only to a `GITHUB_STEP_SUMMARY`, takes HEAD for GitHub's
merge only with `GITHUB_REF` `refs/pull/N/merge`, and runs as a merge
queue's only with `GITHUB_EVENT_NAME=merge_group`: none of the five is
set. So the recipe writes an event file of its own, with `jq` from the
values checked in step 3 alone:

```json
{"pull_request": {"number": 42, "head": {"sha": "0123...cdef"}, "base": {"ref": "main"}},
 "repository": {"default_branch": "main"}}
```

and runs `github.sh` with `GITHUB_EVENT_PATH` (that file),
`GITHUB_BASE_REF`, `PR`, `GITHUB_REPO` (the configuration's
`OWNER/REPO`), `GITHUB_API`, `GITHUB_TOKEN_FILE`, `GITHUB_LOGIN` (the
configuration's, an App's `SLUG[bot]`, as `github.sh`'s header says of a
GitHub App's token: outside GitHub Actions a token that `GET /user`
doesn't answer for finds no comment of its own, and the script would
post a new one every time), `REPO` (the clone), `LAPILLI_SERVE`,
`LAPILLI_SERVE_TOKEN_FILE`, `STATUS=true`, `STATUS_URL` when given, and
the repository's settings from the recipe's configuration. With that,
`commits` takes HEAD as `ci_head`, finds it isn't a merge the CI made
(`ci_merge` is unset), and takes `TARGET_BRANCH` from `ci_branch`, found as
`refs/remotes/origin/BASE`, which the round fetched: the README's own path.
Nothing in `github.sh` or `lib.sh` changes in step 1 but the status's name
and the descriptions above, moved into `status-words.sh` so that the
recipe and the script take them from one place. A test runs the same pull
request through the script as GitHub Actions would and through the
recipe, and holds the two comments and the two statuses to each other.

For each other host (step 2), the recipe sets that host's CI variables the
same way, those of a merge request pipeline (GitLab's
`CI_MERGE_REQUEST_IID`, `CI_MERGE_REQUEST_SOURCE_BRANCH_SHA`,
`CI_MERGE_REQUEST_TARGET_BRANCH_NAME`, `CI_DEFAULT_BRANCH`, and the
project's), never those that say a merged results or merge train pipeline,
which the recipe doesn't make. Which variables each script reads is in its
header; the step lists them, and a script that needs one the API can't
give gets a variable of the recipe's own, said in the script's header.

**Settings are the recipe's configuration, never the pull request's.**
`PATHS`, `LOKI_PATHS`, `EXPECT`, `KEY`, the gates (`FAIL_ON_ERROR`,
`FAIL_ON_EXPECTATIONS`, `FAIL_NO_EXPECTATION`, `FAIL_MISSED`, `FAIL_ROOM`), the
asks (`BY_WEEK`, `INTERVALS`, `ROOM`, `SWEEP`; not `INCIDENT`, which names
one incident for one run), `ALERTMANAGER_CONFIG`, `--since`, `--tz` and
`--rules-select` come from a JSON file of the repository's entries
(a ConfigMap, in the chart), read with `jq`, 64 KiB and 100 repositories
at most. In CI, the pipeline file is the pull request's to change, and
with it what the job is judged by (the README's "Who sets what the job is
given: the pull request"); here a pull request can't change its gates.
`RENDER`, `RENDER_PREPARE` and `PROMTOOL` are refused in the file: the
recipe's container holds a key that mints tokens for every repository it
is given, and runs nothing a commit holds. A repository whose rules are
rendered from a chart or Terraform keeps the CI recipe (question 7).

### The comment and the status, beside a CI job's

The same: the script writes both, as in a CI job through serve. What
differs is where the job's things would be:

| | A CI job through serve | The watch |
|---|---|---|
| The comment | `post`, found by `[//]: # (lapilli-backtest KEY)` and the token's account | the same |
| The report in it | serve's, through `report_of_serve`'s filter | the same |
| The status | `lapilli/backtest[/KEY][ (into BRANCH)]`, pending, then success or failure | the same; `STATUS=true` always |
| The status's link | the job's page (`status_link`) | `STATUS_URL` (serve's Run history, say), or none |
| The job's log | the CI's | the recipe's container log, each line of a run prefixed with the repository's id and the number |
| The step's summary | GitHub Actions' | none |
| A gate failed | the job fails, and its status | its status fails (there is no job to fail) |
| A pull request that changes no rule | no comment (none posted where there is none to edit), the status success, "nothing that decides when a rule fires changed", as the job runs on every pull request | the same; with `ONLY_RULES=true`, a head whose diff touches nothing under `PATHS`, `LOKI_PATHS`, `EXPECT` or `ALERTMANAGER_CONFIG` isn't backtested and gets no status, as a workflow with a `paths:` filter |

A repository should have the watch or a CI job set `lapilli/backtest`,
not both: two accounts would set one name on one commit, the later
standing. A `KEY` of its own for one of them keeps them apart.

### Tokens and the least each host needs

**A GitHub App** (step 1), or a token's file. The App is the form
installed once: made with the permissions below and installed on the
repositories alone. The recipe signs a JWT with the App's key (RS256;
`iat` 60 seconds in the past, `exp` at most 10 minutes ahead, `iss` the
client ID, as GitHub's JWT page says) with `openssl
dgst -sha256 -sign KEYFILE`, the key a file and never an argument's
value; asks `POST /app/installations/ID/access_tokens` with
`repository_ids` (the configured repositories, 500 at most) and
`permissions` narrowed to those below; and keeps the token, which expires
after an hour, in a file of mode 0600, made again with ten minutes left.
A token can't be given a permission the App wasn't, so the App's own
permissions are the ceiling,
and a stolen key reaches what the App can, on the repositories it is
installed on: keep both narrow. GitHub's advice is a key vault that only
signs; a signer of that kind isn't in step 1 (question 4). A token's
format isn't assumed: GitHub says its length isn't fixed.

A token's file (a fine-grained personal access token, or a GitHub App
token another tool refreshes into the file) works too, with
`GITHUB_LOGIN` for its account; read for each request, as the recipes read
theirs.

| Host | What the watch needs | Read from |
|---|---|---|
| GitHub (App) | Contents: read (fetch); Pull requests: write (list them; comments, whose endpoints the permissions page lists under Pull requests and Issues, each write); Commit statuses: write (and read, the statuses of a head). With hooks: the App's webhook, events `pull_request` (and `merge_group`, step 4, merge queues: read) | GitHub's permissions page (its repository tables read through a summary: to confirm on a real App); [pr-backtests.md](../pr-backtests.md), "Each host's status and token" |
| GitLab | a group or project access token (a bot user; on GitLab.com a project access token needs Premium or Ultimate), scopes `api` and `read_repository`, the Developer role (commit status: the permissions table gives creating a commit status from Developer, read through a summary; pr-backtests.md already says "the comment's Reporter can't") | GitLab's tokens, scopes and permissions pages |
| Gitea, Forgejo | a bot account's token, `write:issue`, `read:repository`, `write:repository` and `read:user`, the account able to write to the repository (what the recipes' status needs already) | the recipes' README; not read again |
| Bitbucket Cloud | a repository or workspace access token, pull requests (write) | the recipes' README; Bitbucket's REST pages didn't load for this note (Sources) |
| Azure DevOps | a personal access token or a service principal: Code (read), Code (status), and Contribute to pull requests | pr-backtests.md ("not checked against an account"); not read again |

On Gitea and Forgejo a status needs an account that may write to the
repository, so the watch's account could push: the recipe pushes nothing,
and the token should be one of a bot user's, kept to the repositories it
watches. No host but GitHub has an app installed once across repositories
that mints short-lived tokens; each other host's token is a long-lived
secret in a file, rotated by whoever made it.

### Through serve's backtest port, as it is

The recipe is one more asker of `POST /v1/backtests`, by a plain token
(`token_file:` in `--backtest-trust`, 32 characters at least, read for
each request, compared in constant time: `who`, `plainTokens.of`). It
gets an entry of its own, never one a CI job's token shares. Serve's
lane is unchanged, and so are its bounds, which bound the watch too:

- **50 rules** that differ on either side (`backtestRules`), **1 to 14
  days** (`backtestDays`), a **4 MiB** body (`ledger.MaxBacktestBody`), two
  bodies read at once (`backtestReading`).
- **3 waiting of one entry** (`backtestsOfEntry`), **20 waiting** in all
  (`--backtest-queue`), **30 an hour** of an entry unless its `hourly`
  says otherwise (`ReadTrust`), from a bucket every replica shares
  (`ledger.Take`); past them, 429 with `Retry-After`, which the script
  waits within `SERVE_WAIT`.
- **One at a time**, on the leader, at `--backtest-share` of `--max-rate`
  (a quarter), for at most `--backtest-timeout` (15 minutes) each.

So one watch is one entry: its repositories share three waiting and 30 an
hour. `PARALLEL` is held to 3. A watch of many busy repositories gives an
entry a higher `hourly`, or runs more than one watch, each its own entry
and token (question 6). Serve records each backtest under the entry's
name, as it does a plain token's (`asker.repository`): the Run history
says the watch's name, not the repository's. Serve needs no change for
any of this.

### Forks

Never (3 above). A fork's pull request is in the list, and is kept out by
the list's own word: `head.repo.id` isn't `base.repo.id`, or `head.repo`
is null. In CI, what keeps a fork out is that its run gets no token
(backtests.md, "As built (step 1)"); here the recipe has a token for every
pull request it lists, so the check is the recipe's, made before anything
is fetched, and tested.

- A fork's pull request gets no comment and no status. A branch rule
  requiring `lapilli/backtest` then holds it until a maintainer, having
  read it, pushes its branch into the repository, as with a CI job
  (pr-backtests.md, "Where the status goes": "A fork's pull request, which
  the job skips (below), gets none").
- Each host says a fork differently: GitHub by the head's repository;
  GitLab by `source_project_id` beside `target_project_id` (its event
  reference names both; that the two differ for a fork isn't said in it,
  the troubleshooting page saying only that a merge request's source
  project may be a fork, a private one too); Bitbucket and Azure DevOps by
  their pull request's source repository (to read in step 2, their pages
  not read here). Step 2 says each, from its reference, and tests each.
- What a fork's pull request can make the watch do: a line of a list, and
  a count in the log.

A same-repository pull request is a branch pushed by someone who may push
to the repository: the same people whose CI job could backtest today.

### Merge queues and merge trains

Steps 1 to 3 set no status on a merge queue's group, so **a branch with a
merge queue must not require `lapilli/backtest` from the watch** until
step 4 is in use there: the docs say so, and the recipe's README too.
Step 4 takes GitHub's ("GitHub's merge queue (step 4)", after the
doorbell).

Of the other hosts, as read on 2026-12-15 (Sources):

- **GitLab's merge trains** run pipelines; an external status on a
  train's merge commit isn't a job of its pipeline (pr-backtests.md, "A
  merge train"), so the watch doesn't take part in one.
- **Bitbucket Cloud's merge queues** (generally available, on Standard
  and Premium) need Bitbucket Pipelines on the repository and a
  `merge-queues` pipeline in `bitbucket-pipelines.yml`; the branch is
  updated once the queue's builds pass. Its pages say nothing of an
  external status taking part, so the watch can't: out.
- **Bitbucket Data Center's merge queues** support "Required Builds",
  which use the build status API, run against the queue's merge result
  commit: an external status does take part there. The watch doesn't
  drive Data Center (`recipes/backtest/bitbucket-dc.sh` is a CI recipe's
  alone, and [codehosts.md](codehosts.md) puts Bitbucket's merge queue
  later), so neither does step 4; a watch of Data Center would be its
  place.
- **Gitea, Forgejo and Azure DevOps** have no merge queue: auto-merge
  (Gitea, Forgejo) and auto-complete (Azure DevOps) merge a pull request
  once its own checks pass, which the watch's status on its head already
  is. The watch doesn't drive Gerrit.

So step 4 is GitHub's alone because no other host the watch drives has
a queue an external status takes part in, which ROADMAP's "Not planned"
(nothing for one host that the others could have) allows.

### The doorbell: `lapilli hooks` (step 3)

A command of its own, in Lapilli's image, run as a Deployment of its own
(one replica), not in the watch's pod: containers of one pod share its
network, and the doorbell, which the internet reaches, must reach nothing
the watch does (serve's backtest port, the host's API). It has three
ports: deliveries (and, when enabled, the chat command, "Entry point 2"),
behind a Service and an Ingress of their own, off the cluster only over
TLS, as the backtest port is (`serve.backtest.ingress`); `GET /wakes`,
which only the watch's pod may reach; and its metrics. Serve has none of
it, and the doorbell connects to nothing.

```
lapilli hooks --host github \
  --repositories /etc/lapilli-watch/repositories.json \
  --secret-file /var/run/lapilli/hooks/webhook/secret \
  --listen :8085 --wakes-listen :8086 --metrics-listen :9091
```

#### Its flags

| Flag | Default | |
|---|---|---|
| `--host HOST` | required | the watch's host: `github`, `gitlab`, `gitea` (Gitea and Forgejo), `bitbucket` or `azure-devops`, as `serve.backtest.watch.host` names it. One host a doorbell, as a watch is one host's |
| `--repositories FILE` | required | the watch's own file (below) |
| `--secret-file FILE` | required | the deliveries' proof (the table below) |
| `--authorization-file FILE` | none | `gitea` alone: the webhook's `Authorization` header, whole, checked before the body |
| `--listen ADDR` | `:8085` | deliveries, `POST /v1/hooks`; and `POST /v1/chat/TOOL` for a chat tool enabled |
| `--wakes-listen ADDR` | `127.0.0.1:8086` | `GET /wakes`; the chart gives `:8086`, its NetworkPolicy letting in the watch's pod alone |
| `--metrics-listen ADDR` | none | `/healthz`, `/readyz` and `/metrics`, as serve's |
| `--slack-signing-secret-file FILE`, `--mattermost-token-file FILE`, `--teams-token-file FILE` | none | the chat command, a tool each ("Entry point 2") |
| `--web-url URL` | `https://github.com`, `https://gitlab.com` or `https://bitbucket.org`, by host; required for `gitea` and `azure-devops` (`https://dev.azure.com/ORG`) | where a pull request's link points, for the chat command |
| `--external-url URL` | required with a chat tool | serve's, as `lapilli serve --external-url` takes it: https, no path |
| `--chat-rate N` | 5 | the chat command's answers a second in all, 1 to 50 |

A secret is read from its file, never from a flag's value or the
environment, and never logged.

**The repositories come from the watch's file, not the command line.** The
doorbell reads the same `repositories.json` the watch reads (the chart
mounts the watch's ConfigMap in both): 64 KiB at most, 1 to 100 entries, as
the watch takes it. It reads four keys of each entry, `id`, `repository`,
`project` (Azure DevOps') and `QUEUES` (step 4), and leaves the rest to the
watch, which checks every key. A file the watch would refuse for an
entry's `repository` or `id` (`entry_check` in the host's
`recipes/watch/HOST.sh`) is refused at start. Ids are kept as the watch
keeps them in its work directory (`$work/eI/id`), so that the doorbell's
answer and the watch's ids compare byte for byte:

| Host | The id, as the watch keeps it | In a delivery |
|---|---|---|
| GitHub | digits, as written (a JSON number written as digits, or a string of digits) | `repository.id`, a number |
| GitLab | digits | `object_attributes.target_project_id`, a number |
| Gitea, Forgejo | digits | `repository.id`, a number (its page shows no payload: to confirm) |
| Bitbucket Cloud | `{UUID}`, braces kept, lowercased | `repository.uuid` (to confirm) |
| Azure DevOps | the GUID, 36 characters, lowercased | `resource.repository.id` (from a summary: to confirm) |

Why one file: the two can't drift (a repository added to the watch and not
to the doorbell would never be woken; one left in the doorbell after the
watch dropped it would be answered for nothing); the chat command needs
the repositories' names, which ids on a command line don't give; and the
operator writes one list. Against it: the doorbell reads a file of the
watch's settings, of which it takes four keys; nothing in it is secret,
the tokens and keys being the watch's Secrets, apart (question 13).

**SIGHUP** re-reads `--repositories`; a file that fails its checks leaves
the last one in place, said in the log. The chart restarts the pod when the
file changes (the watch's `checksum/repositories` annotation, on the
doorbell's pod too), so SIGHUP is for a doorbell run outside it. The secret
files are read for each request, as serve reads a plain token's file
(`plainTokens.of`): a Secret rotated in place is taken without a restart
(question 14). SIGINT and SIGTERM stop it, as serve's
`signal.NotifyContext`: the ports stop taking requests, and those under way
get 5 seconds.

**Logs and metrics**, as serve's: `slog`'s text handler on stderr, and
Prometheus' text written by hand on `--metrics-listen`. A line at start
(the host, the ports, how many repositories, which chat tools are on: never
a secret); a line when a repository's wake is kept (its id, the event's
kind, the host's delivery id where it sends one, 64 characters of
`[0-9A-Za-z_-]` at most); a line for each chat answer (the tool, the kind of
answer, the chat user's id kept to 64 characters of `[0-9A-Za-z_.:@-]`);
refusals once a minute for each kind, with their count, as serve's
`noteRefused`. Metrics, their labels bounded:

- `lapilli_hooks_deliveries_total{result}`, `result` one of `taken`,
  `ignored` (verified, but of a kind, a repository or a fork not taken),
  `refused` (not verified), `too_large`, `busy`;
- `lapilli_hooks_wakes_waiting`, a gauge, and
  `lapilli_hooks_wakes_asked_total`;
- `lapilli_hooks_chat_answers_total{tool,answer}`, `tool` one of `slack`,
  `mattermost`, `teams`, `answer` one of `wake`, `rule`, `search`, `help`,
  `busy`; and `lapilli_hooks_chat_refused_total{tool}`.

#### A delivery, `POST /v1/hooks`

1. **The request line and headers**: 16 KiB at most within 10 seconds
   (`MaxHeaderBytes`, `ReadHeaderTimeout`, as serve's ports have them); the
   whole request within 20 seconds (`ReadTimeout`), answered within 30
   (`WriteTimeout`), idle 2 minutes. Another path is 404, another method
   405; one with an `Origin` header is refused, 403, as serve's backtest
   port refuses it; a body that isn't `application/json` is 415 (a host
   whose webhook offers another encoding is set to send JSON).
2. **A header's proof first**, where the host has one: GitLab's secret
   token (`X-Gitlab-Token`), Gitea's and Forgejo's `Authorization` (with
   `--authorization-file`), Azure DevOps' basic authentication. Compared in
   constant time; on a mismatch, 401, and the body isn't read.
3. **The body**: 1 MiB at most (`http.MaxBytesReader`; past it, the
   delivery is dropped, answered 202 and counted `too_large`: nothing of
   such a body is used, and a signature over it can't be told without
   reading it whole), at most 4 deliveries' bodies being read and checked
   at once (the chat command has 4 places of its own), and a body's read
   has a deadline of its own, 5 seconds, from when it takes its place;
   past the places, the delivery is dropped, answered 202 and counted
   `busy` (2026-12-15: it was 503 and 413, which a host counts toward
   switching the webhook off; "After the security review (2026-12-15)").
   Azure DevOps alone is answered 503 with `Retry-After: 1` for both: it
   retries a 503 and counts it as transient, and puts a subscription on
   probation on any other answer that isn't 2xx. A host's signature is
   over the body, so the body is read before its sender is known, as
   little as can be. GitHub caps a payload at 25 MB, far over what a pull
   request's event needs; one past 1 MiB is dropped all the same, and the
   next round finds the pull request anyway, which is why the doorbell may
   drop anything.
4. **The signature**, compared in constant time (`hmac.Equal`): 401 when
   it fails, with no word of why.
5. **The event's kind and one id**, read with `encoding/json` into a
   struct of those fields alone (and, to drop it, a fork's mark: below). A
   verified delivery that isn't JSON, of a kind not taken, of a repository
   the file doesn't name, or that says it is a fork's pull request's, is
   answered 202 and dropped.
6. **A wake kept**: the id, in a set of at most as many ids as the file
   names, in memory. A delivery for an id already waiting adds nothing.
7. **Answers 202** to every delivery it verified, taken or not, and to
   one it dropped for want of a place or for its size (Azure DevOps puts a
   subscription on probation on an answer that isn't 2xx or a transient
   408, 502, 503 or 504, and is answered 503 for those two), and 401 to
   one it didn't verify. The body is empty.

No delivery id is kept, where the accepted text kept GitHub's for an hour:
a delivery replayed or redelivered wakes what the first woke, and the watch
takes a repository's wakes at most once in 10 seconds whatever their
number, so a store of ids would bound nothing more (question 18). GitLab's
signing token is the one proof with a time in it: a `webhook-timestamp`
more than 5 minutes from the doorbell's clock, either way, is refused, as
Standard Webhooks asks.

#### Each host: proof, kinds taken, a fork's dropped

As read on 2026-12-15 (Sources). What only a real account can confirm is
marked so. The round a wake starts reads the host as every round does, so
anything here that proves wrong costs time, never a wrong status.

| Host | `--secret-file` holds | Proof | Kinds taken (every other, 202 and dropped) | A fork's, dropped |
|---|---|---|---|---|
| GitHub (an App's webhook, or a repository's) | the webhook's secret | `X-Hub-Signature-256`: `sha256=` and the hex HMAC-SHA256 of the body. `X-Hub-Signature` (SHA-1) is never taken | `X-GitHub-Event: pull_request` with `action` `opened`, `reopened`, `synchronize`, `edited` (whatever changed, so `changes` isn't read: a base changed is an `edited`) or `ready_for_review` (the actions read through a summary: to confirm); `merge_group` with `checks_requested`, for an entry with `QUEUES` (step 4). `ping` is answered 202 | a `pull_request` whose `pull_request.head.repo` is null, missing, or of an `id` not `repository.id` |
| GitLab | the signing token, `whsec_` and base64 (GitLab 19.0 behind a flag, generally available in 19.1); any other value is the older secret token | the signing token: `webhook-signature`, one or more `v1,BASE64` separated by spaces, one of which must be the HMAC-SHA256, keyed by the token without `whsec_` base64-decoded, of `{webhook-id}.{webhook-timestamp}.{body}`. The secret token: `X-Gitlab-Token`, equal (GitLab advises against it for new webhooks; it is checked before the body) | `X-Gitlab-Event: Merge Request Hook`, `object_kind` `merge_request`, `object_attributes.action` `open`, `reopen` or `update` (whatever changed: a push, which carries `oldrev`, and a target branch changed, in `changes`, are both `update`s) | `object_attributes.source_project_id` not `target_project_id` |
| Gitea, Forgejo | the webhook's secret | `X-Gitea-Signature` and `X-Forgejo-Signature`, the hex HMAC-SHA256 of the raw body with no prefix: at least one present, and every one present right (Forgejo's from its example's code). With `--authorization-file`, the `Authorization` header first | `X-Gitea-Event-Type` (else `X-Gitea-Event`, which Forgejo sends too) `pull_request` or `pull_request_sync`, with `action` `opened`, `reopened`, `edited` or `synchronized` (Gitea's page puts `synchronized` under `pull_request_sync`; a header that says only `pull_request` may carry it). Which event a base changed sends isn't said: to confirm | `pull_request.head.repo.id` not `repository.id` (to confirm; an AGit pull request names the repository itself, and the round keeps it out, "After the security review") |
| Bitbucket Cloud | the webhook's secret | `X-Hub-Signature`: `sha256=` and the hex HMAC-SHA256 of the body ("Right now, Bitbucket will send HMACs using sha256. This might change in the future": another prefix is refused) | `X-Event-Key` `pullrequest:created` or `pullrequest:updated` (that a push and a destination changed send `pullrequest:updated`: to confirm; its event payloads page didn't load) | `pullrequest.source.repository.uuid` not `repository.uuid` (to confirm) |
| Azure DevOps | `USER:PASSWORD`, the subscription's basic authentication | `Authorization: Basic` and the base64 of the file, compared before the body. No signature is offered; basic authentication needs HTTPS | `eventType` `git.pullrequest.created` or `git.pullrequest.updated` (a push to the source branch is an update; a target changed isn't listed: to confirm). Resource details: All, the default; Minimal if an account shows it keeps `resource.repository.id` | none: a fork's pull request isn't described in the pages read |

A secret file holds 32 bytes at least and 4 KiB at most, one line break at
its end taken off (a Mattermost command's token, 26 characters, 26 bytes at
least); for GitLab's signing token, the decoded key is 32 bytes at least.

**A fork's pull request is dropped where its delivery says so.** The
doorbell reads that second field only to drop a delivery, never to decide
what is backtested. A fork's delivery would wake a round that keeps the fork
out anyway, so whoever can open one (anyone, on a public repository) could
otherwise have the watch list the repository every 10 seconds, each list a
request that isn't a `304`, the fork's head having moved. A field missing
or of another type is taken as a fork's. Where a host's payload has no such
field, nothing is dropped and the 10 seconds hold (question 19).

How it is set up once, by host: a GitHub App's one webhook for every
installation (events "Pull request", and "Merge group" for step 4); a
GitLab group webhook (Premium and Ultimate only, the group Owner's) or one
a project, "Merge request events"; Gitea's and Forgejo's a repository
(their organisation and system webhooks weren't read), "Pull Request" and
"Pull Request Synchronized"; Bitbucket's a repository, "Pull Request:
Created" and "Updated"; Azure DevOps' a project, a Web Hooks subscription
each for "Pull request created" and "Pull request updated", filtered to
the repository (to confirm by host, with an account). With the doorbell
on, the chart sets `POLL` to 15 minutes unless `serve.backtest.watch.poll`
says otherwise: a round to catch what a delivery missed.

#### `/wakes`, byte for byte

On `--wakes-listen` alone (in the chart, the Service
`FULLNAME-backtest-wakes`, port 8086):

- `GET /wakes`, no query, no body, no authentication; another method 405,
  another path 404.
- Answered `200`, with `Content-Type: text/plain; charset=utf-8`,
  `Cache-Control: no-store` and `X-Content-Type-Options: nosniff`. The body
  is the ids waiting, in the order they were first kept, each once, each
  followed by one `\n` (LF), and nothing else: no header line, no `\r`, no
  text after the last. No id waiting is an empty body.
- The ids answered are taken out of the set as the answer is made: two asks
  at once share none.
- An id is written as the watch keeps it (the table above):
  `[0-9]{1,20}`; Bitbucket's `\{[0-9a-f-]{1,64}\}`; Azure DevOps'
  `[0-9a-f-]{36}`. At most 100 lines, so a body is under 7 KiB, far within
  the watch's 64 KiB.
- A wake lost (the doorbell restarted, the watch's ask failed, an answer
  not read whole) is a round late, `POLL`, no more.

**In the watch** (`recipes/watch/lib.sh`), with `HOOKS_URL` set: `http://`
or `https://`, a host and a port, no path, query or credentials; the chart
gives `http://FULLNAME-backtest-wakes.NAMESPACE.svc:8086`. Nothing secret
goes there (the watch sends no token, and the doorbell holds nothing to
send), so plain http in the cluster is allowed, as for `LAPILLI_SERVE`.

- While it waits between iterations, it asks `HOOKS_URL/wakes` every 2
  seconds, with `curl` as `request` runs it (no `.curlrc`, no redirect
  followed), `--max-time 5`, the answer kept to 64 KiB by `capped`, only a
  `200` taken. A failing ask is logged when the state changes (ok to
  failing, failing to ok), not every 2 seconds.
- Each line is compared byte for byte with each entry's `$work/eI/id`; a
  line that is no entry's id, or is longer than 64 bytes, is dropped, and
  counted in the next state line. Every entry with that id is marked woken
  (a repository named twice, with two `KEY`s, wakes both).
- An entry marked woken is listed and reconciled alone (`watch_token`,
  `list I`, `reconcile I`, and in step 4 its queue) once 10 seconds have
  passed since it was last listed, by a round or a wake, and while the
  watch isn't `paused`; the mark is then cleared. A wake within 10 seconds
  of a list waits for the 10 seconds: it isn't dropped. `next_list` doesn't
  move, so the full rounds go on every `POLL`.
- `fill` then starts what the list found, as after a round.

Without `HOOKS_URL` nothing is asked, and the watch is as built. For tests
alone: `WATCH_WAKE_EVERY` (the seconds between asks, 0 to 2, default 2) and
`WATCH_WAKE_ASKS` (stop after so many asks, as `ROUNDS` stops after so many
rounds); the chart's `env` refuses both, as it refuses every `WATCH_` name.

#### In the chart

`serve.backtest.hooks`, beside `serve.backtest.watch`, whose host and
repositories it takes:

```yaml
hooks:
  enabled: false
  webhookSecret:            # the deliveries' proof: --secret-file
    name: ""
    key: secret
  authorizationSecret:      # gitea alone, optional: --authorization-file
    name: ""
    key: authorization
  port: 8085                # the container's: --listen
  wakesPort: 8086           # the container's and FULLNAME-backtest-wakes': --wakes-listen
  service:
    port: 8085              # FULLNAME-backtest-hooks' port, a ClusterIP
    annotations: {}
  ingress:                  # as serve.backtest.ingress: tls required unless loadBalancerEndsTLS
    enabled: false
    className: ""
    annotations: {}
    hosts: []
    tls: []
    loadBalancerEndsTLS: false
  from: []                  # required: the ingress controller's pods, as NetworkPolicy peers
  chat:
    webURL: ""              # --web-url; required for gitea and azure-devops
    rate: ""                # --chat-rate: 5 when empty, 1 to 50
    slack:
      signingSecret: {name: "", key: signing-secret}
    mattermost:
      tokenSecret: {name: "", key: token}
    teams:
      tokenSecret: {name: "", key: token}
  resources: {}
```

With `enabled`, it renders:

- **A Deployment**, `FULLNAME-backtest-hooks`, component `backtest-hooks`:
  one replica, Lapilli's own image (`lapilli.image`), args `hooks --host
  HOST --repositories /etc/lapilli-watch/repositories.json --secret-file
  /var/run/lapilli/hooks/webhook/KEY --listen :PORT --wakes-listen
  :WAKESPORT --metrics-listen :METRICSPORT` (`serve.metricsPort`), and, as
  given, `--authorization-file /var/run/lapilli/hooks/authorization/KEY`,
  `--slack-signing-secret-file /var/run/lapilli/hooks/slack/KEY`,
  `--mattermost-token-file /var/run/lapilli/hooks/mattermost/KEY`,
  `--teams-token-file /var/run/lapilli/hooks/teams/KEY`, `--web-url`,
  `--external-url` (serve's external URL, as the chart works it out for
  serve) and `--chat-rate`. Its ports are named `hooks`, `wakes` and
  `metrics`; its probes ask `/healthz` and `/readyz` on `metrics`. It has
  `lapilli.podSecurity` and `lapilli.containerSecurity`, no service
  account token, the watch's ConfigMap (`FULLNAME-backtest-watch`) mounted
  read-only, each Secret a read-only volume of its own in this container
  alone, and the watch's `checksum/repositories` on its pod.
- **Two Services**, both ClusterIP: `FULLNAME-backtest-hooks`
  (`service.port` to `hooks`) and `FULLNAME-backtest-wakes` (`wakesPort` to
  `wakes`). No LoadBalancer or NodePort (question 20).
- **An Ingress** of `FULLNAME-backtest-hooks`, with `ingress.enabled`: the
  path `/v1/hooks`, and `/v1/chat/` with a chat tool on, both `Prefix`;
  refused without `tls` unless `loadBalancerEndsTLS`, as
  `serve.backtest.ingress` is.
- **A NetworkPolicy**, always, of the doorbell's pod: in, `from` to
  `hooks`, the watch's pod (component `backtest-watch`) to `wakes`, and
  `serve.networkPolicy.metricsFrom` to `metrics`; out, nothing (`egress:
  []`, not even DNS: it resolves no name and connects nowhere). On a
  cluster whose network doesn't enforce NetworkPolicy, `/wakes` is open in
  the cluster; the chart's README says what that gives ("Security").

Refused: `enabled` without `serve.backtest.watch.enabled` (the doorbell
wakes the chart's watch alone); no `webhookSecret.name`; an empty `from`;
`authorizationSecret` for a host but `gitea`; a chat tool with no external
URL worked out; `chat.webURL` empty for `gitea` or `azure-devops` with a
chat tool on.

The watch's Deployment, with `hooks.enabled`, gets `HOOKS_URL` (the wakes
Service) and `POLL` 900 unless `watch.poll` is given, and its `env` refuses
`HOOKS_URL`. Its NetworkPolicy still lets nothing in; with
`watch.egress.enabled`, its egress lets it reach the doorbell's pods on
`wakes` too.

### GitHub's merge queue (step 4)

Read from GitHub's documentation on 2026-12-15 (Sources); nothing of it was
run against a repository with a queue, and what one must confirm is marked.

**What GitHub does.** A pull request added to the queue "is grouped into a
merge_group with the latest version of the base_branch as well as changes
from pull requests ahead of it". The group is a branch of the repository,
with the prefix `gh-readonly-queue/{base_branch}`, which a CI outside
GitHub "will need to update ... to run when [it] is pushed to". The
`merge_group` event, action `checks_requested`, names it:
`merge_group.head_ref` ("The full ref of the merge group."), `head_sha`
("The SHA of the merge group."), `base_ref` ("The full ref of the branch
the merge group will be merged into.") and `base_sha` ("The SHA of the
merge group's parent commit."); action `destroyed` says it ended, its
`reason` `dequeued`, `invalidated` or `merged`. "A merge queue will wait for
required checks to be reported before it can proceed with merging", for at
most its "Status check timeout", after which the group is removed, "Timed
out awaiting a successful CI result". A failing required check of
`main/pr-1` removes #1 and makes `main/pr-2` again. The ref's form after the
prefix, `gh-readonly-queue/BRANCH/pr-N-SHA`, is what `github.sh` already
holds a queue's `GITHUB_REF` to; GitHub's pages don't write it out.

**What a required status needs there**: the branch's required checks,
reported on the group's head, `head_sha`. GitHub's pages name two kinds of
status check, check runs and commit statuses, and say that required ones
"must pass"; that a commit status counts in a queue as it does on a pull
request isn't said in so many words. The CI recipe relies on it already
(pr-backtests.md, "A merge queue"); a real repository must confirm it. The
status is the one name a pull request's gets,
`lapilli/backtest[/KEY][ (into BRANCH)]`, so one branch rule holds both.

**Can the API tell the watch a group's base and head? Yes, both, to its
own token.**

- *The head*, by REST: `GET /repos/{owner}/{repo}/git/matching-refs/heads/gh-readonly-queue/BRANCH/`
  lists the queue's refs, each a `ref` with its `object.sha` and
  `object.type`. The ref is the event's `head_ref`, and its commit the
  event's `head_sha`, by the event's own words.
- *The base*, by GraphQL: `repository.mergeQueue(branch:)` ("The merge
  queue for a specified branch"), whose `entries` are `MergeQueueEntry`s
  with `baseCommit` ("The base commit for this entry."), `headCommit` ("The
  head commit for this entry."), `pullRequest`, `position` and `state`, one
  of `AWAITING_CHECKS` ("waiting for checks to pass"), `LOCKED`,
  `MERGEABLE`, `QUEUED` and `UNMERGEABLE`; and its
  `configuration.checkResponseTimeout` ("minutes to wait for a check
  response before considering it a failure"; GitHub answers seconds, seen
  on 2026-12-16). That `baseCommit` is the event's `base_sha`, and whether
  `headCommit` is the group's commit or the pull request's own, the
  reference doesn't say: to confirm, with a group first in a queue and one
  behind another, each beside its `merge_group` delivery. (A public queue's
  group, first in it, read on 2026-12-15: its `baseCommit` was the branch's
  commit and the sha in its ref's name, its `headCommit` the ref's commit.
  Groups behind another, on 2026-12-16, below: the same, with the group
  ahead's head for the branch's commit. The delivery is still to see.)

**So step 4 works by polling alone**, and the doorbell's `merge_group` is a
hint: it wakes the repository's round, and the round asks GitHub. Nothing of
the delivery but the repository's id is read, as for a pull request's; no
commit is ever taken from it (question 12). Without the doorbell, a group
waits for the next round, `POLL`.

**A round, for each branch of `QUEUES`** (a repository's setting in the
watch's file: branch names separated by spaces, each as `BRANCHES` takes
one, and among `BRANCHES` when that is set; none by default, so a
repository without it is asked nothing more, question 16):

1. **Asks the queue**: one GraphQL request, `POST GITHUB_API/graphql` (a
   server of one's own's `GITHUB_API`, `https://HOST/api/v3`, asks
   `https://HOST/api/graphql`), of a fixed query whose variables `jq`
   writes:

   ```graphql
   query($owner: String!, $name: String!, $branch: String!) {
     repository(owner: $owner, name: $name) {
       databaseId
       mergeQueue(branch: $branch) {
         configuration { checkResponseTimeout }
         entries(first: 100) { nodes { state baseCommit { oid } pullRequest { number } } }
       }
     }
   }
   ```

   The answer is kept to 1 MiB. `databaseId` must be the entry's `id`, as
   the list checks `base.repo.id`, or the repository's round ends (that
   `Repository` has `databaseId`: to confirm in the reference); a
   `mergeQueue` of null is no queue. Of each entry only `state`,
   `baseCommit.oid` (40 or 64 lowercase hex) and `pullRequest.number`
   (digits, 1 to 2^31−1) are read, each checked; an entry that fails a
   check is skipped, counted. Only `AWAITING_CHECKS` entries are taken.
2. **Asks the refs**: one REST request, the queue's prefix with its
   trailing `/` (so that `main/` isn't `main-2/`), its answer kept to 1 MiB
   and 1,000 refs. A ref is taken only of the form
   `refs/heads/gh-readonly-queue/BRANCH/pr-N-SHA`, N digits with no leading
   zero and SHA 40 or 64 lowercase hex, its `object.type` `commit` and its
   `object.sha` 40 or 64 lowercase hex.
3. **Pairs them by N.** A group is run when an `AWAITING_CHECKS` entry's
   pull request is N and exactly one ref that names N is at the entry's
   `headCommit.oid`: its head is that commit, its base the entry's
   `baseCommit.oid`. A ref of N at another commit (one left from an earlier
   group: a public queue held refs of no entry on 2026-12-15; a group made
   again while the old ref stands; or a branch someone pushed under the
   prefix, which GitHub allows, seen on 2026-12-16) is passed over. Of two
   or more at the entry's head, the one named `pr-N-BASE`, BASE the entry's
   `baseCommit.oid`, is taken: GitHub's, which can't be moved while queued,
   where a branch someone made can. With none of that name they run neither,
   said in the log, until one is gone. A ref with no such entry, or an entry
   with no ref at its head, waits.
4. **Keeps a group's record** as a pull request's, keyed by the
   repository, `q` and N, the group's head and the branch, in the same work
   directory, and looks a head it has no record of up as `look` does (`GET
   .../commits/{sha}/statuses`, its own account's). `RETRIES` and `STALE`
   hold as for a pull request's head. `ONLY_RULES` doesn't leave a group
   out: a group whose rules didn't change gets its success, as a CI job on
   `merge_group` has no `paths:` filter (pr-backtests.md).
5. **Supersedes** a group's run when its ref names another commit for N,
   when its entry is no longer `AWAITING_CHECKS`, or when its ref has been
   gone from two lists in a row (the `destroyed` event isn't read): `TERM`,
   as a pull request's run.
6. **Fetches** the group by its ref,
   `+refs/heads/gh-readonly-queue/BRANCH/pr-N-SHA:refs/watch/queue` (the
   name checked in 2, and a refspec of nothing else), with every bound and
   git setting of a head's fetch; the fetched commit must be the ref's
   `object.sha`. The base comes with it when it is an ancestor, the clone
   being whole; when it isn't, the run says so (7).
7. **Runs `github.sh` on its merge-queue path, exactly** as a CI job on
   `merge_group` runs it. An event file `jq` writes from the values checked
   in 1 to 3:

   ```json
   {"merge_group": {"head_sha": "HEAD", "base_sha": "BASE",
                    "head_ref": "refs/heads/gh-readonly-queue/main/pr-42-SHA",
                    "base_ref": "refs/heads/main"},
    "repository": {"default_branch": "main"}}
   ```

   and `GITHUB_EVENT_NAME=merge_group`, `GITHUB_EVENT_PATH` (that file),
   `GITHUB_REF` (the ref), `GITHUB_SHA` (the head) and `PR` (N), the rest as
   a pull request's run has them (`GITHUB_REPO`, `GITHUB_API`,
   `GITHUB_TOKEN_FILE`, `GITHUB_LOGIN`, `REPO`, `LAPILLI_SERVE`,
   `LAPILLI_SERVE_TOKEN_FILE`, `STATUS=true`, `STATUS_URL`, the repository's
   settings); never `GITHUB_BASE_REF`, `TARGET`, `TARGET_BRANCH` or
   `STATUS_SHA`, which `github.sh` refuses on that path. `github.sh` then
   holds the run to what it holds a CI's to (`GITHUB_REF` and `GITHUB_SHA`
   the event's, `PR` the ref's N), and `lib.sh` to its `ci_queue` checks:
   HEAD is the group's head, gates or not, and the base an ancestor of it;
   else the run is refused, its status a failure on the head, which the
   queue reads as it would a CI job's.
8. **The status** goes on the group's head, named as above, and **no
   comment** is posted: `post` says "a merge queue's run, of no pull
   request to comment on" and writes the report to the log, the watch's
   container's, each line prefixed with the repository's id and `qN`.

**The token** gains `merge_queues: read` (among an installation token's
permissions: "to manage the merge queues for a repository", `read` or
`write`), asked only when an entry has `QUEUES`: an App made without that
permission can't be given a token with it, and a watch without `QUEUES`
asks for what it asks now. Which permission GraphQL's `mergeQueue` is read
by isn't said: to confirm. The refs are the repository's contents, which
the watch reads already.

**The queue's settings**, which the docs give:

- *Status check timeout* longer than `POLL` (15 minutes with the doorbell,
  60 seconds without: the time to see a group) and `SERVE_WAIT` (30
  minutes: the time a run waits for serve) together: an hour, say. The
  watch reads `checkResponseTimeout` (in seconds, as GitHub answers it)
  and says in its log, once each time it changes, when it is shorter than
  that.
- *Build concurrency* (how many `merge_group` builds at once, 1 to 100) at
  most `PARALLEL`: the watch's entry holds three waiting backtests, and a
  group beyond them waits for a run to end.
- *Only merge non-failing pull requests* on, GitHub's default, for what
  pr-backtests.md says of `base_sha`: whichever base a group behind another
  gets, the branch's commit or the head of the group ahead, a pull request
  then merges only once its own group passed.

**A fork's pull request in a group** is backtested (question 17). Rule 3
keeps a fork's pull request from the watch until a maintainer pushes its
branch into the repository; a group is a branch of the repository, made by
GitHub once someone who may merge into it queued the pull request, which
the CI recipe already runs with the repository's secrets (pr-backtests.md,
"A merge queue"). A group also holds every pull request ahead of it, so a
rule that kept forks out of groups would hold every group behind a fork's
until the queue's timeout. `isCrossRepository` is therefore not read.

**What it costs**: two requests a queue a round, one GraphQL query (about a
point of an installation's 5,000 an hour, 50 more a repository past 20,
12,500 at most) and one REST request; and a backtest a group, as for a pull
request. Ten repositories with a queue each, at `POLL` 60, ask 600 points
and 600 REST requests an hour, far within either limit.

### Cost: requests and memory

**The history: nothing new.** The watch asks serve's port, which asks the
history as it asks it for a CI job's backtest: about one range query a
rule a day a side, a day's read at most (`chunks` in `internal/replay`):
ten rules that differ over 7 days, about 160 requests (backtests.md,
"Queueing and limits", "What it costs"), paced at the lane's share of
`--max-rate`, refused before it waits when it couldn't finish in
`--backtest-timeout` (`fits`). Memory is the lane's, as
[preflight.md](preflight.md) sizes it: a quarter of `--parallel` reads at
once, each `--max-samples` at most at 64 bytes a sample
(`prom.SampleBytes`); a day's read of a rule of 100 series at a minute's
step holds about 100 × 1,440 × 64 bytes, 9 MB. The watch doesn't change
what one backtest costs; it can only ask for more of them, within the
entry's 3 and 30 above.

**The host**, per round and per backtest, on GitHub:

| What | Requests | Rate limit |
|---|---|---|
| A round, a repository whose pull requests didn't change | one conditional list, a `304`, which doesn't count against the primary limit | 5,000 an hour an installation at least, up to 12,500 (15,000 on Enterprise Cloud) |
| A round, a repository whose pull requests changed | the list, a page a hundred open pull requests, 3 at most | the same |
| A head seen after a restart | `GET .../commits/{sha}/statuses`, once | the same |
| A token | one `POST .../access_tokens` an hour | the same |
| A backtest | comments listed (a page a hundred, `find_comment`), one comment posted or edited, two statuses (pending, then how it ended): about 5, 3 of them content-creating, 5 points each | 80 content-creating a minute, 500 an hour; 900 points a minute |

Ten repositories at `POLL` 60: 600 lists an hour at the worst, most of
them `304`; 30 backtests an hour (one entry's `hourly`) are about 150
requests, 90 of them content-creating, within 500. `PARALLEL` 3 keeps it
far from GitHub's 100 concurrent requests. A `403` or `429`
with `x-ratelimit-remaining: 0` ends the round until `x-ratelimit-reset`;
one with `retry-after` waits that long; one with neither waits a minute,
then backs off, as GitHub's page asks, warning that an integration that
goes on while rate limited may be banned. Git's fetches are git's
own traffic, not the REST limit; GitHub's REST page doesn't say how they
are limited.

The other hosts, from their pages, for step 2: GitLab.com's authenticated
API is 2,000 requests a minute a user in its current table, with lower
burst and sustained limits on Free (100 a minute, 5,000 an hour) and
Premium; Bitbucket Cloud's repository data is 1,000 an hour by default
(scaled up to 10,000 on some conditions) for the token's user, so ten
repositories listed every minute would take 600 of it: `POLL` 300 by
default there, said in its script's header; Azure DevOps throttles at 200
TSTUs in a sliding five minutes, what one list costs in TSTUs isn't
documented, and it answers with `Retry-After`; Gitea and Forgejo, run by
their users, document none. Whether Bitbucket, Azure DevOps, Gitea and
Forgejo answer a conditional `304` isn't in the pages read.

**The watch's own memory and disk**: `sh`, `git`, `curl` and `jq`, a few
MB a run beside git's own; a clone a repository in its work directory,
`MAX_CLONE_BYTES` at most each, the chart's `tmpSizeLimit` (2 GiB, as
`serve.changes.pullRequests`) over all.

**Bounds and options** (a setting each, read at start; the chart's values
under `serve.backtest.watch`):

| Setting | Default | Bound | |
|---|---|---|---|
| `POLL` | 60 s (300 on Bitbucket; 900 with the doorbell) | 30 s to 1 h | between lists of a repository |
| `PARALLEL` | 2 | 1 to 3 | runs at once (serve's 3 waiting an entry) |
| `MAX_PULLS` | 300 | 1 to 1,000 | open pull requests listed a repository a round |
| `STALE` | 45 m | `SERVE_WAIT` and more | a pending status of its own older than this is retried; the time between retries |
| `RETRIES` | 2 | 0 to 5 | a key's runs again that judged nothing |
| `MAX_CLONE_BYTES` | 1 GiB | | what a repository's clone may take; a head that doesn't fit is left |
| `BRANCHES` | every branch | | only pull requests into these |
| `DRAFTS` | true | | false leaves drafts out |
| `ONLY_RULES` | false | | true leaves out heads that change no rule's file, and sets them no status (so not with a required status, as pr-backtests.md says of a `paths:` filter) |
| `ONCE` | false | | one round, then exit (a CronJob, a test) |
| `STATUS_URL` | none | https | the status's link |
| `HOOKS_URL` | none | http or https, a host and a port | the doorbell's `/wakes`, asked every 2 seconds (step 3) |

### Fidelity: what is the same, what isn't, what isn't taken

- **The same, exactly.** What is replayed and how, what is judged and by
  what, the report and its summary line, the gates, what can't be
  replayed and how the comment says so: all serve's port's and the
  script's, unchanged. A pull request backtested by the watch and by a CI
  job through serve, at the same two commits, gets the same comment and
  the same status's state (the test that holds the two to each other).
- **The biggest risk: the commits compared aren't GitHub's merge.** The
  watch compares the pull request's own head with the branch it goes
  into from where they part, as a CI job that checks out
  `pull_request.head.sha` does. A repository moving to it from a job that
  checks out GitHub's merge (`refs/pull/N/merge`, a `pull_request` run's
  ref) gets the same rules changed, but each as the pull request wrote
  it, where the target changed the same file since, and the pull
  request's expectations, not the target's: a pull request branched
  before a budget changed is held to its own budget until it is rebased.
  Where a target moves fast the two disagree, and the comment doesn't
  say which it was; step 1 adds no line to it (a comment written by the
  same code). Taking GitHub's merge would mean believing a
  merge made in the background, of a base that moves (the reason the
  README refuses a merge checked out by name), so the watch keeps the
  pull request's own commit, and the docs say so.
- **Later, not otherwise.** A head is backtested a round after it is
  pushed (60 seconds, or a wake), then as serve's queue goes. A base that
  moves after it doesn't start another, as with CI.
- **A run whose head moved** is cancelled by the watch, its status a
  failure on a head no one reads; serve supersedes none of a plain
  token's, and the watch does it a round late at most.
- **Not taken**: forks (never); rules rendered from a chart or Terraform
  (`RENDER`), and promtool's scenarios (`PROMTOOL`), which run what a
  commit holds; GitLab's merge trains and Bitbucket's merge queues;
  GitHub's merge queue but for a repository's `QUEUES` (step 4). Each is
  said in
  [docs/limits.md](../limits.md) and the recipe's README.

## Entry point 2: a chat command

Rejected in full on 2026-12-14 ("The full form, rejected", below, every
reason kept). On 2026-12-15 the maintainer reopened question 8 and asked
for it to be built next. The narrowed form that follows answers each of
those reasons, and was decided on 2026-12-15, as proposed (question 11).

### The narrowed form

**Where it lives.** In `lapilli hooks`, on the same port and Ingress as the
deliveries, in the doorbell's pod: no token, no key, nothing of serve's,
and no route out, its NetworkPolicy letting nothing out. Off unless a
tool's secret file is given; each tool is a route of its own, which
doesn't exist without its file:

| Tool | Route | Flag (chart value) | How it is set up |
|---|---|---|---|
| Slack | `POST /v1/chat/slack` | `--slack-signing-secret-file` (`chat.slack.signingSecret`) | a slash command of an app of one's own, its request URL the route |
| Mattermost | `POST /v1/chat/mattermost` | `--mattermost-token-file` (`chat.mattermost.tokenSecret`) | a custom slash command, POST |
| Microsoft Teams | `POST /v1/chat/teams` | `--teams-token-file` (`chat.teams.tokenSecret`) | an outgoing webhook, called by `@`-mentioning it |

With any of them, `--external-url` (serve's) is required, and `--web-url`
for `gitea` and `azure-devops`. Slack's app mentions and Teams' bots are
not taken: each answers later, through the tool's API, which needs a route
out and a token.

**What it is asked, and what it answers.** The words after the command (in
Teams, after the mention: `<at>…</at>` and any other markup taken off, and
the entities `&amp;`, `&lt;`, `&gt;`, `&quot;` and `&nbsp;` read; how Teams
sends a link in that text: to confirm), 1,000 bytes at most:

- **(a) `backtest LINK`**, LINK a pull request's under `--web-url`, of the
  host's form: `https://github.com/OWNER/REPO/pull/N`;
  `https://gitlab.com/GROUP/…/PROJECT/-/merge_requests/N`;
  `WEB/OWNER/REPO/pulls/N` (Gitea, Forgejo);
  `https://bitbucket.org/WORKSPACE/REPO/pull-requests/N`;
  `https://dev.azure.com/ORG/PROJECT/_git/REPO/pullrequest/N`. Anything
  after N (`/files`, `?…`, `#…`) is ignored, and Slack's `<URL>` and
  `<URL|text>` are read as URL. The repository is matched with the file's
  `repository` (and `project`), letters' case ignored as the hosts ignore
  it, and a match is woken as a delivery wakes it, into the same set: the
  watch's 10 seconds hold. The answer is the same whether it matched or
  not: "Asked the watch to look at pull request #N's repository again: a
  head it hasn't backtested is backtested, and the pull request's comment
  and status say how it went. A head already backtested isn't run again:
  push a commit to ask again." Only N, digits, is repeated, and nothing
  says whether the repository is watched.
- **(b) `rule NAME`**, or one word that isn't `backtest` or `help`. A NAME
  of letters, digits and `_ . : -`, 1 to 200 of them, the first a letter, a
  digit or `_`, is answered "Rule `NAME` in Lapilli:" and a link to
  EXTERNAL/rules/NAME in the tool's explicit form (below), NAME escaped by
  `url.PathEscape` as serve's own links to a rule are (`/rules/{name...}`). Any other NAME is answered with serve's search
  page, "Search Lapilli's rules: EXTERNAL/search", with nothing of NAME in
  it. The doorbell doesn't know serve's rules: the link is made whether the
  rule is there or not, and the page, behind serve's sign-in, says.
- **`help`**, nothing, or anything else: a fixed text of the two forms and
  the host's address.

It computes nothing, reads nothing of serve's or the host's (it can reach
neither), and repeats nothing it was sent but N and a NAME of that
charset.

**Proof, by tool** (read on 2026-12-15):

- *Slack*: `X-Slack-Request-Timestamp`, digits, within 5 minutes of the
  doorbell's clock either way, and `X-Slack-Signature`, `v0=` and the hex
  HMAC-SHA256, keyed by the signing secret, of `v0:`, the timestamp, `:`
  and the raw body; compared with `hmac.Equal`. The body is read first, as
  the signature is over it. The deprecated verification token isn't read.
  A verified request with `ssl_check=1` gets an empty 200 (whether Slack
  signs that request isn't said: to confirm; unsigned, it is refused).
- *Mattermost*: the command's token, a static secret, in an `Authorization`
  header (its page says a bearer token, and its example writes `Token`:
  either word is taken), compared in constant time before the body; a
  `token` field in the body, where there is one, must match too. No
  timestamp.
- *Teams*: `Authorization: HMAC` and the base64 HMAC-SHA256 of the raw body,
  keyed by the outgoing webhook's security token base64-decoded, compared
  as bytes in constant time. The body is read first. No timestamp, and the
  token doesn't expire.

**At once, never later.** The answer is the response to the request: Slack
wants it within 3,000 milliseconds, Teams within five seconds, and
Mattermost states no limit. No `response_url` is used and nothing is posted
later, nor could be: the pod has no route out. An answer takes no I/O but
the secret file's read and the wake's set.

**Who sees the answer.**

- *Slack*: `{"response_type": "ephemeral", "text": …}`, shown "only to the
  user who triggered" it.
- *Mattermost*: `{"response_type": "ephemeral", "text": …}`, the user alone.
- *Teams*: `{"type": "message", "text": …}`. An outgoing webhook's answer
  appears "in the same reply chain as the original message", in a channel
  (outgoing webhooks work in public channels only): everyone in the
  channel reads it, as they read the question (that nothing narrows it: to
  confirm). No answer holds more than the asker wrote (N, NAME) and serve's
  address, so all three tools get the same answer, and Teams' channel is
  shown nothing it didn't have.

**Identity.** The chat user's id (Slack's `team_id` and `user_id`,
Mattermost's `user_id`, Teams' `from.id`) keys that user's rate and goes in
the log line. It is never mapped to serve's roles, never looked up, and
changes no answer: everyone asking gets the same.

**Bounds.**

- The body: 64 KiB at most (Slack's and Mattermost's a form, Teams' an
  activity of JSON), within the port's 20 seconds, among the doorbell's 4
  bodies at once.
- Answers: `--chat-rate` a second in all (5, and 10 at once) and one a
  second a chat user (3 at once), in a table of 4,096 users. Past either,
  or for a user new to a full table, a fixed "busy" answer, a 200, which the
  tools show as an answer rather than an error. Counted by the clock
  given, so tested by counts.
- A wake from a chat is a wake: the watch's once in 10 seconds a repository
  holds, whoever asks.
- Escaping: an answer's text is fixed but for N (digits), NAME (in a code
  span, so that its `_` isn't read as emphasis; the charset has no
  backtick) and a URL made of `--external-url` (checked at start: https, a
  host, no path, query, fragment or credentials, and no `<`, `>`, `|` or
  space) and the escaped NAME. For Slack's mrkdwn, the fixed text's `&`,
  `<` and `>` are written `&amp;`, `&lt;` and `&gt;`, and the link
  `<URL|text>`; for Mattermost's and Teams' Markdown, `[text](URL)`, never
  the URL bare (2026-12-15: a bare link loses a trailing `.`, `:` or `_` to
  the tool's autolinker, so that `rule cpu_high.` linked to
  `/rules/cpu_high`). The JSON is written by `encoding/json`.

**What it must never do.** Approve, apply or propose a change (a person
approves, in a browser: data.md); post what the asker's role couldn't see;
say anything of serve's history, not even counts; run PromQL; post later,
or anywhere but its answer; map a chat user to a role; fetch, follow or
repeat a URL it was sent.

**What it is worth**: from where people talk about a rule, a link to the
page that answers its question; and a way to ask the watch to look again
when a delivery was lost; both behind serve's own sign-in or the host's.
The full form's last paragraph says a chat tool's saved link could make
such a reply with no Lapilli code. What the code adds is the name escaped
into serve's path, a link checked against the host, and the wake, which
only the doorbell can give.

### The full form, rejected (2026-12-14)

**Rejected: not worth building.** What it would be, and why not:

Someone types `/lapilli backtest https://github.com/example/rules/pull/42`
in Slack (a slash command, or `@lapilli` in an app mention), or its like
in Mattermost (a custom slash command) or Microsoft Teams (an outgoing
webhook, or a bot), or asks for "`HighErrorRate` with `for: 10m`", and the
answer comes back in the channel.

**Proof of the request**, as each says:

- *Slack* signs every request: `X-Slack-Signature` is `v0=` and the hex
  HMAC-SHA256, with the app's signing secret, of `v0:` and
  `X-Slack-Request-Timestamp` and `:` and the body, the timestamp within
  five minutes of the receiver's clock. The body must be read to check
  it. The old verification token is deprecated.
- *Mattermost* signs nothing: each request carries the command's token, a
  static secret, for the receiver to compare.
- *Teams' outgoing webhook*: `Authorization: HMAC` and the base64
  HMAC-SHA256 of the body with the webhook's security token, which
  doesn't expire; scoped to a team, public channels only. *A Teams bot*:
  a JWT from the Bot Connector, issuer `https://api.botframework.com`,
  audience the bot's app ID, keys from Bot Framework's OpenID metadata,
  and a `serviceUrl` claim to match.

**Who may ask.** Serve's roles come from its sign-in (`--viewers`,
`--editors`, `--admins`, `--approvers`, a group, `*@DOMAIN`, a role given
in the UI: `roles.go`), each naming a person as serve's identity provider
says them, an email only where the provider says it is verified
([signin.md](signin.md), "Who comes in"). A chat command names a chat
user: Slack's `user_id`, whose email `users.info` gives only with
`users:read.email`, and not always; Mattermost's
`user_id` and `user_name`; Teams' account ids. Mapping one to a role is
taking the chat tool's word for an email in place of the provider's, and
Slack's shared channels hold people of other organisations. It would be a
second sign-in, weaker than the first.

**Three seconds, and later.** Slack wants a slash command acknowledged
within 3,000 milliseconds (an app mention's event, a 2xx within three
seconds, else three retries); a backtest under a quota takes minutes
(backtests.md, "What it costs": some 12 to 21 in its example), so the
answer would go later to `response_url` (Slack's page read doesn't say
for how long it is good; Mattermost's takes five more messages within
30 minutes), past `--backtest-timeout`'s 15 minutes at times. Teams'
outgoing webhook must answer within five seconds and no later answer is
documented: a bot only.

**Rate limits.** Slack posts about one message a second to a channel;
serve's lane runs one backtest at a time, and MCP already counts an
agent's tries and the time they hold the comparison (15 minutes in the
last hour, [mcp.md](../mcp.md)). A chat command would need counting of
its own, by chat user.

**What it must never do.** Approve, apply or propose a change (a person
approves, in a browser: data.md); post what the asker's role couldn't see;
say anything of serve's history but counts.

**Why not.** Each thing it would answer has a place already, with serve's
own sign-in:

- *A pull request*: the watch (or the CI job) comments on it, and its
  readers are the repository's.
- *A rule as it would be changed*: the rule's page, "Number and for"
  (`?tab=sweep`, [servequestions.md](servequestions.md)), and a
  proposal's backtest, where the change is made and approved.
- *From a chat*: MCP's `compare` (a sweep among its asks), `incident` and
  `test_expectation`, for an agent acting for a signed-in person, which
  chat tools' own agents can call, counted and bounded, and gated by
  `--mcp-compare`.
- *From an alert*: the link from each notification to its firing that
  another Run designed ([firinglinks.md](firinglinks.md)), which keeps the verdict a signed-in person
  leaves, and puts "Buttons that answer in the notification itself" in
  what stays out: "the answer would come from the tool, not a signed-in
  person".

What a chat command adds is a reply in a channel, which is the harm: rule
names, thresholds, incident ids and firing counts, kept by the chat tool
and read by everyone in the channel, guests and other organisations'
people among them, where serve shows them only to its roles, and a door
for PromQL that reads serve's history "a count at a time"
(backtests.md, "What the pull request's PromQL can do") to whoever the
mapping lets in. The only form that would hold is a reply that is a link
to serve's page for the question, which computes nothing and shows
nothing; it needs no Lapilli code (a chat tool's saved link or workflow
makes it).

## Security: as an attacker reviews it

### The watch

**What can someone send before they prove who they are?** Nothing: it
listens on nothing. Everything it reads it asks for, over https, of the
API and the git host it was given, with its own token.

**What it reads, and who chose it.** The host's answers are the host's,
but much in them is chosen by whoever opened a pull request, a fork's
author among them: a title, a branch's name, a body. The watch reads seven
fields (step 3 of the round), each checked to its form before it is used,
none evaluated by a shell (each is a variable's value, quoted, or a JSON
value `jq` writes); it follows no URL a host gives (pages are asked by
number, as the recipes ask), and the clone's URL is the configuration's.
A field that fails its check skips its pull request, counted; its value
isn't logged.

**What a pull request can make it do.** Only a pull request whose head is
in the repository, by someone who may push to it:

- *Run its PromQL with serve's access*, within the port's bounds: the
  same as a CI job's through serve, and no more (each selector one
  metric's, `rules.Wide`; 8 days back at most, `rules.Reach`; 50 rules; the
  entry's hour).
- *Be fetched*: git's objects, checked (`transfer.fsckObjects`), no
  submodule, no hook, no work tree, https only; each fetch held to what is
  left of `MAX_CLONE_BYTES` while it runs. Someone who can push can push a
  head that doesn't fit: it is left and said, and costs its own pull
  request alone.
- *Be backtested again and again*, a push a head: the entry's 3 waiting
  and 30 an hour, then 429; the watch runs the oldest first, a repository
  at a time, so one repository's pushes wait behind the others'. Each new
  head cancels the last's run.
- *Never run code*: `RENDER`, `RENDER_PREPARE` and `PROMTOOL` are refused
  in the configuration; no file of a commit is executed, sourced or read
  as configuration by the watch.
- *Never change its settings*: they are the watch's file, not the pull
  request's pipeline.

**A fork's pull request** makes it read a line of a list: kept out by the
head's repository before anything is fetched (tested), never by a check
that can fail open.

**What it holds, and where it goes.**

- *The App's key*: a file from a Secret mounted in the watch's container
  alone, not in `lapilli hooks`' nor serve's; used by `openssl` by its
  path; never in argv, the environment of a script, a log or an error. It
  mints tokens with every permission the App has on every repository it is
  installed on: whoever steals it has that, until it is revoked (a key
  doesn't expire; an App may have up to 25, for rotation). Keep the App's
  permissions to the table's and its installation to the watched
  repositories.
- *The installation token*: narrowed to the configured repositories and
  the table's permissions, an hour long, in a file of mode 0600; given to
  the script as `GITHUB_TOKEN_FILE`, and to git by a credential helper that
  reads the file, never in a URL or argv.
- *Serve's plain token*: a file, sent on curl's stdin by the script
  (`serve_ask`), as now. Whoever steals it backtests as the watch's entry
  until it is rotated (backtests.md, "A plain token").
- The script runs with `env -i` and what it reads: the key's path isn't in
  its environment.

**Where the names they choose end up.** The repository's `OWNER/REPO` is
the configuration's, checked as the script checks `GITHUB_REPO` (letters,
digits and `. _ -` on each side of one `/`), and goes into API paths; the
branch it goes into, the host's word but chosen by whoever may push a
branch, checked, into the status's name and a refspec, as above; the number
and the head, digits and hex. In the log, a line a run: the repository's
id, the number, the head, how it ended; never a title or a branch's name.
The comment is the script's, and what serve's report holds passes
`report_of_serve`'s filter, line by line, as now.

**A required status.** Anyone with push access can set a commit status of
any name; a branch rule that requires `lapilli/backtest` by name alone is
passed by a status a pusher sets on their own head, from their own account
or a workflow of theirs. GitHub lets a required check name the app expected
to set it: "If the status is set by any other person or integration,
merging won't be allowed" (branch protection); rulesets do the same and add
that the app "must have recently submitted a check run", which a commit
status may not count as: to confirm on a real App. Where it holds, the
watch as an App makes the gate stronger than a CI job's, whose workflow a
pull request can change. The docs say to require it so.

**A serve that lies.** The script trusts serve's summary line for the
gates and the status, as it does in CI: a stolen serve could pass every
backtest. That is serve's port's trust, unchanged; the watch adds none.

**Reviewed**: the round's reads and checks (`list_open`, the fork check,
`head_done`), the fetch and its git settings, the token's minting and
files, the script's environment, the supersede and its signals.

### The doorbell (`lapilli hooks`, step 3)

**Before they prove who they are**: the request line and headers, 16 KiB
in 10 seconds; where the host sends a header token (GitLab's secret token,
Gitea's and Forgejo's `Authorization`, Azure DevOps' basic
authentication), nothing more until it matches. Where the proof is a
signature over the body (GitHub, Gitea's and Forgejo's secret, Bitbucket,
GitLab's signing token), the body is read first: 1 MiB at most, within the
request's 20 seconds, four at once (deliveries; chat has four of its
own), each read within 5 seconds of its taking its place, then one
HMAC-SHA256. That is what anyone who reaches the port can make it do:
hold the four places for 5 seconds at a time, again and again, so that a
true delivery is dropped as `busy` (202, its pull request waiting for the
next round; a body cut by the deadline is a dropped delivery too, 202 and
`busy`, not 400). It was 503 for a trickled body of 20 seconds, which a host
counts as a failure. It is the reason the header token is advised where a
host has one. It can't be bounded by the sender's address: behind an
Ingress every request comes from the controller, and `X-Forwarded-For` is
the sender's to write, so the doorbell has no limit keyed on either; an
Ingress that buffers a request's body before passing it on (ingress-nginx
does by default) is what keeps a slow sender off the places.

**What a verified delivery can make it do**: wake one round for one
repository the watch already watches, which the watch takes at most once
in 10 seconds: one list request more (a `304` on GitHub when nothing
changed). It names no pull request, commit, branch or URL that anything
uses. A replayed delivery (no proof but GitLab's signing token has a time
in it) does the same, and nothing else. A stolen secret is worth that, and
the doorbell holds nothing else.

**What someone who may open a pull request can make it do.** A fork's
author on a public repository sends no delivery, but has the host send one
for each push. Where the delivery says the pull request is a fork's, it is
dropped; where it doesn't (Azure DevOps, and the hosts where the field is
to confirm), the 10 seconds hold: 360 lists of that repository an hour at
most, which on GitHub count against the installation's limit, as they
aren't `304`s. The watch's handling of a rate limit (`limited`) would then
pause it, the other repositories with it, until the reset: a delay, never
a wrong status.

**What it holds**: the webhook's secret, and the chat tools' when enabled,
files in a pod of its own. No token, no key, and no route out: its
NetworkPolicy lets in deliveries from `from` (the Ingress's controller),
`GET /wakes` from the watch's pod and metrics from `metricsFrom`, and lets
nothing out, DNS included.

**`/wakes` has no token.** Inside the cluster, only the NetworkPolicy
keeps it to the watch. Where the network doesn't enforce one, any pod can
ask it, and gets the ids (not the names) of the watched repositories that
had a delivery since the last ask, and the power to take those wakes
before the watch does, delaying them to the next round. It can't add a
wake. The chart's README says so. A token would be one more Secret, shared
by two pods, for that alone (question 15).

**What it can make the watch do**, taken over whole (or with `/wakes`
answered by someone else, where the network lets them): give ids, of which
the watch takes only those it watches, each at most once in 10 seconds,
from 64 KiB of answer at most, compared byte for byte and never evaluated:
a repository listed every 10 seconds in place of every `POLL`.

**Where names end up**: a repository's id, in the forms above, in the set,
the answer and the log, only when the file names it; the host's delivery
id, 64 characters of `[0-9A-Za-z_-]` at most, in the log, under `delivery`
where a proof covers it (GitLab's signing token signs `webhook-id`) and
under `delivery_header` where none does (GitHub's `X-GitHub-Delivery`,
Bitbucket's `X-Request-UUID`, Gitea's and Forgejo's, and Azure DevOps'
body field): that is the sender's claim, as a replayed delivery can carry
any id of the charset; nothing else of a payload is kept or said.

**Answers**: 401 with no word of which check failed; 202 for every delivery
verified, and for one dropped past the body's size (`too_large`) or the
reads at once (`busy`), except Azure DevOps', 503 with `Retry-After: 1` for
those two, and for a body cut by the read deadline; 415 for a body that
isn't JSON; 403 with an `Origin`. Chat: the busy answer, 200, past its own
reads at once, 413 past 64 KiB.

**The biggest risk**: a port on the internet that reads up to a mebibyte
before it knows who sent it (four at once, 5 seconds each), with a parser of JSON behind
the signature. It is bounded in size, number and time, the parser is
`encoding/json` into a struct of three fields, each host's check is fuzzed,
and the worst it can do is delay wakes to the next round.

### The merge queue (step 4)

**What is believed, and from whom.** A group's head is its ref's commit as
GitHub's REST API says it now, and its base the entry's `baseCommit` as its
GraphQL API says it now, both asked with the watch's own token over https;
the doorbell's `merge_group` delivery says only which repository to look
at. This replaces the accepted text's plan of taking both commits from the
signed delivery, with which a stolen webhook secret could have named a
base: a stolen secret now wakes a round, as for any delivery (question
12).

**The status is a gate that merges the branch.** A success on a group's
head lets the queue merge it, so what it judged must be the queue's
change:

- the head is the commit fetched by the queue's ref, checked to be the
  ref's `object.sha`, and the script holds HEAD to it, gates or not;
- the base must be an ancestor of the head (`lib.sh`'s `ci_queue` check),
  or the run is refused, its status a failure;
- one ref of N and one `AWAITING_CHECKS` entry of N, or nothing is run;
- a group made again, or ended, supersedes its run;
- the run is given `FAIL_ON_ERROR=true` whatever the entry says, and a
  repository with `QUEUES` and `FAIL_ON_ERROR` false is refused when the
  file is read: a backtest that failed without failing the job would give
  the head a success, which the queue merges on (a pull request's is looked
  at again, a group's isn't);
- the groups are first in the list the watch starts runs from, before every
  pull request, and a pull request whose head is a listed group's head is
  left out, so that its run can't take the group's status name (second
  review, below).

If GitHub's `baseCommit` isn't the event's `base_sha` (to confirm), a group
is judged from another ancestor than a CI job's would be: of more pull
requests (the branch's commit) or of fewer (the head of the group ahead),
never of another history. With "Only merge non-failing pull requests" on,
as the docs say to keep it, a pull request merges only once its own group
passed, either way. **This is step 4's biggest risk**: a gate that merges,
judged on a diff GitHub's pages don't pin down; a group behind another,
against its delivery, is the first thing a real account must check.

**Someone who may push** could push a branch under `gh-readonly-queue/`,
if GitHub lets them (it doesn't say). It is run only as the one ref of an N
whose entry waits, and its status goes on its own commit, which the queue
doesn't read; beside GitHub's ref, neither runs, and the group waits out
its timeout: a delay the pusher could cause by pushing to the branch
anyway.

**A fork's pull request in a group** has its PromQL run with serve's
access, within the port's bounds, once someone who may merge queued it: as
the CI recipe runs it in the repository's context, and as rule 3 takes a
branch a maintainer pushed (question 17). The status's description, which
its author can read on the group's head, says what a CI job's says.

**What the API's answers hold, and where it goes**: three fields of an
entry, a ref's name and two of its object's fields, each checked to its
form before it is used; the GraphQL query fixed, its variables written by
`jq`; the ref's name in a refspec only once it matched the queue's form for
a configured branch; no URL of an answer followed; nothing of an answer
logged but N and the commits.

**The token's one more permission**, `merge_queues: read`, asked only with
`QUEUES`: what a stolen installation token gains by it is reading the
queue.

### The chat command

As an attacker reads the narrowed form:

**Who can reach it**: anyone who reaches the Ingress, as for deliveries.
Before they prove who they are: Slack's and Teams' body, 64 KiB, among the
chat command's four at once (apart from the deliveries'), each read within
5 seconds, then one HMAC; Mattermost's header token, before any body.
The routes of a tool not enabled don't exist (404).

**With a stolen secret or token** (a Slack app's signing secret, a
Mattermost command's token, a Teams webhook's security token, which
doesn't expire): requests that verify, from anywhere. Each answer goes back
to the requester, not into a channel (there is no route out to post); a
watched repository woken, at most once in 10 seconds of the watch; serve's
address learnt. Rotate the secret: its file is read for each request.

**A replay**: Slack's within its five minutes, Mattermost's and Teams' at
any time. It gets the answer it got, and wakes what it woke, bounded as
above.

**Someone in the workspace**, or in a channel shared with another
organisation (Slack's shared channels hold people of other organisations;
whether they may run another's slash command is the tool's setting), who
may run the command: asks (a) of any pull request's link, which wakes a
watched repository and says nothing of which are watched, the answer being
the same; and (b) of any name, which links to serve, where they must sign
in. Their rate is their user's, then everyone's, then the 10 seconds a
repository. They learn serve's address.

**Lapilli's voice in a channel: the biggest risk.** Teams posts the answer
where the channel reads it, under the webhook's name; Slack and Mattermost
show it to the asker alone. Whatever an answer repeats, Lapilli says, so
it repeats only N (digits) and a NAME of `[A-Za-z0-9_.:-]` in a code span,
and links only to `--external-url`, checked at start, never to a URL it was
sent. A NAME such as `..` can't make the link leave serve's rules (a NAME
starts with a letter, a digit or `_`). No markup of the asker's survives:
the charset holds none.

**What it has to give**: nothing of serve's (no route, no token), nothing
of the host's, no PromQL, no counts, no role. That is the bound the full
form lacked: its review "would start where this one ends: a body read
before the signature (Slack, Teams), or a static token in every request
(Mattermost); a person's identity from a chat tool in place of serve's
sign-in; PromQL of the asker's run with serve's access; and what it
answers kept by the chat tool, readable by whoever is in the channel". The
first two remain, bounded as above; the other three are gone.

**What it must never do**: as "The narrowed form" says; the review holds
the code to it (no client of any kind in `internal/hooks` or the command;
no answer but the HTTP response).

## Where it plugs in

- **`recipes/watch/`** (new in step 1): `lib.sh`, the loop and the round,
  host neutral, sourcing `../backtest/safe-path.sh` as the backtest
  scripts do; `github.sh` (step 1) defining `watch_token`, `list_open`,
  `head_done`, `head_ref` and `drive` (the backtest script's variables);
  `gitlab.sh`, `gitea.sh`, `bitbucket.sh`, `azure-devops.sh` (step 2);
  `README.md`. One script a host, as `recipes/changes` has. Step 3 adds
  `HOOKS_URL` and the wake to `lib.sh`; step 4 adds `QUEUES`, `list_queue`
  and `drive_queue` to `github.sh`, and a group's records to `lib.sh`.
- **`recipes/backtest/`**: `status-words.sh` (new), the status's name and
  the descriptions of a run that judged nothing, which the watch sources;
  `lib.sh` holds the same lines between markers rather than sourcing the
  file (as built: a repository's copy of the recipe, and the runners'
  templates, keep their three files; `TestStatusWordsInLib` keeps the two
  the same); nothing else of it changes. Steps 3 and 4 change nothing in
  it: step 4 drives `github.sh`'s merge-queue path as it is.
- **`lapilli serve`**: nothing. The port (`BacktestHandler`, `postBacktest`,
  `who`, `plainTokens`), the lane (`backtestlane.go`) and the ledger's
  `backtests` table take the watch as one more plain token.
- **The chart**: `serve.backtest.watch` (enabled, `host`, `image`, the
  App's `clientId`, `installationId` and `keySecret`, or `tokenSecret`;
  `serveTokenSecret`, one of `serve.backtest.tokens`; `repositories`;
  `poll`, `parallel`, `resources`, `tmpSizeLimit`): a Deployment of one
  replica, `strategy: Recreate`, `FULLNAME-backtest-watch`. Serve's own
  NetworkPolicy lets the watch's pod reach the backtest port, as it lets
  the job of `serve.changes.pullRequests` reach the jobs port
  (`templates/networkpolicy.yaml`); a policy of the watch's own lets
  nothing in, and, as `serve.networkPolicy.egress` does for serve, lets
  out DNS, serve's pods and what its `egress.to` names (the host, as an
  `ipBlock`: a NetworkPolicy names no host by name).
  `charts/sync-recipes.sh` copies `recipes/backtest` and `recipes/watch`
  too (a test holds the copies). The trust entry is the operator's, in the
  trust file, as every entry is. Step 3 adds `serve.backtest.hooks`
  (`values.yaml`; `templates/backtest-hooks.yaml`, new, with its
  Deployment, two Services, Ingress and NetworkPolicy; the watch's
  `HOOKS_URL`, `POLL` and egress in `templates/backtest-watch.yaml`; fills
  and guards in `_helpers.tpl`; the README).
- **`cmd/lapilli`** (step 3): `hooks.go`, the command and its flags, and
  its case in `main.go`'s `run`, `help` and `usage`
  ([commands.md](../commands.md) written by `TestCommandsDocumented
  -write-docs`, its list in `commands_test.go`); **`internal/hooks`**
  (new): each host's check, the chat command's checks and answers, the
  wakes' set and the repositories' file, as functions of a request, a
  secret and a clock, fuzzed ("The interfaces, fixed", below).
- **Docs**: [pr-backtests.md](../pr-backtests.md) gets "Without a CI job",
  and in step 3 the doorbell and the chat command there, in step 4 the
  watch's way in "A merge queue"; `recipes/watch/README.md`; the chart's
  README; ROADMAP's "Pull request backtests"; [limits.md](../limits.md);
  CHANGELOG's Unreleased.

## What stays out

- Serve receiving webhooks, holding a host's token or key, or sending to
  a host.
- A `lapilli` command that writes comments or statuses.
- Forks' pull requests.
- `RENDER`, `RENDER_PREPARE` and `PROMTOOL` in the watch.
- Settings read from a pull request (a file in the repository read from
  the commit it goes into is question 5, not step 1).
- Check runs: commit statuses on every host, as the recipes set them
  (ROADMAP, "Pull request backtests").
- A chat command that computes, reads serve or the host, answers later or
  elsewhere, or maps a chat user to a role: the full form, rejected.
  Slack's app mentions and Teams' bots, which answer through the tool's
  API.
- A commit, a branch or a pull request taken from a delivery or a chat
  message: each says which repository to look at, and no more.
- A doorbell or a merge queue for hosts the watch doesn't drive
  (Bitbucket Data Center, Gerrit); Bitbucket Cloud's merge queues, which
  Pipelines run; GitLab's merge trains.
- A watch of repositories the configuration doesn't name: no
  organisation, group or workspace whole, as no trust entry trusts one
  (backtests.md, open question 6).

## Where it meets other work

- **CI runners that aren't a host's own** (`docs/design/runners.md`, a
  sibling task): a Jenkins or other runner runs the CI recipe in its job;
  the watch is for a repository with no job at all. Both reach serve's
  port with a plain token. A team uses one or the other for a repository's
  `lapilli/backtest`.
- **New code hosts** (`docs/design/codehosts.md`, a sibling task:
  Bitbucket Data Center, Gerrit): each host a backtest script takes is a
  host the watch can drive, by a `recipes/watch/HOST.sh` that lists its
  open changes and sets that script's variables. Gerrit's changes and
  patch sets, and its votes in place of statuses, are that note's to
  say; the watch then needs `list_open` and `head_done` of them. The
  doorbell (step 3) and step 4 take neither until the watch drives it;
  Data Center's merge queue, whose required builds an external status
  takes part in, would then be the place for a step 4 of its own.
- **Rendered-rule changes** ([rendered-changes.md](rendered-changes.md),
  proposed, another Run): rules rendered from a chart are backtested by
  the CI recipe with `RENDER`, never by the watch, which runs nothing a
  commit holds; a change serve proposes to such rules opens its pull
  request by `recipes/changes`, which the watch then backtests like any
  other, of the rule files the repository keeps.
- **Firing links** ([firinglinks.md](firinglinks.md)): a notification's
  link to its firing, where a signed-in person leaves a verdict. The chat
  command answers no question about an alert, and links a rule's name to
  serve's rule page; firing links keep "Buttons that answer in the
  notification itself" out, as the chat command keeps out answering for
  a person.

## Alternatives

- **The CI recipe as it is**: a workflow file a repository. What the
  watch saves.
- **A host's CI started by the watch** (GitHub's `repository_dispatch`, a
  pipeline trigger token): still a CI configuration and a runner.
- **Serve's port takes webhooks**, its queue as the doorbell: serve gets
  a port on the internet and a secret, and still needs a recipe with the
  host's token to fetch and comment.
- **A watch of its own in Go, in Lapilli's image**: weighed in (b) and
  rejected (a second writer of the comment and the status; a host's key in
  the `lapilli` binary).
- **Reading trees through the hosts' APIs, not git**: five tree APIs
  (GitHub's trees and blobs, GitLab's repository tree, Bitbucket's `src`,
  Azure DevOps' items, Gitea's contents), each with its own paging and
  limits, where git reads all five the one way the recipes already read
  commits.
- **A CronJob, not a loop**: no state kept, so every round asks each open
  pull request's statuses again (20 open pull requests every two minutes
  are 600 requests an hour a repository), and a run in progress can't be
  superseded. `ONCE=true` keeps it possible.
- **GitLab's external status checks** (an external service told of a merge
  request, which answers pass or fail through the API; not read for this
  note): GitLab's alone, so not taken (ROADMAP, "Not planned"); a commit
  status is what each host has.

## Tests

Step 1, in `cmd/lapilli` beside the backtest recipes' tests, with their
stand-ins (`commentHost`, `serveStandIn`, `prRepo`, `needRecipeTools`),
under `sh` and `dash`, no wall clock (rounds counted, `ONCE=true` and a
round counter, never a sleep's length):

- A stand-in GitHub: the pulls list with an `ETag` and `304`, a head's
  statuses, and `POST /app/installations/ID/access_tokens`, which
  verifies the JWT with the
  test's public key and holds the body's `repository_ids` and
  `permissions` to the narrowed ones; and git over http on loopback, the
  test's bare repository served by `git http-backend` through Go's
  `net/http/cgi`, which records each request's `Authorization`.
- A new head: one run, the comment and the status as `github.sh` run as
  GitHub Actions writes them for the same commits (held to each other).
- The same head next round: nothing asked but the list (a `304`).
- A fork's pull request, one whose `head.repo` is null, one into a branch
  `BRANCHES` doesn't name: nothing fetched, nothing posted, a count logged.
- A head that moves while its run waits: the run sent `TERM`, serve's
  stand-in sees the `DELETE`, the new head backtested.
- A base changed: backtested again, the status `(into BRANCH)`.
- After a restart (its record gone): a success or failure of its own
  that judged is done; a pending older than `STALE`, a status of that
  name of another account, `status_died`'s failure and a success that
  says "the backtest failed" are run again, the last two `RETRIES` times
  at most.
- Each field the round reads, given otherwise (a number with letters, a
  head of 39 characters, a branch with a space, a `;`, a `$(`, a line
  break): the pull request skipped, nothing of it in a command, a URL or
  the log.
- The token: minted with ten minutes left, not before; never in argv
  (each `curl` and `git` the recipe runs is a shim of the test's, which
  records its argv and environment), the key's path in no script's
  environment.
- `RENDER`, `RENDER_PREPARE`, `PROMTOOL` in the configuration refused at
  start; a configuration past its size or its 100 repositories refused.
- A `403` with `x-ratelimit-remaining: 0`: the round ends, nothing more
  asked until the reset the stand-in gave.
- The chart: the Deployment, the Secrets mounted in the watch's container
  alone, the NetworkPolicy, `image` required, an unknown `host` refused,
  `repositories` empty refused (`chartwatch_test.go`, as `chartbacktest`).

Step 3, lane G (`internal/hooks`, `cmd/lapilli/hooks_test.go`), with no
wall clock: the clock given, counts, never a sleep's length.

- Each host's check against deliveries made in the test, with a known
  secret, by the host's documented algorithm written again in the test
  (not by the code under test): GitHub's `sha256=`; GitLab's signing token
  (`whsec_`, one right `v1,` among several) and its secret token; Gitea's
  and Forgejo's headers (one, the other, both, and both with one wrong,
  refused); Bitbucket's `sha256=`; Azure DevOps' basic authentication.
  Each kind taken gives its id in the watch's form (Bitbucket's and Azure
  DevOps' upper case lowered); each kind not taken, a fork's (and one
  whose head's repository is null or missing), an id the file doesn't
  name, and a body that isn't JSON give `Ignored` and a 202.
- Every byte of a signature, and every byte of a small body, changed in
  turn: refused. A signature of another length, empty, given twice, or of
  another prefix (`sha1=`, `v2,`): refused.
- A header token that doesn't match: refused, with nothing of the body
  read (a reader that counts).
- GitLab's signing timestamp: 300 seconds either way of the clock given
  taken, 301 refused, not digits refused.
- A body past 1 MiB: 202, counted `too_large` (Azure DevOps': 503). A fifth
  delivery at once, the four held by readers that block until the test lets
  them go: 202 counted `busy` (Azure DevOps': 503); a fifth chat request:
  200 with the busy answer, counted in its own metric; chat and deliveries don't share places;
  four trickled bodies end by their read deadline, whose places are then
  free (counted, not timed). An
  `Origin`: 403. Another method or path: 405, 404. A form-encoded body: 415.
- `/wakes`: ids in the order kept, each once, `\n` after each, emptied by
  the answer, its headers as fixed; two asks at once share none; no more
  ids than the file names.
- The file: the watch's tests' files read the same (each id byte for byte
  as the watch writes `$work/eI/id`, held to it by running the host's
  `entry_check` on the same file in the test); one the watch refuses,
  refused; SIGHUP (sent to the process in the test) re-reads it, a bad one
  leaving the last.
- Fuzz tests of each host's check, the wakes' set and the file's reader:
  no panic; nothing taken without the right proof (a fuzzed body under
  another's signature); no id given out of the forms above.
- The command: flags refused as documented (a secret file under 32 bytes, a
  `--web-url` missing for `gitea`, a chat tool without `--external-url`, an
  `--external-url` with a path); a secret file rewritten between two
  requests, taken by the second; no secret in the log or an error (the test
  reads both).

Step 3, lane W (`cmd/lapilli/watch_test.go`, under `sh` and `dash`, rounds
and asks counted):

- A stand-in `/wakes` (Go's `httptest`) answering ids: a watched id lists
  that repository alone (the stand-in host counts each repository's
  lists); an id of two entries with two `KEY`s lists both; an id not
  watched, a line past 64 bytes, a line with `\r`, a line of `$(…)`: nothing
  listed, and nothing of it in a command or the log; the same id twice
  within 10 seconds of a list: listed once, then again once the 10 seconds
  pass (the clock the watch reads is the test's `now` shim); while
  `paused`, none; an answer past 64 KiB, a `500`, a refused connection:
  nothing, and one log line for each change of state; without `HOOKS_URL`,
  nothing asked.
- The chart (`charthooks_test.go`, as `chartwatch_test.go` renders): the
  Deployment, its args and mounts as fixed below, the two Services, the
  Ingress (refused without TLS), the NetworkPolicy (in: `from`, the
  watch's pod, `metricsFrom`; out: none), `HOOKS_URL` and `POLL` 900 in the
  watch, and each refusal above.

The chat command, lane G:

- Slack's, Mattermost's and Teams' requests made in the test with known
  secrets; every byte of a signature and of a small body changed in turn:
  refused; Slack's timestamp at 300 and 301 seconds; Mattermost's token
  wrong, with nothing of the body read; Teams' key used base64-decoded (the
  token used as it is, refused).
- (a): each host's link forms, with `/files`, `?…` and `#…`, Slack's `<…>`
  and `<…|…>`, Teams' `<at>` and entities: the watched repository woken
  (the set read), and the answer's bytes the same for a watched and an
  unwatched one; another host's link, a link with credentials, a path with
  `..`, a number with letters: the help.
- (b): names of the charset linked, escaped as serve's own links to a rule
  are (held to serve's link maker); a name with a space, `<`, a backtick,
  `|`, `*`, or a first `.`: the search link, with nothing of the name in
  the answer.
- Each answer valid JSON of its tool's form, `ephemeral` for Slack and
  Mattermost, under 4 KiB, with no `<`, `>` or `&` in Slack's text but its
  link's brackets.
- Rates, by the clock given: everyone's and a user's, the table of 4,096
  full; the busy answers counted.
- Fuzz tests of each tool's check and of `Reply`: no panic; nothing
  answered without the right proof; nothing of the text in an answer but
  digits and a name of the charset.

Step 4, lane Q (`cmd/lapilli/watch_test.go`, under `sh` and `dash`, rounds
counted):

- A stand-in GitHub answering `POST /graphql` with a queue's entries and
  `GET .../git/matching-refs/heads/gh-readonly-queue/main/` with its refs,
  and the test's bare repository holding a group's commit, made on `main`,
  at `refs/heads/gh-readonly-queue/main/pr-7-SHA`: the run's event file,
  `GITHUB_REF`, `GITHUB_SHA` and `PR` (recorded by the script's shim) as a
  CI's `merge_group` run has them; the status on the group's head, named
  as a pull request's into `main`; no comment asked for; held to
  `github.sh` run as GitHub Actions would run it on the same event (the
  same status's state and description).
- A base that isn't an ancestor: the run refused, its status a failure, as
  `lib.sh` writes it. Two refs of one N at the entry's head, neither named
  for its base, a ref with no `AWAITING_CHECKS` entry, an entry with no ref
  at its head: nothing run. A ref left from an earlier group, at another
  commit beside the group's: passed over, the group run. A ref someone made
  at the entry's head beside GitHub's (named for the base): GitHub's run. An entry's fields otherwise (a
  number with letters, an oid of 39 characters, an unknown state), a ref of
  another form (`pr-07-`, a branch with `..`, an `object.type` `tag`):
  skipped, counted. Another `databaseId`: the round ends.
- A group made again (another SHA for N), its entry no longer
  `AWAITING_CHECKS`, its ref gone from two lists: the run sent `TERM`, and
  serve's stand-in sees the `DELETE`.
- The token: `merge_queues: read` among the permissions asked only with an
  entry's `QUEUES` (the stand-in holds the body); no GraphQL asked without
  one (counted). A `QUEUES` branch outside `BRANCHES`, or not a branch's
  name: refused at start. With `ONLY_RULES`, a group run all the same.
  `checkResponseTimeout` under `POLL` and `SERVE_WAIT`: one log line, not
  one a round. A server of one's own's `GITHUB_API`: GraphQL asked at
  `/api/graphql`.
- With the doorbell, a `merge_group` wake lists that repository's queue
  alone.

## Steps

1. **The watch, on GitHub** (built). `recipes/watch/lib.sh` and `github.sh`, the
   App's token or a token's file, the round as above, through serve's
   port by a plain token; `status-words.sh` shared with the backtest
   scripts; the chart's `serve.backtest.watch`; the tests above; the docs.
   Pull requests whose head is in the repository, into any branch (or
   `BRANCHES`), compared with the branch they go into from where they
   part. Not: forks (never), `RENDER`, `PROMTOOL`, merge queues, the other
   hosts. Serve and the `lapilli` binary unchanged; no ledger schema.
   About 600 lines of sh, 1,200 of tests, 150 of the chart, and docs.
2. **The other hosts** (built): `gitea.sh` (Gitea and Forgejo; also against the
   real Gitea `test/e2e/backtest.sh` starts), `gitlab.sh` (merge request
   head `refs/merge-requests/IID/head`, which GitLab deletes 14 days after
   a merge request is closed or merged), `bitbucket.sh`, `azure-devops.sh`,
   each with its list, its head's ref, its statuses read back, its fork
   check and its rate limits from its reference, and each backtest script's
   CI variables set as a merge request's pipeline would.
3. **The doorbell, with the chat command in it** (proposed on
   2026-12-15): `lapilli hooks` and `internal/hooks`, each host's proof and
   kinds, `/wakes`, the chat command off unless enabled; the watch's wake;
   the chart's `serve.backtest.hooks`. Lanes G and W, at once.
4. **GitHub's merge queue** (proposed on 2026-12-15): `QUEUES`, the queue
   asked by GraphQL and its refs by REST, `github.sh`'s merge-queue path
   driven; the doorbell's `merge_group` a wake. Lane Q, once G and W are
   merged on the branch. Until it is in use on a branch, the docs say not
   to require the watch's status where a queue runs.
5. **If one entry proves too narrow**: a trust entry for a watch that pins
   the repositories by id, with the body naming one, so that serve
   supersedes by pull request and keeps 3 waiting and an hour for each
   repository, and the Run history names the repository. A change to
   serve's port, its own design then, only if step 1's use shows it.

### The lanes

Steps 3 and 4 are built in three lanes, each in a worktree of its own and
merged on one branch. The interfaces between them are fixed below, so that
G and W are built at once.

**Lane G, Go** (step 3 and the chat command):

- `internal/hooks` (new): the API below, a file a host, `chat.go`,
  `wakes.go` and `repositories.go`; its tests and fuzz tests ("Tests").
- `cmd/lapilli/hooks.go`: the command, its flags and help; the three
  servers, with the timeouts above; the 4 bodies at once; the routes; the
  secrets read for each request; SIGHUP; the logs and metrics.
  `cmd/lapilli/main.go` (its `run` and `help` cases, `usage`, the "Run
  lapilli X -h" list), `commands_test.go`'s list, `docs/commands.md`
  written by `go test ./cmd/lapilli -run TestCommandsDocumented
  -write-docs`, and `cmd/lapilli/hooks_test.go`.
- A CHANGELOG line, under Unreleased.
- Not: the chart, the recipes, or any doc but `docs/commands.md`.

**Lane W, sh and the chart** (step 3):

- `recipes/watch/lib.sh`: `HOOKS_URL`, the ask every 2 seconds, the marks
  and the one-entry list, `WATCH_WAKE_EVERY` and `WATCH_WAKE_ASKS`, and its
  header; `cmd/lapilli/watch_test.go`, under `sh` and `dash`, rounds and
  asks counted.
- `charts/lapilli`: `values.yaml` (`serve.backtest.hooks`),
  `templates/backtest-hooks.yaml` (new), `templates/backtest-watch.yaml`
  (`HOOKS_URL`, `POLL`, the `env` refusal, the egress to `wakes`),
  `_helpers.tpl` (fills and guards), the README;
  `cmd/lapilli/charthooks_test.go`, rendering with the args and paths
  below, as `chartwatch_test.go` does; `sh charts/sync-recipes.sh` for the
  copied `lib.sh`.
- `docs/pr-backtests.md` ("Without a CI job": the doorbell, by host, and
  the chat command, by tool), `recipes/watch/README.md`, `docs/limits.md`,
  `ROADMAP.md` (the bullet that names steps 3 to 5), and a CHANGELOG line.
- Not: Go but the tests.

**Lane Q, step 4**, once G and W are merged on the branch:

- In G's: nothing. `merge_group` with `checks_requested` is taken from the
  start (`MergeGroup`), and wakes only an entry with `QUEUES`, which no
  watch's file can hold before Q.
- In W's: `recipes/watch/github.sh` (`QUEUES` among its `entry_keys`,
  checked as `BRANCHES` is; `list_queue`, the GraphQL request and the refs;
  `drive_queue`, the event file and the variables; `merge_queues: read` in
  `watch_token` with `QUEUES`); `lib.sh` (a group's records, `q` and N,
  beside the pull requests'; `reconcile` and `fill` taking groups; the
  host's `list_queue` and `drive_queue` called where the host defines
  them, and named in the header, as its other functions are; `ONLY_RULES`
  leaving no group out; `qN` in the log); `watch_test.go`; in the chart,
  nothing but `values.yaml`'s comment and the README (`QUEUES`, and the
  App's "Merge queues: read"); `sh charts/sync-recipes.sh`.
- Docs: `docs/pr-backtests.md` ("A merge queue": the watch's way beside the
  CI job's; "Without a CI job"), `recipes/watch/README.md`, `docs/limits.md`
  (the watch sets a group's status with `QUEUES`), `ROADMAP.md`, and a
  CHANGELOG line.

### The interfaces, fixed

1. **`/wakes`**, byte for byte as "`/wakes`, byte for byte" says: `GET
   /wakes`; `200`; `Content-Type: text/plain; charset=utf-8`,
   `Cache-Control: no-store`, `X-Content-Type-Options: nosniff`; ids in the
   watch's form, each once, each followed by `\n`, nothing else; the set
   emptied by the answer.
2. **`lapilli hooks`' flags**, their defaults and forms: the table in "Its
   flags". Routes: `POST /v1/hooks`, `POST /v1/chat/slack`, `POST
   /v1/chat/mattermost`, `POST /v1/chat/teams` on `--listen`; `GET /wakes`
   on `--wakes-listen`; `/healthz`, `/readyz`, `/metrics` on
   `--metrics-listen`.
3. **The watch's settings**: `HOOKS_URL` (http or https, a host and a port,
   no path); for tests alone `WATCH_WAKE_EVERY` (0 to 2) and
   `WATCH_WAKE_ASKS`; in step 4, the file's `QUEUES` (branch names, by
   spaces).
4. **Ports and names in the chart**: container ports `hooks` 8085, `wakes`
   8086, `metrics` `serve.metricsPort` (9091); Services
   `FULLNAME-backtest-hooks` (`serve.backtest.hooks.service.port`, 8085)
   and `FULLNAME-backtest-wakes` (`wakesPort`, 8086); the component label
   `backtest-hooks`; `HOOKS_URL` =
   `http://FULLNAME-backtest-wakes.NAMESPACE.svc:WAKESPORT`.
5. **Files and paths**: the repositories at
   `/etc/lapilli-watch/repositories.json` (the watch's ConfigMap, the
   watch's path); the secrets at `/var/run/lapilli/hooks/webhook/KEY`,
   `/var/run/lapilli/hooks/authorization/KEY`,
   `/var/run/lapilli/hooks/slack/KEY`,
   `/var/run/lapilli/hooks/mattermost/KEY` and
   `/var/run/lapilli/hooks/teams/KEY`. Each secret file: 32 bytes to 4 KiB
   (26 bytes to 4 KiB for Mattermost's: its tokens are 26 characters),
   one line break at its end taken off; its form by host as the table in
   "Each host" says (GitHub's, Gitea's and Bitbucket's the webhook's
   secret; GitLab's `whsec_…` or the secret token; Azure DevOps'
   `USER:PASSWORD`); Slack's the app's signing secret, Mattermost's the
   command's token, Teams' the outgoing webhook's security token as Teams
   shows it (base64).
6. **The chat command's settings**: the flags `--slack-signing-secret-file`,
   `--mattermost-token-file`, `--teams-token-file`, `--web-url`,
   `--external-url` and `--chat-rate`; the chart's
   `serve.backtest.hooks.chat.slack.signingSecret`,
   `chat.mattermost.tokenSecret`, `chat.teams.tokenSecret`, `chat.webURL`
   and `chat.rate`, and serve's external URL for `--external-url`.
7. **`internal/hooks`' API**:

   ```go
   package hooks

   // Repository is an entry of the watch's file, as the doorbell reads it.
   type Repository struct {
   	ID      string // as the watch keeps it in $work/eI/id
   	Name    string // "repository"
   	Project string // "project": Azure DevOps'
   	Queues  bool   // "QUEUES" given (step 4)
   }

   // ReadRepositories reads the watch's file for a host, as the watch
   // takes its repository and id: 64 KiB, 1 to 100 entries.
   func ReadRepositories(path, host string) ([]Repository, error)

   type Kind int

   const (
   	Ignored     Kind = iota // verified, not taken
   	PullRequest             // opened, pushed, reopened or retargeted
   	MergeGroup              // GitHub's merge_group, checks_requested
   )

   // Event is what a verified delivery said.
   type Event struct {
   	Kind       Kind
   	Repository string // the id in the watch's form; empty when Ignored
   	Delivery   string // the host's delivery id, for the log, or empty
   }

   // Refused is a delivery or a chat request not verified: 401, its
   // Reason logged and never answered.
   type Refused struct{ Reason string }

   func (r *Refused) Error() string

   // Secret is what --secret-file and --authorization-file hold.
   type Secret struct {
   	Key           []byte
   	Authorization []byte // gitea's, or nil
   }

   // A host's check: a header's proof before r.Body is read; r.Body as
   // the caller bounded it (http.MaxBytesReader); now, the clock.
   type Check func(r *http.Request, s Secret, now time.Time) (Event, error)

   func GitHub(r *http.Request, s Secret, now time.Time) (Event, error)
   func GitLab(r *http.Request, s Secret, now time.Time) (Event, error)
   func Gitea(r *http.Request, s Secret, now time.Time) (Event, error) // and Forgejo
   func Bitbucket(r *http.Request, s Secret, now time.Time) (Event, error)
   func AzureDevOps(r *http.Request, s Secret, now time.Time) (Event, error)

   // CheckOf is --host's check, or nil.
   func CheckOf(host string) Check

   // Wakes is the set /wakes answers.
   type Wakes struct{ /* … */ }

   func NewWakes(most int) *Wakes
   func (w *Wakes) Add(id string) bool // false when waiting already, or full
   func (w *Wakes) ServeHTTP(rw http.ResponseWriter, r *http.Request)

   // Ask is a verified chat request.
   type Ask struct {
   	User string // the tool's id of the asker: a rate's key, and the log's
   	Text string // the words asked, markup taken off
   }

   func Slack(r *http.Request, secret []byte, now time.Time) (Ask, error)
   func Mattermost(r *http.Request, token []byte) (Ask, error)
   func Teams(r *http.Request, token []byte) (Ask, error)

   // Answer is what the chat command answers. Reply reads and writes
   // nothing; the caller wakes Wake, when it isn't empty.
   type Answer struct {
   	Kind   string // "wake", "rule", "search", "help" or "busy"
   	Number string // (a)'s N
   	Wake   string // (a)'s repository id when watched; never shown
   	Name   string // (b)'s NAME, of the charset
   	URL    string // made of --external-url
   }

   func Reply(text, host string, web, external *url.URL, repos []Repository) Answer
   func Busy() Answer

   // Each tool's response body: JSON, escaped for its markup.
   func (a Answer) Slack() []byte
   func (a Answer) Mattermost() []byte
   func (a Answer) Teams() []byte

   // Rate bounds the chat command's answers, by the clock given.
   type Rate struct{ /* … */ }

   func NewRate(perSecond int) *Rate
   func (r *Rate) Allow(user string, now time.Time) bool
   ```

Lane G owns `internal/hooks` and may add to it; lane W reads only the
flags, routes and paths above. A change to any of them is made in this note
first.

## As built (step 1)

As above, but for these:

- A run that judged nothing is also one whose status says "... couldn't be
  judged: the comment says why" (a gate that couldn't be judged, as when
  serve is out) or "the comment couldn't be posted", beside `status_died`'s
  and "the backtest failed": without them a serve outage would leave a gated
  head failed for good. A status saying a setting is wrong is not run again.
  A run that left no status at all is run again, `STALE` apart, as often.
- A closed pull request's run is cancelled once it is gone from two lists in
  a row, as a page boundary can hide one from a single list.
- Each run is given a bare repository of its own, whose objects are the
  clone's (`objects/info/alternates`), so that two runs of one repository
  don't share `HEAD` or the target's ref.
- The host's functions are named in `recipes/watch/lib.sh`'s header.

And in step 2:

- Bitbucket's commit statuses name no one who set them (its published schema,
  `commitstatus`), so "a status set by the recipe's own account" can't be
  told there. Decided on 2026-12-14: the watch never takes a Bitbucket status
  as done. Its own record in the work directory says what became of a head,
  from what its own run of the script said; with that record lost, every
  open head is backtested once more, the same comment edited, within serve's
  bounds on the watch's entry.
- Azure DevOps names a pull request's status the same whatever branch it goes
  into, so a target changed while the watch was down is taken as done.
- A work directory's entry is removed when the repository it was kept for, or
  its address, is no longer the configuration's in that place.

## As built (steps 3 and 4)

As above, but for these. Of the doorbell and the watch's wake, in the three
lanes that built them:

**Lane W, the watch's wake and the chart:**

- `WATCH_WAKE_EVERY=0` skips the loop's 1-second sleep, so that a test asks
  in every pass (the clock a test moves is its own). `WATCH_WAKE_ASKS`
  without `HOOKS_URL` is refused, and it ends a run once that many asks are
  made, and, where `ONCE` or `ROUNDS` is set, only once that is reached too.
- A last line of `/wakes` without its line break is dropped (it may be an
  id cut short), counted with the other lines that are no id of an entry; the
  count is logged when it changes and at most once a minute (and once more at
  the end).
- The chart passes `--external-url` and `--chat-rate` only with a chat tool
  on, and refuses `HOOKS_URL` in the watch's `env`, as it refuses each
  `WATCH_` name.
- `HOOKS_URL` is among the variable names the watch keeps
  (`cmd/lapilli/testdata/names/recipe-variables.txt`).

**Lane G, `internal/hooks` and `lapilli hooks`:**

- The handlers, the gate of 4 bodies read at once and the routes live in
  `cmd/lapilli/hooks.go`, not in `internal/hooks`, which holds each host's
  proof, the wakes, the repositories and the chat command's reading.
- `Ask` gained `Check` (Slack's `ssl_check`, answered without a reply) and
  `Answer` gained `Form` (the help's example link).
- GitLab's and Teams' base64 signatures are decoded strictly (Go's `Strict`
  decoding of the standard alphabet), and a hex signature must be lowercase.
- An id in the repositories file written as `1e3` or of more than 20 digits
  is refused. `Wakes` holds 100 ids at most; `Add` answers false for a
  101st, which is dropped.
- An unreadable secret file answers 401 (the secret is read for each
  request, and nothing is said of why). A query or a body on `GET /wakes` is
  a 400. Equal listen addresses are refused, port 0 apart. A Bitbucket id of
  more than 64 characters is refused.
- The five metrics are named in `docs/metrics.md`.

**Lane Q, GitHub's merge queue (step 4), read narrowly or differently:**

- `defaultBranchRef { name }` is in the GraphQL query, which the note's
  query didn't have: a group's status is named for the repository's default
  branch (`lapilli/backtest`, or `... (into BRANCH)`), which a CI job reads
  from the event's `repository.default_branch`, and the watch had no event.
  It is the same one request, its name checked as a branch's; a missing
  one fails the ask (nothing is run). `isCrossRepository` is not asked.
- A group is a line of the repository's list, `qN`, beside the pull
  requests' (the same fields, the head the group's, the branch its queue's,
  the source its ref), and takes the pull requests' own paths: its state is
  kept under `state/qN.HEAD/BRANCH`, `look`, `fill`, `start`, `reap`,
  `reconcile` and `supersede` are the same functions, and `qN` is in the log
  (`[ID#qN]`, `merge group qN at HEAD: backtesting`). Its base commit is in
  `$e/qbases`, which the run reads, and the clone fetches the group by its
  ref and the branch it goes into alongside. `list_queue` and `drive_queue`
  are the host's functions, named in `lib.sh`'s header. `drive_queue` sets
  `GITHUB_EVENT_NAME=merge_group` and no `GITHUB_ACTIONS`, as the note's
  event file, `GITHUB_REF`, `GITHUB_SHA` and `PR` say; the script's own
  merge-queue path did the rest, unchanged.
- An entry whose state is `QUEUED`, `LOCKED`, `MERGEABLE` or `UNMERGEABLE`
  waits, and isn't counted as skipped; one whose state is anything else, a
  number or an oid that fails its check, is. Two entries of one N run
  neither, as two refs of one N at its head do (said once in the log, again when the
  set changes).
- The refs' answer is read to its first 1,000 refs, and said when it holds
  more; it is not refused. Past 1 MiB, either answer isn't read and the
  queue's groups are those of the last ask. The ref's name after the prefix
  is held to `pr-N-SHA` by form alone: its SHA is compared with nothing.
- A queue that can't be asked (HTTP, a 1 MiB overrun, an answer of another
  shape, `errors`, no default branch) keeps the last groups, says so, and
  makes `ONCE` end in failure; the pull requests' round goes on. Only a
  repository of another id (`databaseId` not the entry's `id`) ends the
  repository's round. The groups of a round count as read whole for the
  "gone from two lists in a row" rule only when the queue was asked
  successfully, as a pull request's list does when it is complete.
- `checkResponseTimeout` is compared with `POLL` plus `SERVE_WAIT`, once each
  time it changes, kept per branch in the work directory; a missing one is
  said too.
- `QUEUES` is a string of 1 to 10 branch names (each as a pull request's
  branch is named, 200 characters at most, never `..`, `//` or a leading `-`
  or `/`), among `BRANCHES` when that is set; anything else is refused when
  the watch starts, with its own line (checked in `lib.sh`, beside
  `entry_check`, which `internal/hooks`' test runs as it stands). `merge_queues: read` is asked for the
  one token of every repository when any entry has `QUEUES`, as the token
  is one.
- `request` in `lib.sh` gained a body and a size (`req_body`, `req_max`): the
  GraphQL request is the one POST the watch makes, and its answers and the
  refs' are held to 1 MiB where a pull request list's are held to 16 MiB.
- `internal/hooks` needed nothing: its `merge_group` is a wake for an entry
  with `QUEUES` from the start. The chart changed in comments alone
  (`values.yaml`, its README); its repositories are passed through.
- Tested with a stand-in for both of GitHub's APIs (`watchqueue_test.go`)
  under `sh` and `dash`; with the doorbell's own handlers beside the watch
  (`hookswatch_test.go`: a signed delivery wakes it, one with a byte changed
  doesn't, a `merge_group` wakes a repository with `QUEUES` and no other);
  and, for a push to a pull request's head, with a real Gitea
  (`test/e2e/backtest.sh`, run in CI: the doorbell on the runner, Gitea's
  `[webhook] ALLOWED_HOST_LIST` set to `private,loopback`, a watch that
  lists once an hour). What was read from GitHub's documentation alone and
  awaits a real account is the note's list: that a commit status counts in
  a queue, `mergeQueue` and `Repository.databaseId` read with Merge queues
  (read), `baseCommit` against `base_sha` of a group behind another, the
  ref's form, and that `matching-refs` lists the queue's refs (the last two
  seen on a public queue on 2026-12-15, below).

## After the security review (2026-12-14)

An attacker's review of steps 1 and 2 changed these:

- Gitea and Forgejo: the list's repository ids don't keep outsiders out, as
  an AGit pull request (a push to `refs/for/BRANCH`, without write access)
  names the repository itself as its head's. Such a one is left out as a
  fork's, and a head is fetched only when it is the tip of a branch of the
  repository.
- Bitbucket: the list's 12-digit hashes are no identity, as two commits can
  share them. A head is taken from its source branch, and kept by the pull
  request, its short hash and its `updated_on`, so that a branch is asked for
  again when the pull request was updated, as a push over it does (not
  checked against an account), and every `STALE` all the same, should it not. A request a pull request a round would have
  passed Bitbucket's limit near 84 open pull requests at `POLL` 300s.
- The list is read newest updated first and backtested oldest first;
  `MAX_PULLS` counts the repository's own pull requests alone; and a page
  past the answer's bound is asked for in smaller pages, then skipped, so
  that what a fork's author writes turns nothing off.
- `MAX_CLONE_BYTES` bounds a fetch while it runs (`ulimit -f` on the one
  pack it keeps), not after it, and a head that doesn't fit is recorded by
  itself: the repository is no longer left until a restart. The record is in
  the work directory, so a new pod fetches such a head once more.
- A gate's description saying a rule couldn't be replayed, a scenario
  couldn't be run or an incident can't be told caught or missed is read as a
  run that judged nothing (`status-words.sh`), and run again.
- `FAIL_ON_ERROR` is true for the watch unless a repository says false (not
  with `QUEUES`, second review, below): the
  repositories share one entry of serve's port, and without it one that
  used the entry up would leave the others' statuses passing unjudged.
- The clone keeps each target branch under a ref named by its hash, so that
  a branch `x` once fetched doesn't stand in the way of `x/y`.
- The chart's egress policy for the watch stays off by default, as serve's
  own is; what a stolen key reaches without it is said in `values.yaml` and
  the READMEs.
- A fetch's memory is bounded too (`ulimit -v`, `MAX_FETCH_MEMORY`, where
  the shell and system take it), and the head being fetched is named in the
  work directory: one found named at start is left, so that a head that gets
  the watch killed does so once. `git gc` is bounded the same way and has a
  mark of its own: found at start, the clone, a cache, is removed, and no
  head is blamed. A git killed while it wrote refs leaves their locks, which
  are removed after a fetch that failed and where the head's mark is found.
  A git the system kills (137) or a file's bound stops (153) is one that
  doesn't fit. 1 GiB of address space may refuse a legitimate large
  fetch: it fails closed, and `MAX_FETCH_MEMORY` raises it. A stop asked for while a fetch runs (the fetch is waited
  for in the background) clears the head's mark: a rollout parks no head. A head that doesn't fit while a run reads
  the clone waits for that run, not for `POLL`.
- Of a list page the fields the watch reads are kept, not the answer, and a
  round reads `MAX_PAGES` pages at most; past them the list isn't complete.
  A page past 16 MiB at the smallest size is still skipped, one of the
  repository's own with it, which the README says among the limits.
- The one comment says the head last run: the watch keeps it by pull request
  and runs a head other than it again, whatever that head's statuses say (a
  head pushed back). The recipes' comment names its commit in its last line,
  in CI too.
- What is kept of a head goes when two complete lists have left it out, as
  runs do: newest first, one updated while the list is read can be missed.
- Azure DevOps: only a status of the pull request's current iteration says
  done; an earlier iteration's of the same commit doesn't.

## After the security review (2026-12-15)

An attacker's review of the doorbell and the chat command (steps 3 and
the chat, lanes G and W) changed these:

- **A body held by anyone could refuse every true delivery.** Four
  connections with a well-formed wrong signature and a large
  `Content-Length`, trickling the body, held the four places for the
  request's 20 seconds, again and again; chat shared the places, so four
  trickled Slack bodies refused a GitLab delivery whose header token was
  right. GitHub doesn't redeliver and GitLab disables a webhook after four
  failures in a row. Now: chat has four places of its own (a fifth chat
  request is answered 200 with the busy answer, counted in `lapilli_hooks_chat_busy_total{tool}`, not in
  the deliveries' `busy`); a body's read has a deadline of its own, 5
  seconds, set when it takes a place (`http.NewResponseController`), so a
  place is held briefly; and a delivery that finds no place is dropped,
  answered 202 and counted `busy`, as any delivery the doorbell may drop (a
  `POLL` round finds its pull request). Azure DevOps alone is answered 503
  with `Retry-After: 1`: it retries a 503 and counts it as transient,
  and puts a subscription on probation on any other answer that isn't 2xx.
- **No limit by the sender's address.** It would be keyed on
  `RemoteAddr`, which behind an Ingress is the controller's for every
  request, or on `X-Forwarded-For`, which the sender writes. What keeps a
  slow sender off the places is the Ingress buffering a request's body
  before passing it on (ingress-nginx does by default; Traefik needs its
  Buffering middleware, an Envoy-based controller Envoy's buffer filter),
  and what keeps an Ingress from refusing a large body itself (ingress-nginx's
  `proxy-body-size` is `1m` by default, 413) is a limit above what a host
  may send (32 MiB in the docs, from the second review: 4 MiB was too
  small). Read from the controllers' documentation, not run; the docs
  and the chart's `values.yaml` say so, with the pages.
- **A fork's author could get a GitLab webhook switched off by 413.** A
  merge request description near 1 MB, edited three times, makes `update`
  deliveries past 1 MiB (the description is in `object_attributes` and,
  twice, in `changes`), each refused 413 before anything could tell it was a
  fork's; four in a row and GitLab disables the hook (a group's, for every
  project). A body past 1 MiB is now dropped, answered 202 and counted
  `too_large`, nothing of it used. Azure DevOps' keeps a transient answer,
  503 with `Retry-After: 1`: its documentation lists 408, 502, 503 and 504
  as the answers that don't put a subscription on probation, and 413 isn't
  one of them.
- **All Teams users shared one rate key.** A real `from.id` (`29:` and some
  87 characters) is longer than the 64 a key was allowed, so `userID` made
  it "unknown" for everyone, and one member asking in a loop made everyone
  "busy". An id longer than 64 characters or outside `[0-9A-Za-z_.:@-]` is
  now keyed, and logged, as `h-` and the first 16 hex characters of its
  SHA-256, for each tool; "unknown" is an id that isn't there.
- **Unsigned headers reached the log as if they were proved.** GitHub's
  `X-GitHub-Delivery`, Bitbucket's `X-Request-UUID`, Gitea's and Forgejo's
  delivery headers (and Azure DevOps' body field) aren't covered by the
  proof, so a replayed delivery can carry any id of the charset into the
  log. They are logged as `delivery_header`, the sender's claim; GitLab's
  signed `webhook-id` keeps `delivery`.
- **Mattermost could not be enabled with a real token.** A slash command's
  token is 26 characters (the documentation's sample; `model.NewId`), under
  the 32-byte floor. Mattermost's floor is 26; the other secrets keep 32.
- **A chat request refused for want of a place** was counted as
  `lapilli_hooks_deliveries_total{result="busy"}`; chat has its own metric.
  (Answered 200 with the busy answer since the second review, below.)
- **A rule link could lose its last character.** Markdown autolinking drops a
  trailing `.`, `:` or `_` from a bare link (Mattermost, likely Teams). The
  links are written in each tool's explicit form: Slack `<URL|text>`,
  Mattermost and Teams `[text](URL)`, the URL's `(`, `)`, `<`, `>`, `|` and
  space written as percent escapes, the text fixed.

### And a second review, of step 4 and the fixes (2026-12-15)

A second attacker's review, of step 4 (GitHub's merge queue in the watch)
and of the first review's fixes, changed these:

- **A group could be merged without a backtest.** `FAIL_ON_ERROR` defaults
  to true for the watch, and a repository could set it false; with `QUEUES`
  a backtest that failed (serve answering 500, the shared entry used up
  until `SERVE_WAIT`, PromQL past the port's bounds) then gave the group's
  head success, "the backtest failed, which fails no job without
  `FAIL_ON_ERROR`", and the queue merges on the first success. (A pull
  request is looked at again until a run judges; a group isn't.) `QUEUES`
  together with `FAIL_ON_ERROR` false is now refused when the file is read,
  and `drive_queue` gives a group's run `FAIL_ON_ERROR=true` after the
  entry's own settings, whatever the entry says.
- **Groups waited behind every pull request.** `list` appended the groups
  after the pull requests and `fill` starts the first runnable line:
  pushes to `PARALLEL` (3 at most) or more pull requests each round kept
  every group from starting before the queue's timeout, and a group
  waiting behind runs on serve's shared budget failed after `SERVE_WAIT`
  and was dequeued. The groups are first in the list `fill` reads, and
  `fill` looks for a runnable group in every repository, in turn order,
  before it takes anything else: one repository's pull requests can't hold
  another's group.
- **The Ingress size the docs advised re-opened the first review's size
  finding.** 4 MiB isn't what a host may send: a GitLab merge request
  description of about 1 MiB of line breaks is 2 bytes each in JSON, three
  copies in an update, about 6 MiB (more where GitLab escapes `<` as
  `\u003c`), so ingress-nginx answered 413 itself, which counts toward
  GitLab switching the hook off, four edits. Read from documentation, now:
  GitHub caps a payload at 25 MB
  (<https://docs.github.com/en/webhooks/webhook-events-and-payloads>),
  GitLab's maximum webhook payload size is 25 MB and a description is at
  most about 1 million characters / 1 MB
  (<https://docs.gitlab.com/administration/instance_limits/>). The docs and
  the chart recommend `proxy-body-size: 32m`, above both: the doorbell is
  to drop what it won't read, and nginx buffers a body that large to disk,
  which is what holds a slow sender. Not run against a real Ingress.
- **A float in GitHub's answer ended the watch.** `checkResponseTimeout`
  written `120.0` or `1.2e2` (jq keeps a number as written) reached
  `$((mins * 60))`, a fatal error in `sh` and `dash`, and the whole watch
  exited. The databaseId and the pull request's number had the same gap but
  failed closed. Each number is now taken from `jq` as an integer written in
  digits (`floor | tostring`, after the range check) and checked to its form
  in the shell before any arithmetic.
- **A pull request could be pointed at a group's head.** A pull request's
  run and a group's share one status name, and `look` takes any status of
  the watch's own on a commit: someone who may push could point a branch at
  a group's head and open a pull request, which was backtested first
  against main's merge-base (a wider comparison, which can hide what the
  head removes of the group ahead), its success racing the group's own onto
  the head. A pull request whose head is a listed group's head is now left
  out, counted and logged by number only. The group is left alone, never
  the pull request's twin: leaving the group out would let a pusher stall
  the queue.
- **Refs past the first page were silently missed.** If a pusher can create
  refs under `gh-readonly-queue/` (unconfirmed; nothing assumes it) the
  list could run to a second page, which the code never read. An answer
  whose `Link` header has `rel="next"` is a failed ask, so a page beyond is
  never silently missed; the 1,000 refs and 1 MiB bounds stay. A real
  account must confirm whether GitHub refuses a push under
  `gh-readonly-queue/`, whether `matching-refs` pages, and what
  `MergeQueueEntry.headCommit` is (docs/limits.md); once its meaning is
  confirmed the watch should require it to equal the ref's sha.
- **A body cut by the read deadline was a 400.** It was answered 400 and
  counted `refused`, which GitLab counts toward switching the hook off, and
  anyone who reaches the port could cut four bodies. It is answered as a
  dropped delivery, 202 (Azure DevOps' 503 with `Retry-After: 1`), and
  counted `busy`.
- **A chat request without a place was an error to the asker.** Slack,
  Mattermost and Teams show a 503 as an error. It is answered 200 with
  `hooks.Busy()`'s fixed answer in the tool's own form, a line the asker
  reads, and counted in `lapilli_hooks_chat_busy_total` as before.

Its recheck found that the fix for groups waiting behind pull requests left
a repository with `QUEUES` backtesting none of its pull requests whenever
its queue held no group, its usual state: the round read the groups and the
pull requests with awk's `NR == FNR`, which is true for every line of the
second file when the first is empty, so each pull request was taken for a
group's head and left out. The round tells the files apart by `FILENAME`,
as `list_queue`'s pairing does, and a test holds an empty queue beside an
open pull request.

Before the release, the watch's own two requests were sent to a public
repository's queue (2026-12-15, a person's token, read only) while a group
waited first in it: the entry's `baseCommit` was the branch's commit and the
sha in its ref's name, `matching-refs` listed the ref, and the entry's
`headCommit` was the ref's commit. So the pairing does what the review
asked for once that was seen: the query reads `headCommit` too, an entry
without one is skipped and counted, and a group runs only when its ref is
at the entry's head. A ref elsewhere (pushed under `gh-readonly-queue/`,
or moved between the two answers) is not run and is said once, by number.

On 2026-12-16 the watch ran against a queue of its own: a public repository
made for it and deleted after, a ruleset with the queue (squash, all green,
five groups built at once, an hour's timeout) and `lapilli/backtest`
required, a person's token, `lapilli serve` 0.76.3 and a Prometheus on the
same machine, the watch's recipe from `main`. Three pull requests queued at
once made three groups, each waiting for checks: every entry's `headCommit`
was its ref's commit, and each `baseCommit` the group ahead's head (the
branch's commit for the first), the sha in the ref's name and the parent of
the group's commit. One round of the watch set the three groups' statuses,
and the queue merged them together: a commit status counts as the queue's
required check. GitHub deleted the groups' refs after the merge. Before
that round, a branch made under `gh-readonly-queue/` by `git push` and by
REST was taken, and a queued group's ref couldn't be moved by either
("Branches that are queued for merging cannot be updated"); a branch made
for the second pull request at another commit was passed over, and its
group ran. A pull request taken out of the queue had its ref deleted at
once; queued again on the same base, its ref had the same name at a new
commit, which the watch takes as a group made again. `matching-refs`
answered 120 branches under one prefix at once, with no `Link` header, and
`checkResponseTimeout` was 3600 for an hour and 300 for five minutes: the
watch had read it as minutes, and now reads seconds. Since anyone who may
push can make a ref under the prefix, at an entry's head too, and move it
after, of two or more refs at an entry's head the watch takes GitHub's,
named `pr-N-BASE` for the entry's base; with none of that name, neither
runs. An App's Merge queues (read) permission and the `merge_group`
delivery are still to see.

## Questions for the maintainer

Questions 1 to 10 were decided on 2026-12-14, by the maintainer, as
proposed: the note was accepted as written. On 2026-12-15 the maintainer
reopened question 8 and asked for the chat command to be built next, and
decided questions 11 to 20, as proposed.

1. **Listing first, the webhook later as a doorbell; or the webhook
   first?** Proposed: listing first. It needs no port on the internet,
   misses nothing a failed delivery would, and believes nothing of an
   event; the doorbell then only makes it sooner.
   **Decided on 2026-12-14, by the maintainer: listing first; the
   webhook later, as a doorbell.**
2. **The watch as a recipe (sh, the user's recipes image) or a `lapilli`
   command (Go, Lapilli's image)?** Proposed: a recipe, so that the
   comment and the status come from `lib.sh` as they do in CI, and the
   `lapilli` binary holds no code host's key, as changes.md keeps it.
   **Decided on 2026-12-14, by the maintainer: a recipe.**
3. **Forks.** Proposed: never, as decided for serve's port on
   2026-11-18.
   **Decided on 2026-12-14, by the maintainer: never.**
4. **A GitHub App's key in a file.** Proposed: yes, in step 1, with the
   App's permissions and installation kept narrow and the docs saying
   what a stolen key reaches; a signer in a key vault later, if asked
   for.
   **Decided on 2026-12-14, by the maintainer: a file, in step 1.**
5. **Settings from a file in the repository**, read from the commit the
   pull request goes into (never its head), so that a repository opts in
   and sets its own `PATHS`? Proposed: not in step 1. The configuration
   names each repository by its id, as a trust entry does; a file from
   the target is a later question, as it widens who sets a gate from the
   operator to whoever may merge to the default branch.
   **Decided on 2026-12-14, by the maintainer: not in step 1.**
6. **One serve entry for a watch** (3 waiting, 30 an hour, for all its
   repositories)? Proposed: yes, for step 1, with `hourly` raised or a
   watch an entry where more is needed; step 5 only if that proves
   narrow.
   **Decided on 2026-12-14, by the maintainer: yes, one entry for a
   watch in step 1.**
7. **Rules rendered from a chart or Terraform** (`RENDER`). Proposed: not
   in the watch, ever, as it would run what a commit holds beside a key
   for every repository it watches; such a repository keeps the CI
   recipe.
   **Decided on 2026-12-14, by the maintainer: never in the watch.**
8. **The chat command.** Proposed: not built, for the reasons above;
   chat tools' agents use MCP, and alerts' links lead to serve's pages.
   **Decided on 2026-12-14, by the maintainer: not built.**
   **Reopened on 2026-12-15 by the maintainer, who asked for it to be
   built next: question 11.**
9. **Names.** Proposed: `recipes/watch` and `serve.backtest.watch` for
   the recipe, `lapilli hooks` for the doorbell. ("Watch" is not
   Kubernetes' watch; another name if it reads so.)
   **Decided on 2026-12-14, by the maintainer: `recipes/watch`,
   `serve.backtest.watch` and `lapilli hooks`.**
10. **Asking for a backtest again.** A CI job has its run's button; the
    watch has none, and a comment or a label it read to ask would be
    input from whoever may write one. Proposed: a new push asks again
    (an empty commit will do), and the watch runs again on its own only
    a run that judged nothing (above, `RETRIES`); a button on serve's Run
    history for a signed-in editor is a later question, as it would make
    serve tell the watch something.
    **Decided on 2026-12-14, by the maintainer: a new push; `RETRIES`
    only for runs that judged nothing.**
11. **The chat command, narrowed.** In `lapilli hooks`' pod, which has no
    route out; off unless a tool's secret is given; answers at once only
    (no `response_url`, nothing later); (a) a pull request's link wakes its
    repository, (b) a rule's name is answered with a link to serve's page;
    no chat user mapped to serve's roles. Proposed: yes, as "The narrowed
    form" says, for Slack's slash commands, Mattermost's custom slash
    commands and Teams' outgoing webhooks, Teams' answer, seen by its
    channel, being the same as the others'.
    **Decided on 2026-12-15, by the maintainer, as proposed.**
12. **A merge group's commits: from the delivery, or from GitHub?**
    Proposed: from GitHub, asked by the watch with its own token (the head
    by the queue's ref, the base by the queue's entry), the `merge_group`
    delivery only a wake; so step 4 works by polling alone, and a stolen
    webhook secret names no commit.
    **Decided on 2026-12-15, by the maintainer, as proposed.**
13. **The doorbell's repositories: the watch's file, or ids on its command
    line?** Proposed: the watch's file (`--repositories FILE`), the chart
    mounting the one ConfigMap in both: the two can't drift, and the chat
    command needs the names.
    **Decided on 2026-12-15, by the maintainer, as proposed.**
14. **Secrets read for each request, or at start and on SIGHUP?**
    Proposed: for each request, as serve reads a plain token's file, so
    that a Secret rotated in place is taken at once; SIGHUP re-reads the
    repositories' file, for which the chart restarts the pod anyway.
    **Decided on 2026-12-15, by the maintainer, as proposed.**
15. **A token on `/wakes`?** Proposed: none. The NetworkPolicy, always
    rendered with the doorbell, keeps it to the watch's pod. Where the
    network doesn't enforce it, someone else in the cluster could delay
    wakes to the next round and learn which watched repositories had a
    delivery, and the README says so; a token would be one more Secret,
    shared by two pods, for that. Outside the chart, `--wakes-listen`
    listens on loopback unless told otherwise.
    **Decided on 2026-12-15, by the maintainer, as proposed.**
16. **`QUEUES` a repository, none by default?** Proposed: yes. A
    repository without it is asked nothing more, and the token gets no more
    permission; one with it gets its groups backtested, and the token
    `merge_queues: read`.
    **Decided on 2026-12-15, by the maintainer, as proposed.**
17. **A fork's pull request in a merge group.** Proposed: backtested, as
    the group is a branch of the repository, made once someone who may
    merge queued the pull request: as rule 3 takes a branch a maintainer
    pushed, and as the CI recipe runs it. The other answer, never, would
    hold every group behind a fork's until the queue's timeout.
    **Decided on 2026-12-15, by the maintainer, as proposed.**
18. **No store of delivery ids.** The accepted text kept GitHub's
    `X-GitHub-Delivery` for an hour, 4,096 at most. Proposed: no store. The
    watch takes a repository's wakes at most once in 10 seconds, so a
    delivery replayed or redelivered does what any does, and a store would
    bound nothing more. GitLab's signing timestamp is still held to 5
    minutes.
    **Decided on 2026-12-15, by the maintainer, as proposed.**
19. **A fork's delivery dropped by the doorbell.** Proposed: yes, where the
    payload says the head's repository (GitHub and GitLab; Gitea, Forgejo
    and Bitbucket to confirm), the field read only to drop: otherwise
    anyone who may open a pull request on a public repository could have
    the watch list it every 10 seconds.
    **Decided on 2026-12-15, by the maintainer, as proposed.**
20. **The doorbell only behind an Ingress.** Proposed: its Service a
    ClusterIP, reached from outside only through an Ingress with TLS (or a
    load balancer in front of it that ends TLS), as its NetworkPolicy's
    `from` names the controller's pods; no LoadBalancer or NodePort Service
    of its own, which `serve.backtest.service` offers the backtest port,
    until someone needs one.
    **Decided on 2026-12-15, by the maintainer, as proposed.**


## Sources

Read on 2026-12-15, for steps 3 and 4 and the chat command. Where only a
model's summary of a page was read, it is marked "(summary)", and is to
confirm.

- GitHub, the merge queue: managing one (the `gh-readonly-queue/{base_branch}`
  prefix a CI outside GitHub must run on, waiting for required checks, the
  status check timeout and its removal's words, build concurrency, merge
  limits, "Only merge non-failing pull requests"):
  https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/configuring-pull-request-merges/managing-a-merge-queue;
  merging with one (a group of the base and the pull requests ahead; a
  failing check removing a pull request and remaking the group behind it):
  https://docs.github.com/en/pull-requests/collaborating-with-pull-requests/incorporating-changes-from-a-pull-request/merging-a-pull-request-with-a-merge-queue
- GitHub, the `merge_group` event's payload (`head_sha`, `head_ref`,
  `base_sha`, `base_ref`, `head_commit`; `checks_requested`, and
  `destroyed` with its `reason`), from the schemas GitHub's webhooks
  library publishes:
  https://raw.githubusercontent.com/octokit/webhooks/main/payload-schemas/api.github.com/merge_group/checks_requested.schema.json,
  https://raw.githubusercontent.com/octokit/webhooks/main/payload-schemas/api.github.com/merge_group/destroyed.schema.json;
  the delivery headers and the 25 MB cap, and `pull_request`'s actions and
  each event's App permission (summary):
  https://docs.github.com/en/webhooks/webhook-events-and-payloads
- GitHub GraphQL: `Repository.mergeQueue`, `MergeQueue`,
  `MergeQueueConfiguration` (`checkResponseTimeout`), `MergeQueueEntry`
  (`baseCommit`, `headCommit`, `pullRequest`, `state`),
  `MergeQueueEntryState`, `PullRequest.isInMergeQueue`,
  `mergeQueueEntry` and `isCrossRepository`:
  https://docs.github.com/en/graphql/reference/pulls,
  https://docs.github.com/en/graphql/reference/repos; its limits (points
  an hour an installation, the cost of a query):
  https://docs.github.com/en/graphql/overview/rate-limits-and-query-limits-for-the-graphql-api
- GitHub REST: matching references:
  https://docs.github.com/en/rest/git/refs#list-matching-references; an
  installation token's permissions (`merge_queues`):
  https://docs.github.com/en/rest/apps/apps#create-an-installation-access-token-for-an-app;
  check runs and commit statuses as status checks:
  https://docs.github.com/en/pull-requests/collaborating-with-pull-requests/collaborating-on-repositories-with-code-quality-features/about-status-checks
- GitLab: merge request events (`action`, `oldrev`, `changes`,
  `target_project_id`, `source_project_id`, `project` the target):
  https://gitlab.com/gitlab-org/gitlab/-/raw/master/doc/user/project/integrations/webhook_events.md;
  webhooks (the signing token: `webhook-id`, `webhook-timestamp`,
  `webhook-signature`, `whsec_`, the versions; the secret token advised
  against; disabling after failures):
  https://gitlab.com/gitlab-org/gitlab/-/raw/master/doc/user/project/integrations/webhooks.md;
  GitLab.com's webhook limits (10 seconds, 25 MB, a namespace's rate):
  https://docs.gitlab.com/user/gitlab_com/#webhooks
- Gitea's webhooks (`X-Gitea-Delivery`, `X-Gitea-Event`,
  `X-Gitea-Event-Type`, `X-Gitea-Signature`, the `Authorization` header,
  the `pull_request` and `pull_request_sync` events):
  https://docs.gitea.com/usage/webhooks; Forgejo's (its headers and
  signature from its example):
  https://forgejo.org/docs/latest/user/webhooks/
- Bitbucket Cloud: webhooks (`X-Hub-Signature`, sha256 "might change"):
  https://support.atlassian.com/bitbucket-cloud/docs/manage-webhooks/;
  merge queues (Pipelines and a `merge-queues` pipeline; Standard and
  Premium):
  https://support.atlassian.com/bitbucket-cloud/docs/manage-pull-requests-with-merge-queues/,
  https://www.atlassian.com/blog/bitbucket/merge-queue-apis-now-available-in-bitbucket-cloud
  (summary). Its event payloads page didn't load again
  (https://support.atlassian.com/bitbucket-cloud/docs/event-payloads/):
  `X-Event-Key`, `repository.uuid` and the pull request's source
  repository are to confirm.
- Bitbucket Data Center's merge queues and their required builds:
  https://confluence.atlassian.com/bitbucketserver/manage-pull-requests-with-merge-queues-1721012227.html,
  https://developer.atlassian.com/server/bitbucket/how-tos/merge-queue-check-guide
- Azure DevOps: service hook events (`git.pullrequest.created`,
  `git.pullrequest.updated` and its notification types; summary):
  https://learn.microsoft.com/en-us/azure/devops/service-hooks/events?view=azure-devops;
  web hooks (basic authentication over HTTPS, resource details):
  https://learn.microsoft.com/en-us/azure/devops/service-hooks/services/webhooks?view=azure-devops;
  retries, probation and the 2 MB payload:
  https://learn.microsoft.com/en-us/azure/devops/service-hooks/troubleshoot?view=azure-devops
- Slack: slash commands (the fields, 3,000 milliseconds, `ephemeral` by
  default, `ssl_check`):
  https://docs.slack.dev/interactivity/implementing-slash-commands;
  verifying requests: https://docs.slack.dev/authentication/verifying-requests-from-slack;
  escaping in mrkdwn: https://docs.slack.dev/messaging/formatting-message-text
- Mattermost's custom slash commands (the token, `response_type`,
  Markdown): https://docs.mattermost.com/developers/integrate/slash-commands/custom
- Microsoft Teams' outgoing webhooks (the HMAC, five seconds, public
  channels, the reply chain; the page updated 2026-11-23):
  https://learn.microsoft.com/en-us/microsoftteams/platform/webhooks-and-connectors/how-to/add-outgoing-webhook

Read on 2026-12-14, for the rest. Where a page was long, parts of it were read through
a model's summary of it; those parts are marked "(summary)" and are to
confirm.

- GitHub, webhooks: validating deliveries (`X-Hub-Signature-256`,
  `X-Hub-Signature` "only included for legacy purposes", constant-time
  comparison):
  https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries;
  delivery headers and the 25 MB cap (the `pull_request` and
  `merge_group` sections: summary):
  https://docs.github.com/en/webhooks/webhook-events-and-payloads;
  responding within 10 seconds, queues, `X-GitHub-Delivery` unchanged on
  redelivery:
  https://docs.github.com/en/webhooks/using-webhooks/best-practices-for-using-webhooks;
  no automatic redelivery, three days:
  https://docs.github.com/en/webhooks/testing-and-troubleshooting-webhooks/redelivering-webhooks,
  https://docs.github.com/en/webhooks/using-webhooks/handling-failed-webhook-deliveries
- GitHub Apps: the JWT:
  https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-a-json-web-token-jwt-for-a-github-app;
  installation tokens (an hour, `repository_ids`, `permissions`, the
  ceiling, the token's format):
  https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-an-installation-access-token-for-a-github-app;
  private keys (PEM, 25, no expiry, a key vault):
  https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/managing-private-keys-for-github-apps;
  permissions (repository tables: summary):
  https://docs.github.com/en/rest/authentication/permissions-required-for-github-apps,
  https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/choosing-permissions-for-a-github-app
- GitHub REST: rate limits:
  https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api;
  conditional requests:
  https://docs.github.com/en/rest/using-the-rest-api/best-practices-for-using-the-rest-api;
  pulls (`state`, `per_page` 100, the schema, `mergeable`):
  https://docs.github.com/en/rest/pulls/pulls; statuses (push access, the
  latest first, 1,000 a sha and context):
  https://docs.github.com/en/rest/commits/statuses; issue comments:
  https://docs.github.com/en/rest/issues/comments
- GitHub, required checks from an app:
  https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches,
  https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/available-rules-for-rulesets;
  the merge queue:
  https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/configuring-pull-request-merges/managing-a-merge-queue;
  a pull request's head ref:
  https://docs.github.com/en/pull-requests/collaborating-with-pull-requests/reviewing-changes-in-pull-requests/checking-out-pull-requests-locally
- GitLab: webhooks (secret token, signing token, headers, auto-disabling,
  group webhooks' tier): https://docs.gitlab.com/user/project/integrations/webhooks/;
  merge request events (`action` values; field meanings: summary):
  https://docs.gitlab.com/user/project/integrations/webhook_events/;
  rate limits: https://docs.gitlab.com/user/gitlab_com/rate_limits/,
  https://docs.gitlab.com/user/gitlab_com/; project access tokens:
  https://docs.gitlab.com/user/project/settings/project_access_tokens/,
  https://docs.gitlab.com/security/tokens/access_token_scopes/; roles
  (commit status row: summary): https://docs.gitlab.com/user/permissions/;
  commit status states: https://docs.gitlab.com/api/commits/; merge
  requests' list: https://docs.gitlab.com/api/merge_requests/; a merge
  request's head ref:
  https://docs.gitlab.com/user/project/merge_requests/merge_request_troubleshooting/
- Gitea: https://docs.gitea.com/usage/webhooks; Forgejo:
  https://forgejo.org/docs/latest/user/webhooks/ (its signature from the
  example's code); whether Gitea keeps `refs/pull/N/head`: not in
  https://docs.gitea.com/usage/pull-request, to confirm in step 2 against
  the real Gitea the e2e starts
- Bitbucket Cloud: webhooks (the signature: summary):
  https://support.atlassian.com/bitbucket-cloud/docs/manage-webhooks/;
  API limits: https://support.atlassian.com/bitbucket-cloud/docs/api-request-limits/.
  Not loaded for this note: its event payloads
  (https://support.atlassian.com/bitbucket-cloud/docs/event-payloads/),
  its pull requests and commit statuses REST pages
  (https://developer.atlassian.com/cloud/bitbucket/rest/api-group-pullrequests/,
  https://developer.atlassian.com/cloud/bitbucket/rest/api-group-commit-statuses/):
  step 2 reads them
- Azure DevOps: web hooks:
  https://learn.microsoft.com/en-us/azure/devops/service-hooks/services/webhooks?view=azure-devops;
  events (pull request fields: summary):
  https://learn.microsoft.com/en-us/azure/devops/service-hooks/events?view=azure-devops;
  retries and probation:
  https://learn.microsoft.com/en-us/azure/devops/service-hooks/troubleshoot?view=azure-devops;
  rate limits:
  https://learn.microsoft.com/en-us/azure/devops/integrate/concepts/rate-limits?view=azure-devops
- Slack: https://docs.slack.dev/authentication/verifying-requests-from-slack,
  https://docs.slack.dev/interactivity/implementing-slash-commands,
  https://docs.slack.dev/apis/events-api/,
  https://docs.slack.dev/reference/methods/users.info,
  https://docs.slack.dev/apis/web-api/rate-limits
- Mattermost: https://docs.mattermost.com/developers/integrate/slash-commands/custom;
  its token's form (read 2026-12-15; the page's sample is 26 characters, and
  the source's `model.NewId` says "a [A-Z0-9] string 26 characters long", a
  zbase32 of a UUID, which is source and not documentation):
  https://developers.mattermost.com/integrate/slash-commands/custom/,
  https://github.com/mattermost/mattermost/blob/master/server/public/model/utils.go
- Ingress controllers (read 2026-12-15, documentation only, none run): the
  request buffering and body size of ingress-nginx
  (https://kubernetes.github.io/ingress-nginx/user-guide/nginx-configuration/configmap/,
  https://kubernetes.github.io/ingress-nginx/user-guide/nginx-configuration/annotations/),
  Traefik's Buffering middleware
  (https://doc.traefik.io/traefik/reference/routing-configuration/http/middlewares/buffering/)
  and Envoy's buffer filter
  (https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_filters/buffer_filter,
  https://www.envoyproxy.io/docs/envoy/latest/api-v3/extensions/filters/http/buffer/v3/buffer.proto)
- Microsoft Teams: https://learn.microsoft.com/en-us/microsoftteams/platform/webhooks-and-connectors/how-to/add-outgoing-webhook;
  Bot Framework:
  https://learn.microsoft.com/en-us/azure/bot-service/rest-api/bot-framework-rest-connector-authentication
