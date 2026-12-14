# Backtests no CI job starts: a pull request watched, a webhook that wakes the watch, and a chat command weighed

Status: accepted (2026-12-14); steps 1 and 2 built, steps 3 to 5 still to do. Under [GOVERNANCE.md](../../GOVERNANCE.md) this adds a
recipe that holds a code host's credentials beside `lapilli serve` and
acts on every pull request of the repositories it is given, and, in a
later step, a command with a port that takes input from outside (a code
host's webhook), so it is designed first, as a pull request, and reviewed
as an attacker would ([CONTRIBUTING.md](../../CONTRIBUTING.md); "Security:
as an attacker reviews it" below, for each entry point). It builds on
[backtests.md](backtests.md) (serve's backtest port, which it uses as it
is), [recipes/backtest](../../recipes/backtest) (whose host scripts write
the comment and the status, and still do), and
[changes.md](changes.md) (a recipe beside serve holds the repository's
credentials, never serve). Its questions are at the end, each with a
proposed answer and what was decided.

What it says of GitHub, GitLab, Gitea, Forgejo, Bitbucket Cloud, Azure
DevOps, Slack, Mattermost and Microsoft Teams was read from their public
documentation on 2026-12-14 ("Sources"). None of it was run against an
account. Where a page didn't say, or only a model's summary of a long page
did, it is said so here, and marked as what a real account would have to
confirm.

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
  is accepted only as a doorbell for it, later: it says which repository
  to look at again, and nothing it carries is believed.
- **Entry point 2, a chat command: rejected.** Not worth building beside
  serve's pages, MCP, the comment every pull request gets, and the links
  from notifications another Run is designing; it would take a chat
  tool's word for who a person is, and put what serve shows only to its
  roles in a channel anyone in it reads.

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
`FAIL_ON_EXPECTATIONS`, `EXPECT_REQUIRED`, `FAIL_MISSED`, `FAIL_ROOM`), the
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

Not in steps 1 to 3. GitHub's merge queue checks each group on a commit of
its own (`gh-readonly-queue/BRANCH/...`), and waits for the required checks
to be reported before it merges; a group whose check isn't reported in time
is removed, "Timed out awaiting a successful CI result" (GitHub's merge
queue page). The watch sets no status on a group's head, so **a branch with
a merge queue must not require `lapilli/backtest` from the watch** until
step 4: the docs say so, and the recipe's README too.

Step 4 takes GitHub's `merge_group` event through `lapilli hooks`: there,
the event's `merge_group.base_sha` and `head_sha` decide what is compared,
as the CI recipe takes them from the event GitHub gives the run, so the
doorbell carries them, checked by the delivery's signature, and the round
checks them as `github.sh` checks a queue's run (the head fetched by the
queue's ref, the base its ancestor). Polling alone can't: a queue's ref
names its pull request and head, not its base. GitHub's GraphQL API may
list a queue's entries with their base; it wasn't read for this note.

GitLab's merge trains run pipelines; an external status on a train's
merge commit isn't a job of its pipeline (pr-backtests.md, "A merge
train"), so the watch doesn't take part in one.

### The doorbell: `lapilli hooks` (step 3)

A command of its own, in Lapilli's image, run as a Deployment of its own
(one replica), not in the watch's pod: containers of one pod share its
network, and the doorbell, which the internet reaches, must reach nothing
the watch does (serve's backtest port, the host's API). Two ports: one
for deliveries, behind a Service and an Ingress of its own, off the
cluster only over TLS, as the backtest port's (`serve.backtest.ingress`);
and one the watch asks, `GET /wakes`, which its NetworkPolicy opens to the
watch's pod alone. Serve has none of it.

```
lapilli hooks --listen :8085 --wakes-listen :8086 --host github \
  --secret-file /etc/lapilli/hooks/secret --repositories 123456789,987654321
```

For a delivery it:

1. **Reads the request line and headers**, 16 KiB at most within 10
   seconds (`MaxHeaderBytes`, `ReadHeaderTimeout`, as `Run` in
   `internal/serve/serve.go` sets them for serve's metrics port), and
   refuses one with an `Origin`, as serve's backtest port does.
2. **Checks what can be checked before the body**: a header token where
   the host sends one (below).
3. **Reads the body**, 1 MiB at most within 10 seconds, at most 4 bodies
   at once and 1 of an address, past them 503: a host's signature is over
   the body, so it is read before its sender is known, as little as can
   be. GitHub caps a payload at 25 MB, far over what a `pull_request`
   event's needs to be; one past 1 MiB is dropped all the same, and the
   next round finds the pull request anyway, which is why the doorbell
   may drop anything.
4. **Checks the signature** in constant time (`hmac.Equal`).
5. **Reads one field**, the repository's id (GitHub's `repository.id`;
   each other host's field in step 3, from its reference), as digits; and
   the event's kind from its header, kept to pull requests. An id
   `--repositories` doesn't name is answered 202 and dropped.
6. **Keeps a wake**: the id, in a set of at most as many as
   `--repositories` names, in memory. The watch asks `GET /wakes` every two
   seconds, and is answered the ids waiting, one a line, the set then
   emptied; it takes only ids it watches, and lists each at most once in
   10 seconds. A wake lost (the doorbell restarted, the watch's ask
   failed) is a round late, no more.
7. **Answers 202** to every delivery it verified, taken or not, and 401
   to one it didn't. Azure DevOps puts a subscription on probation on an
   answer that isn't 2xx or a transient 408, 502, 503 or 504, and loses
   events while it is: a verified event Lapilli doesn't want is still 2xx.

Each host's proof, as its documentation says:

| Host | Proof | Before the body | Replays and duplicates |
|---|---|---|---|
| GitHub (App or repository webhook) | `X-Hub-Signature-256`, `sha256=` and the hex HMAC-SHA256 of the body; `X-Hub-Signature` (SHA-1) is kept for legacy use only, never taken | nothing | no timestamp: a captured delivery verifies again. `X-GitHub-Delivery` is a GUID, the original's when redelivered: kept an hour, 4,096 at most, a repeat dropped |
| GitLab | the signing token (GitLab 19.0 behind a flag, generally available in 19.1, as Standard Webhooks): `webhook-signature` `v1,BASE64`, HMAC-SHA256 of `{webhook-id}.{webhook-timestamp}.{body}`, the key the token without `whsec_`, base64-decoded. Or the older secret token, sent as it is in the `X-Gitlab-Token` header, which GitLab advises against for new webhooks | the secret token; the signing token's id and timestamp | the signing token: a timestamp older than 5 minutes refused, `webhook-id` kept as GitHub's GUID. The secret token: none |
| Gitea | `X-Gitea-Signature`, the hex HMAC-SHA256 of the raw body, with no prefix; or the optional `Authorization` header, apart from the webhook's secret | the `Authorization` header, when set (advised) | `X-Gitea-Delivery`, a UUID of each attempt: a redelivery is another attempt, so not deduplicated by it |
| Forgejo | `X-Forgejo-Signature`, the hex HMAC-SHA256 of the body, as its documentation's example computes it (no table says so); the `Authorization` header option, which Forgejo stores encrypted | the `Authorization` header, when set | `X-Forgejo-Delivery`; retry behaviour not stated |
| Bitbucket Cloud | `X-Hub-Signature`, `sha256=` and a hex HMAC-SHA256 (from a summary of its webhooks page: to confirm); its other headers and retries weren't read | nothing | not read: to confirm with an account |
| Azure DevOps | no signature in the pages read; basic authentication, over HTTPS only, and custom headers | the `Authorization` header | retries a transient failure up to eight times; deduplicated by the event's id, a field not read here: to confirm |

The secret is one file a host (`--secret-file`), read at start and at
each `SIGHUP`, 32 bytes at least, never logged. What a delivery may do
when every check passes is wake one round for one repository the recipe
already watches; what one forged with a stolen secret may do is the same.
No field of the payload decides a commit, a branch, a pull request or a
URL, until step 4 takes a merge group's two commits from GitHub's signed
event.

How it is set up once, by host: a GitHub App's one webhook for every
installation; a GitLab group webhook (Premium and Ultimate only, the group
Owner's) or one per project; Gitea's and Forgejo's per repository (their
organisation and system webhooks weren't read); Bitbucket's and Azure
DevOps' per repository or project, as their pages say (to confirm). With
the doorbell on, `POLL` can be long (15 minutes), a round to catch what a
delivery missed.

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
  commit holds; GitHub's merge queue (step 4) and GitLab's merge trains;
  the hosts but GitHub (step 2). Each is said in
  [docs/limits.md](../limits.md) and the recipe's README.

## Entry point 2: a chat command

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
  another Run designs (`docs/design/firinglinks.md` on the branch
  `JMcunst/firing-links`), which keeps the verdict a signed-in person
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
GitLab's signing token), the body is read first: 1 MiB at most within 10
seconds, four at once and one an address, then one HMAC-SHA256. That is
what anyone who reaches the port can make it do, and the reason the
header token is advised where a host has one.

**What a verified delivery can make it do**: wake one round for one
repository the recipe already watches, at most once in 10 seconds: one
list request more (a `304` on GitHub when nothing changed). It names no
pull request, commit, branch or URL that anything uses. A replayed
delivery (no timestamp on GitHub, Gitea, Forgejo or Bitbucket) does the
same, once its delivery id is past the hour kept, and nothing else. A
stolen secret is worth that, and the doorbell holds nothing else.

**What it holds**: the webhook's secret, a file, in a pod of its own. No
token, no key, and no route out: its NetworkPolicy lets in deliveries
from the Ingress's controller and `GET /wakes` from the watch's pod, and
lets nothing out.

**What it can make the watch do**, taken over whole: answer `/wakes` with
ids, of which the watch takes only those it watches, each at most once in
10 seconds, 64 KiB of answer at most. A repository listed every 10
seconds in place of every `POLL`: on GitHub, `304`s.

**Where names end up**: the repository's id as digits, in its set, its
answer and the log, only when it is one `--repositories` names; the
delivery's id, 64 characters of `[0-9a-fA-F-]` at most, in the log, once a
minute for each refusal's kind; nothing else of a payload is kept or said.

**Answers**: 401 with no word of which check failed; 202 for every
delivery verified; 413 past the body's size; 503 past the reads at once.

**Step 4 (merge queues)** is the first time a payload's fields decide
what is compared: `merge_group.base_sha` and `head_sha`, believed because
GitHub signed them, as `github.sh` believes them because Actions put them
in the run. A stolen secret could then name an older base for a group's
head, and have a success set on it; the round holds the base to be an
ancestor of the head as fetched by the queue's ref, and step 4's review
weighs whether to ask GitHub for the group instead (GraphQL, not read).

### The chat command

Rejected above; were it built, its review would start where this one
ends: a body read before the signature (Slack, Teams), or a static token
in every request (Mattermost); a person's identity from a chat tool in
place of serve's sign-in; PromQL of the asker's run with serve's access;
and what it answers kept by the chat tool, readable by whoever is in the
channel. None of that has a bound Lapilli can hold, which is why it isn't
designed further.

## Where it plugs in

- **`recipes/watch/`** (new): `lib.sh`, the loop and the round, host
  neutral, sourcing `../backtest/safe-path.sh` as the backtest scripts do;
  `github.sh` (step 1) defining `watch_token`, `list_open`, `head_done`,
  `head_ref` and `drive` (the backtest script's variables);
  `gitlab.sh`, `gitea.sh`, `bitbucket.sh`, `azure-devops.sh` (step 2);
  `README.md`. One script a host, as `recipes/changes` has.
- **`recipes/backtest/`**: `status-words.sh` (new), the status's name and
  the descriptions of a run that judged nothing, which the watch sources;
  `lib.sh` holds the same lines between markers rather than sourcing the
  file (as built: a repository's copy of the recipe, and the runners'
  templates, keep their three files; `TestStatusWordsInLib` keeps the two
  the same); nothing else of it changes.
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
  `charts/sync-recipes.sh` copies
  `recipes/backtest` and `recipes/watch` too (a test holds the copies).
  The trust entry is the operator's, in the trust file, as every entry is.
  Step 3 adds `serve.backtest.hooks`: a Deployment of its own,
  `FULLNAME-backtest-hooks`, its secret's Secret, a Service and an
  Ingress, and the NetworkPolicy above; the watch's lets it ask `/wakes`.
- **`cmd/lapilli`** (step 3): `hooks.go`, the command and its flags
  ([commands.md](../commands.md) written by `TestCommandsDocumented
  -write-docs`); **`internal/hooks`** (new): each host's check, as
  functions of a request and a secret, fuzzed.
- **Docs**: [pr-backtests.md](../pr-backtests.md) gets "Without a CI job";
  `recipes/watch/README.md`; the chart's README; ROADMAP's "Pull request
  backtests"; [limits.md](../limits.md); CHANGELOG's Unreleased.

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
- A chat command.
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
  say; the watch then needs `list_open` and `head_done` of them.
- **Rendered-rule changes** ([rendered-changes.md](rendered-changes.md),
  proposed, another Run): rules rendered from a chart are backtested by
  the CI recipe with `RENDER`, never by the watch, which runs nothing a
  commit holds; a change serve proposes to such rules opens its pull
  request by `recipes/changes`, which the watch then backtests like any
  other, of the rule files the repository keeps.
- **Firing links** (another Run): the chat command's questions about an
  alert go there.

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

Step 3: `internal/hooks` against each host's documented signature, from
deliveries made in the test with a known secret; a body read only after
a header token matched, where there is one (counted, not timed); a
signature's every byte changed refused; a repeated GitHub delivery id
dropped; a GitLab signing timestamp of six minutes ago refused (the clock
given, not the wall's); a fuzz test of each check; `/wakes` answering
only ids `--repositories` names, never a payload's other text; and the
watch, given a `/wakes` of ids it doesn't watch, of a line too long, or
of the same id twice in 10 seconds (rounds counted), listing none of
them more.

## Steps

1. **The watch, on GitHub.** `recipes/watch/lib.sh` and `github.sh`, the
   App's token or a token's file, the round as above, through serve's
   port by a plain token; `status-words.sh` shared with the backtest
   scripts; the chart's `serve.backtest.watch`; the tests above; the docs.
   Pull requests whose head is in the repository, into any branch (or
   `BRANCHES`), compared with the branch they go into from where they
   part. Not: forks (never), `RENDER`, `PROMTOOL`, merge queues, the other
   hosts. Serve and the `lapilli` binary unchanged; no ledger schema.
   About 600 lines of sh, 1,200 of tests, 150 of the chart, and docs.
2. **The other hosts**: `gitea.sh` (Gitea and Forgejo; also against the
   real Gitea `test/e2e/backtest.sh` starts), `gitlab.sh` (merge request
   head `refs/merge-requests/IID/head`, which GitLab deletes 14 days after
   a merge request is closed or merged), `bitbucket.sh`, `azure-devops.sh`,
   each with its list, its head's ref, its statuses read back, its fork
   check and its rate limits from its reference, and each backtest script's
   CI variables set as a merge request's pipeline would.
3. **The doorbell**: `lapilli hooks` and `internal/hooks`, each host's
   proof, its Deployment, Service, Ingress and NetworkPolicy.
4. **GitHub's merge queue**, through the doorbell's `merge_group`, once
   step 3 is in use; until then the docs say not to require the watch's
   status where a queue runs.
5. **If one entry proves too narrow**: a trust entry for a watch that pins
   the repositories by id, with the body naming one, so that serve
   supersedes by pull request and keeps 3 waiting and an hour for each
   repository, and the Run history names the repository. A change to
   serve's port, its own design then, only if step 1's use shows it.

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
- `FAIL_ON_ERROR` is true for the watch unless a repository says false: the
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

## Questions for the maintainer

All ten were decided on 2026-12-14, by the maintainer, as proposed: the
note is accepted as written.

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

## Sources

Read on 2026-12-14. Where a page was long, parts of it were read through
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
- Mattermost: https://docs.mattermost.com/developers/integrate/slash-commands/custom
- Microsoft Teams: https://learn.microsoft.com/en-us/microsoftteams/platform/webhooks-and-connectors/how-to/add-outgoing-webhook;
  Bot Framework:
  https://learn.microsoft.com/en-us/azure/bot-service/rest-api/bot-framework-rest-connector-authentication
