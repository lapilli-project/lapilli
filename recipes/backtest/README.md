# Pull request backtests

Each of these scripts backtests the alert rules a pull request (or a merge
request) changes against your metric history, and comments the report on
it: what fired before the change, what fires after, rule by rule, over the
period you name. It runs in the pull request's CI job, where the checkout
already is, and posts with a token of the host's that may comment.

| Script | Host | Needs |
|---|---|---|
| `github.sh` | GitHub, GitHub Enterprise | `GITHUB_TOKEN_FILE`; in GitHub Actions, nothing more ([`action.yml`](action.yml) runs it) |
| `gitlab.sh` | GitLab | `GITLAB_TOKEN_FILE`; in GitLab CI, nothing more |
| `bitbucket.sh` | Bitbucket Cloud | `BITBUCKET_TOKEN_FILE`, and `BITBUCKET_USER_UUID` to edit its comment (below) |
| `azure-devops.sh` | Azure Repos | `AZURE_DEVOPS_TOKEN_FILE`; in Azure Pipelines, nothing more |
| `gitea.sh` | Gitea, Forgejo | `GITEA_TOKEN_FILE`; in Gitea or Forgejo Actions, nothing more; elsewhere `GITEA_API`, `GITEA_REPO`, `PR` |
| `bitbucket-dc.sh` | Bitbucket Data Center | `BITBUCKET_DC_URL`, `BITBUCKET_DC_PROJECT`, `BITBUCKET_DC_REPO`, `BITBUCKET_DC_TOKEN_FILE`, `PR`; `BITBUCKET_DC_USER_ID` to edit its comment ([below](#bitbucket-data-center)) |
| `gerrit.sh` | Gerrit | `GERRIT_URL`, `GERRIT_PROJECT`, `GERRIT_USER`, `GERRIT_TOKEN_FILE`, `PR` (Gerrit Trigger sets it and the project) ([below](#gerrit)) |

Each takes the pull request's number, the repository and the API from its
CI's own variables; outside it, set them (each script's header lists
them). An API is asked over https, or plain http to the machine itself
only: the token goes with each request. Each runs Lapilli in the job, or
sends the rules to `lapilli serve` instead, which backtests them with its
own access to the history and judges them by its record, so that the job
holds no credential for the metrics ([Through lapilli
serve](#through-lapilli-serve)). Each also needs:

- `LAPILLI_VERSION`, the Lapilli release to install, such as `v0.33.0` (one
  with `--markdown`); the action's `version`, which is the release the
  action is at unless given ([below](#the-release-the-action-installs)).
  The archive for the machine is downloaded from the
  release and checked against the release's `SHA256SUMS` before it is
  unpacked; `LAPILLI_SHA256` pins its sum too, which a release replaced
  later can't match. `LAPILLI_RELEASES` downloads from a mirror holding the
  same files, over https and only with `LAPILLI_SHA256`: whoever serves an
  archive could serve a `SHA256SUMS` that agrees. `LAPILLI` runs a
  `lapilli` already on the machine instead. Through `lapilli serve`,
  nothing is installed: these are passed over, the job's log saying so.
- Where the rules are: `PATHS`, directories in the repository,
  space-separated (`alerts`), as `--rules` reads them; or `RENDER`, a
  command that writes them on its stdout, run in each commit's files
  (below). A file named in `PATHS` works too, but renamed in a pull
  request it is a file one commit hasn't: its rules read as taken away on
  one side and added on the other. A path neither commit has, any of them,
  fails the job at once: its rules would never be compared.
- The arguments: `lapilli verdict`'s flags for where the history is and
  over what period, as `lapilli verdict` takes them: `--prometheus URL` (or
  `--google-project`, `--auth`, `--prometheus-token-file`), `--since 14d`, and any
  others, such as `--tz Asia/Seoul` or `--rules-select grafana_alert=1`.
  The recipe gives `--rules`, `--compare`, `--changed-only` and
  `--markdown` itself. A file an argument names in the checkout
  (`--incidents`, `--on-call`, a token's file) is refused: it is the pull
  request's, which could take out the incident its change misses: in any
  directory of the clone, whichever of them `REPO` is or the job runs from.

And, as wanted:

- `INCIDENTS`, a file of incidents in the repository, read from the commit
  the pull request goes into, `TARGET` itself, never the pull request's
  own, nor where it branched from: a file, not a link, of 8 MiB at most. Or `--incidents` with a file from outside the
  checkout, such as one an earlier step wrote from your incident tool
  ([recipes/incidents](../incidents)).
- `IMPACT`, a PromQL expression that returns something while users are
  hurt, whose windows are incidents too (`--impact`); `IMPACT_FOR`, how
  long it must last (`--impact-for`, default `5m`); and `MATCH`, the
  labels a firing and an incident must agree on, comma-separated
  (`--match` each). See [Judged by user impact](#judged-by-user-impact).
- `IMPACT_FILE`, a file of named impact signals in the repository, each
  with its own expression, `for`, `match` and `lead` (`--impact-file`),
  read from the commit the pull request goes into as `INCIDENTS` is, never
  the pull request's own: a file, not a link, of 8 MiB at most. It goes
  with no `IMPACT` nor `IMPACT_FOR`, which are of the one signal with no
  name, and not with `LAPILLI_SERVE`. `--impact-file` among the arguments
  is refused when the file is in the checkout, as `--incidents` is.
- `TARGET`, the commit the pull request goes into (default `HEAD^1`, the
  merge commit's first parent, as GitHub checks a pull request out); or
  `TARGET_BRANCH`, a branch: the clone's `origin/BRANCH` when the checkout
  fetched it (a full clone fetches every branch), or else fetched from
  `origin`, which needs the checkout's credentials kept. The rules compared
  against are those of the commit `HEAD` and the target share last (`git
  merge-base`): what the pull request itself changes, whether the checkout
  is a merge or the pull request's own commit, and so are the
  expectations the rules in place are held to. `INCIDENTS` is the
  target's own, as it is now: a pull request branched from before an
  incident was written down is judged by it all the same. Each script
  defaults it from its CI. `HEAD^1`, given or not, however written
  (`HEAD~1`, `HEAD^`, its hash in any case or short, `HASH^0`, the
  branch's `NAME~1`, as git resolves it; a branch's name alone, such as
  `main`, is the branch the job named), is a merge's first parent, taken
  only of the CI's merge: where the CI says the pull request's head
  (GitHub's `pull_request.head.sha`), `HEAD` the commit it says it merged
  it in (a `pull_request` event's `GITHUB_SHA`, of `refs/pull/N/merge`)
  and `HEAD^2` that head, or, where it says none, `HEAD` a merge. A merge
  with that head for its second parent isn't GitHub's by that alone: one
  the pull request's author pushed has whatever first parent its author
  chose. Of the pull request's own commit, such as GitHub Actions' checkout
  of `pull_request.head.sha`, a merge of its own among them (an "Update
  branch"), it is the pull request's own earlier commit, so with no
  `TARGET_BRANCH` the branch the CI says the pull request goes into is
  taken (GitHub's `GITHUB_BASE_REF`, with `fetch-depth: 0`), and, where it
  says none, a gate (`FAIL_ON_ERROR`, `FAIL_ON_EXPECTATIONS`,
  `FAIL_NO_EXPECTATION`, `FAIL_MISSED`) or `STATUS` is refused, and the job
  fails: give `TARGET` or `TARGET_BRANCH`, or check out the merge. A
  `HEAD` that is neither the head the CI says nor its merge of it, such as
  the pull request's branch checked out by its name (`ref:
  github.head_ref`) after it moved, is refused with a gate or `STATUS`
  whatever `TARGET` is, as both would say of the event's head what was
  read of another commit: the job fails, and its status is a failure on
  the event's head, saying so, whatever `STATUS_SHA` says, so that no
  earlier run's success or pending there stands for this one. Check out
  the head's commit (`ref: pull_request.head.sha`) or the merge, the
  commit GitHub's event names (`GITHUB_SHA`): `refs/pull/N/merge` checked
  out by its name in a run again after the base moved is GitHub's merge
  made again, not that commit, and is refused too, as is a `GITHUB_SHA`
  whose second parent isn't the event's head. In GitHub Actions, an event
  of no pull request (`push`, `workflow_run`) has no merge GitHub made:
  the job giving `PR`, `HEAD` a merge is its author's, and `TARGET`
  `HEAD^1` is refused with a gate or `STATUS`; give `TARGET` or
  `TARGET_BRANCH`, and with `STATUS`, `TARGET_BRANCH`, as the status's
  name says the branch. In a merge queue's run (`merge_group`), the base
  is the event's, `merge_group.base_sha`, and the head its
  `merge_group.head_sha`, which the checkout must be, gates or not; a
  `TARGET` but `HEAD^1`, a `TARGET_BRANCH` or a `STATUS_SHA` of another
  commit is refused ([GitHub Actions](#github-actions)). A
  `TARGET` the job gives where the CI says what the pull request goes into
  (Gitea's Actions, GitLab's merge request pipelines, Bitbucket's and
  Azure's pull request builds) is the job's, and taken as it is, as one
  the script takes from the CI is; `HEAD^1` written out is the default,
  none given, so the script's own is taken. Gitea's and Forgejo's Actions
  make no merge, in any event: `HEAD` a merge is its author's, and the
  branch the pull request goes into is taken. A branch's name in
  `TARGET`, such as `origin/main`, is that branch in full,
  `refs/remotes/origin/main`, or
  else `refs/heads/origin/main`: git reads a name as a tag's first, and
  anyone who can push a tag could name one `origin/main`, so a name a tag
  has too, or a short hash one is named as, is refused (with a gate or
  `STATUS`, the job fails). A full ref (`refs/remotes/origin/main`) or a
  commit's full hash is taken as it is.
- `KEY`, to tell apart the comments of several jobs on one pull request,
  one per Prometheus say (default `default`).
- `FAIL_ON_ERROR=true`, to fail the job when the backtest fails (below).
- `FAIL_ON_RECORDING=false`, to leave a change to a recording rule out of
  `FAIL_ON_ERROR` and `FAIL_MISSED` (the action's `fail-on-recording`);
  on by default ([`docs/pr-backtests.md`](../../docs/pr-backtests.md)).
- `ALERTMANAGER_CONFIG`, Alertmanager's configuration file in the repository,
  read from both commits: the pull request's is `--alertmanager-config`, so the
  comment starts with the pages before and after, and the commit it goes into's,
  when it has the file and it differs, is `--alertmanager-config-before`, so that
  a change to the routing shows in the pages
  ([Who a firing reached, worked out](../../docs/notifications-worked-out.md))
- `EXPECT`, an expectations file in the repository
  ([docs/design/expectations.md](../../docs/design/expectations.md)): the
  rules that differ are held to it, the pull request's file for the rules
  it proposes and the commit it goes into's for those in place
  (`--expect`, `--expect-before`), and the comment has a table of what the
  change broke. A pull request is held to the expectations in its own
  commit: where the job checks out the pull request's own commit, not a
  merge, a budget the target changed since it branched isn't its until it
  is rebased; a merge (GitHub's, GitLab's merged results pipelines) holds
  it to the target's. A pull request may add the file; one that takes it away is
  read as holding none, what it held shown taken away. `FAIL_ON_EXPECTATIONS=true` fails the job when the change breaks
  an expectation the rules in place meet, and `FAIL_NO_EXPECTATION=true` when
  it adds a rule no expectation holds, each once the comment is posted
  (`EXPECT_REQUIRED`, the second's name before 0.77.0, is read as it until
  the next major release, the job's log saying so once).
  Unlike `FAIL_ON_ERROR`, this isn't a failure of the backtest: the
  comment shows the report, and a branch rule can require the job. Held to
  them, a run that can't judge them fails the job too: the file
  unreadable, a rule that differs not replayed (the history out of
  reach), no report at all; and one that broke them whose comment couldn't
  be posted. Anything else that goes wrong fails it only with
  `FAIL_ON_ERROR`, as before.
- `PROMTOOL`, with `EXPECT`: promtool on the runner (its path, or its name
  on `PATH`, installed in a step before; never one in the checkout, which
  would be the pull request's to run), which runs the scenarios `EXPECT`
  names (`scenarios:`, promtool's own test files, paths relative to it)
  of the rules that differ, and of a rule alike whose test file the pull
  request edits (a pull request that edits only that is judged by it, and
  commented on, in this local mode; serve's backtest port runs no scenario,
  so through it such a pull request is "nothing changed"), before and after
  (`--promtool`). The directory
  `EXPECT` is in is read from each commit as `PATHS` is (`git archive`, a
  symbolic link refused, `MAX_TREE_FILES` and `MAX_TREE_BYTES`), and each
  test file there. promtool reads each, its `rule_files` the rule's group
  as Lapilli writes it whatever the file named, with no environment, 30s
  at most, on Linux within 256Mi of memory (`--promtool-memory SIZE` as
  an argument gives another; give a promtool built with cgo 512Mi), and
  runs nothing of the pull request's: it evaluates PromQL on
  test series of its own. A scenario that fails is broken as a budget is,
  what promtool said in the comment; one that couldn't be run after the
  change (its test file gone, a time out) fails the job with
  `FAIL_ON_EXPECTATIONS=true`, as it can't be judged. Without `PROMTOOL`,
  each scenario is not known, never met. Refused with `LAPILLI_SERVE`:
  serve runs none a pull request sends.
- `FAIL_MISSED=true` (or `1`), with `INCIDENTS`, `IMPACT` or
  `--incidents`: the job fails when the change leaves an incident a rule
  caught before it caught by no rule after it, once the comment says which
  (`lapilli verdict --fail-missed`, which the recipe gives it). A rule left
  alone that still catches it keeps it caught: lapilli replays those too,
  then. Like `FAIL_ON_EXPECTATIONS`, it isn't a failure of the backtest,
  and a run that can't judge it fails the job: a rule that differs not
  replayed, an incident lapilli can't tell caught or missed as a rule
  after the change couldn't be replayed (`missed_not_known`), no report, a
  lapilli without `--fail-missed`. Either gate
  failing fails the job. With `LAPILLI_SERVE`, serve's incidents judge,
  and the rules left alone are judged by serve's record of them
  ([below](#through-lapilli-serve)).
- `BY_WEEK=true` (or `1`): the comment also has the comparison cut by
  week, folded under "Week by week" with a sentence on whether black
  stones are fewer in each (`lapilli verdict --compare --by-week`, which
  the recipe gives it; [compare.md](../../docs/compare.md#week-by-week)).
  With `LAPILLI_SERVE`, the request's `by_week`: the comment and the
  report have the weeks as the report of a run of Lapilli's own does. A
  serve that doesn't know the field (before the one that has it) refuses
  the request as unknown; the recipe says so and asks again without it,
  and the comment is as it is without. The weeks are set side by side
  only with two whole weeks: the action's default period, `since: 7d`, is
  one, and the fold says so; give `since: 14d` (or `LAPILLI_SINCE=14d`),
  which is also the most lapilli serve replays.
- `INTERVALS=true` (or `1`): each precision in the comment has the range
  it could be in, 95%, beside it (`--intervals`). With `LAPILLI_SERVE`,
  the request's `intervals`, with `precision_interval` in the report, and
  asked again without it of a serve that doesn't know it, as `BY_WEEK`.
- `ROOM=true` (or `1`): the comment also has "Still caught, with little
  room now": of the incidents a rule that differs still catches after the
  change, those with little room now that had none before, with how far
  the rule's `for` and its numbers could go and still catch them, before
  and after (`lapilli verdict --compare --room`;
  [compare.md](../../docs/compare.md#still-caught-with-little-room-now)).
  Nothing fails on it. It costs questions of the history, within the
  run's timeout. With `LAPILLI_SERVE`, the request's `room`: serve says only
  what the rule says (its `for` and numbers, the one step tried, and whether
  a replay with it still caught the incident), not how far the history says
  it could go. A serve that doesn't know a field (`by_week`, `intervals`,
  `room` or `sweep`) refuses the request naming it; the recipe says so and
  asks again without that field alone, four times at most.
- `FAIL_ROOM=true` (or `1`), with `ROOM`: the job fails when a row of "Still
  caught, with little room now" is there (`lapilli verdict --compare --room
  --fail-little-room`, [compare.md](../../docs/compare.md#failing-on-it)). A
  row whose room before wasn't worked out and rooms not looked at fail
  nothing (nor a `for` past the 48 hours a request has, not tried, nor a serve
  with `--rooms=false`, whose summary says `rooms.off`). With `LAPILLI_SERVE`,
  the request's `fail_room`.
- `INCIDENT=ID`, with `INCIDENTS`: the comment is of that one incident's
  hours, with a section "ID with this change"
  ([compare.md](../../docs/compare.md#one-incident-with-the-change)); with
  `FAIL_MISSED` the job fails when the change loses it. Not with `ROOM`,
  `SWEEP`, `BY_WEEK` or `INTERVALS`. With `LAPILLI_SERVE`, the request's
  `incident`, for an incident within the days serve's entry backtests.
- `SWEEP=true` (or `1`): the comment also has "Around the changed rules":
  for each rule the change tunes (it moves its number, its `for` or both
  and nothing else of its condition), three at most, a folded table of
  other round numbers and `for`s with the rule before and the change
  marked, judged by the incidents, and whether a row better than the change
  holds on the last 7 days (`lapilli verdict --compare --sweep-changed`;
  [compare.md](../../docs/compare.md#the-numbers-around-a-change)). It picks
  nothing and nothing fails on it. It needs `INCIDENTS` or `IMPACT`, and
  costs questions of the history, within the run's timeout. With
  `LAPILLI_SERVE`, the request's `sweep`: serve says only counts judged from
  firings, and the pairs count toward the 50 rules a backtest replays, with
  the rules that differ. `SWEEP=grid` tries every number with every `for`
  of a Grafana rule too, where `true` tries a cross of them: each pair is a
  replay of its own (`--sweep-grid`; through serve, the request's
  `sweep_grid`).
- `STATUS=true` (or `1`): a commit status on the pull request's head
  commit too, `lapilli/backtest` (`lapilli/backtest/KEY` with a `KEY` of
  its own), success or failure as the job ends, with why, linking to the
  job; set after the comment, whatever became of it. Once the commits are
  found it is set pending, in the host's words (GitHub's, Gitea's and
  Azure DevOps' `pending`, GitLab's `running`, Bitbucket's `INPROGRESS`),
  so that while the job runs, and once it died, it reads as no verdict,
  never as an earlier run's success on the same commit: a job ended by a
  signal (a cancel) or by an error of its own sets it failure, saying so,
  and one killed outright leaves it pending. A pending status the host
  refuses is said, and the run goes on. A job that ends otherwise than
  passing, before or after, sets the one failure where the head is known:
  a run refused, a path of `PATHS` in neither commit, a setting found
  wrong once `STATUS`'s own are read, a clone that hasn't the merge's
  parents; on the head the CI says, or `STATUS_SHA`, or else `HEAD` where
  it is a commit of one parent. Each script takes
  the head commit from its CI (GitHub's and Gitea's event, a merge
  queue's `merge_group.head_sha` among them, GitLab's
  `CI_MERGE_REQUEST_SOURCE_BRANCH_SHA` or `CI_COMMIT_SHA`,
  `BITBUCKET_COMMIT`, `SYSTEM_PULLREQUEST_SOURCECOMMITID`), or `STATUS_SHA`,
  or `HEAD` when it isn't a merge, and sets it only when that is the
  commit read or a parent of it, never the commit the pull request goes
  into nor the one compared against; on GitHub, of a `HEAD` that is
  neither the event's head nor GitHub's merge of it (`GITHUB_SHA`), the
  refusal's failure alone, on the event's head. `STATUS_URL` links elsewhere, https,
  or http to this machine. A status is a commit's and its name's, not a
  pull request's: the same head opened again as a pull request into a
  branch its author chose would set the status the default branch's rule
  requires, judged against that branch. So where the CI says the
  repository's default branch (GitHub's and Gitea's event,
  `repository.default_branch`; GitLab's `CI_DEFAULT_BRANCH`), a pull
  request into another branch sets `lapilli/backtest (into BRANCH)`
  (`lapilli/backtest/KEY (into BRANCH)`), and the default's is left as its
  own pull request set it; a branch whose name holds more than letters,
  digits and `. _ / -`, or 200 of them, sets none. In an event of no pull
  request (GitHub's `push` or `workflow_run`, Gitea's `push`, GitLab's
  branch pipeline), the CI says the default branch alone: the branch is
  `TARGET_BRANCH`, named as the CI's would be, and a job that gives
  `TARGET` instead, or neither, sets no status, as one of the default's
  name, judged against whatever `TARGET` is, would stand for the
  default's pull requests. A rule of another branch requires that
  branch's name, in place of `lapilli/backtest`, which the same head's
  pull request into the default branch sets and would meet the rule
  still; a rule of a pattern (`release/*`) asks one name of every branch
  it matches, none of them each branch's own, so give each such branch a
  rule of its own; and require each status by its name in full, never a
  pattern of names (Gitea's and Forgejo's `lapilli/backtest*`), which
  would take the names a pull request's author makes by the branch they
  open it into. Bitbucket Pipelines doesn't say the
  default branch, and its build status of a key is a commit's: there, two
  pull requests of one branch into two destinations set the same one, the
  last standing for both, so run the step only for pull requests into the
  branches a rule protects. Azure DevOps' status is the pull request's
  own. A status the host refuses is said in the job's
  log, and fails the job only with `FAIL_ON_ERROR=true`. The token needs more for it
  ([Stopping a merge](../../docs/pr-backtests.md#stopping-a-merge) has
  each host's API and scopes).

They need `sh`, `git`, `curl`, `jq` and `tar`, on Linux or macOS.

## What a run does

1. Finds the two commits, and installs Lapilli, unless `LAPILLI` is given
   or the rules go to `lapilli serve`.
2. Reads the rules of the commit the pull request goes into, then of the
   pull request's, from git, as git keeps them (`git archive`, so a
   commit's `.gitattributes` neither leaves a file out nor runs a filter):
   those `PATHS` names, or all of each commit with `RENDER`. A path one
   commit hasn't is a directory with no rules, so a pull request that adds
   the first rules, or takes the last away, is compared too. A commit with
   a symbolic link where the rules are read (anywhere, with `RENDER`) isn't
   read: a link could lead to any file the job can read. Nor, on a runner
   whose file system folds case (macOS's, Windows'), is one with two paths
   under `PATHS` or `LOKI_PATHS` that differ only in case, or one with
   files the runner's file system takes as one: one would be written over
   the other, and its rules never backtested. The job's log names them.
3. With `RENDER`, runs `RENDER_PREPARE`, then `RENDER`, in each commit's
   files, the base's first, and takes what `RENDER` writes as that commit's
   rules.
4. Runs `lapilli verdict --rules PULL-REQUEST --compare TARGET
   --changed-only --markdown`, with the arguments given: only the rules
   that differ are replayed. Or sends both commits' rules to `lapilli
   serve`, which does the same with its own access and record, and waits
   for its report. A recording rule that differs is a change, and
   the comment says it isn't replayed (the alerts that read it are,
   against what it recorded).
5. Finds the comment it posted before: the token's account's, whose first
   line is `[//]: # (lapilli-backtest KEY)`, a link reference definition,
   which no host shows. It edits that one, or posts one. When nothing that
   decides when a rule fires changed and there is no comment yet, it posts
   none; when there is one, it says that nothing changes now. A merge
   queue's run, of no pull request, posts none: the report goes to the
   job's log. In GitHub Actions, the report, as the comment has it but
   its first line, is also added to the step's summary, which the run's
   page shows, whether or not a comment was posted.
6. With `STATUS`, sets the commit status on the pull request's head
   commit, success or failure as the job is about to end, and ends it;
   pending from step 1 on, once the commits are found.

## In each CI

Where no CI job should be added, [the watch](../watch/README.md) runs these
scripts for a repository's pull requests from beside `lapilli serve`.

The recipe's three files (`lib.sh`, `safe-path.sh` and the host's script)
are small: keep a copy in the repository, from the tag of the release you
install, or fetch them at that tag in the job (`ci/backtest/` below), the
three beside each other: a script that can't find `safe-path.sh` says so
and stops. (`status-words.sh` is for the watch, which reads the status's
words from it; a repository's copy doesn't need it.) Run it as `/bin/sh
ci/backtest/HOST.sh`, by the shell's path, not a `sh` that `PATH` finds.
On GitHub, the action needs none of them. Run the job on pull requests that touch the rules, on a
runner that can reach your Prometheus.

### GitHub Actions

```yaml
on:
  pull_request:
    paths: ['alerts/**']
permissions:
  contents: read
  pull-requests: write
jobs:
  backtest:
    # Pull requests from forks: see below.
    if: github.event.pull_request.head.repo.full_name == github.repository
    runs-on: ubuntu-latest # one that can reach your Prometheus
    steps:
      - uses: actions/checkout@v4
        with: {fetch-depth: 2, persist-credentials: false}
      # The commit a release's tag names, which no tag moved changes; it
      # pins the release of lapilli installed too (below).
      - uses: lapilli-project/lapilli/recipes/backtest@COMMIT-OF-THE-vX.Y.Z-TAG # vX.Y.Z
        with:
          paths: alerts
          incidents: incidents.yaml
          prometheus-url: ${{ vars.PROMETHEUS_URL }}
          since: 14d
```

The same action is published as its own repository for GitHub
Marketplace, `lapilli-project/backtest-action`: a wrapper, released with
each Lapilli release, that runs this recipe pinned by the commit of that
release's tag. `uses: lapilli-project/backtest-action@COMMIT-OF-THE-vX.Y.Z-TAG # vX.Y.Z`
works the same, and takes the same inputs but the old names `gcp-project`
and `expect-required`.

In a merge queue, run it on `merge_group` too, with the same `with:`:
the merge group's head (`merge_group.head_sha`) is backtested against the
commit GitHub's event names as its base (`merge_group.base_sha`), the
pull requests ahead in the queue in the head too; no comment is posted,
the report going to the step's log and its summary; and `status` sets
`lapilli/backtest` on the head, where the queue reads a required status.
The `if:` above skips a group's run, whose event names no pull request,
so say so (`github.event_name == 'merge_group' || ...`), and fetch the
history (`fetch-depth: 0`): a group behind another holds more than one
commit over its base. A run whose event has no `merge_group`, whose
`GITHUB_REF` isn't the queue's for the branch
(`refs/heads/gh-readonly-queue/BRANCH/pr-N-SHA`, the event's
`merge_group.head_ref`), or whose `GITHUB_SHA` isn't the head, is refused
at once, with no status; one whose checkout isn't the head, or whose base
isn't an ancestor of it, fails, its status a failure on the head.
Keep the queue's "Only merge non-failing pull requests" on, GitHub's
default, where the status is required: GitHub doesn't say whether a
group's base, behind another group, is the branch's commit or the head
of the group ahead, and with it off, a pull request whose group failed
merges once a group behind it passes. [Stopping a
merge](../../docs/pr-backtests.md#a-merge-queue) has the workflow.

The report is added to the step's summary (`GITHUB_STEP_SUMMARY`) in
every run, a pull request's beside its comment: the comment's Markdown,
but its hidden first line, and nothing else, within the 1 MiB GitHub
takes of a step's summary ([The report in the step's
summary](../../docs/pr-backtests.md#the-report-in-the-steps-summary)).

`fetch-depth: 2` fetches the merge commit's parents; `persist-credentials:
false` keeps the job's token out of the checkout's git configuration,
where `RENDER` could read it. The action's inputs are `version` (default:
the release the action is at), `sha256`, `paths` or `render` and
`render-prepare`, `incidents`, `impact`, `impact-for`, `match`,
`prometheus-url`, `auth`, `google-project`, `aws-region`, `since` (default
`7d`), `args` (more flags, split at spaces and never expanded by a shell),
`target`, `key`, `fail-on-error`, `fail-on-recording`, `expect`, `fail-on-expectations`,
`fail-no-expectation`, `promtool`, `fail-missed`, `incidents-from`,
`incidents-token`, `incidents-env` and `impact-file` ([below](#incidents-from-your-incident-tool)),
`status` (which needs the
job's `statuses: write`), `token` (default the job's own) and `login` (the
account a GitHub App's token comments as, `NAME[bot]`); and, to backtest
through `lapilli serve`, `serve-url`, `audience` and `serve-wait`
([below](#through-lapilli-serve)). `gcp-project` and `expect-required` are
the old names of `google-project` and `fail-no-expectation`, taken until the
next major release with a deprecation notice; given with the new name, either
is an error. For a cloud's
managed Prometheus, sign in first
with the cloud's own action through OpenID Connect (`id-token: write`):
`aws-actions/configure-aws-credentials`, `azure/login` or
`google-github-actions/auth`, and give `auth`; or send the rules to
`lapilli serve`, which needs no sign-in in the job.

### GitLab CI

```yaml
backtest-rules:
  image: alpine:3.20
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
      changes: [alerts/**/*]
  variables:
    GIT_DEPTH: 0
    LAPILLI_VERSION: v0.33.0
    PATHS: alerts
    INCIDENTS: incidents.yaml
    # A CI/CD variable of type File holding a project access token (role
    # Reporter, scope api), masked: GitLab gives its path.
    GITLAB_TOKEN_FILE: $BACKTEST_TOKEN
  script:
    - apk add --no-cache git curl jq
    - /bin/sh ci/backtest/gitlab.sh --prometheus "$PROMETHEUS_URL" --since 14d
```

In a merge request pipeline the script takes the merge request, its
project (`CI_MERGE_REQUEST_PROJECT_ID`) and the API from GitLab's
variables, and the target from `CI_MERGE_REQUEST_TARGET_BRANCH_SHA` (merged
results) or else the target branch, `CI_MERGE_REQUEST_TARGET_BRANCH_NAME`,
which it fetches from `origin` with the job's own credentials, as a
GitLab job's clone keeps them; `GIT_DEPTH: 0` fetches the history they
are in. The rules are compared from where the two parted either way, and
`INCIDENTS` is read from the target as it is. A target branch whose name
holds more than letters, digits and `. _ / -` leaves the merge base
(`CI_MERGE_REQUEST_DIFF_BASE_SHA`), `INCIDENTS` read from it, the job's
log saying so. In a merge train's pipeline (`CI_MERGE_REQUEST_EVENT_TYPE`
`merge_train`), the job checks out a merge commit (`CI_COMMIT_SHA`) of the
source branch's head on the target branch with the merge requests ahead
in the train, GitLab's reference says: it is compared with its first
parent, the commit the pipeline is based on, `INCIDENTS` that commit's,
not with `CI_MERGE_REQUEST_TARGET_BRANCH_SHA`, which the reference says of
merged results pipelines alone; a checkout of another commit, or a
train's commit that isn't a merge of the source branch's head, is
refused, gates or not ([A merge
train](../../docs/pr-backtests.md#a-merge-train)).

### Bitbucket Pipelines

```yaml
pipelines:
  pull-requests:
    '**':
      - step:
          name: Backtest the alert rules
          image: alpine:3.20
          clone:
            depth: full
          script:
            - apk add --no-cache git curl jq
            # BACKTEST_TOKEN: a secured repository variable, a repository
            # access token with the pull requests write scope.
            - export BITBUCKET_TOKEN_FILE=$(command -p mktemp)
            - printf '%s' "$BACKTEST_TOKEN" > "$BITBUCKET_TOKEN_FILE"
            - export BITBUCKET_USER_UUID='{...}' # the token's account, as its first comment's run says
            - LAPILLI_VERSION=v0.33.0 PATHS=alerts INCIDENTS=incidents.yaml /bin/sh ci/backtest/bitbucket.sh --prometheus "$PROMETHEUS_URL" --since 14d
```

Bitbucket Pipelines clones the pull request's branch alone: the script
fetches the destination (`BITBUCKET_PR_DESTINATION_BRANCH`) itself, as
Bitbucket's clone lets a step fetch. A
repository access token can't say whose it is (`GET /user` needs the
account scope, which it can't have): the first run posts a comment and
says, in the job's log, the account it posted as; set
`BITBUCKET_USER_UUID` to it, and later runs edit that comment. Without it,
each run posts one. Bitbucket shows HTML in a comment as text: what
Lapilli folds in `<details>` is a bold line and a list there.

### Azure Pipelines (Azure Repos)

A pull request into an Azure Repos branch runs the pipeline its branch
policy names (Build validation). Give the project's build service
"Contribute to pull requests" on the repository.

```yaml
steps:
  - checkout: self
    fetchDepth: 0
  - script: |
      AZURE_DEVOPS_TOKEN_FILE=$(command -p mktemp)
      printf '%s' "$SYSTEM_ACCESSTOKEN" > "$AZURE_DEVOPS_TOKEN_FILE"
      AZURE_DEVOPS_TOKEN_FILE=$AZURE_DEVOPS_TOKEN_FILE LAPILLI_VERSION=v0.33.0 PATHS=alerts INCIDENTS=incidents.yaml \
        /bin/sh ci/backtest/azure-devops.sh --prometheus "$PROMETHEUS_URL" --since 14d
      command -p rm -f "$AZURE_DEVOPS_TOKEN_FILE"
    env:
      SYSTEM_ACCESSTOKEN: $(System.AccessToken)
      PROMETHEUS_URL: $(PROMETHEUS_URL)
```

The script compares against the branch the pull request goes into
(`SYSTEM_PULLREQUEST_TARGETBRANCH`), as the order of the merge commit's
parents isn't documented: `origin/BRANCH`, which the checkout fetches with
every other branch. The checkout drops its credentials when it is done
(`persistCredentials` is false unless set), so the script fetches nothing
itself; a checkout that leaves the branch out (a `fetchFilter`, a sparse
or shallow fetch) needs `persistCredentials: true` for the script to fetch
it. The comment is a thread of its own, posted
closed: resolved, so the policy that comments be resolved doesn't wait for
it. The token's identity (`connectionData`) and a comment's author are
told apart by their id, as Azure DevOps documents both; this hasn't been
checked against an account.

### Gitea and Forgejo Actions

```yaml
on:
  pull_request:
    paths: ['alerts/**']
jobs:
  backtest:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with: {fetch-depth: 0, persist-credentials: false}
      - run: |
          GITEA_TOKEN_FILE=$(command -p mktemp)
          printf '%s' "$BACKTEST_TOKEN" > "$GITEA_TOKEN_FILE"
          GITEA_TOKEN_FILE=$GITEA_TOKEN_FILE LAPILLI_VERSION=v0.33.0 PATHS=alerts INCIDENTS=incidents.yaml \
            /bin/sh ci/backtest/gitea.sh --prometheus "$PROMETHEUS_URL" --since 14d
        env:
          # A bot's token: write:issue, read:repository, read:user.
          BACKTEST_TOKEN: ${{ secrets.BACKTEST_TOKEN }}
          PROMETHEUS_URL: ${{ vars.PROMETHEUS_URL }}
```

Actions checks out the pull request's own commit there: the script takes
the branch it goes into (`GITHUB_BASE_REF`) as `fetch-depth: 0` fetched
it, `origin/BRANCH`, without the credentials `persist-credentials: false`
keeps from the job, and compares from where they
parted.

### Bitbucket Data Center

`bitbucket-dc.sh` is for Bitbucket Data Center (once Bitbucket Server);
Bitbucket Cloud is `bitbucket.sh`. **It is checked against a stand-in built
from Atlassian's API description, not against a real server**; what only a
real server can confirm is [listed below](#what-bitbucket-data-center-leaves-open).

Run it from whatever builds the pull request (Jenkins, Bamboo, another CI),
in a checkout of the pull request's own head commit, not a merge of it with
the branch it goes into, with that branch fetched from `origin`:

```sh
BITBUCKET_DC_TOKEN_FILE=$(command -p mktemp)
printf '%s' "$BACKTEST_TOKEN" > "$BITBUCKET_DC_TOKEN_FILE"
BITBUCKET_DC_URL=https://bitbucket.example.com BITBUCKET_DC_PROJECT=TEAM BITBUCKET_DC_REPO=alerts \
  BITBUCKET_DC_TOKEN_FILE=$BITBUCKET_DC_TOKEN_FILE BITBUCKET_DC_USER_ID=42 PR=7 \
  LAPILLI_VERSION=v0.33.0 PATHS=alerts INCIDENTS=incidents.yaml \
  /bin/sh ci/backtest/bitbucket-dc.sh --prometheus "$PROMETHEUS_URL" --since 14d
command -p rm -f "$BITBUCKET_DC_TOKEN_FILE"
```

- `PR` is the pull request's id: Jenkins' Bitbucket Branch Source has it in
  `CHANGE_ID`.
- `BITBUCKET_DC_HEAD`, where what started the job says which commit it was
  started for. Without it the pull request's latest commit is read as the
  job runs, and a checkout that isn't it (a push since) ends the job failed,
  with no report and no status: that commit's own run says it.
- `BITBUCKET_DC_USER_ID`: the API has no way to ask which account a token
  is. The first comment's run says it in the job's log; set it then, and
  later runs edit that comment. Without it, each run posts one.
- `MAX_BYTES`: the pull request's activities, read to find the comment,
  are held to this many bytes together (default 268435456, 256 MiB). Past
  it the comment isn't looked for, and the job says so.
- **The token** is an HTTP access token, best a repository's, with
  repository **read**, or **write** where the server refuses read to a
  comment or a status (which of the two a server asks isn't settled by its
  documentation). It can't merge. A personal project (`~user`) is refused.
- **The status** (`STATUS=true`) is a build status on the commit,
  `INPROGRESS`, then `SUCCESSFUL` or `FAILED`, with the key
  `lapilli-backtest` (with `KEY`, `lapilli-backtest-KEY`; into a branch
  other than the default, `lapilli-backtest (into BRANCH)`, the branch's
  `/` written `:`, so that `release/1.x` is `release:1.x` and apart from
  `release-1.x`). To stop a
  merge, a repository admin lists that key in the *Required builds* merge
  check: the recipe sets no check.
- **That check is no boundary against anyone who can read the repository**,
  the pull request's author included: posting a build status takes only
  that, and the key is public, so they can post `SUCCESSFUL` over the
  recipe's `FAILED`, or, on a server where only a status's first poster may
  write over it, post it first. A reviewer must read the comment. A status
  the server refuses, pending or final, fails the job whatever
  `FAIL_ON_ERROR` says.
- **A pull request from a fork** gets no status and no gate: with `STATUS`
  or a gate the job fails, saying why, as the `origin/BRANCH` a clone of the
  fork compares against is its author's to choose. Without either, the report
  alone is posted.
- A Jenkins job that builds through Bitbucket Branch Source also sends a
  build status of its own; the recipe's is under a key of its own.

### Gerrit

`gerrit.sh` reviews a change's patch set: a message with the report, and,
with `STATUS`, a vote on a label of Lapilli's own, which a submit
requirement holds the change to. Read [Pull requests from
forks](#pull-requests-from-forks) before giving a job the token: any
registered user's change may start it. Run it from Gerrit Trigger, Zuul or
any job that checks out the patch set's own commit (`refs/changes/..`), with
the change's branch fetched from `origin`:

```sh
GERRIT_TOKEN_FILE=$(command -p mktemp)
printf '%s' "$BACKTEST_TOKEN" > "$GERRIT_TOKEN_FILE"
GERRIT_URL=https://review.example.com GERRIT_PROJECT=team-a/alerts GERRIT_USER=lapilli \
  GERRIT_TOKEN_FILE=$GERRIT_TOKEN_FILE PR="$GERRIT_CHANGE_NUMBER" PATCHSET="$GERRIT_PATCHSET_NUMBER" \
  GERRIT_LABEL=Lapilli-Backtest STATUS=true \
  LAPILLI_VERSION=v0.33.0 PATHS=alerts INCIDENTS=incidents.yaml \
  /bin/sh ci/backtest/gerrit.sh --prometheus "$PROMETHEUS_URL" --since 14d
command -p rm -f "$GERRIT_TOKEN_FILE"
```

- Gerrit Trigger's `GERRIT_CHANGE_NUMBER` and `GERRIT_PATCHSET_NUMBER` are
  `PR` and `PATCHSET` by default. A Zuul job passes `zuul.change` and
  `zuul.patchset` as `PR` and `PATCHSET`, checks out the patch set's
  revision, and gives `TARGET=refs/remotes/origin/BRANCH`: Zuul's merge of
  the changes ahead in the queue isn't backtested as the change yet.
  Without `PATCHSET`, the checkout must be the change's current patch set.
- The change is compared with the branch it goes into now, as Gerrit says.
  Gerrit Trigger's `GERRIT_BRANCH`, when set, must be that one: a change
  moved since the event fails the job; trigger it again.
- **The token** is the account's authentication token (its HTTP password,
  on older servers), of a service account in the CI's group with Read on the
  project.
- **A message per patch set**, tagged `autogenerated:lapilli-backtest-KEY`,
  which lets Gerrit hide those of older patch sets. Messages can't be
  edited: run again on the same patch set, a report is posted only when it
  differs (its period aside). A message is cut to 16,000 bytes.
- **The vote** (`STATUS=true` with `GERRIT_LABEL`) is -1 when the job ends
  badly, +1 when it ends well, and taken back while it runs. `Code-Review`
  and `Verified` are refused: a label of its own, one for each `KEY`. A
  vote of the account's under another tag (another `KEY`'s or job's, or one
  by hand) is neither taken back nor raised, and the job fails; only a -1 is
  cast over its +1. A
  `MERGED` or `ABANDONED` change gets the report and no vote. A vote Gerrit
  refuses, pending or final, fails the job whatever `FAIL_ON_ERROR` says.
- With Gerrit Trigger or Zuul voting themselves, the job's own exit is a
  gate already; the label is for where that isn't the vote a submit
  requirement holds to.

The project's owner sets up the label, who may vote on it and the submit
requirement; the recipe sets none of it (Lapilli writes nothing but alert
rules). In the project's `project.config` (`refs/meta/config`):

```ini
[label "Lapilli-Backtest"]
  function = NoBlock
  value = -1 The backtest failed the change, or couldn't judge it
  value = 0 No backtest of this patch set
  value = +1 Backtested
  defaultValue = 0

[submit-requirement "Lapilli-Backtest"]
  submittableIf = label:Lapilli-Backtest=MAX AND -label:Lapilli-Backtest=MIN
  applicableIf = -branch:refs/meta/config

[access "refs/heads/*"]
  label-Lapilli-Backtest = -1..+1 group lapilli-ci
```

(`lapilli-ci` is the CI's group, listed in the project's `groups` file.)
Give the label no `copyCondition` that carries a vote to a patch set with
another tree or parent: a +1 is for the patch set it was given on. The
recipe can't read the label's definition and doesn't check this.

#### What Bitbucket Data Center leaves open

No Bitbucket Data Center runs in this project's CI. These come from the
documentation alone:

| Not settled by the documentation | What `bitbucket-dc.sh` does meanwhile |
|---|---|
| whether a token with repository read may comment and set statuses | asks as the token allows; a refusal is said in the job's log (give write then) |
| which account a project or repository token comments as | asks none: takes `BITBUCKET_DC_USER_ID` from the first comment |
| whether `INPROGRESS`, or no status at all, stops a merge under *Required builds* | leaves `INPROGRESS`, or sets `FAILED` on a job that doesn't end well, never `SUCCESSFUL` |
| the characters a build status key may hold (the spaces, parentheses and `:` of `(into BRANCH)`) | a status the server refuses is said in the job's log |
| whether the marker line is hidden, and how the report's tables show | finds its comment by that line either way |
| the pull request page's link, and whether activities come newest first | a wrong link leads nowhere and the status is set all the same; the comment with the highest id is taken whatever the order |

## On other CI runners

The scripts run in any CI that has a clone of the pull request. Outside the
host's own, give them what the host's would have: the repository and the
API (`GITHUB_REPO`, `GITEA_API` and `GITEA_REPO`, ...), the pull request's
number (`PR`), the branch it goes into (`TARGET_BRANCH`), and a token in a
file. [`ci/`](ci) holds a template for seven runners, each with a short
README. Keep the script, `lib.sh` and `safe-path.sh` in `ci/backtest/`, as
the templates name them.

On Jenkins, Buildkite, CircleCI, CodeBuild and TeamCity, `lib.sh` reads the
runner's own variables and says what it took, on one line of the job's log.
This is new in v0.76.2: keep scripts from v0.76.2 or later. It fills only
what the job hasn't given, so your `PR`, `TARGET_BRANCH` and `TARGET` win,
and it does nothing inside a host's own CI.

| Runner | Template | Read from the runner | Yours to give |
|---|---|---|---|
| Jenkins | [`Jenkinsfile`](ci/jenkins/Jenkinsfile) | the number, the target | the repository and API, the token |
| Buildkite | [`pipeline.yml`](ci/buildkite/pipeline.yml) | the number, the target, the head | the same |
| CircleCI | [`config.yml`](ci/circleci/config.yml) | the head | the number and the target too |
| CodeBuild | [`buildspec.yml`](ci/codebuild/buildspec.yml) | the number, the target | the repository, the token |
| TeamCity | [`settings.kts`](ci/teamcity/settings.kts) | that it is TeamCity | the number and the target too |
| Google Cloud Build | [`cloudbuild.yaml`](ci/cloudbuild/cloudbuild.yaml) | nothing | all |
| Tekton | [`task.yaml`](ci/tekton/task.yaml) | nothing | all |

On all of them:

- **A fork's pull request gets no backtest and no status.** Each template,
  or a setting of the runner's named below, keeps it out. With a gate or
  `STATUS`, `lib.sh` also refuses one the runner says is a fork's (Jenkins,
  Buildkite, CircleCI); without, it warns and goes on. Neither keeps a fork
  out where the pipeline file is the pull request's own: the runner's
  setting does ([Pull requests from forks](#pull-requests-from-forks)).
- **The templates set no `STATUS`.** Gate on the job's own result. If you
  set `STATUS`, know that on these runners the status names no target
  branch (`lapilli/backtest`, never `(into BRANCH)`), so a required status
  could be met by the same head opened again into another branch.
- **What was checked.** Jenkins with the Gitea plugin has an end-to-end
  test in CI (`test/e2e/backtest-jenkins.sh`). The others are written from each runner's documentation and tested
  with stand-ins for its variables and commands, not on a real account.

### Jenkins

A multibranch pipeline or an organization folder, with GitHub, Gitea,
GitLab or Bitbucket branch sources. [`ci/jenkins/Jenkinsfile`](ci/jenkins/Jenkinsfile)
is Gitea's (and Forgejo's); for GitHub, give `GITHUB_REPO` in place of
`GITEA_API` and `GITEA_REPO`, the variable `GITHUB_TOKEN_FILE`, and run
`github.sh`.

**What it takes**: an agent with `git`, `jq`, `curl` and `sha256sum`; a
"Secret file" credential `backtest-token` holding a token that may comment
on the pull request (a bot's, with what [Safety](#safety) lists); and the
three files in `ci/backtest/`.

**What the job gives**: `CHANGE_ID` is the pull request's number and
`CHANGE_TARGET` the branch it goes into. The pull request is compared from
where it parted from that branch, under either strategy.

**Why the target matters.** With "Merging the pull request with the current
target branch revision", Jenkins builds a merge whose *first* parent is the
pull request's head, the other way round from GitHub's. Comparing that
merge with `HEAD^1`, as a job with no target would, compares it with the
pull request's own commit: the comment then shows what *main* changed, not
the pull request. Where the target is known, `HEAD^1` is never taken. The template also passes `TARGET_BRANCH="$CHANGE_TARGET"`, which
covers scripts older than v0.76.2, and stops a run whose target is
named in a way the scripts can't use.

**Settings to keep**, in the branch source:

- the strategy "Merging the pull request with the current target branch
  revision", which fetches the target branch. With "The current pull
  request revision" alone, the target isn't in the clone: add the "Specify
  ref specs" trait with `+refs/heads/*:refs/remotes/@{remote}/*` (not
  checked on a real Jenkins);
- trust "From users with Admin or Write permission", or narrower: of a pull
  request from anyone else, Jenkins takes the `Jenkinsfile` from the base
  branch, but still checks out the pull request's files, the scripts in
  `ci/backtest/` among them;
- with GitHub Branch Source, 1989.v8b_98b_d4859b_7 or later: Jenkins'
  advisory SECURITY-3876 (2026-12-09) says earlier versions trust forks
  owned by the origin repository's owner.

**Forks.** A fork's pull request has `CHANGE_FORK` set, and the template's
`when` skips it. A pull request Jenkins trusts can change the `Jenkinsfile`
and the scripts, with the job's credentials.

**Gating.** Jenkins reports the build's own result on the pull request's
head: require that. Jenkins names no head commit, so `STATUS` needs
`STATUS_SHA`, and is refused without it.

**Not a multibranch job** (a freestyle job, a webhook plugin of its own):
there is no `CHANGE_ID` or `CHANGE_TARGET`, so nothing is read. Give `PR`
and `TARGET_BRANCH`. Without a target, a merge is compared with its first
parent, which for a merge Jenkins made is the wrong one.

### CircleCI

[`ci/circleci/config.yml`](ci/circleci/config.yml), for a GitHub App
pipeline with a pull request trigger.

**What it takes**: a context `backtest` with `BACKTEST_TOKEN`.

**What the job gives**: `CIRCLE_SHA1`, the commit built. The pull request
and its target are the pipeline values
`pipeline.event.github.pull_request.number` and `.base.ref`, which the
template passes as `PR` and `TARGET_BRANCH`. `CIRCLE_PULL_REQUEST` isn't
used: with several pull requests of one branch it names one at random. A
project without a GitHub App trigger has no such values: give `PR` and
`TARGET_BRANCH` yourself.

**Forks.** A forked build has `CIRCLE_PR_NUMBER`, and the template stops
there. Keep "Pass secrets to builds from forked pull requests" off.

**Through lapilli serve**: set `LAPILLI_SERVE`, and the job asks
`circleci run oidc get` for an ID token of that audience
([Through lapilli serve](#through-lapilli-serve); the trust entry is
`ci: circleci`). A job rerun with SSH is refused: someone has a shell in it.
So is a token that doesn't say `oidc.circleci.com/ssh-rerun` is `false`.
CircleCI documents that claim on its tokens; whether a token that
`circleci run oidc get` asks for carries it is not confirmed on a real job.
If yours doesn't, every backtest of the job is refused, and serve's log
says the claim is missing.
On CircleCI the scripts don't send a `LAPILLI_ID_TOKEN` whose audience is
a UUID alone, as CircleCI's default (the organization's id) is. On another
CI such a token is sent, and serve's trust file decides.

### Buildkite

[`ci/buildkite/pipeline.yml`](ci/buildkite/pipeline.yml).

**What it takes**: the pipeline's secret `BACKTEST_TOKEN`.

**What the job gives**: `BUILDKITE_PULL_REQUEST`, the number;
`BUILDKITE_PULL_REQUEST_BASE_BRANCH`, the target; `BUILDKITE_COMMIT`, the
head. With the merge refspec
(`BUILDKITE_PULL_REQUEST_USING_MERGE_REFSPEC`) the checkout is a merge and
`BUILDKITE_COMMIT` isn't taken for the head, so `STATUS` needs
`STATUS_SHA="$BUILDKITE_PULL_REQUEST_HEAD_COMMIT"`, and a gate or a status
is refused unless HEAD is that commit or a merge whose second parent it is.

**Forks.** The step's `if:` skips a fork's pull request. Keep "Build pull
requests from third-party forked repositories" off: with it on, a fork can
change the pipeline. `lib.sh` also takes a pull request whose
`BUILDKITE_PULL_REQUEST_REPO` isn't the pipeline's `BUILDKITE_REPO`, by
host and path, for a fork's.

**Through lapilli serve**: set `LAPILLI_SERVE`, and the job asks
`buildkite-agent oidc request-token` for an ID token of that audience. The
trust entry (`ci: buildkite`) pins the organization and the *pipeline*, not
a repository: whoever may edit the pipeline may point it elsewhere. It
takes builds from a webhook, the UI and the API, never a scheduled one or
one another pipeline triggered.

### TeamCity

[`ci/teamcity/settings.kts`](ci/teamcity/settings.kts), a step of a build
with the Pull Requests build feature.

**What it takes**: the password parameter `env.BACKTEST_TOKEN`.

**What the job gives**: the parameters `env.PR` and `env.TARGET_BRANCH`,
set to `%teamcity.pullRequest.number%` and
`%teamcity.pullRequest.target.branch%`. TeamCity's own are not environment
variables, so a build of your own has to set these too. Keep them as
`env.` parameters: TeamCity writes a `%parameter%` in a script's text into
the script, and a branch's name can hold `$(...)`.

**Forks.** Set the build feature's "By authors" filter. **On Azure DevOps**
TeamCity builds Azure's merge, and a status set on it is never shown: leave
`STATUS` off.

### Google Cloud Build

[`ci/cloudbuild/cloudbuild.yaml`](ci/cloudbuild/cloudbuild.yaml), for a
pull request trigger.

**What it takes**: the token in Secret Manager as `backtest-token`.

**What the job gives**: nothing by itself. The step passes `$_PR_NUMBER`
and `$_BASE_BRANCH` as `PR` and `TARGET_BRANCH`, and unshallows the clone,
which has one commit. Its `origin` must be able to fetch the target branch.

**Forks.** Keep the trigger's comment control, so that an outside
contributor's pull request waits for an owner's `/gcbrun`.

### AWS CodeBuild

[`ci/codebuild/buildspec.yml`](ci/codebuild/buildspec.yml), for a pull
request webhook, with a "Full" clone depth.

**What it takes**: the token in Secrets Manager as `backtest/github-token`.

**What the job gives**: `CODEBUILD_WEBHOOK_TRIGGER` (`pr/N`) and
`CODEBUILD_WEBHOOK_BASE_REF`, the target.

**Forks.** On a fork's pull request CodeBuild runs the fork's
`buildspec.yml` and `ci/backtest/` scripts, with the token and the
project's role. Set the project's pull request build policy
([Pull request comment approval](https://docs.aws.amazon.com/codebuild/latest/userguide/pull-request-build-policy.html)):
`requiresCommentApproval` `FORK_PULL_REQUESTS` (or `ALL_PULL_REQUESTS`),
with `approverRoles` `GITHUB_ADMIN`, `GITHUB_MAINTAIN` and `GITHUB_WRITE`.
AWS says it is on by default for newly created projects, so check an older
one. A fork's pull request then gets no backtest and no status until one of
those approves it, and an approved one runs its own scripts with the token:
read them first. A buildspec kept in the project doesn't help, since the
scripts still come from the checkout. A webhook filter on
`ACTOR_ACCOUNT_ID`, if you use one too, is a regular expression. Our advice
(AWS's pages don't say it) is to anchor it, `^(1111|2222)$`, so that it
can't match an account whose id only holds one of yours.

### Tekton

[`ci/tekton/task.yaml`](ci/tekton/task.yaml), a Task for a PipelineRun
that Pipelines-as-Code or a TriggerBinding fills in.

**What it takes**: a Secret `backtest-token` with a key `token`.

**What the job gives**: nothing by itself: the parameters `pr`,
`target-branch`, `repository` and `prometheus-url`, and for a status
`status: "true"` with `head`.

**Forks.** Keep one out with Pipelines-as-Code's access rules, or, with
Triggers, with the interceptor's `secretRef` and a filter of your own.
Without the webhook's secret checked, anyone who reaches the listener sets
these parameters.

## Rules rendered from a chart

`RENDER` runs in a copy of each commit's files, with `REPO` the clone's
full path, and writes the rules: a Helm chart's whole rendering, or a
Kustomize overlay's, of which only the documents of rules are read, the
rest passed over, counted, and said in the comment. Render both commits
with the same values files and flags, so that only the pull request
differs:

```yaml
      - uses: lapilli-project/lapilli/recipes/backtest@COMMIT-OF-THE-vX.Y.Z-TAG # vX.Y.Z
        with:
          render: helm template monitoring charts/monitoring -f charts/monitoring/values-prod.yaml
          render-prepare: helm dependency build charts/monitoring >&2
          prometheus-url: ${{ vars.PROMETHEUS_URL }}
          args: --rules-select grafana_alert=1
```

`RENDER_PREPARE` runs first, for what a commit lacks (a chart's
dependencies); what it writes goes to the job's log, not read as rules. A
rendering with no rules in it is no rules on that side, but a command that
fails is a failure: for a chart the pull request adds, which the commit it
goes into hasn't, say so in the command, `[ ! -d charts/monitoring ] ||
helm template monitoring charts/monitoring`.

`RENDER` and `RENDER_PREPARE` run what the pull request holds (a chart's
templates, a Kustomize plugin) with the job's rights. Each commit's run has
a `HOME` of its own, the base's first, and of the job's environment only
`PATH`, `TMPDIR`, the locale (`LANG`, `LC_ALL`, `LC_CTYPE`, `TZ`), the
proxy and CA settings (`HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY`,
`ALL_PROXY`, `SSL_CERT_FILE`, `SSL_CERT_DIR`) and Helm's own directories
(`HELM_CONFIG_HOME`, `HELM_CACHE_HOME`, `HELM_DATA_HOME`, `HELM_PLUGINS`,
`HELM_REPOSITORY_CACHE`; where the job sets `XDG_CONFIG_HOME`,
`XDG_CACHE_HOME` or `XDG_DATA_HOME` instead, the `helm` directory in each).
So what an earlier step's `helm repo add` or `helm registry login` kept
there, where Helm keeps it by default, is still found, and a render that runs code can read it. Kept under
the job's `HOME` alone (no `XDG_CONFIG_HOME`), it isn't, as each commit's
run has a `HOME` of its own: add the repository in `render-prepare`, or name
`HELM_CONFIG_HOME` in the job's `env:`.

Nothing else is given: not the job's registry or cloud credentials
(`DOCKER_CONFIG`, `KUBECONFIG`, `AWS_*`,
`GOOGLE_APPLICATION_CREDENTIALS`), nor any other variable. A command that
needs one names it in `RENDER_ENV`, space-separated, in the step's or job's
`env:`: a registry helm logs in to through Docker's configuration
(`DOCKER_CONFIG`), a cloud's registry helper (`AWS_PROFILE`,
`GOOGLE_APPLICATION_CREDENTIALS`, ...), a repository's password the command
passes itself, Kustomize's plugin home or a version manager's directory:

```yaml
        env:
          RENDER_ENV: CHART_USER CHART_PASSWORD
```

`HELM_REGISTRY_CONFIG` and `HELM_REPOSITORY_CONFIG` are not given either,
whatever they name: a job may point one at a file holding every login it has,
such as Docker's `config.json`. To share a login or a repository list kept in
such a file on purpose, name the variable (`RENDER_ENV: HELM_REGISTRY_CONFIG`);
the pull request's render can then read every login in the file. Safer is a
file that holds the chart registry's login alone.

The command can read what is named, so name only what the render needs.
The recipe's and the CI's own tokens (`GITHUB_TOKEN_FILE` and the other
scripts' token files, `LAPILLI_ID_TOKEN`, `GITHUB_TOKEN`, `CI_JOB_TOKEN`,
`SYSTEM_ACCESSTOKEN` and the like, CircleCI's ID tokens, Buildkite's agent
and job API tokens and its S3 keys, TeamCity's build properties file, GitHub
Actions' files a step writes to, and on CodeBuild the container's
credentials, the project's role) are never given, though `RENDER_ENV` names
them. This is defence in depth, not a boundary. What runs is the job's own
user: it can read any file the job can, the token's file among them; on
Linux, the environment every process of the job started with, the recipe's
and the CI's runner's included, under `/proc/PID/environ`; and it can
change what the job does next. Helm's `template` runs no code of the
chart's; a Kustomize plugin, or a `RENDER` that runs the repository's
scripts, does. That is one reason forks are kept out.

## Rules rendered from Terraform

Rules kept with the Grafana provider's `grafana_rule_group` are read from
the JSON Terraform writes of a plan, where every value is resolved:

```yaml
      - uses: lapilli-project/lapilli/recipes/backtest@COMMIT-OF-THE-vX.Y.Z-TAG # vX.Y.Z
        with:
          render-prepare: terraform init -input=false >&2
          render: terraform plan -refresh=false -out=tfplan >/dev/null && terraform show -json tfplan
          prometheus-url: ${{ vars.PROMETHEUS_URL }}
```

The job needs Terraform, and `terraform init` (in `RENDER_PREPARE`) so that
the provider is there. Whether the plan also needs the provider's own
settings (the Grafana's URL and credentials) isn't something Lapilli has
checked: give the job what your configuration needs to plan. Only the
`grafana_rule_group` resources are read, from the root module and its child
modules; the rest of the plan is passed over.

A plan's JSON holds every resource's values, the sensitive ones among them
(a data source's credentials, a password), and a plan of a real
configuration is large. So the recipe keeps only the `grafana_rule_group`
resources of what `RENDER` writes, with `jq`, before anything leaves the
job: nothing else of the plan is sent to `lapilli serve`, kept in a
ledger or passed to `lapilli verdict`. Anything else that posts a plan's
JSON to serve's port should send only those, as this does:

```sh
terraform show -json tfplan | jq -c '
  def rule_groups: [(.resources // [])[] | select(.mode == "managed" and .type == "grafana_rule_group")
    | {address, mode, type, name} + (if has("index") then {index} else {} end) + {values}];
  def keep: {resources: rule_groups}
    + (if has("address") then {address} else {} end)
    + (if (.child_modules | type) == "array" then {child_modules: [.child_modules[] | keep]} else {} end);
  {format_version}
    + (if (.planned_values.root_module | type) == "object" then {planned_values: {root_module: (.planned_values.root_module | keep)}} else {} end)
    + (if (.values.root_module | type) == "object" then {values: {root_module: (.values.root_module | keep)}} else {} end)'
```

serve keeps only the rule groups of a Terraform JSON it is sent, as well.

## Judged by user impact

Without incidents, the comment counts firings: what fired before the
change and what fires after. It can't say what a rule that differs would
have caught, or missed. `INCIDENTS` gives the incidents written down;
`IMPACT` gives the times users were hurt, as a PromQL expression that
returns something while they are, whose windows become incidents too
(`lapilli verdict --impact`), so a thin incident log still works.
`IMPACT_FOR` is how long a window must last (`--impact-for`, default
`5m`; a second or more, as lapilli reads it: `10m`, `1.5h`, `1d12h`, but
not a bare number nor `ms`), and `MATCH` the labels a firing and an incident must agree on when
both have them, comma-separated (a `--match` each). By service, each
window carries the service hit, and a firing of one service doesn't catch
another's:

```yaml
      - uses: lapilli-project/lapilli/recipes/backtest@COMMIT-OF-THE-vX.Y.Z-TAG # vX.Y.Z
        with:
          paths: alerts
          prometheus-url: ${{ vars.PROMETHEUS_URL }}
          since: 14d
          # The share of requests that fail, by service, above 1%.
          impact: >-
            sum by (service) (rate(http_requests_total{code=~"5.."}[5m]))
            / sum by (service) (rate(http_requests_total[5m])) > 0.01
          impact-for: 10m
          match: service
```

The comment then counts, for each rule that differs, its firings that
caught an incident and those that caught nothing, before and after, and
lists each incident caught differently: which rule caught it, how long
after it began, and what the other side did. `impact` reaches `lapilli`
as one argument, as it is: never split at spaces, nor expanded by a shell
(`args`, split at spaces, can't hold an expression). In the other CIs, set `IMPACT`,
`IMPACT_FOR` and `MATCH` as variables; GitLab expands `$` in a variable's
value unless it has `expand: false`. `--impact` among the arguments works
too, but not beside `IMPACT`, nor `--impact-for` beside `IMPACT_FOR`:
lapilli would take the last. `--match` among the arguments adds to
`MATCH`. `MATCH` without `IMPACT`, `INCIDENTS` or an argument giving
either, and `IMPACT_FOR` without `IMPACT` or that lapilli wouldn't take,
fail the job at once.

## Through lapilli serve

With `LAPILLI_SERVE`, the URL of `lapilli serve`'s backtest port
(`--backtest-listen`, [docs/serve-connecting.md](../../docs/serve-connecting.md#pull-request-backtests);
the chart's `serve.backtest`), the recipe installs and runs nothing. It
reads both commits' rules as it always does (`git archive`, a symbolic
link refused; `RENDER` and `RENDER_PREPARE` run here, in the job, and
serve gets what they wrote) and the expectations of `EXPECT`, sends them
to serve, and posts the report serve gives back, which is the one
`lapilli verdict --compare --changed-only --markdown` writes, with the
same summary line. Serve replays the rules that differ with its own access
to the history, at its share of the rate, and judges them by its record:
the job needs no credential for the metrics, and no cloud sign-in. The
comment, `FAIL_ON_ERROR`, `FAIL_ON_EXPECTATIONS`, `FAIL_NO_EXPECTATION` and
`STATUS` are as they are without it. `FAIL_MISSED` holds the change to
serve's incidents and impact windows, with no `INCIDENTS` or `IMPACT`: the
rules that differ are judged by the backtest, and the rules left alone by
serve's record, which rules caught each incident: a catch
counts only where the rule was then, as parsed, the rule it is after the
change (one serve reads from Prometheus's rules API, which prints its
expression again, is the rule its file writes). A
rule left alone that serve doesn't run as the pull request has it, or
whose record doesn't hold an incident's time (serve's runs began after
it, or couldn't replay the rule), may have caught it unrecorded: serve
replays those rules over that incident, within a limit, and the incident
is caught or missed. One a rule couldn't be replayed for, or that the limit
left unsettled (`missed_limited`), is not known, and the job fails, as with
lapilli when a rule couldn't be replayed. It needs lapilli serve 0.70.0 or later. Serve runs no scenario `EXPECT` names: each is
said as not run through lapilli serve, and `PROMTOOL` is refused; run
`promtool test rules` in a step of its own to gate on them. The design is
[docs/design/backtests.md](../../docs/design/backtests.md).

On GitHub Actions, give the action `serve-url` and `audience`, and the
job `id-token: write`:

```yaml
permissions:
  contents: read
  pull-requests: write
  id-token: write # the ID token the action asks GitHub for
jobs:
  backtest:
    if: github.event.pull_request.head.repo.full_name == github.repository
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with: {fetch-depth: 2, persist-credentials: false}
      - uses: lapilli-project/lapilli/recipes/backtest@COMMIT-OF-THE-vX.Y.Z-TAG # vX.Y.Z
        with:
          paths: alerts
          expect: expectations.yaml
          serve-url: https://lapilli-ci.example.com
          audience: https://lapilli-ci.example.com
          since: 14d
```

`LAPILLI_SERVE` is https, or plain http to this machine (`127.0.0.1`,
`[::1]`, `localhost`) or to a Service in the cluster,
`NAME.NAMESPACE.svc` or `NAME.NAMESPACE.svc.cluster.local` (each a DNS
label, a letter first), as a runner in the cluster reaches the chart's
Service, `http://FULLNAME-backtest.NAMESPACE.svc:8084`; plain http goes
through no proxy (`--noproxy '*'`), whatever `http_proxy` says, as the
token would cross it in the clear. A name of one label isn't taken in
plain http: it is looked up under the runner's search domains, which
needn't be the cluster's; nor is `NAME.NAMESPACE` alone: a namespace may
be named as a top-level domain, and the name then be one on the
internet. That is wider than what a host's API and a release are taken
at, plain http to the machine itself, and narrower than what serve takes
an identity provider at.

**The token.** Serve takes what its trust file (`--backtest-trust`) names
for the repository: a CI's ID token for the audience the entry names,
which should be the port's URL, never the CI's default; or, where the CI
has none, a plain token. One of:

- `LAPILLI_ID_TOKEN`, the ID token itself, in a variable.
- `LAPILLI_SERVE_TOKEN_FILE`, a file holding the plain token.
- `LAPILLI_SERVE_AUDIENCE`, for `github.sh`, and `gitea.sh` in Forgejo
  Actions: the recipe asks the CI for the job's ID token for that
  audience, as `core.getIDToken(audience)` does
  (`ACTIONS_ID_TOKEN_REQUEST_URL` and `ACTIONS_ID_TOKEN_REQUEST_TOKEN`),
  right before it is sent, for each request. The action does this with
  `audience`. The audience is `LAPILLI_SERVE`'s URL, which no other
  service takes; another is refused unless `SERVE_AUDIENCE_ANY=1` (the
  action's `audience-any: true`) says the trust file names another, the
  job's log saying so. A cloud's audience, or the CI's own default, is
  refused either way:
  `sts.amazonaws.com` (any under `amazonaws.com`, `amazonaws.com.cn` or
  `amazonaws.eu`),
  `api://AzureADTokenExchange`, `//iam.googleapis.com/...`,
  `https://iam.googleapis.com/...`, `https://sts.googleapis.com...`,
  `sigstore`, and GitHub's own, `https://github.com/...`: other services
  take a token for those, and serve, or whoever is on the way to it, could
  use it there. The job's log says when the audience isn't
  `LAPILLI_SERVE` (without a trailing slash): the port's URL is one no
  other service takes. In GitHub Actions, `github.sh` masks the token in
  the job's log (`::add-mask::`, on stdout) as soon as it has it, as
  `core.getIDToken` does; `gitea.sh` doesn't, though Forgejo's runner reads
  the command as GitHub's does: nothing the recipe runs prints the token.

By CI:

- **GitHub Actions.** `permissions: id-token: write` for the job, then
  the action's `serve-url` and `audience` (or `LAPILLI_SERVE` and
  `LAPILLI_SERVE_AUDIENCE` for `github.sh`). Without the permission, the
  job can't ask, and the step fails at once, saying so.
- **GitLab CI.** The job names its ID token, with serve's audience, as
  `LAPILLI_ID_TOKEN`:

  ```yaml
  backtest-rules:
    image: alpine:3.20
    rules:
      - if: $CI_PIPELINE_SOURCE == "merge_request_event"
        changes: [alerts/**/*]
    id_tokens:
      LAPILLI_ID_TOKEN:
        aud: https://lapilli-ci.example.com
    variables:
      GIT_DEPTH: 0
      PATHS: alerts
      LAPILLI_SERVE: https://lapilli-ci.example.com
      GITLAB_TOKEN_FILE: $BACKTEST_TOKEN
    script:
      - apk add --no-cache git curl jq
      - /bin/sh ci/backtest/gitlab.sh --since 14d
  ```

- **Bitbucket Pipelines.** The step asks for an ID token with serve's
  audience under `oidc: audiences:`, and gives the job's
  `BITBUCKET_STEP_OIDC_TOKEN` as `LAPILLI_ID_TOKEN`:

  ```yaml
  pipelines:
    pull-requests:
      '**':
        - step:
            name: Backtest the alert rules
            image: alpine:3.20
            clone:
              depth: full
            oidc:
              audiences:
                - https://lapilli-ci.example.com
            script:
              - apk add --no-cache git curl jq
              - export BITBUCKET_TOKEN_FILE=$(command -p mktemp)
              - printf '%s' "$BACKTEST_TOKEN" > "$BITBUCKET_TOKEN_FILE"
              - export BITBUCKET_USER_UUID='{...}'
              - LAPILLI_SERVE=https://lapilli-ci.example.com LAPILLI_ID_TOKEN=$BITBUCKET_STEP_OIDC_TOKEN PATHS=alerts /bin/sh ci/backtest/bitbucket.sh --since 14d
  ```

  The trust entry pins the repository's and the workspace's UUIDs, as
  the repository's OpenID Connect settings show them (in braces). Bitbucket
  writes its workspace's own audience in every token, beside the step's:
  a token sent to serve is then one that whatever trusts the workspace's
  own audience (an AWS role set up as Bitbucket's guide sets it) takes
  too. Ask for serve's audience alone, in this step alone, and reach serve
  over https; and have those other services trust an audience of their
  own, which the steps that need them ask for under `oidc: audiences:`,
  rather than the workspace's, so that a token serve is sent is of no use
  to them. The token names no pull request: a newer commit's backtest
  waits behind the older one, as on GitLab. The recipe doesn't send
  `BITBUCKET_STEP_OIDC_TOKEN` of itself, and refuses at once a
  `LAPILLI_ID_TOKEN` whose `aud` names Bitbucket's workspace audience
  alone (`ari:cloud:bitbucket:...`, its payload read, not verified), from
  a step that asked for no audience of serve's: serve would refuse it,
  and sending it would hand it over for nothing.
- **Forgejo Actions.** The workflow sets `enable-openid-connect: true`,
  and `gitea.sh` asks for the token with `LAPILLI_SERVE_AUDIENCE`.
- **Gitea Actions and Azure Pipelines.** A plain token, in
  `LAPILLI_SERVE_TOKEN_FILE`, from a secret, as the host's own token is
  kept: Gitea gives no ID token, and Azure Pipelines' is Microsoft
  Entra's, for a service connection, which serve doesn't take. It is a
  long-lived secret: whoever holds it backtests as that entry until it is
  rotated.

**What is sent**, as `POST /v1/backtests`, a JSON body jq writes: each
commit's files, as `--rules` would read them, named by their path under
what `PATHS` names (`alerts/team/api.yaml` as `team/api.yaml`, a file
`PATHS` names by its own name, what `RENDER` wrote as `rules.yaml`); hidden
ones too (a name in the path beginning with a dot), as Prometheus's
`rule_files` glob loads `alerts/.page.yaml` and `alerts/..page.yaml` and
`--rules` reads one that holds rules, serve passing over those that hold
none, but one that isn't UTF-8 text and has no BOM (a `.DS_Store`), and
none under a `.git` directory; one in UTF-16 or UTF-32, its BOM first,
which Prometheus reads as rules, is said as a file that isn't UTF-8 text
is; the expectations, the pull request's and the commit it goes into's (a
file of no bytes is sent, as `""`, as `--expect` takes one; a commit
without the file sends none); the days `--since` gives; `--tz` and `--rules-select`; the pull request's
number and the commit checked out. Its files are sent as text, so a rule
file that isn't UTF-8 isn't sent, and two of `PATHS` holding a file of one
name can't be: each is said in the comment, which file in the job's log.
A request past the 4 MiB serve takes is said before anything is sent.

**Grafana and Loki rules.** Serve backtests rules in Prometheus's format,
and a Grafana-managed rule in `PATHS` (a provisioning file, as `--rules`
reads one) only when each of its queries names, by its uid, a data source
the rules serve runs read already, and asks it as they do. A Loki ruler's
rules come from `LOKI_PATHS` (the action's `loki-paths`): directories or
files in the repository, as `PATHS` names them, none of `PATHS`, with
`PATHS` and not `RENDER`, sent marked as a Loki ruler's, as `--loki-rules`
reads them; serve backtests them where its own rules hold a Loki ruler's,
against its `--loki`, with its tenant. Any other is refused, the comment
saying the rule reads "a data source no rule in effect reads", naming none
of serve's
([docs/serve-connecting.md](../../docs/serve-connecting.md#pull-request-backtests)).
`LOKI_PATHS` is refused without `LAPILLI_SERVE`: `lapilli verdict
--compare` takes no Loki ruler's files.

**Waiting.** Serve answers with an id and a key, and the recipe asks
where its backtest is every `SERVE_POLL` seconds (10), the job's log
saying where it is in the queue and, while it runs, how many of its
requests to the history it has asked, when that changes and every 30
seconds. When serve says to wait (`Retry-After`: a full queue, the entry's
hour, serve not ready yet), it waits so long, 5 minutes at most, and 5
seconds at least, or `SERVE_POLL` if longer, so that a `Retry-After` of 0
isn't a loop of requests (`SERVE_RETRY_MIN`, for tests, lowers the 5, to a
second at least, whatever it and `SERVE_POLL` say). Past
`SERVE_WAIT` (`30m`; the action's `serve-wait`), the backtest is cancelled
(`DELETE`), and the comment says it didn't come back; a job that stops
first, cancelled say, cancels it as it exits.

**What serve decides, refused here.** Where the history is and how it is
asked, and what judges the firings, are serve's: a pull request doesn't
choose the judging that flatters it. With `LAPILLI_SERVE`, `INCIDENTS`,
`IMPACT`, `IMPACT_FOR` and `MATCH` fail the job at once, and so does every
argument but `--since` (whole days, `1d` to `14d`: serve replays what has
settled), `--tz` and `--rules-select`: `--prometheus`, `--google-project`,
`--auth`, `--aws-region`, `--prometheus-token-file`, `--step`, `--late`,
`--scrape-interval`, `--lead`, `--match`, `--refire`, `--sleep-hours`,
`--shifts`, `--on-call`, the `--impact` flags, `--incidents`, `--from`,
`--to`, the `--loki`, `--grafana` and `--ruler` flags, `--alarms`, and any
other. The action's `prometheus-url`, `auth`, `google-project` and
`aws-region` too. `LAPILLI_VERSION`, `LAPILLI_SHA256`, `LAPILLI` and
`LAPILLI_RELEASES` are passed over, and `SERVE_WAIT`, `SERVE_POLL` and the
tokens' variables are refused without `LAPILLI_SERVE`.

**What reads differently through serve**, as the comment's heading says
("judged by lapilli serve's record"):

- Catches are judged against the incidents and impact windows serve keeps:
  a catch that is "not known" in CI with no `INCIDENTS` can be met or
  broken through serve.
- Firings are judged by serve's weeks and its settings, as its change
  reviews are, where `lapilli verdict` judges each by the two weeks before
  it: the same pull request can read differently through serve than in CI
  with a file of the same incidents.
- "While people slept" is by serve's `--sleep-hours` and `--shifts`, not
  the job's flags.
- The comment holds no label of a series a rule read, and a reason a rule
  couldn't be replayed is one of a few of Lapilli's words, never what the
  history said.

**When it can't**, the comment says so, in serve's words where it has
them, and the job succeeds unless `FAIL_ON_ERROR=true`; held to the
expectations, it fails as one whose expectations couldn't be judged:
serve out of reach; the token refused (401: serve's log says why); the
request refused (400: the rules, a bound, or the period, with what period
would fit); a token that started another backtest (409); the same request
asked twice; no room in the queue within `SERVE_WAIT`; a newer commit's
backtest that took this one's place (of a merge queue's run, a group the
queue built again); one that failed in serve, or didn't
finish within its `--backtest-timeout`; one that didn't come back within
`SERVE_WAIT`.

**A newer commit takes the place** of a backtest of the same pull request
still waiting only on GitHub and Forgejo, whose ID token names the pull
request (`ref`, `refs/pull/N/merge`): only of another commit, and on
GitHub, of the same workflow, only of an earlier run of it (the token's
`run_number`), so that two jobs of one run (a `KEY` each) never take
each other's place, nor a run that asks late, or an earlier run run
again, a newer one's. In GitHub's merge queue, a group the queue built
again takes the place of the one of the same pull request and branch
still waiting so, by the queue's `ref`
(`refs/heads/gh-readonly-queue/BRANCH/pr-N-SHA`), never a pull request's
own backtest. GitLab's names a merge request's
source branch, not its number, and Bitbucket's names no pull request, so
a GitLab merge request's or a Bitbucket pull request's older backtests
aren't superseded: each waits its turn and is posted, the newest last,
and the entry's three waiting at most bound how many; nor are those of a
plain token, or of a `push`.

## The release the action installs

Without `version`, the action installs the release it is at: the first
`## [X.Y.Z]` heading in the `CHANGELOG.md` of the commit it is at,
read offline from the files GitHub fetched for the `uses:` line. At the
commit a release's tag names, that is the release (each release's workflow
checks it). Through `lapilli-project/backtest-action`, the release
installed is the one its tag names, as for this path. Dependabot and
Renovate move the commit and its `# vX.Y.Z` comment together, and so the
binary with them; nothing else in the workflow names a release to fall behind:

```yaml
# .github/dependabot.yml
version: 2
updates:
  - package-ecosystem: github-actions
    directory: /
    schedule:
      interval: weekly
```

With the workflow's own file among the paths it runs on (`paths:
['alerts/**', '.github/workflows/backtest.yml']`), the pull request that
moves the commit runs the job too: the new release is installed and run,
and as no rule changed, nothing is posted. Dependabot's pull requests run
with Dependabot's secrets, not the repository's Actions secrets, and with
`impact` set its query runs even when no rule changed: if reading the
history takes a secret (a token for `--prometheus-token-file`, say), each
such run's backtest fails, and says so. Put the same values in
Dependabot's secrets, or expect those runs to fail.

At a commit between two releases (a branch, or a commit no tag names),
the scripts are that commit's and the binary is the release before it,
the first heading below `## [Unreleased]`. A flag the scripts give that
the release hasn't is refused, and the comment says lapilli refused its
arguments. Pin the commit of a release's tag.

A `version` given is installed whatever commit the action is at; the
job's log says when it isn't the release the action is at. The action of
v0.48.0 or before needs `version`, and so does a copy of the action kept
in another repository (`uses: ./ci/backtest`): the release is read from
Lapilli's own files, two directories above the action's, only when
Lapilli's `go.mod` (`module lapilli.dev`) is there. Without it, or with a
`CHANGELOG.md` that names no release, the step fails at once, asking for
`version`.

`sha256` pins one release's archive. Once the `uses:` line moves to
another release, whose archive has another sum, the step installs nothing
and says so in the comment: `LAPILLI_SHA256 isn't the sum Lapilli vX.Y.Z's
SHA256SUMS gives lapilli-vX.Y.Z-linux-amd64.tar.gz (...): not run`; with
`fail-on-error: true`, the job fails. Nothing unpinned runs, but nothing
runs: neither Dependabot nor Renovate changes `sha256`. Put the new
release's sum in the same pull request, from its `SHA256SUMS`; or leave
`sha256` out, and the commit pins the release, whose archive is checked
against its `SHA256SUMS` all the same. Only a pinned sum holds against a
release whose files were replaced later.

## The comment

Lapilli writes it (`lapilli verdict --compare --markdown`, see
[Pull request backtests in CI](../../docs/pr-backtests.md)): the period and its
time zone, how many of the rules that differ couldn't be replayed, if any,
the totals before and after, the rules that differ as a table, the
recording rules that differ, those that couldn't be replayed, with why,
those that differ but fire as they did folded away, and with incidents,
those caught differently. It is cut short at 64,000 characters, saying so. When
nothing that decides when a rule fires changed, it is a heading and one
line.

When something fails (the install, reading a commit, `RENDER`, the
backtest), the comment says what, in a fenced block with the last lines of
what was said about it, and the job succeeds: a backtest that can't run
shouldn't hold a pull request up, unless you ask it to. With
`FAIL_ON_ERROR=true` the job fails too, once the comment says why: also
when a rule that differs couldn't be replayed, and when the comment can't
be posted. A rule that differs couldn't be replayed, for this, whatever
why, as the summary's `unreplayed` counts them: the history out of reach
(not let in, turned away, `--timeout` too short), or the query refused as
written, which is the pull request's to mend. `lapilli verdict`'s own
`--fail-unreplayed`, which fails only on the first, for a scheduled run of
every rule where a rule refused as written would fail each run alike, isn't
taken: the recipe decides when the job fails. A setting that is wrong (no
`PATHS`, a `PATHS` neither commit has, a `TARGET` that isn't a ref, a flag
the recipe gives or decides, a file in the checkout) fails the job at once,
whatever it says.

`lapilli verdict`'s stderr is copied to the job's log as it is written, so
a long backtest, against a Prometheus with a request quota, say, shows how
it is going every 30 seconds rather than looking hung; none of those lines
goes in the comment.

#### Incidents from your incident tool

`incidents-from` names one recipe of [recipes/incidents](../incidents),
`pagerduty`, `incident-io`, `jira`, `github`, `compass`, `grafana-irm`,
`rootly`, `firehydrant`, `servicenow` or `statuspage`, and the action runs it, for the days `since`
says, and gives lapilli what it writes (`--incidents`): no step of your own
before it.

```yaml
      - uses: lapilli-project/lapilli/recipes/backtest@COMMIT-OF-THE-vX.Y.Z-TAG # vX.Y.Z
        with:
          paths: alerts
          prometheus-url: ${{ vars.PROMETHEUS_URL }}
          since: 14d
          incidents-from: jira
          incidents-token: ${{ secrets.JIRA_API_TOKEN }}
          incidents-env: |
            JIRA_URL=https://example.atlassian.net
            JIRA_EMAIL=bot@example.com
            JIRA_JQL=project = OPS AND issuetype = Incident
```

- **Whose recipe.** The release the `uses` line pins, its own files: never
  a file of the pull request's checkout, nor one on the runner's `PATH`.
  The step's shell is `/bin/sh` by its path, not one found on `PATH`, and
  before anything else the step rebuilds `PATH` with shell builtins alone
  (`safe-path.sh`, as for the host scripts below), so that a program the pull
  request adds to a directory an earlier step put on `PATH` isn't what runs
  `mktemp`, `jq` or `dirname` with the token in the environment. The recipe runs in an empty directory, with an empty
  environment but that `PATH`, a `HOME` and `TMPDIR` of its own, the
  proxy and certificate variables the job has
  (`HTTPS_PROXY`, `NO_PROXY`, `SSL_CERT_FILE` and the like), and what
  `incidents-env` gives. Its output is written to a file of mode `0600` in
  a directory of the job's `RUNNER_TEMP` of mode `0700`, which is gone when
  the job's step ends. What it says on stderr is in the log after a `| `.
  A job that is cancelled, its step's shell signalled, stops the recipe and
  removes the token's file.
- **The period.** For a recipe that reads `SINCE` (`pagerduty`,
  `incident-io`, `compass`, `grafana-irm`, `rootly`, `firehydrant`,
  `servicenow`, `statuspage`), `since`
  before now, and the two weeks the record reaches back (a firing is judged
  by an incident in the 14 days before it) and a day more, as a time:
  `since: 7d` asks for 22 days. incident.io's `SINCE` is a date, as its
  header says, so it is given the date; the others a time (RFC 3339).
  `since` is `14d`, `36h`, `1d12h`, `90m` (days, hours, minutes and seconds,
  whole or decimal). PagerDuty documents six months at most, so a `since`
  past 165 days is refused, with the days it asked for. `jira` and `github`
  ask for what their own settings say (`JIRA_JQL`, `LIMIT`): `since` doesn't
  reach them, so a query that doesn't reach back two weeks before `since`
  leaves firings not judged. With `incidents-from`, `--since`, `--from`,
  `--to` and `--incidents` in `args` are refused, in the same step, before
  the tool is asked: the period is `since`'s and the incidents the recipe's.
- **When the tool answers nothing.** No incident for the period is said in
  the step's log and in the comment, and fails nothing: a quiet period is
  legitimate, but a mistyped label or filter, or a token that sees nothing,
  looks the same. Whoever can relabel or edit the incidents in the tool
  changes what judges the pull request, with no review of it.
- **When it fails.** The failure is said in the log, and the job fails as
  every refused run does: the next step records it, the comment says that
  the incidents couldn't be read (never what the recipe wrote), and with
  `status` the commit status is a failure, never an earlier run's success.
- **Titles reach the comment.** The comment shows each incident's id and
  title. An `incidents` file is as public as the repository, but a Jira or
  PagerDuty isn't: where the pull requests' comments can be read by people
  who can't read the tool, give `--redact` in `args` (`args: --redact`),
  which leaves the titles out.
- **The token.** `incidents-token`, a `secrets.` value (the runner masks
  one before any script runs; a value that isn't a secret is shown in the
  step's `env`, which no action can prevent), read-only. It is masked
  (`::add-mask::`) first, each line, with `%` and line breaks escaped as the
  runner reads them; written to a file of mode `0600` in a directory
  of mode `0700` of its own, and given to the recipe as the variable its
  `*_TOKEN_FILE` names (`PAGERDUTY_TOKEN_FILE` and so on), never in a
  command line, never said. It is in a step that runs before the one that
  backtests, so what `RENDER` runs, what lapilli runs and what the pull
  request holds can't read it from an environment or a file. That isn't
  the token kept from all code in the job: the runner's own process holds
  the job's secrets until the job ends, and an earlier step that ran the
  pull request's code can have left a process behind. Where `RENDER` runs
  the repository's scripts, give the backtest a job of its own, which
  has no earlier step. With no token, a pull request from a
  fork (it gets no secrets) fails with a message, and no recipe is run; what
  the pull request holds never takes its place. For `servicenow` with
  `SERVICENOW_USER` in `incidents-env`, the token is that user's password
  (without it, an OAuth access token). `statuspage` with
  `STATUSPAGE_PUBLIC_URL` takes none, and `incidents-token` is refused then;
  the public API gives the 50 most recent incidents only, and the recipe fails when they
  don't reach back over the period. The one recipe that stands in for a
  missing token is `github`: without `incidents-token`, it uses `token`, the
  job's own, which reads this repository's issues with the job's
  `issues: read`; give it a token of its own to read another repository's,
  or another host's. `gh` is given the token from a file read in its own
  environment, as `GH_TOKEN` for github.com and `*.ghe.com`, and as
  `GH_ENTERPRISE_TOKEN` for any other host; the host is `GH_HOST`, else the
  job's own server (`GITHUB_SERVER_URL`), and the job's own token is refused
  for another host, in `GH_HOST` or in `GITHUB_REPO` as `HOST/OWNER/REPO`.
- **The settings.** `incidents-env` is `NAME=value` lines, a name for each
  setting [the recipe's README](../incidents/README.md) documents, such as
  `JIRA_URL`, `JIRA_EMAIL`, `JIRA_JQL`, `JIRA_START_FIELD`, `GITHUB_REPO`,
  `GITHUB_LABEL`, `LIMIT`, `ALERTS`, `ALERT_LABELS`, `MAX_PAGES` and
  `PLAIN_HTTP`. [variables.txt](../incidents/variables.txt) lists them for
  each recipe, and a test fails when a script reads a variable it doesn't.
  Any other name is refused by its name (not its value, which is never
  said) before a recipe is run: `PATH`, `LD_PRELOAD`, `BASH_ENV`, `HOME`,
  the token's variable, `SINCE` (it is `since`), and the variables that
  say where the token is sent (`PAGERDUTY_API`, `JSM_API` and the like,
  which exist for tests). A name given twice, or a line that is no
  assignment, is refused. They don't make `incidents-env` harmless:
  `JIRA_URL`, `GRAFANA_URL`, `SERVICENOW_URL`, `GH_HOST` and the host in
  `GITHUB_REPO` do choose where the token is sent, and `PLAIN_HTTP=true` sends it in the
  clear. Write them in the workflow, and never build them from anything in
  the pull request (its title, branch name, body or files).
- **With `incidents`.** Both are refused: lapilli takes one
  `--incidents`, and the last it is given would silently be the only one
  judged by. Give the file, or the tool. With `impact`, as with `incidents`,
  the expression's windows are incidents too. `serve-url` refuses it, as it
  does `incidents`: serve judges by its own.
- **`impact-file`**, a file of named signals in the repository
  (`--impact-file`), is read from the commit the pull request goes into,
  as `incidents` is. It goes with `incidents`, `incidents-from` and `match`,
  and not with `impact` or `impact-for`.

## Pull requests from forks

The rules in a pull request become queries, sent to your Prometheus with
the job's credentials, whose results show in the comment; `RENDER` runs
what the pull request holds; and a pull request can change the job
itself. Run this for pull requests from people already trusted with what
the job can reach, never for a fork's with your metric credentials or on a
runner inside your network:

- **GitHub.** `pull_request` from a fork gets no secrets and a read-only
  token, so the job can't comment; leave it so. Never run this on
  `pull_request_target` with the pull request checked out: that hands the
  fork's code your secrets and a token that writes. The `if:` above skips
  forks' runs, a convenience: it keeps no one out, as the pull request can
  change it. Through lapilli serve, what keeps a fork out is GitHub giving
  a fork's `pull_request` run no ID token, unless, on a private
  repository, "Send write tokens to workflows from pull requests" is on:
  keep that setting off. The trust entry's pins don't: a fork's run in the
  repository carries the repository's own `repository_id`, as a branch's
  does. A merge queue's run (`merge_group`) of a fork's pull request,
  once someone who may write to the repository queued it, runs in the
  repository's own context, with its secrets and an ID token, and the
  `if:` doesn't skip it: through lapilli serve, a trust entry takes it only
  where it names `event_name: merge_group`. Self-hosted runners that
  reach your Prometheus: require approval for workflows from outside
  collaborators, and don't give them to public repositories.
- **Forgejo.** Its reference says `enable-openid-connect` "is disabled for
  `pull_request` events from forked repositories": a fork's run gets no
  ID token to send lapilli serve. Forgejo's tokens carry `repository_id`
  from Forgejo 16 on.
- **GitLab.** A fork's merge request pipeline runs in the fork, without
  your project's variables. Running it in the parent project (a
  maintainer's "Run pipeline") hands it them: review the merge request
  first. A protected variable reaches only pipelines of protected
  branches, which a merge request's branch usually isn't: keep the
  backtest's variables unprotected and masked, the project's merge
  requests to its members, and runners that reach your Prometheus off
  pipelines of forks.
- **Bitbucket.** "Pull requests from a forked repository don't trigger
  the pipeline", Atlassian says; a fork's own pipelines run in the fork,
  whose ID token names the fork's repository (and, in another workspace,
  comes from another issuer), which the trust entry doesn't pin. Keep
  secured variables and self-hosted runners from pipelines of forks.
- **Azure Pipelines.** Keep secrets and the self-hosted agents that reach
  your Prometheus from builds of forks.
- **Gitea and Forgejo.** A fork's pull request gets no secrets; keep it
  so, and register runners that reach your Prometheus to repositories that
  don't take forks' workflows.
- **Gerrit.** Any registered user may, by default, upload a change, and
  Gerrit Trigger or Zuul runs its jobs on it. A job that runs the change's
  own pipeline (a `Jenkinsfile` loaded from `$GERRIT_REFSPEC`) or its
  `RENDER` commands gives that person the job's secrets. Trigger only on
  what someone trusted has asked for (a vote only a trusted group may give,
  with Gerrit Trigger's comment-added event), and take the pipeline from a
  protected ref, not the change. **The voting account's HTTP token is the
  key to the gate of every change in the project**: whoever reads it can
  vote +1 on the label anywhere the account may.
- **Bitbucket Data Center.** Whatever builds pull requests decides what a
  fork's, or any reader's, runs: don't build forks with the job's secrets,
  take the pipeline from the branch the pull request goes into (or trust
  only authors in your project), and keep the HTTP access token and your
  Prometheus out of builds that don't.
- **Zuul.** A secret is used only by jobs of the project that defines it,
  and, defined in an untrusted project, only in post-review pipelines.
  Define the backtest's job and secret in a config project, whose playbooks
  a change can't alter, limit it to the projects meant with
  `allowed-projects`, and keep it off untrusted projects: in a pipeline that
  runs before review, the change's own `RENDER` commands run on the job's
  node with what the job has there.

Who sets what the job is given: the pull request. Each host runs the
pipeline a pull request holds (GitHub's `pull_request` workflow,
`.gitlab-ci.yml`, `bitbucket-pipelines.yml`, ...), so every input and
variable written there (`impact`, `match`, `incidents`, `version`, the
`uses:` line) is the pull request's to change, as is whether the job runs
at all. `INCIDENTS` is read from the commit the pull request goes into so
that a pull request that changes only that file can't take out the
incident its change misses; one that changes what it is judged by
(`impact`, `match`) changes the pipeline, in its diff beside the rules.
To keep that from passing unreviewed, have a code owner review the
pipeline's file (`CODEOWNERS` on `.github/workflows/`, say) as well as the
rules. `IMPACT` is a query sent with the job's credentials, as the pull
request's rules are: it reaches nothing they can't. These are more
reasons forks are kept out.

## Safety

- What the pull request holds is untrusted, and the comment is read by
  everyone who can read the pull request. Lapilli writes rule names,
  labels and the reasons a rule couldn't be replayed as code spans, which
  no host reads as Markdown, HTML, a mention, a reference or a link. A
  query that failed as the history couldn't be read (anything but the
  history's own answer to the query as written: not a proxy's page, nor a
  gateway's) says only that in the comment, its reason going to the job's
  log; from the rest, Lapilli takes
  out where the history is: the `--prometheus`, `--loki`, `--grafana` and
  `--ruler` URLs, the user names in them and their hosts, each as a whole
  word, any IP address and port, the tenants and a `--google-project`. What
  went wrong, and what `RENDER` or `lapilli` said of it, goes in a fenced
  block, nothing of it outside: its last lines only, the same taken out
  before they are cut, with no backtick (which could end the block) and no
  control or format character (which could hide or reorder what is
  shown). Of what `lapilli` said, no line about why a rule couldn't be
  replayed, nor one with what a server or the network answered (`query
  failed: `, which begins every reason a query gives, `HTTP 403: ...`,
  `dial tcp`, a TLS error), nor a progress line: those are in the job's log
  alone, as the rules that couldn't be replayed are in the report. The path of a link refused is said only in the job's log.
- The incident tool's token (`incidents-token`) is given to the first
  step of the action and no other: that step ends before the pull
  request's files are read or a command of its is run, so what `RENDER`,
  `RENDER_PREPARE` and `lapilli` run have it in no environment or file the
  job has left (not from all code in the job: see the token's paragraph
  above, and give the backtest a job of its own where `RENDER` runs the
  repository's scripts). The recipe
  it runs is the release's own, in an empty directory and an empty
  environment. A file of incidents, or of signals, that changes while the
  rules are rendered refuses the run: it catches the simple case alone, as
  code that can rewrite the file can replace lapilli too. It is checked with
  `render` only, and of a regular file: with `render`, a file that isn't one
  (`--incidents <(...)`, a named pipe, a file that isn't there) is refused
  with a message, as it can't be read twice; with none, it is read as it
  was, once, by lapilli. A change to the workflow file in a pull request can change
  what the job is given, including the secret, as it can any job's: keep
  this for pull requests from people trusted with the repository's secrets,
  as above.
- Each host's script (`github.sh`, `gitlab.sh`, `bitbucket.sh`,
  `azure-devops.sh`, `gitea.sh`) and the action's steps make `PATH` safe
  before they run a program with a token in reach, with shell builtins alone
  (`safe-path.sh`): no empty or relative entry, and no directory that is, or
  is under, the checkout. The checkout is the CI's own variable for it
  (`GITHUB_WORKSPACE`, `CI_PROJECT_DIR`, `BITBUCKET_CLONE_DIR`,
  `BUILD_SOURCESDIRECTORY` and `BUILD_REPOSITORY_LOCALPATH`); and only when
  the job is in none of those (run by hand, or in a clone of its own) the
  nearest directory above it with a `.git`, going on past one that is a file
  (a submodule's, a worktree's), so an outer repository such as a `HOME` that
  is one doesn't take the job's own tools. A directory is in it by identity,
  as `-ef` says, so a link, a firmlink or another letter case of it is the
  same, and a link of the checkout that leads out of it is left out too. So a
  `jq`, `curl` or `git` a pull request adds to a directory an earlier step put
  on `PATH` doesn't run with the token. What isn't seen: a program reached by
  a link kept outside the checkout (`~/.local/bin/jq` linking into it), and
  one in a directory the job keeps outside the checkout for the pull request
  to write. A tool the job keeps only in the checkout isn't found, which the
  message says. `RENDER` and `RENDER_PREPARE`, which run the repository's own
  commands on purpose, get the `PATH` the job had, and of the rest of its
  environment only what [Rules rendered from a chart](#rules-rendered-from-a-chart)
  says (they can still find the rest in a parent process's). The commands that make the token's file
  (`mktemp`, `rm`) run before the script: write them `command -p mktemp`, as
  the examples above do. Where the pipeline file or the scripts are the pull
  request's own, it can change this too: it helps where the scripts are
  fetched at a tag and the pipeline is held elsewhere.
- Of the settings, only `RENDER` and `RENDER_PREPARE` are run as shell
  commands. The others are quoted wherever they are used, and those that
  stand for flags reach `lapilli` as their arguments: `IMPACT` as one
  argument, as it is; `PATHS` split at spaces, never expanded. The
  action's inputs reach its script as variables, never in its text.
- What the recipe copies to the job's log is each line after a `| `,
  control characters taken out, and Azure's `##vso[` and GitHub's older
  `##[` (both read anywhere in a line) made inert: GitHub's and Gitea's
  `::` commands are read only at a line's start, so none of it is a
  command, an annotation or a mask.
- The token is read from a file and given to `curl` on stdin, never on a
  command line, which `ps` shows; so are the token `lapilli serve` takes
  and the key its backtest is read by, which the recipe keeps in a
  variable of its own, out of the environment of what it runs. `curl`
  reads no `.curlrc`, speaks only HTTP and HTTPS (to serve, only its URL's
  own), follows no redirect from a host's API or serve, and a release's
  download only to HTTPS. What serve answers is read with `jq` alone; what
  it says goes to the job's log made inert, as `lapilli`'s stderr does,
  and to the comment only in the fenced block, or as its report. Of the
  report, its first line is posted as serve wrote it only when it is the
  summary line lapilli writes, a JSON object of numbers and `true` or
  `false`, or there is no report; and each line after it only when it is
  one lapilli writes: what came from the rules in code spans, each closed
  on its own line (in a table, with no `|` in it but `\|`, as a host
  splits a row's cells first, and no `|` with two backslashes or more
  before it, which hosts read differently: lapilli writes a backslash
  right before a `|` as `\u{5c}`), outside them only lapilli's own words and
  punctuation, and `<details>` as lapilli writes it, opened then closed.
  Any other line (a quick action, which GitLab runs from a note with the
  job's token; a mention, a reference, HTML, a link, an image; a fence; a
  character that doesn't show) is left out whole, a line saying so in
  place of each run of them, and is in the job's log; so is what is past
  the first 65,536 characters, more than lapilli writes. A comment is kept
  under 60,000 bytes: a report longer than that is cut to its first lines,
  saying so.
  Plain http to serve goes through no proxy. What it downloads is capped (16 MiB from a host,
  256 MiB for a release) as it streams, not only by `--max-filesize`,
  which before curl 8.4.0 (Ubuntu 22.04 has 7.81) caps only an answer that
  says its length first.
- Only a comment the token's own account posted, whose first line is the
  recipe's, is edited: a comment someone else posted with that line is
  left alone, and a deleted one, or GitLab's own note. When the host can't
  say who the token is, none is looked for, and a new one is posted. On
  GitHub, the job's own token can't ask: in GitHub Actions it is taken as
  `github-actions[bot]`; set `GITHUB_LOGIN` (the action's `login`) for a
  GitHub App's. On Bitbucket, set `BITBUCKET_USER_UUID`.
- Nothing a host gives is followed: comments are listed page by page by
  number (Bitbucket's `next` link says only that there is a next), and
  their ids checked to be numbers before they reach a URL.
- What is read of them is held to `MAX_BYTES` bytes together (default
  268435456, 256 MiB), on GitHub, GitLab and Bitbucket as on Bitbucket Data
  Center: past it the comment isn't looked for, and the job says so.

Give the token what commenting needs, and no more: GitHub Actions'
`pull-requests: write` (a fine-grained token: pull requests, write);
GitLab, a project access token with the Reporter role and the `api` scope;
Bitbucket, a repository access token with pull requests (write); Azure
DevOps, the build service's "Contribute to pull requests"; Gitea and
Forgejo, `write:issue`, `read:repository` and `read:user`; Bitbucket Data
Center, a repository HTTP access token with repository read (write where
refused); Gerrit, the HTTP token of a service account with Read, and the
label's vote. With `STATUS`,
also what a status needs: GitHub's `statuses: write` (commit statuses,
write); GitLab's Developer role; nothing more on Bitbucket; Gitea's and
Forgejo's `write:repository`, the account able to write to the
repository; Azure DevOps' Code (status)
([Stopping a merge](../../docs/pr-backtests.md#stopping-a-merge)).
