# The recipes' variables, read through before 1.0

Status: accepted (2026-12-16), each question below as proposed; built in
the same pull request, for 0.77.0. ROADMAP's "The names looked at once more"
read the flags, routes, chart values and action inputs through in 0.72 and
left one surface: "The recipes' variables are still to be read through:
`EXPECT_REQUIRED`, the recipe's `--fail-no-expectation` (the action's
`fail-no-expectation` sets it), keeps the name the flag left." From 1.0 a
variable a recipe's header lists is kept through every 1.x, and one renamed
is read under its old name until the next major release (ROADMAP, "What 1.0
keeps"). A rename now costs a job that isn't changed a log line; the same
rename after 1.0 costs that and two names for the rest of 1.x. Under
[GOVERNANCE.md](../../GOVERNANCE.md#releases) a variable renamed asks for a
minor release: these would be in 0.77.0, not before 2026-12-26. Nothing
here changes what a recipe does. Its questions are at the end, each with a
proposed answer.

In short:

- Every variable a header lists was read: the 448 lines of
  `cmd/lapilli/testdata/names/recipe-variables.txt`, 240 names in 60 of
  the 63 scripts, 73 of them in more than one; each against what sets it
  (the action, the chart, the watch, another recipe, a person) and against
  what else names the same thing.
- Two renames. The backtest recipe's `EXPECT_REQUIRED` is
  `FAIL_NO_EXPECTATION`, the name its flag and the action's input took in
  0.72, and so is the key of a repository in the watch's file. The changes
  recipe's `EXPECT_FILE` is `EXPECT`, the name the backtest, the watch and
  the action give the same file. Everything else stays, each group with
  its reason below.
- An old name is read as the new by one shell function, `renamed OLD NEW`,
  the same bytes in each script that has one, as the render environment
  is: the old alone is taken, and stderr says once `github.sh:
  EXPECT_REQUIRED is FAIL_NO_EXPECTATION now; EXPECT_REQUIRED will go in a
  major release`; both, with different values, end the run naming both.
  The header lists the old name as `old name of` the new, which
  `TestRecipeVariablesStable` reads.
- Found along the way, not names: `PLAIN_HTTP` and the `*_API` addresses
  are read by 16 scripts and documented, but listed in no header there; the
  watch's repository keys are held by no list; and the switches take
  different words for true.

## What was read

Each `recipes/*/*.sh` header (its comment lines from the second up to the
first line of code, as `names_test.go` parses them), the recipes' READMEs,
`recipes/backtest/action.yml` and its Marketplace wrapper,
`recipes/incidents/variables.txt`, the CI templates under
`recipes/backtest/ci`, and what sets the variables from outside a recipe:

- **The action** sets the backtest's settings from its inputs, one variable
  an input (`paths` is `PATHS`), and its incidents-from step's own
  (`INCIDENTS_FROM` and the rest).
- **The chart** sets a few itself: `LAPILLI_URL`, `LAPILLI_TOKEN_FILE` and
  the host's or tracker's `*_TOKEN_FILE` for the jobs; `CLOSE_ISSUES` and
  `COMMENTS` for the trackers; `PATHS`, `SINCE`, `RENDER`,
  `RENDER_PREPARE`, `UNRENDERED`, `MAX`, `MAX_TREE_FILES`,
  `MAX_TREE_BYTES` and `EVERY` for the rules' history; `LAPILLI_SERVE`,
  `LAPILLI_SERVE_TOKEN_FILE`, `WATCH_CONFIG`, `POLL`, `PARALLEL`,
  `HOOKS_URL`, `WORK_DIR` and the GitHub App's three for the watch. It
  passes the rest as people give them: `serve.jobsAPI.copy.jobs[].env` and
  `.tokenFiles`, `serve.changes.pullRequests.env`, `serve.trackers.env`,
  `serve.backtest.watch.env`, and `serve.backtest.watch.repositories`, whose
  keys are the backtest's variables. A values file names recipe variables
  in all of these.
- **Recipes that run recipes.** The watch runs the backtest script from an
  empty environment (`env -i`), each repository's keys its variables and
  `SERVE_WAIT`, `SERVE_POLL`, `SERVE_RETRY_MIN` and `STATUS_URL` passed on;
  follow.sh runs git.sh; incidents-from.sh runs an incident recipe with
  what variables.txt lets through.
- **Go.** No part of `lapilli` runs a recipe or sets one's variable.
  `internal/rendered` and `internal/deploys` name a few in their messages
  (`RENDER_VALUES`, `DEPLOYS_KEEP`), and `internal/hooks` reads four keys
  of the watch's file; none is renamed here.

Each listed name was also checked to be read by its recipe (all are; two
by another program, `AWS_REGION` by the AWS CLI and `SERVE_POLL` passed on
by the watch), and each name a recipe reads to be listed (*Found along the
way*, item 1).

## The conventions found

The names keep these, with the exceptions each says:

- **A backtest setting the action sets is the input's name in capitals**,
  dashes as underscores: `fail-on-error` is `FAIL_ON_ERROR`, `impact-file`
  `IMPACT_FILE`; and the input is the flag's name where a flag says the
  same (`--fail-missed`, `--by-week`, `--impact-for`). The exceptions:
  `fail-no-expectation` sets `EXPECT_REQUIRED`, its flag's name before
  0.72; `version`, `sha256`, `serve-url` and `audience` set
  `LAPILLI_VERSION`, `LAPILLI_SHA256`, `LAPILLI_SERVE` and
  `LAPILLI_SERVE_AUDIENCE` (what is Lapilli's own carries `LAPILLI_`);
  `audience-any` and `serve-wait` set `SERVE_AUDIENCE_ANY` and
  `SERVE_WAIT`; `login` sets `GITHUB_LOGIN`.
- **A host's or a tool's own setting carries its name**: `GITHUB_`,
  `GITLAB_`, `GITEA_`, `BITBUCKET_`, `BITBUCKET_DC_`, `AZURE_DEVOPS_`,
  `GERRIT_`, `JIRA_`, `JSM_`, `COMPASS_`, and on. A setting every host's
  script reads carries none (`PR`, `KEY`, `STATUS`, `TARGET`,
  `TARGET_BRANCH`, `MAX_BYTES`).
- **The suffix says what it is**: `_TOKEN_FILE` a file holding the secret
  it signs in with (`_KEY_FILE` and `_PASSWORD_FILE` where the tool calls
  it a key or a password); `_API` an API's address; `_URL` a server's or a
  site's base (where git fetches from, in the watch; the server whose API
  is under it, in the trackers); `_WEB` where its pages are (the trackers,
  to tell an issue's link); `_ID` an id.
- **A bound is `MAX_` and what it counts**: `MAX_PAGES` (the tool's pages,
  each recipe saying how many items a page holds), `MAX_BYTES` (read in
  all), `MAX_ALERT_REQUESTS`, `MAX_LOGS`, `MAX_ISSUES`, `MAX_TREE_FILES`.
- **A period is `SINCE` and `UNTIL`**, in the form each header says (a
  date, RFC 3339, ISO 8601).
- **A switch is `true` or `false`**, most taking `1` and `0` too (*Found
  along the way*, item 3).

## The renames

| Old | New | Where | Why |
|---|---|---|---|
| `EXPECT_REQUIRED` | `FAIL_NO_EXPECTATION` | `recipes/backtest/lib.sh`, read for all seven host scripts and in bitbucket-dc.sh's check of a fork; a key of a repository in `WATCH_CONFIG` (recipes/watch, the chart's `serve.backtest.watch.repositories`) | The flag's name before 0.72 (`--expect-required` is `--fail-no-expectation`), and the one backtest setting the action sets that isn't its input's name (`fail-no-expectation` sets it). It is a gate, as `FAIL_MISSED` and `FAIL_ROOM` are, and its name now says so. |
| `EXPECT_FILE` | `EXPECT` | `recipes/changes/lib.sh`, read for all seven host scripts | One file under two names: the expectations file in the repository that serve's `--expect` is made from, which the backtest (`EXPECT`), the watch's repositories (`EXPECT`) and the action (`expect`) name. A values file with both the watch and the changes job holds the one path twice, under two names. |

Neither new name is read anywhere today. `FAIL_NO_EXPECTATION` takes what
`EXPECT_REQUIRED` took, `true` or `false` (question 3).

**`EXPECT_FILE`, weighed.** Its reasons are the weaker: nothing in it
misleads, and its job writes the file the backtest reads, a role of its
own. It is proposed because a person sets both for one path, often in one
values file, and the second name is a trap more than a dialect: `EXPECT`
given to the changes job today is passed over, the job's log saying that
the drafts accepted wait and to give `EXPECT_FILE`. Kept, that stays
through 1.x; renamed, each changes job that sets it says a line a run
until its values change (question 1).

## What stays, and why

Grouped by kind; a name not named here is in its kind's group.

- **The backtest's settings** (`PATHS`, `LOKI_PATHS`, `RENDER`,
  `RENDER_PREPARE`, `RENDER_ENV`, `INCIDENTS`, `INCIDENT`, `IMPACT`,
  `IMPACT_FILE`, `IMPACT_FOR`, `MATCH`, `ALERTMANAGER_CONFIG`, `EXPECT`,
  `PROMTOOL`, `TARGET`, `TARGET_BRANCH`, `KEY`, `STATUS`, `STATUS_SHA`,
  `STATUS_URL`, `MAX_TREE_FILES`, `MAX_TREE_BYTES`) and its gates and
  sections (`FAIL_ON_ERROR`, `FAIL_ON_RECORDING`, `FAIL_ON_EXPECTATIONS`,
  `FAIL_MISSED`, `FAIL_ROOM`, `BY_WEEK`, `ROOM`, `SWEEP`, `INTERVALS`):
  each is its input's name, and its flag's where the flag says the same.
  `FAIL_ROOM` and `SWEEP` are shorter than their flags
  (`--fail-little-room`; `--sweep-changed`, and `SWEEP=grid` for
  `--sweep-grid`), but they are the input's (`fail-room`, `sweep`) and
  serve's request field's (`fail_room`, `sweep`), both kept: renamed alone
  they would part from those, and renamed with them they would cost three
  old names for one setting. That the gates are of two shapes,
  `FAIL_ON_ERROR` and `FAIL_MISSED`, is the inputs' too.
- **Lapilli's own** (`LAPILLI`, `LAPILLI_VERSION`, `LAPILLI_SHA256`,
  `LAPILLI_RELEASES`, `LAPILLI_SERVE`, `LAPILLI_SERVE_TOKEN_FILE`,
  `LAPILLI_SERVE_AUDIENCE`, `LAPILLI_ID_TOKEN`, `SERVE_AUDIENCE_ANY`,
  `SERVE_WAIT`, `SERVE_POLL`, `SERVE_RETRY_MIN`, `LAPILLI_URL`,
  `LAPILLI_TOKEN_FILE`). `LAPILLI_SERVE` is an address with no `_URL`,
  beside `LAPILLI_URL`, `HOOKS_URL` and the input `serve-url`. It stays:
  every job that backtests through serve sets it (each CI template, the
  chart's watch), its being set is what turns serve's path on, and it says
  what it is. `LAPILLI_URL` and `LAPILLI_TOKEN_FILE` are serve's port and
  token for the recipe at hand: the jobs port for the changes, the trackers
  and the three `put.sh`, the notifications port for the events recipe.
  One meaning, where this recipe tells serve, in recipes that never meet.
- **`PR`**, the number of what is reviewed, whatever the host calls it (a
  pull request's number, a merge request's iid, a Gerrit change's number).
  **`PATCHSET`** stays unprefixed beside it: the two are what a job maps
  from its CI (Gerrit Trigger's `GERRIT_CHANGE_NUMBER` and
  `GERRIT_PATCHSET_NUMBER`, Zuul's `zuul.change` and `zuul.patchset`), not
  a setting of Gerrit's, and a `GERRIT_PATCHSET` would sit among Gerrit
  Trigger's own names, where the plugin's next variable could stand over
  it.
- **`BASE`**, the branch the changes recipe opens pull requests into,
  stays beside the backtest's `TARGET_BRANCH`. One is a setting with a
  default (`main`); the other the branch a pull request under test goes
  into, which the CI says and the variable stands in for where it
  doesn't. They aren't set side by side, and `BASE` is in every changes
  job that doesn't open into `main`, and in Gerrit's `refs/for/BASE`.
- **`RULES_PATHS`** (changes) stays beside `PATHS` (the backtest, the
  versions, the watch's key). Without a chart both name the rule files.
  With `RENDER` they part: the backtest refuses `PATHS` (it renders all of
  each commit), git.sh takes it as the paths whose commits make a version,
  and the changes recipe requires `RULES_PATHS` as the bound of what it may
  write, values files included. One name would be refused in one job and
  required in the next, for one repository. It is also the setting every
  changes job gives (the chart requires it), so a rename would cost each.
- **Hosts' and tools' own**, by the conventions above. Two pairs hold one
  value under two names and stay, each in its family: on GitHub
  Enterprise, the trackers' `GITHUB_WEB` and the watch's `GITHUB_URL`
  (every tracker has a `_WEB`, every watch host a `_URL`). Two hosts'
  settings take two shapes: the trackers' azure-boards.sh takes
  `AZURE_DEVOPS_URL` and `AZURE_DEVOPS_ORG` where the other Azure DevOps
  recipes take `AZURE_DEVOPS_ORG_URL`, and the trackers' gitlab.sh takes
  `GITLAB_URL` (the server, its API under it) where the other GitLab
  recipes take `GITLAB_API`. Each name means one thing wherever it is, and
  a rename maps one name to one: what would help is the other shape read
  too, an addition (*Found along the way*, item 4). The trackers' states
  are named partly for the tracker's own word (`AZURE_BOARDS_REMOVED`, for
  Azure's `Removed`) and partly for Lapilli's (`YOUTRACK_DROPPED`); a job
  sets one tracker's, and each reads plainly there.
- **Secrets that aren't tokens**: `DATADOG_API_KEY_FILE`,
  `DATADOG_APP_KEY_FILE`, `NEW_RELIC_API_KEY_FILE`, `GITHUB_APP_KEY_FILE`
  and `SERVICENOW_PASSWORD_FILE` are named for what the tool calls them;
  Datadog takes two keys, or a token in their place
  (`DATADOG_TOKEN_FILE`).
- **The clouds' own words** (the firings): `AWS_REGION` and
  `GOOGLE_CLOUD_PROJECT`, which those clouds' own tools read too,
  `DATADOG_SITE`, `NEW_RELIC_REGION`, `NEW_RELIC_ACCOUNT_ID`,
  `SUBSCRIPTIONS`, `COMPARTMENT_ID`, `SUBTREE`. A firings script reads one
  cloud. No variable kept `--gcp-project`'s `GCP_`: the backtest takes the
  Google project as the flag itself, among its arguments, as the action's
  `google-project` passes it, and the one variable that names one,
  google-cloud.sh's `GOOGLE_CLOUD_PROJECT`, is Google's own name.
- **Bounds**: `MAX_` and what each counts. `MAX_REQUESTS` (the responses'
  pagerduty.sh, alerts and log entries) is wider than the incidents'
  `MAX_ALERT_REQUESTS`, and `MAX_READ` (the events recipe, a read's bytes)
  is not `MAX_BYTES` (in all): other meanings, other names. Two aren't
  `MAX_` and what: `MAX` (git.sh and follow.sh, the versions written) is
  the chart's `serve.rulesHistory.max`, and `LIMIT` (the incidents'
  github.sh) is `gh`'s `--limit`, passed on as it is.
- **Times**: `SINCE`, `UNTIL`, `INCIDENTS_SINCE`, `AFTER`, `LATE`, `KEEP`,
  `STALE`, `SYNC_DAYS`, and the seconds between looks, `EVERY` in
  follow.sh and `POLL` in the watch and the events recipe. `EVERY` and
  `POLL` mean the same, and each is its chart value's
  (`serve.rulesHistory.every`, `serve.backtest.watch.poll`), both kept.
- **Files and places**: `REPO`, the clone in every recipe that has one,
  and what `RENDER` is given as the clone's full path (renamed, a
  repository's render command that reads `$REPO` would read nothing);
  `CLONE`, what `git clone` is given; `OUT`, `HISTORY`, `DEPLOYS`,
  `DEPLOYS_KEEP`, `OFFSET_FILE`, `KCAT_CONFIG`, `WATCH_CONFIG`, `WORK_DIR`,
  `GIT_SH`, `RENDER_VALUES`, `RENDER_PATCHES`, `RENDER_1` and on.
- **Set by the action or another recipe, not by a person**:
  `INCIDENTS_FROM`, `INCIDENTS_TOKEN`, `INCIDENTS_ENV`, `INCIDENTS_ARGS`,
  `INCIDENTS_JOB_TOKEN`, `INCIDENTS_FAILED`, `INCIDENTS_EMPTY`,
  `FOLLOWING`. Listed, so that the interface between the two is held.
- **The rest say what they do in the recipe that has them**: `ALERTS`,
  `ALERT_LABELS`, `URGENCY`, `BATCH`, `SKIP`, `FOLLOW`, `ONCE`, `RETRIES`
  (a request's, in the events recipe; a head's run, in the watch: times
  again, in recipes that don't meet), `DRAFTS`, `BRANCHES`, `ONLY_RULES`,
  `PARALLEL`, `MAX_PULLS`, `HOOKS_URL`, `CLOSE_ISSUES`, `COMMENTS`,
  `COMMENT_NAMES`, `PLAIN_HTTP`, `UNRENDERED`, `GIT_NAME`, `GIT_EMAIL`,
  `MAX_CHANGES`, `RENDER_VALUES_ADD`, `RENDER_SHARED`, `KAFKA_BROKERS`,
  `KAFKA_TOPIC`, `KAFKA_GROUP`, `KAFKA_START`.

## How an old name is read

As a flag's is ([docs/upgrading.md](../upgrading.md#renamed-names)): the
old name is read as the new, the job's log says so once, and both given
with different values is an error naming both.

### The header

The new name takes the old one's line, and the old keeps a line of its
own, in one form:

```sh
#   FAIL_NO_EXPECTATION
#                    true, with EXPECT: the job fails when the change adds
#                    a rule no expectation holds, once the comment says
#                    which (default false)
#   EXPECT_REQUIRED  old name of FAIL_NO_EXPECTATION, read as it until the
#                    next major release
```

`#`, two to four spaces, the old name, one or more spaces, `old name of `,
the new name. `names_test.go` reads it as such (*Tests*); its failure
message for a name gone already says to list the old name so.

### The code

One function, between markers, the same bytes in each script that reads
an old name, held equal by a test as the render environment is
(`TestRecipesShareTheRenderEnvironment`):

```sh
# >>> the renamed variables: the same in each recipe that reads one under
# its old name, which a test holds equal.
# renamed OLD NEW: OLD is read as NEW until the next major release
# (docs/upgrading.md#renamed-names). Given alone, OLD is taken as NEW and
# stderr says so; given with NEW, the same value is taken, and another
# ends the run naming both. Empty is not given. OLD is unset, so that a
# recipe this one runs neither sees it nor says it again. Builtins alone;
# OLD and NEW are the recipe's own words, never a job's, and no value is
# said.
renamed() {
  eval "renamed_old=\${$1:-} renamed_new=\${$2:-}"
  if [ -n "$renamed_old" ]; then
    if [ -n "$renamed_new" ] && [ "$renamed_new" != "$renamed_old" ]; then
      printf '%s: %s and %s are both given, and differ: %s is %s now; keep %s\n' \
        "${recipe:-${0##*/}}" "$1" "$2" "$1" "$2" "$2" >&2
      exit 1
    fi
    printf '%s: %s is %s now; %s will go in a major release\n' \
      "${recipe:-${0##*/}}" "$1" "$2" "$1" >&2
    eval "$2=\$renamed_old; export $2"
  fi
  unset "$1" renamed_old renamed_new
}
# <<< the renamed variables
```

`eval` sees only the two names the recipe wrote and `$renamed_old`, never a
value: a value with spaces, a newline, `$(...)` or `*` is copied as it is.
It runs before anything else reads either name, after `say` (the backtest
and changes recipes print as `$recipe`, the host's script, which the block
uses too):

- `recipes/backtest/lib.sh`: `renamed EXPECT_REQUIRED FAIL_NO_EXPECTATION`.
  The host scripts read no gate before they source lib.sh: bitbucket-dc.sh's
  `forked` and lib.sh's `runner_defaults`, which read the gates to refuse a
  fork's run, are functions lib.sh runs later, and read the new name.
- `recipes/changes/lib.sh`: `renamed EXPECT_FILE EXPECT`.

The block is in lib.sh, not a file of its own: a repository's copy of the
backtest recipe is lib.sh, safe-path.sh and the host's script, and a
fourth file would break each copy that doesn't take it, which is why the
status words are copied into lib.sh too. A later rename in a script with
no lib.sh (the firings, the incidents, the responses, the events, the
versions) puts the block and its call in that script. One in
recipes/incidents also lists the old name in `variables.txt` with the new
one's kind, so that incidents-env takes it, and the action's incidents-from
step passes it on as given. One of a `*_TOKEN_FILE` keeps the chart's
checks on both names (the env maps refuse a `_TOKEN_FILE` key, `tokenFiles`
takes one).

### The watch's repositories

`WATCH_CONFIG`'s keys are the backtest's variables, so the key is renamed
with it. `recipes/watch/lib.sh`'s `config_flags` takes `FAIL_NO_EXPECTATION`
in place of `EXPECT_REQUIRED`, and a table of old keys,
`config_renamed='EXPECT_REQUIRED:FAIL_NO_EXPECTATION'`, is applied to the
watch's copy of the file before it is checked, in the jq that checks it:
in each repository an old key alone moves to the new; both, differing,
refuse the file, naming the repository and both keys, as a wrong key is
refused; both alike are taken. The watch says once as it starts, for each
old key in use, `watch/github.sh: WATCH_CONFIG: EXPECT_REQUIRED is
FAIL_NO_EXPECTATION now (2 repositories); EXPECT_REQUIRED will go in a
major release`. The backtest script it runs is given the new name alone,
and says nothing. `lapilli hooks`, which reads the same file, reads four
keys of it (`id`, `repository`, `project`, `QUEUES`) and leaves the rest
to the watch: unchanged.

### What is said, and when

- Once a run, on stderr, the job's log: `github.sh: EXPECT_REQUIRED is
  FAIL_NO_EXPECTATION now; EXPECT_REQUIRED will go in a major release`, as
  a flag says `lapilli verdict: --expect-required is --fail-no-expectation
  now; --expect-required will go in a major release`. A CronJob or a watch
  says it each run or each start. That is the cost a rename asks of a job
  that isn't changed, and why the renames are two.
- Both given, differing: `github.sh: EXPECT_REQUIRED and
  FAIL_NO_EXPECTATION are both given, and differ: EXPECT_REQUIRED is
  FAIL_NO_EXPECTATION now; keep FAIL_NO_EXPECTATION`, and the run ends,
  exit 1, before the host is asked anything: no comment and no status, as
  for any setting that is wrong ("a setting that is wrong fails it at
  once").
- No value is said: a renamed variable may hold a path or an address a log
  shouldn't show (neither of these two does).
- Empty is not given. CI systems pass an input or a parameter left out as
  an empty variable (the action's `env:` does), and the recipes take an
  empty setting as its default already.

## The senders

- **The action** (`recipes/backtest/action.yml`). Its inputs keep their
  names: `fail-no-expectation`, and `expect-required` with its
  `deprecationMessage`. The step's `env:` sets `FAIL_NO_EXPECTATION` from
  `fail-no-expectation`, the old input is taken into it as today, and the
  step unsets `EXPECT_REQUIRED` before it runs github.sh: a job-level
  `EXPECT_REQUIRED` was never read through the action (the step's own
  `env:` set it from the input, over the job's), and shouldn't start to be,
  nor end the run as a value that differs. The Marketplace wrapper passes
  the inputs on, unchanged.
- **The watch** writes `FAIL_NO_EXPECTATION=` lines for the backtest
  script, as above.
- **The chart** sets neither variable. Each reaches a recipe only as a
  person gives it, `EXPECT_FILE` in `serve.changes.pullRequests.env` and
  `EXPECT_REQUIRED` in a repository of `serve.backtest.watch.repositories`,
  passed on as given and taken by the recipe under either name. The
  comment of `serve.changes.pullRequests.env` in `values.yaml` (and its
  copy, `files/values.yaml`) says `EXPECT`. `NOTES.txt` names an old
  variable it finds in those values, as it names an old chart key
  (question 4). The chart's copies of the recipes change with them, as
  `TestChartRecipesAreTheRepositorys` holds.
- **serve's Go**: nothing. No part of `lapilli` sets a recipe's variable.
  The changes recipe's reason for a draft that failed (`EXPECT_FILE is not
  a file a draft is written to`), which serve keeps and shows, says
  `EXPECT` from then on, as a reason's words may change.
- **The CI templates** under `recipes/backtest/ci` set neither.

## Tests

- **`names_test.go`.** `TestRecipeVariablesStable` reads an old name's
  header line as `PATH OLD NEW`, a line of the list file with a third
  field. It fails when `NEW` isn't a variable the same header lists, or
  when the script doesn't call `renamed OLD NEW` on a line of its own. The
  list's line `recipes/backtest/lib.sh EXPECT_REQUIRED` becomes
  `recipes/backtest/lib.sh EXPECT_REQUIRED FAIL_NO_EXPECTATION`, edited by
  hand, and `recipes/backtest/lib.sh FAIL_NO_EXPECTATION` is added; the
  same for `EXPECT_FILE` and `EXPECT`. An old name is then held as the old
  name of that new one: it can't be pointed at another, or turned back
  into a name of its own, without the list changing.
- **The block**, held equal in each script that has it
  (`TestRecipesShareTheRenamedVariables`), and run on its own under `sh`
  and `dash` (`RECIPE_SH`), case by case: the old alone (taken, one line,
  the old unset after); the new alone (nothing said); both alike (taken,
  one line); both differing (exit 1, both named, neither value in the
  output); an empty old (not given); a value with spaces, a newline,
  `$(...)`, backquotes and `*` (taken byte for byte, nothing run).
- **Each old name through its recipe** (`TestRenamedVariablesTaken`): a
  table with a row for each three-field line of the list, which fails for
  a line with no row, so that a later rename brings its own.
  `EXPECT_REQUIRED=true` through github.sh fails the job for a rule no
  expectation holds, as `FAIL_NO_EXPECTATION=true` does, and says the line
  once; through bitbucket-dc.sh a fork's pull request is refused under it,
  as under the new name; with `FAIL_NO_EXPECTATION=false` beside it, the
  run ends naming both. `EXPECT_FILE` through the changes recipe writes an
  accepted draft to the file, with `internal/serve/draftrecipe_test.go`'s
  stand-in, and says the line.
- **The watch**: a repository with `"EXPECT_REQUIRED": true` runs the
  backtest script with `FAIL_NO_EXPECTATION=true` and without the old;
  with two such repositories the watch's log says it once; one with both
  keys, differing, is refused naming both.
- **The action**: `fail-no-expectation` and `expect-required` each set
  `FAIL_NO_EXPECTATION` (`TestBacktestActionRenamedInputs`), and a
  job-level `EXPECT_REQUIRED=true` beside `fail-no-expectation: false` is
  passed over, as today.
- The tests that give `EXPECT_REQUIRED` or `EXPECT_FILE` now
  (`backtest_test.go`, `backtest_codehosts_test.go`,
  `backtestrunners_test.go`, `backtestserve_recipe_test.go`,
  `internal/serve/draftrecipe_test.go`) give the new names, but for the
  cases above.

## Docs

- [docs/upgrading.md](../upgrading.md#renamed-names), *Renamed names*: a
  fourth bullet, **A recipe's variable.** `OLD` is read as `NEW`, and the
  job's log says, once a run, `github.sh: OLD is NEW now; OLD will go in a
  major release`; given under both names with different values, the run
  ends naming both. The header lists the old name as `old name of` the
  new; the watch's repositories take an old key the same way. In the
  table:

  | Old | New | Since |
  |---|---|---|
  | recipe variable `EXPECT_REQUIRED` (recipes/backtest), and the key of the watch's repositories | `FAIL_NO_EXPECTATION` | 0.77.0 |
  | recipe variable `EXPECT_FILE` (recipes/changes) | `EXPECT` | 0.77.0 |

  and "A variable a recipe's header lists is read under its old name the
  same way; none has been renamed or taken away since 0.72.0" becomes "A
  variable a recipe's header lists is read under its old name, as the
  bullet above says; the two renamed are in the table."
- The headers and READMEs: `recipes/backtest/lib.sh` and its README (the
  gates, where a fork's or a merge's run is refused, the comment's
  failure), `recipes/backtest/bitbucket-dc.sh`'s message,
  `recipes/watch/README.md` (the keys, and that an old one is taken),
  `recipes/changes/lib.sh` and its README.
- `docs/pr-backtests.md`, `docs/serve.md`, `SECURITY.md`, the chart's
  `values.yaml` comment, and the design notes that say how the recipes are
  now (backtests.md, expectations.md, runners.md, hooks.md), as 0.72
  changed `--expect-required` in them. CHANGELOG's past entries stay.
- ROADMAP: "The recipes' variables are still to be read through: ..."
  becomes "The recipes' variables were read through for 0.77
  ([design/recipe-names.md](docs/design/recipe-names.md)): two renamed."
- CHANGELOG, `[Unreleased]`, under **Changed**:

  ```markdown
  - **Two recipe variables renamed before 1.0, the old names still read**
    ([docs/upgrading.md](docs/upgrading.md#renamed-names)). The backtest
    recipe's `EXPECT_REQUIRED` is `FAIL_NO_EXPECTATION`, the name its flag
    and the action's input took in 0.72.0, and so is the key of a
    repository in the watch's file (`serve.backtest.watch.repositories`).
    The changes recipe's `EXPECT_FILE` is `EXPECT`, the name the backtest
    and the watch give the same file. Each old name is read as the new
    until the next major release, the job's log saying once a run
    `github.sh: EXPECT_REQUIRED is FAIL_NO_EXPECTATION now; EXPECT_REQUIRED
    will go in a major release`; given under both names with different
    values, the job fails naming both. The action's inputs keep their
    names. Nothing to do on upgrading: take the new name when you next
    touch the job's file or the values.
  ```

## What stays out

- No variable is taken away, and none is given another default.
- No value changes meaning: `FAIL_NO_EXPECTATION` takes what
  `EXPECT_REQUIRED` took.
- No chart value is renamed: `serve.rulesHistory.every` and `.max` stay,
  and with them `EVERY` and `MAX`.
- The block maps the names its calls list, and nothing else: no recipe
  guesses an old name.

## Found along the way

Not names, and not changed here; each is a pull request of its own if
taken.

1. **Read and documented, held by no list.** `PLAIN_HTTP` is read by 16
   scripts beside `trackers/lib.sh` (the firings' datadog.sh,
   google-cloud.sh and newrelic.sh; the incidents' nine that call an API;
   the responses' four), each README says what it does, and
   `variables.txt` lets incidents-env give it; but only `trackers/lib.sh`'s
   header lists it, so `TestRecipeVariablesStable` holds it for the
   trackers alone, and a script could stop reading it with no test
   failing. The same for the addresses that go with it, which the READMEs
   give as the way to reach a tool inside a cluster: `DATADOG_API`,
   `NEW_RELIC_API`, `GOOGLE_MONITORING_API`, `COMPASS_API`,
   `FIREHYDRANT_API`, `INCIDENT_IO_API`, `JSM_API`, `PAGERDUTY_API`,
   `ROOTLY_API`, `STATUSPAGE_API` (`variables.txt` says they "exist for
   tests", and incidents-from refuses them, as they choose where the token
   goes). Question 5.
2. **The watch's repository keys are held by no list.** They are the
   backtest's variables by name, with `QUEUES`, `SINCE`, `TZ`,
   `RULES_SELECT` and Azure DevOps' `project`; a values file holds them
   under `serve.backtest.watch.repositories`; and the watch refuses a key
   it doesn't know, so a key renamed with no old name breaks a values file
   at once. ROADMAP's keep list doesn't name them. Question 6.
3. **The switches take different words for true.** `FAIL_ON_ERROR`,
   `FAIL_ON_EXPECTATIONS` and `EXPECT_REQUIRED` take `true` or `false`;
   `STATUS`, `FAIL_MISSED`, `FAIL_ROOM`, `BY_WEEK`, `ROOM`, `SWEEP` and
   `INTERVALS` take `1` and `0` too; `FAIL_ON_RECORDING` takes `0` too; the
   incidents' `ALERTS` takes `yes` or `no`; `SERVE_AUDIENCE_ANY` takes `1`
   alone. Nothing is taken wrongly: a word not taken is an error, never
   off, and the checks of a fork's run take anything but empty, `false`
   and `0` as on, so a `1` refuses a fork's run before lib.sh says `want
   true or false`. But what 1.x keeps is each one's list; taking `true`,
   `false`, `1` and `0` everywhere is an addition a minor release can
   make.
4. **Two shapes of one host's address.** The trackers' azure-boards.sh
   could take `AZURE_DEVOPS_ORG_URL` as the other Azure DevOps recipes do,
   beside `AZURE_DEVOPS_URL` and `AZURE_DEVOPS_ORG`, and the trackers'
   gitlab.sh `GITLAB_API`, so that one values file says each once. An
   addition.
5. **The Marketplace action and ROADMAP's "the same".** ROADMAP says the
   Marketplace action has the same inputs; it has them but the two old
   names, as its README says. No user of it ever had those, so nothing is
   broken; the sentence could say so.
6. **`SERVE_RETRY_MIN`** is a test's knob in the kept list (question 2).

## Questions for the maintainer

Answered 2026-12-16: each as proposed.

1. **`EXPECT_FILE` renamed, or kept apart?** Proposed: renamed, to
   `EXPECT`. It is the weaker of the two: it misleads no one, and its job
   writes the file the backtest reads. But it is one file, one path, set
   beside the watch's `EXPECT` in one values file, and 0.77.0 is the last
   release in which a rename costs a log line and not two names through
   1.x.
2. **`SERVE_RETRY_MIN`, a test's knob, kept through 1.x?** Its header line
   says "for tests", but it is a header's line, so 1.x keeps it. The watch
   writes its own test knobs in prose ("For tests alone: ..."), not as a
   header's variables. Proposed: move it there in 0.77.0, still read, so
   no job breaks, its list line taken out by hand and the change said
   under Changed. Before 1.0 a minor release may take a variable away
   (GOVERNANCE.md), and docs/upgrading.md's "none ... taken away since
   0.72.0" would then name this one.
3. **`FAIL_NO_EXPECTATION` taking `1` and `0`, as the later gates do?**
   Proposed: not in this change. The new name takes what the old took, so
   the old read as the new means the same; the switches' words made one is
   item 3 above, for all of them at once.
4. **The chart's NOTES for an old name in a values file?** Proposed: yes.
   The recipe's line is in a CronJob's or the watch's log, which people
   read when something fails; `helm upgrade`'s NOTES are read with the
   values at hand. `_renamed.tpl` gets a short list of the recipes' old
   names, and `NOTES.txt` names each one found in an env map or in the
   watch's repositories, a line each, as it names an old chart key. The
   pods still get the name as given.
5. **List what is read and documented but not listed** (`PLAIN_HTTP` in 16
   scripts, and the `*_API` addresses)? Proposed: yes, before 1.0:
   `PLAIN_HTTP` in each script's header, and the `*_API` addresses too, as
   the READMEs give them as the way to reach a tool in a cluster and
   `PLAIN_HTTP` does nothing without them; `variables.txt` keeps them
   refused for incidents-env, as they choose where the token goes. An
   addition, with no old name.
6. **The watch's repository keys held as the variables are?** Proposed:
   yes. A third list, `cmd/lapilli/testdata/names/watch-keys.txt`, read
   from `recipes/watch/lib.sh`'s `config_flags` and `config_strings` and
   each host's `entry_keys`; a test like the other two; and ROADMAP's keep
   list naming them beside the variables. The key renamed here is its
   first old name, `EXPECT_REQUIRED FAIL_NO_EXPECTATION`.
7. **Both names given alike: taken, or an error?** Proposed: taken, with
   the line, as the chart takes a value set alike under both keys. A job's
   environment is put together from several places (a job's and a step's
   `env:`, a CI's project variables, a values file), as a chart's values
   are; a flag given twice is an error because a command line is one
   person's, written at once.
