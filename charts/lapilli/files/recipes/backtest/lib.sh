# shellcheck shell=sh
# What every backtest recipe does, sourced by each host's script, which sets
# recipe, PR and host_api (its API's URL) and defines, for its host:
#
#   host_auth            writes the host's auth header line(s) to stdout
#   host_me              writes the account the token is, or fails
#   find_comment ME      writes the id of the oldest comment on pull
#                        request PR by ME whose first line is $marker, or
#                        nothing; fails when the host does
#   post_comment FILE    posts the Markdown in FILE as a comment on PR
#   edit_comment ID FILE puts the Markdown in FILE in comment ID's place
#   post_status STATE TEXT
#                        sets the status $status_context, STATE pending,
#                        success or failure, in the host's own words for
#                        them, and TEXT its description, on the commit
#                        $status_sha, linking to $status_url if not empty
#
# Where none of them does, a runner that isn't the host's own CI (Jenkins,
# Buildkite, CircleCI, AWS CodeBuild, TeamCity) may say some of the same
# in variables of its own (runner_defaults, docs/design/runners.md).
#
# and may define host_first, run once the helpers are there and PR,
# host_api, KEY and STATUS are read, before the other settings are, to ask
# the host what they default to (host_patient asks it, waiting out a 429);
# and may set comment_max, the most bytes of a comment it takes (default
# 65000), and host_edits=no, for a host that edits no comment, whose
# edit_comment posts a new message instead, or, setting posted_none, none
# and says why; and status_required=yes, for a host whose status or vote
# anyone else's can stand in the way of, so that a pending or final one
# refused fails the job whatever FAIL_ON_ERROR says. It may set status_commit, the pull request's head commit as its CI
# says, and status_link, the job's page, for STATUS; and ci_branch, the
# branch the pull request goes into as its CI says, ci_head, the pull
# request's head commit as it says, and ci_merge, the commit its CI says
# it made merging that head into the branch, by which a TARGET of HEAD's
# first parent is told the CI's merge's or the pull request's own, and a
# HEAD that is neither the head nor that merge is told (commits); or
# ci_base, that its CI says the commit or the branch the pull request goes
# into, which the script gave as TARGET or TARGET_BRANCH, unless the job
# gave its own TARGET: one given there is the job's, and taken as it is,
# but HEAD^1, the default, written out, which is none given.
# And ci_merges, that its CI says the merge it made where it made one, so
# that HEAD a merge in an event of no pull request, or in any event of a
# CI that makes none, is its author's, not the CI's; and ci_default and
# ci_into, the repository's default branch and
# the one the pull request goes into, as its CI says them, for the
# status's name. And ci_queue, that the run is a merge queue's (GitHub's
# merge_group), of a commit the queue made, ci_head, on the commit of the
# branch it goes into that its CI says, TARGET, with ci_base: no pull
# request is commented on, the report going to the job's log; HEAD must
# be ci_head, gates or not; and TARGET must be an ancestor of it, the
# base compared against. And ci_summary=github, that the CI shows a
# step's summary, GitHub Actions' GITHUB_STEP_SUMMARY, which the report
# is added to (job_summary). And ci_wrong, a setting of the job's the script
# found wrong, said once the status can be set: the job fails, its status
# a failure on ci_head. And ci_merge_only, that the base is said of the
# CI's merge alone (GitLab's merge trains): HEAD must be ci_merge, its
# second parent ci_head, gates or not, and its first parent is the base.
#
# In a clone of the repository with the pull request checked out, it
# installs a pinned Lapilli release, checked against the release's
# SHA256SUMS; takes the rules of the pull request's commit and of the commit
# it goes into, as they are kept or as RENDER renders them; backtests the
# one against the other (lapilli verdict --compare --changed-only
# --markdown, with the arguments it was given: --prometheus URL, --since
# 14d, ...); and posts the report as one comment on the pull request, found
# again by a hidden first line, $marker, and edited on later runs. When
# nothing that decides when a rule fires changed and there is no comment
# yet, it posts none.
#
#   PR               the pull request's number (each host's script finds
#                    it in its CI's variables)
#   LAPILLI_VERSION  the Lapilli release to install, such as v0.33.0
#   LAPILLI_SHA256   the sha256 of the release's archive for this machine,
#                    pinned: optional from the release itself, which its
#                    SHA256SUMS is checked against either way; needed with
#                    LAPILLI_RELEASES
#   LAPILLI          optional: a lapilli to run instead of installing one
#   LAPILLI_RELEASES optional: a mirror holding the release's files (default
#                    https://github.com/lapilli-project/lapilli/releases/download),
#                    over https, with LAPILLI_SHA256
#   PATHS            where the rules are: directories or files in the
#                    repository, space-separated (alerts, rules/shop.yaml),
#                    as --rules reads them; or
#   RENDER           a command that writes the rules on its stdout, run in
#                    each commit's files, for rules rendered from a chart:
#                    RENDER='helm template monitoring charts/monitoring', or
#                    RENDER='kustomize build overlays/prod'. What else it
#                    writes, lapilli passes over; add --rules-select to the
#                    arguments to keep only labelled objects
#   RENDER_PREPARE   optional: a command run in each commit's files before
#                    RENDER, for what they lack, such as a chart's
#                    dependencies. Both run with REPO the clone's full path,
#                    a HOME of each commit's own and, of the job's
#                    environment, PATH, TMPDIR, the locale, proxy and CA
#                    settings and Helm's own directories (what "helm repo add"
#                    and "helm registry login" kept there) alone
#   RENDER_ENV       names of more environment variables RENDER and
#                    RENDER_PREPARE are given, space-separated, such as a
#                    private chart registry's login; never the recipe's or
#                    the CI's tokens
#   INCIDENTS        optional: a file of incidents in the repository, read
#                    from the commit the pull request goes into, never the
#                    pull request's own: --incidents. A file in the checkout
#                    is the pull request's, and isn't taken as an argument
#   IMPACT           optional: a PromQL expression that returns something
#                    while users are hurt, such as a 5xx ratio above 1%
#                    (--impact): its windows are incidents too, which the
#                    rules that differ are judged by. Given to lapilli as
#                    one argument, as it is: never split at spaces, nor
#                    expanded
#   IMPACT_FILE      optional: a file of named impact signals in the
#                    repository (--impact-file), each with its own PromQL
#                    expression, "for", match and lead, read from the
#                    commit the pull request goes into, never the pull
#                    request's own, as INCIDENTS is. It goes with no IMPACT
#                    or IMPACT_FOR, which are of the one signal with no name
#   INCIDENTS_FAILED optional, set by the GitHub action: the incidents its
#                    first step was to read from an incident tool couldn't
#                    be read. The run is refused (the job fails, and a
#                    status, if asked for, says so, never an earlier run's),
#                    the comment says it, and counts as the incidents given
#   INCIDENTS_EMPTY  optional, set by the GitHub action: the incident tool
#                    gave no incident for the period; the comment says so
#   IMPACT_FOR       optional: how long impact must last in a series to be
#                    an incident (--impact-for; lapilli's default 5m), a
#                    second or more, as lapilli reads it: 10m, 1.5h, 1d12h
#   MATCH            optional: the labels a firing and an incident must
#                    agree on when both have them, comma-separated, such
#                    as service or service,cluster: a --match each, beside
#                    any among the arguments
#   ALERTMANAGER_CONFIG
#                    optional: Alertmanager's configuration file in the
#                    repository, read from both commits: the pull request's
#                    is --alertmanager-config, so the comment starts with the
#                    pages before and after (docs/notifications-worked-out.md),
#                    and the commit it goes into's, when it has the file and it
#                    differs, is --alertmanager-config-before, so that a change
#                    to the routing shows in the pages
#   EXPECT           optional: an expectations file in the repository
#                    (docs/design/expectations.md): the rules that differ
#                    are held to it, the pull request's file for the rules
#                    it proposes and the commit it goes into's for those in
#                    place (--expect, --expect-before), and the comment
#                    says what the change broke
#   FAIL_ON_EXPECTATIONS
#                    true: the job fails when the change breaks an
#                    expectation the rules in place meet, once the comment
#                    says which (default false). With FAIL_NO_EXPECTATION=true,
#                    also when it adds a rule no expectation holds; with
#                    PROMTOOL, also when a scenario of a rule that differs
#                    couldn't be run after the change (scenarios_unrun)
#   FAIL_NO_EXPECTATION
#                    true, with EXPECT: the job fails when the change adds
#                    a rule no expectation holds, once the comment says
#                    which (default false)
#   EXPECT_REQUIRED  old name of FAIL_NO_EXPECTATION, read as it until the
#                    next major release
#   FAIL_MISSED      true (or 1), with INCIDENTS or IMPACT: the job fails
#                    when the change leaves an incident a rule caught
#                    before it caught by no rule after it, once the comment
#                    says which (lapilli's --fail-missed; default false).
#                    Also when a rule that differs couldn't be replayed,
#                    or an incident can't be told caught or missed (the
#                    summary's missed_not_known), as neither can be
#                    judged. With LAPILLI_SERVE, serve's incidents judge,
#                    and the rules left alone are judged by serve's record
#                    of them (fail_missed)
#   BY_WEEK          true (or 1): the comment also has the comparison cut
#                    by week, folded (lapilli's --by-week; default false).
#                    With LAPILLI_SERVE, the request's by_week
#   ROOM             true (or 1): the comment also says which catches the
#                    change keeps with little room now that they didn't
#                    have before: of the incidents a rule that differs
#                    still catches, how far its "for" and its numbers
#                    could go and still catch them, before and after
#                    (lapilli's --room; default false). With LAPILLI_SERVE,
#                    the request's room
#   FAIL_ROOM        true (or 1), with ROOM: the job fails when a row of
#                    "Still caught, with little room now" is there: a rule
#                    that differs keeps an incident, but a step further
#                    would lose it now and wouldn't have before, once the
#                    comment says which (lapilli's --fail-little-room;
#                    default false). A row whose room before wasn't worked
#                    out, and rooms not looked at, fail nothing; the comment
#                    says which. With LAPILLI_SERVE, the request's
#                    fail_room
#   INCIDENT         the id of one incident, as written down in INCIDENTS
#                    (or, with LAPILLI_SERVE, as serve has it): the
#                    comment is of that incident's hours, with a section
#                    "ID with this change" that says whether the change
#                    catches it still, sooner or later, loses it or gains it
#                    (lapilli's --incident ID --compare; every rule is
#                    replayed on both sides). With FAIL_MISSED, the job
#                    fails when the change loses it. Not with ROOM, SWEEP,
#                    BY_WEEK, INTERVALS or FAIL_ROOM. With LAPILLI_SERVE,
#                    the request's incident, which serve answers for an
#                    incident within the days its entry backtests alone
#   SWEEP            true (or 1): the comment also sweeps the numbers
#                    around each rule the change tunes (a rule that moves
#                    its number, its "for" or both, nothing else of its
#                    condition): other round numbers and "for"s, the rule
#                    before among them, judged by the incidents, with the
#                    last 7 days kept apart (lapilli's --sweep-changed;
#                    default false). grid sweeps a Grafana rule's every
#                    number with every "for" too, not a cross of them, each
#                    pair a replay of its own (--sweep-grid). With
#                    LAPILLI_SERVE, the request's sweep and sweep_grid
#   INTERVALS        true (or 1): each precision in the comment has the
#                    range it could be in, 95% (lapilli's --intervals;
#                    default false). With LAPILLI_SERVE, the request's
#                    intervals
#   STATUS           true (or 1): also sets a commit status on the pull
#                    request's head commit (of a merge queue's run, the
#                    merge group's), lapilli/backtest (with KEY,
#                    lapilli/backtest/KEY; of a pull request into a branch
#                    other than the default, where the CI says both,
#                    lapilli/backtest (into BRANCH); where the CI says the
#                    default alone, as in an event of no pull request,
#                    the branch is TARGET_BRANCH, and with none no status
#                    is set), success or failure
#                    as the job ends, with a short description: the host's
#                    commit statuses (Bitbucket's build statuses, Azure DevOps'
#                    pull request statuses, on the iteration at that
#                    commit), which a branch rule can require. Set after
#                    the comment, whatever became of it; and pending
#                    (GitLab's running, Bitbucket's INPROGRESS) once the
#                    commits are found, until then: a job that dies
#                    leaves it pending, or failure when it ends on a
#                    signal or an error of its own, never a success
#   STATUS_SHA       optional: the commit the status goes on, its full
#                    hash; default the pull request's head commit as the
#                    CI says, or HEAD when it isn't a merge. Either way the
#                    commit the backtest read, or a parent of it, a merge
#                    the CI made of the pull request: of a merge, the
#                    parent that is the pull request's, never TARGET nor
#                    the commit compared against. Where the CI says the
#                    pull request's head (GitHub's event) and HEAD is
#                    neither that head nor the CI's merge of it, the one
#                    status set is the refusal's failure, on that head,
#                    whatever STATUS_SHA says
#   STATUS_URL       optional: the page the status links to, https, or
#                    http to this machine (default the job's, as the CI
#                    says)
#   PROMTOOL         optional, with EXPECT: promtool on this machine, a
#                    path or a name on PATH, outside the checkout, which
#                    runs the scenarios EXPECT names (scenarios:,
#                    promtool's own test files) of the rules that differ,
#                    before and after (--promtool): the directory EXPECT is
#                    in is read from each commit, as PATHS is, and its test
#                    files there. promtool reads each, its rule_files the
#                    rule's group as Lapilli writes it, and runs nothing of
#                    them. Refused with LAPILLI_SERVE, which runs none
#   TARGET           the commit the pull request goes into, as the clone has
#                    it (default HEAD^1: the merge commit's first parent, as
#                    GitHub checks a pull request out); the rules compared
#                    against are those of the commit HEAD and TARGET share
#                    last (git merge-base), as are the expectations of the
#                    rules in place; INCIDENTS is TARGET's own. HEAD's
#                    first parent, however written (HEAD^1, HEAD~1, HEAD^,
#                    its hash), is taken only of the CI's merge: where the
#                    CI says the pull request's head, HEAD the commit it
#                    says it merged it in (GitHub's GITHUB_SHA of
#                    refs/pull/N/merge) and HEAD^2 that head, or, where it
#                    says none, HEAD a merge. Of the pull request's own
#                    commit, a merge of its own among them, with no
#                    TARGET_BRANCH, the branch the CI says it goes into is
#                    taken (GitHub's GITHUB_BASE_REF), or else, with a gate
#                    (FAIL_ON_ERROR, FAIL_ON_EXPECTATIONS, FAIL_NO_EXPECTATION,
#                    FAIL_MISSED) or STATUS, the run is refused and the job
#                    fails, as it would judge the pull request against
#                    itself. So is a HEAD that is neither the head the CI
#                    says nor its merge of it, a branch checked out by name
#                    and moved since: with a gate or STATUS the run is
#                    refused and the job fails, as they would say of that
#                    head what was read of another commit; its status is
#                    a failure on that head, saying so, never one on HEAD
#                    or on STATUS_SHA. A TARGET given where the CI says
#                    the base (Gitea's Actions, GitLab's merge requests,
#                    Bitbucket's and Azure's pull requests) is taken as it
#                    is. A branch's name is the branch in full,
#                    refs/remotes/NAME before refs/heads/NAME, and one a
#                    tag has too (refs/tags/NAME, which git takes first)
#                    is refused, as is a short hash a tag is named as; a
#                    full ref or a full hash is taken as it is
#   TARGET_BRANCH    instead, a branch: origin/BRANCH as the checkout
#                    fetched it, or else fetched from origin, for a CI that
#                    clones the pull request's branch alone
#   REPO             the clone, or a directory of it (default: the
#                    directory this runs in)
#   KEY              tells apart the comments of several jobs on one pull
#                    request: letters, digits, dots, dashes and underscores
#                    (default: default)
#   FAIL_ON_ERROR    true: the job fails when the backtest does, or a rule
#                    that differs couldn't be replayed, for whatever reason
#                    (the summary's unreplayed: the history out of reach, or
#                    a query it refused as written), or the comment can't be
#                    posted, once the comment says so if it can (default
#                    false), or a rule that reads a recording rule the
#                    change alters couldn't be replayed with the change
#                    (the summary's recording_not_replayed; FAIL_ON_RECORDING
#                    below). lapilli's
#                    --fail-unreplayed, which leaves out
#                    the queries refused as written, isn't taken
#   FAIL_ON_RECORDING  false (or 0): FAIL_ON_ERROR and FAIL_MISSED leave out
#                    a rule that reads a recording rule the change alters
#                    and couldn't be replayed with it (default true): a
#                    pull request that changes a recording rule is then
#                    failed by them whenever one does, such as an alert on
#                    a selector with no name ({job="x"}), which reads any
#                    recorded name
#   MAX_TREE_FILES, MAX_TREE_BYTES
#                    the most files (20000) and bytes (256 MiB) a commit is
#                    read with: with RENDER all of its files, without, those
#                    PATHS names
#
# Or through lapilli serve (docs/design/backtests.md), which backtests the
# rules with its own access to the history, judged by its record: nothing
# is installed or run here, and the job holds no credential for the
# metrics.
#
#   LAPILLI_SERVE    serve's backtest port (--backtest-listen), such as
#                    https://lapilli-ci.example.com: https, or plain http,
#                    through no proxy, to this machine (127.0.0.1, [::1],
#                    localhost) or to a Service in the cluster,
#                    NAME.NAMESPACE.svc or NAME.NAMESPACE.svc.cluster.local.
#                    The rules of both
#                    commits and the expectations are sent there (POST
#                    /v1/backtests), and its report read back every
#                    SERVE_POLL seconds; the comment, and the job's exit, are
#                    as they are without it. LAPILLI_VERSION, LAPILLI_SHA256,
#                    LAPILLI and LAPILLI_RELEASES are passed over. Serve
#                    decides what judges the firings and where the history
#                    is: INCIDENTS, IMPACT, IMPACT_FILE, IMPACT_FOR and MATCH
#                    are refused,
#                    and of the arguments only --since (whole days, 1d to
#                    14d), --tz and --rules-select are taken
#   LOKI_PATHS       optional, with PATHS: where a Loki ruler's rule files
#                    are, directories or files in the repository as PATHS
#                    names them, none of PATHS: sent as a Loki ruler's, as
#                    --loki-rules reads them, their queries LogQL. Serve
#                    backtests them where its own rules hold a Loki
#                    ruler's, against its --loki
#   LAPILLI_ID_TOKEN the CI's ID token for the audience serve's trust file
#                    names (GitLab's id_tokens:, Bitbucket's
#                    BITBUCKET_STEP_OIDC_TOKEN from a step whose oidc:
#                    asks for serve's audience alone: one whose aud names
#                    Bitbucket's workspace audience alone isn't sent); or
#   LAPILLI_SERVE_TOKEN_FILE
#                    a file holding the plain token serve's trust file
#                    names, for a CI with no ID token; or
#   LAPILLI_SERVE_AUDIENCE
#                    the audience to ask the CI for an ID token for, where
#                    the host's script asks (github.sh, and gitea.sh in
#                    Forgejo Actions: ACTIONS_ID_TOKEN_REQUEST_URL), as the
#                    trust file names it: the port's URL, LAPILLI_SERVE's
#                    (another is refused, unless SERVE_AUDIENCE_ANY=1),
#                    never the CI's default nor a cloud's, which are
#                    refused whatever SERVE_AUDIENCE_ANY says
#   SERVE_AUDIENCE_ANY
#                    1: LAPILLI_SERVE_AUDIENCE may be other than
#                    LAPILLI_SERVE's URL, for a trust file whose audience
#                    is another, the job's log saying so
#                    (sts.amazonaws.com, api://AzureADTokenExchange,
#                    //iam.googleapis.com/..., https://github.com/...):
#                    other services take a token for those. In GitHub
#                    Actions, github.sh masks the token (::add-mask::) as
#                    soon as it has it
#   SERVE_WAIT       how long to wait for serve's report (default 30m), a
#                    second to a day, as IMPACT_FOR is read; past it, the
#                    backtest is cancelled (DELETE) and said in the comment
#   SERVE_POLL       how many seconds apart serve is asked (default 10, 0
#                    to 60)
#
# For tests alone: SERVE_RETRY_MIN, the least serve's Retry-After is waited,
# in seconds (default 5, 0 to 5), or SERVE_POLL if longer; a second at
# least, whatever both say.
#
# What can fail once it runs (the install, the commits, RENDER, the
# backtest) is said in the comment, and the job succeeds unless
# FAIL_ON_ERROR=true; a setting that is wrong fails it at once.
#
# What the pull request holds is untrusted, and the comment is read by
# everyone who can read the pull request. Lapilli writes what comes from the
# rules as code spans, which no host reads as Markdown, HTML, a mention or a
# link. What went wrong, and what RENDER or the backtest said of it, goes in
# a fenced block, nothing outside it: its last lines only, with no backtick
# (which could end the block), no control or format character (which could
# hide or reorder what is shown), and where the history is (the URLs, user
# names, hosts, tenants and project in the arguments, any IP address) taken
# out before they are cut; of what lapilli said, nothing about why a rule
# couldn't be replayed, nor what a server or the network answered, nor how
# the run went (its progress lines), which the job's log alone has. What is
# copied to the job's log, lapilli's stderr as it comes, is each line after
# a "| ", and Azure's ##vso[ and GitHub's older ##[ made inert, so none of
# it is a CI's command. A
# commit
# holding a symbolic link where the rules are read, or anywhere with RENDER,
# isn't read: a link could lead to any file the job can read. The host's
# token is read from a file and given to curl on stdin, never on a command
# line; so is serve's, and the key its backtest is read by. What serve
# answers is read with jq alone, and what it says copied to the job's log
# as lapilli's stderr is, and to the comment only in the fenced block or as
# its report: its summary line as serve wrote it, or no report, and of the
# rest only lines lapilli writes, any other left out (report_of_serve).
# RENDER and RENDER_PREPARE run what the pull request holds, with the
# job's rights: of its environment they are given only what RENDER's line
# above says and what RENDER_ENV names, and a HOME of their own for each
# commit, the base first, but can read whatever
# the job can, the token's file included, and on Linux the environment the
# job's processes started with (/proc/PID/environ). Run this only for pull requests
# from people trusted with what the job can reach (the README says how,
# host by host).

set -eu
# inert: text as a CI's log can take it: no control character but the tab
# and the line break, and Azure Pipelines' ##vso[ and GitHub's older ##[
# (##[error], ##[add-matcher]), which each reads anywhere in a line, made
# inert.
inert() { tr -d '\000-\010\013-\037\177' | sed 's/##\([vV][sS][oO]\)\[/##\1(/g; s/##\[/##(/g'; }
say() { printf '%s: %s\n' "${recipe:-lib.sh}" "$(printf '%s' "$*" | tr '\n\t' '  ' | inert)" >&2; }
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
renamed EXPECT_REQUIRED FAIL_NO_EXPECTATION
# >>> the render environment: the same in recipes/backtest/lib.sh,
# recipes/changes/lib.sh and recipes/versions/git.sh, which a test holds equal.
# What a command of the repository's is given of the job's environment:
# these, and what RENDER_ENV names, but for what RENDER_NEVER names. Not
# HELM_REGISTRY_CONFIG or HELM_REPOSITORY_CONFIG: a job may point one at a
# file of every login it has, such as Docker's; helm's own, in its config
# directory, are found without them.
RENDER_KEEPS="PATH TMPDIR LANG LC_ALL LC_CTYPE TZ HTTP_PROXY HTTPS_PROXY NO_PROXY ALL_PROXY http_proxy https_proxy no_proxy all_proxy SSL_CERT_FILE SSL_CERT_DIR HELM_CACHE_HOME HELM_DATA_HOME HELM_PLUGINS HELM_CONFIG_HOME HELM_REPOSITORY_CACHE"
# The names the recipes' and the CIs' tokens are kept in, GitHub Actions'
# files a step writes to, and, on CodeBuild, the container's credentials,
# which are the project's role: in each of the three recipes'
# RENDER_NEVER.
RENDER_TOKENS="LAPILLI_TOKEN_FILE GITHUB_TOKEN_FILE GITLAB_TOKEN_FILE BITBUCKET_TOKEN_FILE AZURE_DEVOPS_TOKEN_FILE GITEA_TOKEN_FILE BITBUCKET_DC_TOKEN_FILE GERRIT_TOKEN_FILE \
  GIT_CONFIG_COUNT GIT_CONFIG_PARAMETERS GIT_CONFIG_GLOBAL GIT_CONFIG_SYSTEM GIT_ASKPASS SSH_ASKPASS SSH_AUTH_SOCK GIT_SSH GIT_SSH_COMMAND \
  GITHUB_STEP_SUMMARY GITHUB_OUTPUT GITHUB_ENV GITHUB_PATH GITHUB_STATE \
  LAPILLI_INPUT_TOKEN LAPILLI_ID_TOKEN LAPILLI_SERVE_TOKEN_FILE GITHUB_TOKEN GH_TOKEN GITEA_TOKEN ACTIONS_ID_TOKEN_REQUEST_TOKEN \
  ACTIONS_ID_TOKEN_REQUEST_URL ACTIONS_RUNTIME_TOKEN CI_JOB_TOKEN CI_JOB_JWT CI_JOB_JWT_V1 CI_JOB_JWT_V2 \
  CI_REGISTRY_PASSWORD CI_DEPLOY_PASSWORD CI_REPOSITORY_URL CI_DEPENDENCY_PROXY_PASSWORD CI_BUILD_TOKEN \
  CIRCLE_OIDC_TOKEN CIRCLE_OIDC_TOKEN_V2 CIRCLE_OIDC_TOKEN_V3 BUILDKITE_AGENT_ACCESS_TOKEN \
  BUILDKITE_AGENT_JOB_API_SOCKET BUILDKITE_AGENT_JOB_API_TOKEN BUILDKITE_S3_ACCESS_KEY_ID BUILDKITE_S3_SECRET_ACCESS_KEY \
  TEAMCITY_BUILD_PROPERTIES_FILE \
  SYSTEM_ACCESSTOKEN BITBUCKET_STEP_OIDC_TOKEN GH_ENTERPRISE_TOKEN INCIDENTS_TOKEN INCIDENTS_JOB_TOKEN INCIDENTS_FROM_FILE"
[ -z "${CODEBUILD_BUILD_ID:-}" ] || RENDER_TOKENS="$RENDER_TOKENS AWS_CONTAINER_CREDENTIALS_RELATIVE_URI AWS_CONTAINER_CREDENTIALS_FULL_URI AWS_CONTAINER_AUTHORIZATION_TOKEN AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE"
# render_names: RENDER_ENV holds names, which with_environment evaluates.
# One RENDER_NEVER holds is said, and with RENDER_NEVER_REFUSED, refused, as
# are git's GIT_CONFIG_KEY_n and GIT_CONFIG_VALUE_n, which carry a credential
# helper as well as GIT_CONFIG_COUNT does.
render_names() {
  set -f
  for v in ${RENDER_ENV:-}; do
    case $v in
      [0-9]* | *[!A-Za-z0-9_]*) say "RENDER_ENV: want the names of environment variables, space-separated"; exit 1 ;;
    esac
    case $v in
      GIT_CONFIG_KEY_* | GIT_CONFIG_VALUE_*) RENDER_NEVER="${RENDER_NEVER:-} $v" ;;
    esac
    case " ${RENDER_NEVER:-} " in
      *" $v "*)
        say "RENDER_ENV: $v is never given to RENDER: it is for the recipe's or the CI's own tokens"
        [ -z "${RENDER_NEVER_REFUSED:-}" ] || exit 1
        ;;
    esac
  done
  set +f
}
# with_environment COMMAND ASSIGNMENT...: sh -c COMMAND, with those of the
# job's variables and the ASSIGNMENTs, which win. Called in a subshell.
with_environment() {
  command_line=$1
  shift
  set -f
  for v in $RENDER_KEEPS ${RENDER_ENV:-}; do
    case " ${RENDER_NEVER:-} " in
      *" $v "*) continue ;;
    esac
    eval "[ -z \"\${$v+x}\" ] || set -- \"$v=\$$v\" \"\$@\""
  done
  # Helm's own directories, where the job put them by XDG's variables, so
  # that what "helm repo add" and "helm registry login" kept is still found
  # under another HOME. Helm's alone: XDG's directories hold other tools'
  # credentials too.
  [ -n "${HELM_CONFIG_HOME:-}" ] || [ -z "${XDG_CONFIG_HOME:-}" ] || set -- "$@" HELM_CONFIG_HOME="$XDG_CONFIG_HOME/helm"
  [ -n "${HELM_CACHE_HOME:-}" ] || [ -z "${XDG_CACHE_HOME:-}" ] || set -- "$@" HELM_CACHE_HOME="$XDG_CACHE_HOME/helm"
  [ -n "${HELM_DATA_HOME:-}" ] || [ -z "${XDG_DATA_HOME:-}" ] || set -- "$@" HELM_DATA_HOME="$XDG_DATA_HOME/helm"
  env -i "$@" sh -c "$command_line"
}
# <<< the render environment
RENDER_NEVER=$RENDER_TOKENS
# logged FILE: FILE in the job's log, each line after a "| ": GitHub's and
# Gitea's ::commands are read only at a line's start.
logged() { inert <"$1" | sed 's/^/  | /' >&2; }
# live FILE: stdin into FILE, and each line in the job's log as it comes,
# as logged writes it: a long backtest says how it goes every 30 seconds,
# and a job that says nothing for minutes looks hung.
live() {
  : >"$1"
  while IFS= read -r line || [ -n "$line" ]; do
    printf '%s\n' "$line" >>"$1"
    printf '%s\n' "$line" | inert | sed 's/^/  | /' >&2
  done
}
# shown FILE: what a server answered, as a JSON string of 300 bytes at
# most, to be said.
shown() { head -c 300 "$1" | jq -Rsc . 2>/dev/null || echo '"(unreadable)"'; }
# safe_url URL: https, or plain http to this machine itself, with no user
# in its authority: a token or a release goes nowhere else in the clear.
safe_url() {
  case $1 in
    https://*) rest=${1#https://} ;;
    http://*) rest=${1#http://} ;;
    *) return 1 ;;
  esac
  auth=${rest%%/*}
  case $auth in
    *@* | '' | *[!]A-Za-z0-9.:_[-]*) return 1 ;;
  esac
  case $1 in https://*) return 0 ;; esac
  case $auth in
    127.0.0.1 | 127.0.0.1:* | localhost | localhost:* | '[::1]' | '[::1]':*) return 0 ;;
  esac
  return 1
}
# serve_url URL: whether lapilli serve's backtest port may be at URL, which
# the CI's token goes to: https, or plain http to this machine (127.0.0.1,
# [::1], localhost) or to a Service in a cluster, NAME.NAMESPACE.svc or
# NAME.NAMESPACE.svc.cluster.local, each a DNS label with a letter first;
# no user in its authority, no query. Wider than safe_url, which a host's
# API and a release go to: a runner in the cluster reaches the chart's
# Service, FULLNAME-backtest, in plain http. Narrower than serve's own
# signin.SafeURL: a name of one label is looked up under the resolver's
# search domains, which needn't be the cluster's, and NAME.NAMESPACE may be
# a name on the internet (a namespace may be a top-level domain's name).
# Plain http goes through no proxy (serve_curl).
serve_url() {
  case $1 in
    https://*) rest=${1#https://} ;;
    http://*) rest=${1#http://} ;;
    *) return 1 ;;
  esac
  auth=${rest%%/*}
  case $auth in
    *@* | '' | *[!]A-Za-z0-9.:_[-]*) return 1 ;;
  esac
  case $rest in *\?* | *\#*) return 1 ;; esac
  case $1 in https://*) return 0 ;; esac
  case $auth in
    '[::1]') name='[::1]' port= ;;
    '[::1]':*) name='[::1]' port=${auth#'[::1]:'} ;;
    \[*) return 1 ;;
    *:*) name=${auth%%:*} port=${auth#*:} ;;
    *) name=$auth port= ;;
  esac
  case $port in *[!0-9]* | ??????*) return 1 ;; esac
  name=$(printf '%s' "$name" | tr 'ABCDEFGHIJKLMNOPQRSTUVWXYZ' 'abcdefghijklmnopqrstuvwxyz')
  case $name in
    127.0.0.1 | localhost | '[::1]') return 0 ;;
  esac
  label='[a-z]([a-z0-9-]{0,61}[a-z0-9])?'
  printf '%s\n' "$name" | grep -Eqx "$label\\.$label\\.svc(\\.cluster\\.local)?"
}
# token_ok TOKEN: whether TOKEN can go in a header as it is, as lapilli
# serve takes a bearer token: visible characters, none a space, 8 KiB at
# most. Read through printf, a builtin, never on a command line.
token_ok() {
  [ -n "$1" ] && [ "${#1}" -le 8192 ] && [ -z "$(printf '%s' "$1" | tr -d '\041-\176')" ]
}

# id_token_audience reads an ID token on stdin, its payload decoded and
# not verified, and writes bitbucket-default when its aud names Bitbucket's
# workspace audiences alone (ari:cloud:bitbucket:...), bare-uuid when it is
# one UUID and nothing else (on CircleCI, its default), ok
# when it names another, unknown when it can't be read: serve decides the
# rest.
id_token_audience() {
  jq -Rr 'def b64url: gsub("-"; "+") | gsub("_"; "/") | . + ("=" * ((4 - (length % 4)) % 4));
    (split(".") | if length == 3 then .[1] else "" end) as $p
    | (try ($p | b64url | @base64d | fromjson) catch null) as $c
    | if ($c | type) != "object" then "unknown"
      else ($c.aud | if type == "string" then [.] elif type == "array" then map(strings) else [] end) as $aud
        | if ($aud | length) > 0 and ($aud | all(ascii_downcase | startswith("ari:cloud:bitbucket:"))) then "bitbucket-default"
          elif ($aud | length) == 1 and ($aud[0] | ascii_downcase | test("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")) then "bare-uuid"
          else "ok" end
      end' 2>/dev/null || echo unknown
}

# capped MOST FILE: stdin into FILE, MOST bytes of it at most; it fails
# when there was more. Before curl 8.4.0 (Ubuntu 22.04 has 7.81),
# --max-filesize caps only an answer that says its length first: what curl
# writes is capped so, whatever its version. A command whose stdin it is
# writes $tmp/failed when it fails: { CMD || : >"$tmp/failed"; } | capped.
capped() { head -c "$(($1 + 1))" >"$2" && [ "$(wc -c <"$2")" -le "$1" ]; }

# host METHOD URL [FILE]: asks the host's API, the answer in $out, 16 MiB
# at most; writes the HTTP status, or "failed". curl reads no .curlrc (-q),
# follows no redirect, and speaks only HTTP and HTTPS.
host() {
  rm -f "$tmp/failed"
  if { ask_host "$@" || : >"$tmp/failed"; } | capped 16777216 "$out" && [ ! -e "$tmp/failed" ]; then
    code=$(sed -n 's/^HTTP\/[0-9.]* \([0-9][0-9][0-9]\).*/\1/p' "$tmp/headers" | tail -n 1)
    echo "${code:-failed}"
  else
    echo failed
  fi
}

# host_patient METHOD URL [FILE]: host, which on a 429 (too many requests)
# waits the seconds Retry-After gives, 2 where it gives none, 30 at most,
# and asks once more.
host_patient() {
  patient=$(host "$@")
  if [ "$patient" = 429 ]; then
    after=$(awk 'tolower($1) == "retry-after:" { v = $2 } END { sub(/\r$/, "", v); print v }' "$tmp/headers")
    case $after in
      '' | *[!0-9]*) after=2 ;;
      ???*) after=30 ;;
    esac
    [ "$after" -le 30 ] || after=30
    say "the host answered 429, too many requests: asked again in ${after}s"
    sleep "$after"
    patient=$(host "$@")
  fi
  echo "$patient"
}

# ask_host METHOD URL [FILE]: the answer on stdout, its headers in
# $tmp/headers.
ask_host() {
  : >"$tmp/headers"
  if [ $# -ge 3 ]; then
    host_auth | curl -q -sS --max-time 30 --max-filesize 16777216 --proto '=http,https' -X "$1" -H @- -H 'Content-Type: application/json' \
      --data-binary "@$3" -D "$tmp/headers" -o - "$2"
  else
    host_auth | curl -q -sS --max-time 30 --max-filesize 16777216 --proto '=http,https' -X "$1" -H @- -D "$tmp/headers" -o - "$2"
  fi
}

# full_hash HASH: whether HASH is a commit's full hash, SHA-1's or
# SHA-256's, in lowercase hex.
full_hash() {
  case $1 in '' | *[!0-9a-f]*) return 1 ;; esac
  [ "${#1}" -eq 40 ] || [ "${#1}" -eq 64 ]
}

# repo_id URL: URL's host and path, the host in lowercase, so that the
# forms one repository is written in read as one: git@host:path,
# ssh://git@host:22/path, git://host/path and https://host/path.git. No
# scheme, user, ssh port, trailing / or .git; the path as written, its
# case too. It fails on what it can't read, and writes no user nor
# password a URL holds: what it writes can be said in the log.
repo_id() {
  id=$1
  case $id in '' | *[!A-Za-z0-9._~%+@:/-]*) return 1 ;; esac
  case $id in
    ssh://* | git+ssh://*)
      id=${id#*://}
      at=${id%%/*}
      at=${at##*@}
      case $at in
        *:*[!0-9]* | *:) return 1 ;;
        *:*) at=${at%:*} ;;
      esac
      case $id in */*) id=$at/${id#*/} ;; *) return 1 ;; esac
      ;;
    https://* | http://* | git://*)
      id=${id#*://}
      at=${id%%/*}
      case $id in */*) id=${at##*@}/${id#*/} ;; *) return 1 ;; esac
      ;;
    *://*) return 1 ;;
    *:*)
      at=${id%%:*}
      case $at in */*) return 1 ;; esac
      id=${at##*@}/${id#*:}
      ;;
    *) return 1 ;;
  esac
  at=${id%%/*}
  path=${id#*/}
  while :; do
    case $path in
      /*) path=${path#/} ;;
      */) path=${path%/} ;;
      *.git) path=${path%.git} ;;
      *) break ;;
    esac
  done
  # A password with a / in it, not escaped, would leave some of it here:
  # a host is a name and a port's number alone, and a path holds no @.
  case $path in '' | *@*) return 1 ;; esac
  case $at in
    '' | *[!A-Za-z0-9._:-]* | :* | *:*[!0-9]* | *:) return 1 ;;
  esac
  printf '%s/%s' "$(printf '%s' "$at" | tr 'ABCDEFGHIJKLMNOPQRSTUVWXYZ' 'abcdefghijklmnopqrstuvwxyz')" "$path"
}

# runner_defaults: what a CI runner that isn't the code host's own says of
# the pull request, in its own variables (docs/design/runners.md): Jenkins'
# multibranch pipelines, Buildkite, CircleCI, AWS CodeBuild or TeamCity.
# It fills only what is empty: PR, and the contract's ci_merges, ci_branch,
# ci_into, ci_head and status_commit; never TARGET, TARGET_BRANCH nor
# ci_base, so what the job gives stays the job's. Where a host's script
# said any of the contract inside its own CI, that CI's word stands, and
# nothing is read here. Each value is checked and never evaluated: one that
# isn't what it should be is left out, and said.
runner_defaults() {
  # Buildkite's merge refspec, and the head it says it merged (commits).
  ci_refspec='' ci_second_parent=''
  [ -z "${ci_head:-}${ci_merge:-}${ci_base:-}${ci_branch:-}${ci_merges:-}${ci_queue:-}" ] || return 0
  run_pr='' run_branch='' run_head='' run_fork='' run_no_head=''
  if [ -n "${JENKINS_URL:-}" ] && [ -n "${CHANGE_ID:-}" ]; then
    runner=Jenkins run_pr=$CHANGE_ID run_branch=${CHANGE_TARGET:-}
    run_no_head="Jenkins doesn't say the pull request's head commit: give STATUS_SHA, or gate on the build's own status"
    [ -z "${CHANGE_FORK:-}" ] || run_fork="CHANGE_FORK is set"
    [ -n "$run_branch" ] || say "Jenkins names no branch the pull request goes into (CHANGE_TARGET): give TARGET_BRANCH"
  elif [ "${BUILDKITE:-}" = true ] && case ${BUILDKITE_PULL_REQUEST:-} in '' | *[!0-9]*) false ;; esac; then
    runner=Buildkite run_pr=$BUILDKITE_PULL_REQUEST run_branch=${BUILDKITE_PULL_REQUEST_BASE_BRANCH:-}
    if [ "${BUILDKITE_PULL_REQUEST_USING_MERGE_REFSPEC:-}" = true ]; then
      run_no_head="Buildkite checked out a merge (its merge refspec) and HEAD isn't the pull request's head: give STATUS_SHA, BUILDKITE_PULL_REQUEST_HEAD_COMMIT"
      ci_refspec=1
      ! full_hash "${BUILDKITE_PULL_REQUEST_HEAD_COMMIT:-}" || ci_second_parent=$BUILDKITE_PULL_REQUEST_HEAD_COMMIT
    else
      run_head=${BUILDKITE_COMMIT:-}
    fi
    # Two URLs of one repository are written differently (git:// for the
    # pull request, git@ for the pipeline), so they are compared as host
    # and path.
    if ! pipeline_repo=$(repo_id "${BUILDKITE_REPO:-}") || ! pr_repo=$(repo_id "${BUILDKITE_PULL_REQUEST_REPO:-}"); then
      run_fork="BUILDKITE_REPO and BUILDKITE_PULL_REQUEST_REPO can't both be read as a repository's URL"
    elif [ "$pipeline_repo" != "$pr_repo" ]; then
      run_fork="BUILDKITE_PULL_REQUEST_REPO, $pr_repo, isn't the pipeline's repository, BUILDKITE_REPO, $pipeline_repo"
    fi
  elif [ "${CIRCLECI:-}" = true ]; then
    # CIRCLE_PULL_REQUEST is one of several, chosen at random: the pull
    # request and its target are the job's.
    runner=CircleCI run_head=${CIRCLE_SHA1:-}
    [ -z "${CIRCLE_PR_NUMBER:-}" ] || run_fork="CIRCLE_PR_NUMBER is set"
  elif [ -n "${CODEBUILD_BUILD_ID:-}" ] && case ${CODEBUILD_WEBHOOK_TRIGGER:-} in pr/*[!0-9]* | pr/) false ;; pr/*) ;; *) false ;; esac; then
    runner=CodeBuild run_pr=${CODEBUILD_WEBHOOK_TRIGGER#pr/}
    case ${CODEBUILD_WEBHOOK_BASE_REF:-} in
      refs/heads/?*) run_branch=${CODEBUILD_WEBHOOK_BASE_REF#refs/heads/} ;;
      *) say "CodeBuild's CODEBUILD_WEBHOOK_BASE_REF isn't a branch (refs/heads/NAME): give TARGET_BRANCH" ;;
    esac
  elif [ -n "${TEAMCITY_VERSION:-}" ]; then
    runner=TeamCity
  else
    return 0
  fi
  # A gate, or a status: what a fork's pull request is refused with. Any
  # value but none, false or 0 is taken as on: a wrong one fails later.
  run_gated=
  for v in "${STATUS:-}" "${FAIL_ON_ERROR:-}" "${FAIL_ON_EXPECTATIONS:-}" "${FAIL_NO_EXPECTATION:-}" "${FAIL_MISSED:-}" "${FAIL_ROOM:-}"; do
    case $v in '' | false | 0) ;; *) run_gated=1 ;; esac
  done
  if [ -n "$run_fork" ]; then
    if [ -n "$run_gated" ]; then
      say "$runner: a fork's pull request ($run_fork): it isn't backtested with a gate or STATUS, with the job's credentials: skip forks in the job"
      exit 1
    fi
    say "$runner: a fork's pull request ($run_fork): its job can change what runs here, with the job's credentials: skip forks in the job"
  fi
  case ${STATUS:-} in
    true | 1)
      if [ -n "$run_no_head" ] && [ -z "${STATUS_SHA:-}" ]; then
        say "STATUS: $run_no_head"
        exit 1
      fi
      ;;
  esac
  ci_merges=1
  if [ -z "${PR:-}" ] && [ -n "$run_pr" ]; then
    case $run_pr in
      *[!0-9]* | 0*) say "$runner names a pull request that isn't a number: give PR" ;;
      *) PR=$run_pr ;;
    esac
  fi
  if [ -n "$run_branch" ]; then
    case $run_branch in
      -* | *[!A-Za-z0-9._/-]*) run_branch= ;;
    esac
    if [ -n "$run_branch" ] && [ "${#run_branch}" -le 255 ]; then
      ci_branch=$run_branch
      ci_into=${ci_into:-$run_branch}
    else
      say "$runner names a branch the pull request goes into that isn't taken (letters, digits and . _ / -, 255 at most): give TARGET_BRANCH"
    fi
  fi
  if [ -n "$run_head" ]; then
    if full_hash "$run_head"; then
      ci_head=$run_head
      status_commit=${status_commit:-$run_head}
    else
      say "$runner names a head commit that isn't a full hash: it isn't taken"
    fi
  fi
  took=
  [ -z "${PR:-}" ] || took="pull request $PR"
  if [ -n "${TARGET_BRANCH:-}" ] || [ "${TARGET:-HEAD^1}" != HEAD^1 ]; then
    took="${took:+$took, }the target as the job gives it"
  elif [ -n "${ci_branch:-}" ]; then
    took="${took:+$took }into $ci_branch, compared from where they parted"
  fi
  [ -z "${ci_head:-}" ] || took="${took:+$took, }its head $ci_head"
  [ -z "$took" ] || say "$runner: $took"
}

# The settings, checked before anything runs.
runner_defaults
case ${PR:-} in
  '' | *[!0-9]* | 0*) say "PR ${PR:-}: want the pull request's number"; exit 1 ;;
esac
if ! safe_url "${host_api:-}"; then
  say "the host's API ${host_api:-}: want an https URL, or http to this machine"
  exit 1
fi
KEY=${KEY:-default}
case $KEY in
  '' | *[!A-Za-z0-9._-]*) say "KEY $KEY: want letters, digits, dots, dashes and underscores"; exit 1 ;;
esac
[ "${#KEY}" -le 64 ] || { say "KEY $KEY: want 64 characters at most"; exit 1; }
# The comment's first line: a link reference definition, which every
# host's Markdown shows nothing of.
marker="[//]: # (lapilli-backtest $KEY)"
case ${STATUS:-false} in
  true | 1) status_on=1 ;;
  false | 0 | '') status_on= ;;
  *) say "STATUS $STATUS: want true or false"; exit 1 ;;
esac
# The status's name and the words for a run that judged nothing. The watch
# (recipes/watch) reads the same words from status-words.sh, which holds
# this block too (TestStatusWordsInLib keeps the two the same), so that a
# repository's copy of the recipe needs no fourth file.
# status-words:start
# The description of a job that ended before it could say how the backtest
# went (status_died in lib.sh): a signal, a failed command.
status_died_text="the job ended before the backtest did: its log says why"
# What the description of a backtest that failed starts with (serve refused
# it or couldn't end it, the history out of reach); without FAIL_ON_ERROR it
# is a success that judged nothing.
status_failed="the backtest failed"
# What a gate that couldn't judge says, after what it would have judged: a
# run that judged nothing of it.
status_unjudged="couldn't be judged"
# What lib.sh's gates say when what they would judge isn't known: a rule
# that differs not replayed, a scenario not run, an incident that can't be
# told caught or missed. Each is near a description's start, which a status
# cuts at 140 characters.
status_unreplayed="couldn't be replayed"
status_unrun="couldn't be run"
status_untold="can't be told caught or missed"
# A verdict whose comment couldn't be posted: nothing on the pull request
# says it.
status_unposted="the comment couldn't be posted"

# status_judged STATE DESCRIPTION: whether a status of this recipe's, its
# state success or failure, says a verdict, rather than that the run judged
# nothing.
status_judged() {
  case $1 in success | failure) ;; *) return 1 ;; esac
  case $2 in
    "$status_died_text" | "$status_failed"* | *"$status_unjudged: the comment says why" | "$status_unposted") return 1 ;;
    *"$status_unreplayed"* | *"$status_unrun"* | *"$status_untold"*) return 1 ;;
  esac
}

# status_name KEY DEFAULT INTO: status_context, the status's name, for the
# job's KEY and, where the CI says the repository's default branch and the
# one the pull request goes into (DEFAULT and INTO) and they differ, that
# branch: lapilli/backtest (into BRANCH). Where a name can't hold it
# (letters, digits and . _ / -, 200 at most), status_unnamed says why, and
# no status is set.
status_name() {
  status_context=lapilli/backtest
  [ "$1" = default ] || status_context=lapilli/backtest/$1
  if [ -z "$2" ] || [ -z "$3" ] || [ "$3" = "$2" ]; then
    return 0
  fi
  status_unheld="the branch the pull request goes into isn't the repository's default, and a status's name can't hold it (letters, digits and . _ / -, 200 at most): no status set, as one of the default's name would stand for the default's pull requests"
  case $3 in
    -* | *[!A-Za-z0-9._/-]*) status_unnamed=$status_unheld ;;
    *)
      if [ "${#3}" -le 200 ]; then
        status_context="$status_context (into $3)"
      else
        status_unnamed=$status_unheld
      fi
      ;;
  esac
}
# status-words:end
# What the host is asked before the settings below are read (host_first).
! command -v host_first >/dev/null 2>&1 || host_first
# The status's name: one a job, as the comment's KEY is. A status is a
# commit's, of that name, not a pull request's: the same head opened again
# as a pull request into a branch its author chose would set the status a
# rule of the default branch requires, a success of a backtest against
# that branch in place of the failure against the default. So, where the
# CI says the repository's default branch (ci_default) and the branch the
# pull request goes into (ci_into), and the two differ, the name says that
# branch: lapilli/backtest (into BRANCH). One the name can't hold (but
# letters, digits and . _ / -, 200 at most) leaves the status unset. In
# an event of no pull request (push, workflow_run, a branch's pipeline),
# the CI says the default branch but not the one the pull request goes
# into: the job's TARGET_BRANCH is that branch, named as the CI's would
# be. A TARGET, or none, names no branch, and leaves the status unset: one
# of the default's name, of a backtest against whatever TARGET is, would
# stand for the default's pull requests. status_unnamed says why.
status_unnamed=
if [ -n "${ci_default:-}" ] && [ -z "${ci_into:-}" ]; then
  if [ -n "${TARGET_BRANCH:-}" ]; then
    ci_into=$TARGET_BRANCH
  else
    status_unnamed="the CI says no branch the pull request goes into, and TARGET_BRANCH names none: no status set, as one of the default's name, of a backtest against whatever TARGET is, would stand for the default's pull requests. Give TARGET_BRANCH, the branch it goes into"
  fi
fi
status_name "$KEY" "${ci_default:-}" "${ci_into:-}"
status_url=
status_refused=
if [ -n "$status_on" ]; then
  if [ -n "${STATUS_SHA:-}" ] && ! full_hash "$STATUS_SHA"; then
    say "STATUS_SHA $STATUS_SHA: want the commit's full hash, in lowercase hex"
    exit 1
  fi
  # The CI's head commit is said as it is, and refused as STATUS_SHA is.
  if [ -z "${STATUS_SHA:-}" ] && [ -n "${status_commit:-}" ] && ! full_hash "$status_commit"; then
    say "the pull request's head commit, as the CI says, isn't a full hash: give STATUS_SHA"
    exit 1
  fi
  status_url=${STATUS_URL:-${status_link:-}}
  if [ -n "$status_url" ] && { ! safe_url "$status_url" || [ "${#status_url}" -gt 255 ] || [ -n "$(printf '%s' "$status_url" | tr -d '\041-\176')" ]; }; then
    if [ -n "${STATUS_URL:-}" ]; then
      say "STATUS_URL $STATUS_URL: want an https URL, or http to this machine, of 255 characters at most"
      exit 1
    fi
    # The job's page, as the CI says it: a link alone, left out.
    say "the job's page, as the CI says, isn't an https URL, or http to this machine, of 255 characters at most: the status links to none"
    status_url=
  fi
else
  for v in "STATUS_SHA ${STATUS_SHA:-}" "STATUS_URL ${STATUS_URL:-}"; do
    if [ -n "${v#* }" ]; then
      say "${v%% *} is for the commit status: give STATUS=true too"
      exit 1
    fi
  done
fi
# settings_failed: with STATUS, the job ending on a setting found wrong
# from here on, before the commits are found: its status a failure saying
# so, on the pull request's head as the CI says, or STATUS_SHA, or else HEAD
# where it is a commit of one parent, so that an earlier run's success or
# pending there doesn't stand for this run. The settings read before these
# (PR, the host's API, KEY, STATUS and its own) can't set one.
settings_failed() {
  [ -n "$status_on" ] && [ -z "$status_unnamed" ] || return 0
  status_sha=
  for c in "${ci_head:-}" "${STATUS_SHA:-}" "${status_commit:-}"; do
    if full_hash "$c"; then
      status_sha=$c
      break
    fi
  done
  if [ -z "$status_sha" ]; then
    c=$(git -C "${REPO:-.}" rev-parse --verify -q 'HEAD^{commit}' 2>/dev/null) || return 0
    [ "$(git -C "${REPO:-.}" rev-list --parents -n 1 "$c" 2>/dev/null | wc -w)" -eq 2 ] || return 0
    status_sha=$c
  fi
  tmp=$(mktemp -d) || return 0
  out=$tmp/out
  if post_status failure "a setting is wrong: the job's log says which"; then
    say "set the commit status $status_context on $status_sha: failure, as a setting is wrong"
  else
    say "the commit status $status_context couldn't be set on $status_sha"
  fi
  rm -rf "$tmp"
}
trap 'rc=$?; [ "$rc" = 0 ] || settings_failed || :; exit "$rc"' EXIT
if [ -n "${ci_wrong:-}" ]; then
  say "$ci_wrong"
  exit 1
fi
case ${FAIL_ON_ERROR:-false} in
  true) strict=1 ;;
  false | '') strict= ;;
  *) say "FAIL_ON_ERROR $FAIL_ON_ERROR: want true or false"; exit 1 ;;
esac
case ${FAIL_ON_RECORDING:-true} in
  true | 1 | '') recording_gate=1 ;;
  false | 0) recording_gate= ;;
  *) say "FAIL_ON_RECORDING $FAIL_ON_RECORDING: want true or false"; exit 1 ;;
esac
case ${FAIL_ON_EXPECTATIONS:-false} in
  true) held=1 ;;
  false | '') held= ;;
  *) say "FAIL_ON_EXPECTATIONS $FAIL_ON_EXPECTATIONS: want true or false"; exit 1 ;;
esac
case ${FAIL_NO_EXPECTATION:-false} in
  true) required=1 ;;
  false | '') required= ;;
  *) say "FAIL_NO_EXPECTATION $FAIL_NO_EXPECTATION: want true or false"; exit 1 ;;
esac
case ${FAIL_MISSED:-false} in
  true | 1) missed_gate=1 ;;
  false | 0 | '') missed_gate= ;;
  *) say "FAIL_MISSED $FAIL_MISSED: want true or false"; exit 1 ;;
esac
case ${BY_WEEK:-false} in
  true | 1) by_week=1 ;;
  false | 0 | '') by_week= ;;
  *) say "BY_WEEK $BY_WEEK: want true or false"; exit 1 ;;
esac
case ${ROOM:-false} in
  true | 1) room=1 ;;
  false | 0 | '') room= ;;
  *) say "ROOM $ROOM: want true or false"; exit 1 ;;
esac
case ${FAIL_ROOM:-false} in
  true | 1) room_gate=1 ;;
  false | 0 | '') room_gate= ;;
  *) say "FAIL_ROOM $FAIL_ROOM: want true or false"; exit 1 ;;
esac
incident=${INCIDENT:-}
sweep_grid=
case ${SWEEP:-false} in
  true | 1) sweep=1 ;;
  grid) sweep=1 sweep_grid=1 ;;
  false | 0 | '') sweep= ;;
  *) say "SWEEP $SWEEP: want true or false, or grid"; exit 1 ;;
esac
case ${INTERVALS:-false} in
  true | 1) intervals=1 ;;
  false | 0 | '') intervals= ;;
  *) say "INTERVALS $INTERVALS: want true or false"; exit 1 ;;
esac
repo=${REPO:-.}
# HEAD^1, given or not, takes HEAD for a merge the CI made (commits).
# Given otherwise, where the CI says what the pull request goes into
# (ci_base), it is taken as it is.
target_given=
case ${TARGET:-HEAD^1} in HEAD^1) ;; *) target_given=1 ;; esac
TARGET=${TARGET:-HEAD^1}
case $TARGET in
  -* | *[!A-Za-z0-9._/^~-]*) say "TARGET $TARGET: want a commit or a ref, such as HEAD^1 or origin/main"; exit 1 ;;
esac
case ${TARGET_BRANCH:-} in
  -* | *[!A-Za-z0-9._/-]*) say "TARGET_BRANCH $TARGET_BRANCH: want a branch's name"; exit 1 ;;
esac
case ${ci_branch:-} in
  -* | *[!A-Za-z0-9._/-]*)
    say "the branch the pull request goes into, as the CI says, isn't one taken as TARGET_BRANCH: give TARGET or TARGET_BRANCH"
    ci_branch=
    ;;
esac
tree_files=${MAX_TREE_FILES:-20000}
tree_bytes=${MAX_TREE_BYTES:-268435456}
for n in "MAX_TREE_FILES $tree_files" "MAX_TREE_BYTES $tree_bytes"; do
  case ${n#* } in *[!0-9]* | '') say "$n: want a number"; exit 1 ;; esac
done
[ -z "${RENDER:-}" ] || render_names
if [ -n "${RENDER:-}" ] && [ -n "${PATHS:-}" ]; then
  say "RENDER renders all of each commit: leave out PATHS"
  exit 1
fi
if [ -z "${RENDER:-}" ] && [ -z "$(printf '%s' "${PATHS:-}" | tr -d ' ')" ]; then
  say "say where the rules are: PATHS, files or directories in the repository, or RENDER, a command that writes them"
  exit 1
fi
if [ -n "${RENDER_PREPARE:-}" ] && [ -z "${RENDER:-}" ]; then
  say "RENDER_PREPARE prepares each commit's files for RENDER: give RENDER too"
  exit 1
fi
# in_repo PATH WHAT: whether PATH is a path in the repository, as git names
# it: nothing outside it, no options.
in_repo() {
  case $1 in
    -* | /* | *[!A-Za-z0-9._/-]*) return 1 ;;
  esac
  case /$1/ in
    */../* | */./* | //) return 1 ;;
  esac
}
set -f
for p in ${PATHS:-}; do
  in_repo "$p" || { say "PATHS: $p isn't a path in the repository"; exit 1; }
done
for p in ${LOKI_PATHS:-}; do
  in_repo "$p" || { say "LOKI_PATHS: $p isn't a path in the repository"; exit 1; }
  for q in ${PATHS:-}; do
    if [ "${p%/}" = "${q%/}" ]; then
      say "LOKI_PATHS: $p is in PATHS too: a Loki ruler's files are named in LOKI_PATHS alone"
      exit 1
    fi
  done
done
set +f
if [ -n "$(printf '%s' "${LOKI_PATHS:-}" | tr -d ' ')" ] && [ -n "${RENDER:-}" ]; then
  say "LOKI_PATHS goes with PATHS: RENDER writes one file of rules, read as --rules reads it"
  exit 1
fi
# Through lapilli serve, serve judges the firings: by the incidents and the
# impact windows it keeps, and its own settings, which a pull request
# doesn't choose. What only serve mode reads is refused without it.
serve=
if [ -n "${LAPILLI_SERVE:-}" ]; then
  for v in "INCIDENTS ${INCIDENTS:-}" "IMPACT ${IMPACT:-}" "IMPACT_FILE ${IMPACT_FILE:-}" "IMPACT_FOR ${IMPACT_FOR:-}" "MATCH ${MATCH:-}"; do
    if [ -n "${v#* }" ]; then
      say "${v%% *}: lapilli serve judges the firings by the incidents and impact windows it keeps, by its own settings: leave it out with LAPILLI_SERVE"
      exit 1
    fi
  done
  if [ -n "${PROMTOOL:-}" ]; then
    say "PROMTOOL: lapilli serve runs no scenario a pull request sends, each said as not run, and nothing is run here: run promtool test rules in a step of its own, or the recipe without LAPILLI_SERVE"
    exit 1
  fi
else
  for v in "SERVE_WAIT ${SERVE_WAIT:-}" "SERVE_POLL ${SERVE_POLL:-}" "SERVE_RETRY_MIN ${SERVE_RETRY_MIN:-}" "LAPILLI_SERVE_AUDIENCE ${LAPILLI_SERVE_AUDIENCE:-}" \
    "SERVE_AUDIENCE_ANY ${SERVE_AUDIENCE_ANY:-}" "LOKI_PATHS $(printf '%s' "${LOKI_PATHS:-}" | tr -d ' ')" \
    "LAPILLI_SERVE_TOKEN_FILE ${LAPILLI_SERVE_TOKEN_FILE:-}" "LAPILLI_ID_TOKEN ${LAPILLI_ID_TOKEN:+x}"; do
    if [ -n "${v#* }" ]; then
      say "${v%% *} is for a backtest through lapilli serve: give LAPILLI_SERVE, its backtest port, too"
      exit 1
    fi
  done
fi
# A file, not a directory: a path ending in / is refused, as git would
# take it for the one file a directory holds.
if [ -n "${INCIDENTS:-}" ] && { ! in_repo "$INCIDENTS" || [ "${INCIDENTS%/}" != "$INCIDENTS" ]; }; then
  say "INCIDENTS $INCIDENTS: want a file in the repository"
  exit 1
fi
if [ -n "${IMPACT_FILE:-}" ] && { ! in_repo "$IMPACT_FILE" || [ "${IMPACT_FILE%/}" != "$IMPACT_FILE" ]; }; then
  say "IMPACT_FILE $IMPACT_FILE: want a file in the repository"
  exit 1
fi
if [ -n "${IMPACT:-}" ] && [ -z "$(printf '%s' "$IMPACT" | tr -d ' \t\n')" ]; then
  say "IMPACT: want a PromQL expression that returns something while users are hurt"
  exit 1
fi
# duration DUR: whether lapilli's --impact-for takes DUR, a second or more,
# as it reads one: whole days first, if any (1d, 1d12h), then numbers each
# with its unit, h, m or s, a fraction allowed (90s, 1.5h, 1h30m). Not a
# bare number, nor ms, nor a sign.
duration() { seconds "$1" >/dev/null; }
# seconds DUR: DUR, as duration takes it, in whole seconds.
seconds() {
  case $1 in '' | *[!0-9dhms.]*) return 1 ;; esac
  printf '%s\n' "$1" | awk '{
    s = $0; total = 0
    if (match(s, /^(0|[1-9][0-9]*)d/)) { total = substr(s, 1, RLENGTH - 1) * 86400; s = substr(s, RLENGTH + 1) }
    while (s != "") {
      if (!match(s, /^([0-9]+(\.[0-9]*)?|\.[0-9]+)[hms]/)) exit 1
      u = substr(s, RLENGTH, 1)
      total += substr(s, 1, RLENGTH - 1) * (u == "h" ? 3600 : u == "m" ? 60 : 1)
      s = substr(s, RLENGTH + 1)
    }
    if (total < 1) exit 1
    printf "%d\n", (total > 999999999 ? 999999999 : total)
  }'
}
if [ -n "${IMPACT_FOR:-}" ] && ! duration "$IMPACT_FOR"; then
  say "IMPACT_FOR $IMPACT_FOR: want a duration of a second or more, such as 10m, 1.5h or 1d"
  exit 1
fi
if [ -n "${IMPACT_FILE:-}" ] && [ -n "${IMPACT:-}" ]; then
  say "IMPACT_FILE gives the impact signals, each with its name: leave out IMPACT, the one signal with no name"
  exit 1
fi
if [ -n "${IMPACT_FOR:-}" ] && [ -z "${IMPACT:-}" ]; then
  say "IMPACT_FOR is how long IMPACT must last: give IMPACT too"
  exit 1
fi
# MATCH's labels, a comma apart; spaces beside a comma passed over.
match=$(printf '%s' "${MATCH:-}" | sed 's/^ *//; s/ *$//; s/ *, */,/g')
case $match in
  '') ;;
  ,* | *, | *,,* | *[!A-Za-z0-9_.,]*) say "MATCH $MATCH: want label names, comma-separated, such as service or service,cluster"; exit 1 ;;
esac
if [ -n "${EXPECT:-}" ] && { ! in_repo "$EXPECT" || [ "${EXPECT%/}" != "$EXPECT" ]; }; then
  say "EXPECT $EXPECT: want a file in the repository"
  exit 1
fi
if [ -n "${ALERTMANAGER_CONFIG:-}" ] && { ! in_repo "$ALERTMANAGER_CONFIG" || [ "${ALERTMANAGER_CONFIG%/}" != "$ALERTMANAGER_CONFIG" ]; }; then
  say "ALERTMANAGER_CONFIG $ALERTMANAGER_CONFIG: want a file in the repository"
  exit 1
fi
if [ -z "${EXPECT:-}" ] && { [ -n "$held" ] || [ -n "$required" ]; }; then
  say "FAIL_ON_EXPECTATIONS and FAIL_NO_EXPECTATION hold the rules to EXPECT: give EXPECT, the expectations file"
  exit 1
fi
if [ -n "${PROMTOOL:-}" ] && [ -z "${EXPECT:-}" ]; then
  say "PROMTOOL runs the scenarios EXPECT holds the rules to: give EXPECT, the expectations file"
  exit 1
fi
if [ -n "${LAPILLI_SERVE:-}" ]; then
  serve=${LAPILLI_SERVE%/}
  if ! serve_url "$serve"; then
    say "LAPILLI_SERVE $LAPILLI_SERVE: want lapilli serve's backtest port, an https URL, or plain http to this machine (127.0.0.1, [::1], localhost) or to a Service in the cluster, NAME.NAMESPACE.svc or NAME.NAMESPACE.svc.cluster.local"
    exit 1
  fi
  case $serve in https://*) serve_proto='=https' ;; *) serve_proto='=http' ;; esac
  # Nothing is installed or run here.
  passed=
  for v in "LAPILLI_VERSION ${LAPILLI_VERSION:-}" "LAPILLI_SHA256 ${LAPILLI_SHA256:-}" "LAPILLI ${LAPILLI:-}" "LAPILLI_RELEASES ${LAPILLI_RELEASES:-}"; do
    [ -z "${v#* }" ] || passed="$passed ${v%% *}"
  done
  [ -z "$passed" ] || say "lapilli serve backtests the rules, and nothing is installed or run here:$passed passed over"
  serve_wait_given=${SERVE_WAIT:-30m}
  if ! serve_wait=$(seconds "$serve_wait_given") || [ "$serve_wait" -gt 86400 ]; then
    say "SERVE_WAIT $serve_wait_given: want how long to wait for lapilli serve, a second to a day, such as 30m or 1h"
    exit 1
  fi
  serve_poll=${SERVE_POLL:-10}
  case $serve_poll in
    [0-9] | [1-5][0-9] | 60) ;;
    *) say "SERVE_POLL $serve_poll: want how many seconds apart to ask lapilli serve, 0 to 60"; exit 1 ;;
  esac
  # The least serve's Retry-After is waited: a Retry-After of 0, or none,
  # isn't a loop of requests. Lowered only for tests, and never below a
  # second, whatever SERVE_RETRY_MIN and SERVE_POLL say.
  retry_min=${SERVE_RETRY_MIN:-5}
  case $retry_min in
    [0-5]) ;;
    *) say "SERVE_RETRY_MIN $retry_min: want the least seconds lapilli serve's Retry-After is waited, 0 to 5 (for tests; 5 unless set)"; exit 1 ;;
  esac
  [ "$retry_min" -ge "$serve_poll" ] || retry_min=$serve_poll
  [ "$retry_min" -ge 1 ] || retry_min=1
  case $(date +%s 2>/dev/null) in
    '' | *[!0-9]*) say "date +%s doesn't say the time in seconds here: SERVE_WAIT can't be kept"; exit 1 ;;
  esac
  # The token: one of three, kept in a variable of the recipe's own,
  # never in the environment of what it runs.
  token_from=
  serve_token=
  if [ -n "${LAPILLI_ID_TOKEN:-}" ]; then
    serve_token=$LAPILLI_ID_TOKEN
    token_from=LAPILLI_ID_TOKEN
    if ! token_ok "$serve_token"; then
      say "LAPILLI_ID_TOKEN: want an ID token, visible characters and no space, 8 KiB at most"
      exit 1
    fi
    # A Bitbucket step's token that names its workspace's audience alone
    # (a step whose oidc: names none of serve's) is refused by serve, and
    # taken by whatever trusts the workspace's audience: it isn't sent.
    # Its payload is read, not verified, for its aud alone; on stdin.
    # On CircleCI, so is its default audience, the organization's id, a
    # UUID; elsewhere a UUID may be the audience serve's file names.
    case $(printf '%s' "$serve_token" | id_token_audience) in
      bitbucket-default)
        say "LAPILLI_ID_TOKEN names Bitbucket's workspace audience alone (ari:cloud:bitbucket:...), which lapilli serve refuses and other services that trust the workspace take: give the step oidc: audiences: with serve's audience, its port's URL"
        exit 1 ;;
      bare-uuid)
        if [ "${CIRCLECI:-}" = true ]; then
          say "LAPILLI_ID_TOKEN's audience is a UUID alone, as CircleCI's default (the organization's id) is, which other services take a token for: ask for serve's audience, its port's URL"
          exit 1
        fi ;;
    esac
  fi
  # Bitbucket's step token, which the job gives as LAPILLI_ID_TOKEN, is
  # in the step's environment too: nothing the recipe runs here needs it.
  unset LAPILLI_ID_TOKEN BITBUCKET_STEP_OIDC_TOKEN
  one="give lapilli serve one token: LAPILLI_ID_TOKEN, LAPILLI_SERVE_TOKEN_FILE or LAPILLI_SERVE_AUDIENCE"
  if [ -n "${LAPILLI_SERVE_TOKEN_FILE:-}" ]; then
    [ -z "$token_from" ] || { say "$one"; exit 1; }
    if [ ! -f "$LAPILLI_SERVE_TOKEN_FILE" ] || [ ! -r "$LAPILLI_SERVE_TOKEN_FILE" ]; then
      say "LAPILLI_SERVE_TOKEN_FILE $LAPILLI_SERVE_TOKEN_FILE can't be read"
      exit 1
    fi
    token_from=LAPILLI_SERVE_TOKEN_FILE
  fi
  if [ -n "${LAPILLI_SERVE_AUDIENCE:-}" ]; then
    [ -z "$token_from" ] || { say "$one"; exit 1; }
    if [ "${ci_tokens:-}" != actions ]; then
      say "LAPILLI_SERVE_AUDIENCE: ${recipe:-lib.sh} asks its CI for no ID token: give LAPILLI_ID_TOKEN, the one the CI gives the job for serve's audience (GitLab's id_tokens:, Bitbucket's BITBUCKET_STEP_OIDC_TOKEN), or LAPILLI_SERVE_TOKEN_FILE"
      exit 1
    fi
    if [ -z "${ACTIONS_ID_TOKEN_REQUEST_URL:-}" ] || [ -z "${ACTIONS_ID_TOKEN_REQUEST_TOKEN:-}" ]; then
      say "LAPILLI_SERVE_AUDIENCE: the job can't ask for an ID token (no ACTIONS_ID_TOKEN_REQUEST_URL): give it permissions: id-token: write (GitHub Actions), or enable-openid-connect: true (Forgejo Actions)"
      exit 1
    fi
    if ! safe_url "$ACTIONS_ID_TOKEN_REQUEST_URL"; then
      say "ACTIONS_ID_TOKEN_REQUEST_URL: want an https URL, or http to this machine"
      exit 1
    fi
    if [ "${#LAPILLI_SERVE_AUDIENCE}" -gt 1024 ] || [ -n "$(printf '%s' "$LAPILLI_SERVE_AUDIENCE" | tr -d '\041-\176')" ]; then
      say "LAPILLI_SERVE_AUDIENCE: want the audience serve's trust file names, such as https://lapilli-ci.example.com"
      exit 1
    fi
    # A cloud's audience, or the CI's own default, is one other services
    # take: serve, and whoever is on the way to it, could take a token for
    # it there (AWS's STS, Azure's and Google Cloud's workload identity
    # federation, Sigstore, GitHub's default, the owner's URL).
    aud=$(printf '%s' "$LAPILLI_SERVE_AUDIENCE" | tr 'ABCDEFGHIJKLMNOPQRSTUVWXYZ' 'abcdefghijklmnopqrstuvwxyz')
    aud_host=${aud#https://}
    aud_host=${aud_host#http://}
    aud_host=${aud_host%%/*}
    aud_host=${aud_host%%:*}
    case $aud_host in
    amazonaws.com | *.amazonaws.com) aud=refused ;;
    sts.*.amazonaws.com.cn | sts.amazonaws.com.cn | *.sts.*.amazonaws.com.cn) aud=refused ;;
    sts.*.amazonaws.eu | sts.amazonaws.eu | *.sts.*.amazonaws.eu) aud=refused ;;
    esac
    case $aud in
      refused | api://azureadtokenexchange* | //iam.googleapis.com | //iam.googleapis.com/* | https://iam.googleapis.com | \
        https://iam.googleapis.com/* | https://sts.googleapis.com* | sigstore | https://github.com | https://github.com/* | https://github.com:*)
        say "LAPILLI_SERVE_AUDIENCE $LAPILLI_SERVE_AUDIENCE: a cloud's audience, or the CI's own default, which other services take a token for: give serve's own, the one its trust file names, its port's URL"
        exit 1
        ;;
    esac
    # The port's own URL alone, unless SERVE_AUDIENCE_ANY=1 says the trust
    # file names another: a list of what others take is never whole (a
    # registry's, an enterprise's, another cloud's region).
    case ${SERVE_AUDIENCE_ANY:-} in
      '' | 1) ;;
      *) say "SERVE_AUDIENCE_ANY ${SERVE_AUDIENCE_ANY}: want 1, to ask for an audience other than LAPILLI_SERVE's URL"; exit 1 ;;
    esac
    if [ "${LAPILLI_SERVE_AUDIENCE%/}" != "$serve" ]; then
      if [ "${SERVE_AUDIENCE_ANY:-}" != 1 ]; then
        say "LAPILLI_SERVE_AUDIENCE $LAPILLI_SERVE_AUDIENCE isn't LAPILLI_SERVE, $serve, where the token goes: give the port's URL, an audience no other service takes, or SERVE_AUDIENCE_ANY=1 for a trust file that names another"
        exit 1
      fi
      say "LAPILLI_SERVE_AUDIENCE $LAPILLI_SERVE_AUDIENCE isn't LAPILLI_SERVE, $serve, where the token goes (SERVE_AUDIENCE_ANY=1)"
    fi
    token_from=actions
  fi
  if [ -z "$token_from" ]; then
    say "LAPILLI_SERVE: give the token lapilli serve takes: LAPILLI_ID_TOKEN, the CI's ID token for serve's audience; LAPILLI_SERVE_TOKEN_FILE, a file holding a plain token; or, with github.sh or gitea.sh, LAPILLI_SERVE_AUDIENCE, to ask the CI for one"
    exit 1
  fi
elif [ -z "${LAPILLI:-}" ]; then
  case ${LAPILLI_VERSION:-} in
    v[0-9]*.[0-9]*.[0-9]*) ;;
    *) say "LAPILLI_VERSION ${LAPILLI_VERSION:-}: want the Lapilli release to install, such as v0.33.0"; exit 1 ;;
  esac
  case $LAPILLI_VERSION in
    *[!a-z0-9.-]*) say "LAPILLI_VERSION $LAPILLI_VERSION: want a release's tag, such as v0.33.0"; exit 1 ;;
  esac
  case ${LAPILLI_SHA256:-} in
    '') ;;
    *[!0-9a-f]*) say "LAPILLI_SHA256: want a sha256 in lowercase hex"; exit 1 ;;
    *) [ "${#LAPILLI_SHA256}" -eq 64 ] || { say "LAPILLI_SHA256: want a sha256, 64 hex digits"; exit 1; } ;;
  esac
  if [ -n "${LAPILLI_RELEASES:-}" ]; then
    # Over plain http, or from a mirror, whoever gives the archive could
    # give a SHA256SUMS that agrees: the sum pinned is what holds.
    if ! safe_url "$LAPILLI_RELEASES"; then
      say "LAPILLI_RELEASES $LAPILLI_RELEASES: want an https URL, or http to this machine"
      exit 1
    fi
    if [ -z "${LAPILLI_SHA256:-}" ]; then
      say "LAPILLI_RELEASES: a mirror's archive is taken only as LAPILLI_SHA256, pinned, says: give it"
      exit 1
    fi
  fi
fi
for tool in git curl jq tar; do
  command -v "$tool" >/dev/null 2>&1 || { say "$tool isn't installed: the recipe needs sh, git, curl, jq and tar (a directory of the checkout, an empty or a relative entry is left out of PATH here, so one kept there isn't found: install it elsewhere)"; exit 1; }
done
if [ -n "$serve" ] && ! command -v cmp >/dev/null 2>&1; then
  say "cmp isn't installed: through lapilli serve, the recipe needs it too (diffutils, or busybox's)"
  exit 1
fi
# The clone, all of it, whichever of its directories REPO is, and where
# this runs: a file an argument names in the clone is the pull request's,
# which is judged by it.
[ -d "$repo" ] || { say "REPO $repo isn't a directory"; exit 1; }
if top=$(git -C "$repo" rev-parse --show-toplevel 2>/dev/null) && [ -n "$top" ]; then
  clone=$(cd "$top" && pwd -P)
else
  clone=$(cd "$repo" && pwd -P)
fi
here_now=$(pwd -P)
# guard_add FILE: a file of incidents or impact signals, which what RENDER
# runs mustn't change: guard_sum is its checksum, taken before the rules are
# rendered and again after, the same or the run is refused. It catches the
# simple case: code that can rewrite the file can replace lapilli too. It is
# taken with RENDER alone, and only of a regular file: what isn't one (a
# pipe, a process substitution as --incidents <(...), a file that isn't
# there) is read once, by lapilli, as it was before, and left unguarded.
guard_files=
guard_add() { guard_files="$guard_files$1
"; }
guard_sum() {
  printf '%s' "$guard_files" | while IFS= read -r f; do
    [ -z "$f" ] || [ ! -f "$f" ] || printf '%s %s\n' "$(cksum <"$f" 2>/dev/null || echo unreadable)" "$f"
  done
}
# in_clone PATH: whether PATH, as lapilli opens it from here, is in the
# clone.
in_clone() {
  case $1 in /*) f=$1 ;; *) f=$here_now/$1 ;; esac
  d=$(cd "$(dirname -- "$f")" 2>/dev/null && pwd -P) || return 1
  case $d/ in "$clone"/*) return 0 ;; esac
  return 1
}
# serve_since DUR: --since, through lapilli serve: whole days, 1 to 14,
# ending at what serve has settled, into serve_days.
serve_since() {
  case $1 in
    [1-9]d | 1[0-4]d) serve_days=${1%d} ;;
    *) say "--since $1: through lapilli serve, whole days, 1d to 14d, ending where serve has settled"; exit 1 ;;
  esac
}
# PROMTOOL, as lapilli is given it: found here, on PATH or by its path,
# and never in the checkout, where it would be the pull request's to run.
promtool=
if [ -n "${PROMTOOL:-}" ]; then
  case $PROMTOOL in
    -*) say "PROMTOOL $PROMTOOL: want promtool's path, or its name on PATH"; exit 1 ;;
  esac
  if ! promtool=$(command -v -- "$PROMTOOL" 2>/dev/null) || [ -z "$promtool" ] || [ ! -f "$promtool" ] || [ ! -x "$promtool" ]; then
    say "PROMTOOL $PROMTOOL: no such program here (a directory of the checkout, an empty or a relative entry is left out of PATH, so one kept there isn't found): install promtool first, or give its path"
    exit 1
  fi
  case $promtool in /*) ;; *) promtool=$here_now/$promtool ;; esac
  if in_clone "$promtool"; then
    say "PROMTOOL $PROMTOOL is in the checkout, the pull request's, which it would run: give one from outside the checkout"
    exit 1
  fi
fi
serve_days='' serve_tz='' serve_select=''
# Each argument in turn, to the end and around: the same, in order, after.
# incidents_given: an argument gives incidents, or impact. Through lapilli
# serve, want is the flag the next argument is the value of, and taken
# says the argument is one serve is sent.
incidents_given=
incidents_arg=
sends=
want=
n=$#
while [ "$n" -gt 0 ]; do
  a=$1
  shift
  n=$((n - 1))
  if [ -n "$want" ]; then
    case $want in
      --since) serve_since "$a" ;;
      --tz) serve_tz=$a ;;
      --rules-select) serve_select=$a ;;
    esac
    want=
    set -- "$@" "$a"
    continue
  fi
  taken=
  if [ -n "$serve" ]; then
    case $a in
      --since | --tz | --rules-select) want=$a taken=1 ;;
      --since=*) serve_since "${a#*=}"; taken=1 ;;
      --tz=*) serve_tz=${a#*=} taken=1 ;;
      --rules-select=*) serve_select=${a#*=} taken=1 ;;
      --prometheus | --prometheus=* | --google-project | --google-project=* | --gcp-project | --gcp-project=* | --auth | --auth=* | --aws-region | --aws-region=* | \
        --prometheus-token-file | --prometheus-token-file=* | --prometheus-user | --prometheus-user=* | --bearer-token-file | --bearer-token-file=* | --step | --step=* | --late | --late=* | --scrape-interval | --scrape-interval=*)
        say "${a%%=*}: lapilli serve decides where the history is, and how it is asked: leave it out with LAPILLI_SERVE"
        exit 1
        ;;
      --lead | --lead=* | --match | --match=* | --refire | --refire=* | --sleep-hours | --sleep-hours=* | --work-hours | --work-hours=* | \
        --shifts | --shifts=* | --on-call | --on-call=* | --noisy-* | --impact | --impact=* | --impact-* | --incidents | --incidents=*)
        say "${a%%=*}: lapilli serve judges the firings, by its record and its own settings, which a pull request doesn't choose: leave it out with LAPILLI_SERVE"
        exit 1
        ;;
      --from | --from=* | --to | --to=*)
        say "${a%%=*}: lapilli serve replays only what has settled: give --since, whole days, 1d to 14d"
        exit 1
        ;;
      --loki | --loki=* | --loki-* | --grafana | --grafana=* | --grafana-* | --ruler | --ruler=* | --ruler-* | --alarms | --alarms=*)
        say "${a%%=*}: lapilli serve backtests the rules read from PATHS, LOKI_PATHS or RENDER against its own history, its Loki and its Grafana's data sources: leave it out with LAPILLI_SERVE"
        exit 1
        ;;
    esac
  fi
  case $a in
    --incidents | --incidents=*) incidents_given=1 incidents_arg=1 ;;
    --impact | --impact=* | --impact-file | --impact-file=*) incidents_given=1 ;;
    # A report sent elsewhere, whose failure lapilli says as exit 1 too.
    --slack-webhook-file | --slack-webhook-file=*) sends=1 ;;
  esac
  case $a in
    --impact | --impact=*)
      if [ -n "${IMPACT:-}" ]; then
        say "$a: IMPACT says already when users were hurt: give one of them"
        exit 1
      fi
      ;;
    --impact-file | --impact-file=*)
      if [ -n "${IMPACT_FILE:-}" ]; then
        say "$a: IMPACT_FILE gives the impact signals already: give one of them"
        exit 1
      fi
      if [ -n "${IMPACT:-}" ]; then
        say "$a: IMPACT gives the one signal with no name, which a file of signals doesn't go with: give one of them"
        exit 1
      fi
      ;;
    --impact-for | --impact-for=*)
      if [ -n "${IMPACT_FOR:-}" ]; then
        say "$a: IMPACT_FOR says already how long impact must last: give one of them"
        exit 1
      fi
      ;;
  esac
  case $a in
    --rules | --rules=* | --compare | --compare=* | --rules-history | --rules-history=* | --changed-only | --markdown | \
      --json | --metrics | --check-replay* | --check-content*)
      say "$a: the recipe gives lapilli the rules and asks for the report itself; give it the rest, such as --prometheus URL and --since 14d"
      exit 1
      ;;
    --fail-unreplayed | --fail-unreplayed=*)
      say "$a: the recipe fails the job itself, with FAIL_ON_ERROR=true, when a rule that differs couldn't be replayed"
      exit 1
      ;;
    --fail-missed | --fail-missed=*)
      say "$a: the recipe gives lapilli --fail-missed itself, and fails the job: give FAIL_MISSED=true"
      exit 1
      ;;
    --expect | --expect=* | --expect-before | --expect-before=* | --fail-expectations* | --fail-no-expectation* | --expect-required*)
      say "$a: the recipe reads the expectations from both commits itself: give EXPECT, and FAIL_ON_EXPECTATIONS or FAIL_NO_EXPECTATION"
      exit 1
      ;;
    --promtool | --promtool=*)
      say "${a%%=*}: the recipe gives lapilli promtool itself: give PROMTOOL"
      exit 1
      ;;
    --incidents | --impact-file | --on-call | --prometheus-token-file | --bearer-token-file | --grafana-token-file | --ruler-token-file | --loki-token-file | --slack-webhook-file)
      case $a in --incidents | --impact-file) [ "$n" -eq 0 ] || guard_add "$1" ;; esac
      if [ "$n" -gt 0 ] && in_clone "$1"; then
        say "$a $1: a file in the checkout is the pull request's, which it would be judged by: give it from outside the checkout, or INCIDENTS (IMPACT_FILE for --impact-file)"
        exit 1
      fi
      ;;
    --incidents=* | --impact-file=* | --on-call=* | --prometheus-token-file=* | --bearer-token-file=* | --grafana-token-file=* | --ruler-token-file=* | --loki-token-file=* | --slack-webhook-file=*)
      case $a in --incidents=* | --impact-file=*) guard_add "${a#*=}" ;; esac
      if in_clone "${a#*=}"; then
        say "${a%%=*} ${a#*=}: a file in the checkout is the pull request's, which it would be judged by: give it from outside the checkout, or INCIDENTS (IMPACT_FILE for --impact-file)"
        exit 1
      fi
      ;;
  esac
  if [ -n "$serve" ] && [ -z "$taken" ]; then
    say "${a%%=*}: through lapilli serve, the recipe sends it --since, --tz and --rules-select alone, and serve decides the rest: leave it out with LAPILLI_SERVE"
    exit 1
  fi
  set -- "$@" "$a"
done
if [ -n "$want" ]; then
  say "$want: want a value"
  exit 1
fi
if [ -n "$match" ] && [ -z "${INCIDENTS:-}${IMPACT:-}${IMPACT_FILE:-}${INCIDENTS_FAILED:-}$incidents_given" ]; then
  say "MATCH is what a firing and an incident must agree on: give IMPACT or INCIDENTS too"
  exit 1
fi
# Through lapilli serve, serve's incidents and impact windows are the
# incidents.
if [ -n "$missed_gate" ] && [ -z "$serve" ] && [ -z "${INCIDENTS:-}${IMPACT:-}${IMPACT_FILE:-}${INCIDENTS_FAILED:-}$incidents_given" ]; then
  say "FAIL_MISSED fails the job when the change leaves an incident caught by no rule: give the incidents, INCIDENTS or IMPACT"
  exit 1
fi
if [ -n "$room_gate" ] && [ -z "$room" ]; then
  say "FAIL_ROOM fails the job on the catches a change keeps with little room now: give ROOM=true too"
  exit 1
fi
if [ -n "$incident" ]; then
  case $incident in
    *[![:print:]]*) say "INCIDENT is an incident's id: no control character"; exit 1 ;;
  esac
  if [ "${#incident}" -gt 200 ]; then
    say "INCIDENT is an incident's id: 200 characters at most"
    exit 1
  fi
  if [ -n "$room$room_gate$sweep$by_week$intervals" ]; then
    say "INCIDENT is of the hours of one incident: it goes with none of ROOM, FAIL_ROOM, SWEEP, BY_WEEK and INTERVALS, which are of weeks"
    exit 1
  fi
  if [ -z "$serve" ] && [ -z "${INCIDENTS:-}$incidents_arg${INCIDENTS_FAILED:-}" ]; then
    say "INCIDENT is picked from the incidents written down: give INCIDENTS"
    exit 1
  fi
fi
# A sweep judges each number and "for" against what went wrong.
if [ -n "$sweep" ] && [ -z "$serve" ] && [ -z "${INCIDENTS:-}${IMPACT:-}${IMPACT_FILE:-}${INCIDENTS_FAILED:-}$incidents_given" ]; then
  say "SWEEP sweeps the numbers around a change and judges them by what went wrong: give the incidents, INCIDENTS or IMPACT"
  exit 1
fi

tmp=$(mktemp -d)
# A backtest serve took and hasn't ended is cancelled when the job ends
# first (bt_live), so that serve doesn't run what no one waits for; and a
# status set pending, and not yet set to how the job ends (status_left),
# is set failure (status_died).
bt_live=
status_left=
trap '[ -z "$bt_live" ] || serve_cancel || :; [ -z "$status_left" ] || status_died || :; rm -rf "$tmp"' EXIT
trap 'exit 1' INT TERM HUP
out=$tmp/out
mkdir "$tmp/empty"
: >"$tmp/problem.log"

# unmet: what the change does to the expectations that fails the job
# (FAIL_ON_EXPECTATIONS, FAIL_NO_EXPECTATION), said once the comment is posted;
# lost, what it does to the incidents (FAIL_MISSED). judged and
# missed_judged: the report says what became of each.
unmet=
judged=
lost=
missed_judged=
room_judged=
# trouble WHAT [LOG]: the backtest can't be what the comment shows: WHAT,
# said in the comment, with LOG's last lines.
problem=
# refused is why commits refused the run, in a few words, for the status:
# a gate or a status would judge the pull request against its own commit,
# or say of its head what was read of another. It fails the job. strayed:
# HEAD is neither the pull request's head as the CI says nor the CI's merge
# of it, so the only status set is the refusal's failure, on that head.
refused=
strayed=
trouble() {
  problem=$1
  : >"$tmp/problem.log"
  if [ $# -ge 2 ] && [ -s "$2" ]; then
    cp "$2" "$tmp/problem.log"
  fi
  say "$1"
}

# stop WHY: a setting found wrong once the commits are: the job fails at
# once, WHY in its log and no comment posted, and with STATUS its status is
# a failure saying so, never what an earlier run left.
stop() {
  say "$1"
  status 1 "a setting is wrong: the job's log says which" || :
  exit 1
}

# sha256 FILE: its sha256, with whichever tool the machine has.
sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d ' ' -f 1
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | cut -d ' ' -f 1
  else
    openssl dgst -sha256 -r "$1" | cut -d ' ' -f 1
  fi
}

# fetch_lapilli: the lapilli to run, in $bin: LAPILLI, or the release
# LAPILLI_VERSION for this machine, downloaded and checked against the
# release's SHA256SUMS (and LAPILLI_SHA256, when given) before it is
# unpacked.
fetch_lapilli() {
  # Through lapilli serve, nothing is run here.
  [ -z "$serve" ] || return 0
  if [ -n "${LAPILLI:-}" ]; then
    bin=$LAPILLI
    return 0
  fi
  case $(uname -s) in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) trouble "Lapilli has no release for this machine's system"; return 1 ;;
  esac
  case $(uname -m) in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) trouble "Lapilli has no release for this machine's processor"; return 1 ;;
  esac
  name=lapilli-$LAPILLI_VERSION-$os-$arch
  from=${LAPILLI_RELEASES:-https://github.com/lapilli-project/lapilli/releases/download}
  mkdir "$tmp/release"
  for f in "$name.tar.gz 268435456" "SHA256SUMS 65536"; do
    # A release's files are redirected to where they are kept: https only.
    rm -f "$tmp/failed"
    if ! { curl -q -fsSL --max-time 300 --max-filesize "${f#* }" --proto '=http,https' --proto-redir '=https' -o - \
      "${from%/}/$LAPILLI_VERSION/${f% *}" 2>"$tmp/curl.log" || : >"$tmp/failed"; } | capped "${f#* }" "$tmp/release/${f% *}" ||
      [ -e "$tmp/failed" ]; then
      trouble "Lapilli $LAPILLI_VERSION's ${f% *} couldn't be downloaded" "$tmp/curl.log"
      return 1
    fi
  done
  want=$(awk -v f="$name.tar.gz" '$2 == f || $2 == "*" f { print $1; exit }' "$tmp/release/SHA256SUMS")
  case $want in
    *[!0-9a-f]* | '') trouble "Lapilli $LAPILLI_VERSION's SHA256SUMS has no sum for $name.tar.gz"; return 1 ;;
  esac
  if [ "${#want}" -ne 64 ]; then
    trouble "Lapilli $LAPILLI_VERSION's SHA256SUMS has no sum for $name.tar.gz"
    return 1
  fi
  if [ -n "${LAPILLI_SHA256:-}" ] && [ "$LAPILLI_SHA256" != "$want" ]; then
    trouble "LAPILLI_SHA256 isn't the sum Lapilli $LAPILLI_VERSION's SHA256SUMS gives $name.tar.gz ($want): not run"
    return 1
  fi
  got=$(sha256 "$tmp/release/$name.tar.gz")
  if [ "$got" != "$want" ]; then
    trouble "$name.tar.gz isn't the file SHA256SUMS names (its sha256 is $got, not $want): not run"
    return 1
  fi
  if ! tar -xzf "$tmp/release/$name.tar.gz" -C "$tmp/release" "$name/lapilli" 2>"$tmp/tar.log"; then
    trouble "$name.tar.gz couldn't be unpacked" "$tmp/tar.log"
    return 1
  fi
  bin=$tmp/release/$name/lapilli
  say "installed Lapilli $LAPILLI_VERSION ($name.tar.gz, sha256 $got)"
}

# own_parent REF: whether REF is HEAD's first parent, written as one: from
# HEAD or a hash (HEAD^1, HEAD~1, a hash in any case or short, HASH^0, a
# branch's name~1), as git resolves both; and, of a HEAD with no parent the
# clone has (a depth of 1), whether REF is HEAD^1 as written. A name alone
# (main, origin/main) is the branch the job named, and taken as it is.
own_parent() {
  [ "$1" != HEAD^1 ] || return 0
  case $1 in
    *[~^]* | HEAD*) ;;
    *[!0-9A-Fa-f]*) return 1 ;;
    *) [ "${#1}" -ge 7 ] || return 1 ;;
  esac
  p=$(git -C "$repo" rev-parse --verify -q "HEAD^1^{commit}" 2>/dev/null) || return 1
  [ -n "$p" ] && [ "$(git -C "$repo" rev-parse --verify -q "$1^{commit}" 2>/dev/null)" = "$p" ]
}

# target_ref REF: REF, as the job means it, for git to resolve. HEAD,
# FETCH_HEAD, a full ref (refs/...) and a commit's full hash, in any case,
# are as they are; a branch's name is the branch in full, refs/remotes/NAME
# before refs/heads/NAME, what follows it (~1, ^0) kept. Git takes a name
# for a tag first (refs/tags/NAME, before either), and anyone who can push
# a tag can make one named origin/main, or a short hash: a name that a tag
# has too fails. Any other, a short hash or a remote's name, is as git
# resolves it, no tag having it.
target_ref() {
  tref=${1%%[~^]*}
  case $tref in
    HEAD | FETCH_HEAD | refs/*) printf '%s' "$1"; return 0 ;;
    *[!0-9A-Fa-f]*) ;;
    *)
      if [ "${#tref}" -eq 40 ] || [ "${#tref}" -eq 64 ]; then
        printf '%s' "$1"
        return 0
      fi
      ;;
  esac
  [ -n "$tref" ] || { printf '%s' "$1"; return 0; }
  if git -C "$repo" show-ref --verify -q "refs/tags/$tref"; then
    return 1
  fi
  for tref_full in "refs/remotes/$tref" "refs/heads/$tref"; do
    if git -C "$repo" show-ref --verify -q "$tref_full"; then
      printf '%s' "$tref_full${1#"$tref"}"
      return 0
    fi
  done
  printf '%s' "$1"
}

# ci_merged: whether HEAD is the merge the CI made of the pull request,
# its first parent the commit the pull request goes into, where the CI
# says its head (ci_head): the commit the CI says is that merge
# (ci_merge), its second parent the head, as a clone that has its parents
# shows. The parents alone don't say: a merge the pull request's author
# made of the head has it for a parent too, the other any commit.
ci_merged() {
  [ -n "${ci_merge:-}" ] && [ "$(git -C "$repo" rev-parse --verify -q "HEAD^{commit}" 2>/dev/null)" = "$ci_merge" ] &&
    [ "$(git -C "$repo" rev-parse --verify -q "HEAD^2^{commit}" 2>/dev/null)" = "$ci_head" ]
}

# commits: the pull request's commit, $head, and the commit its rules are
# compared against, $base: the last HEAD and TARGET share.
commits() {
  if ! gitdir=$(git -C "$repo" rev-parse --absolute-git-dir 2>"$tmp/git.log"); then
    trouble "REPO isn't a git clone" "$tmp/git.log"
    return 1
  fi
  # The commit checked out, known from here on: a run refused below has
  # its status on it where the CI says no head and it isn't a merge.
  if ! head=$(git -C "$repo" rev-parse --verify -q "HEAD^{commit}"); then
    trouble "the clone has no commit checked out"
    return 1
  fi
  # Where the CI says the pull request's head (ci_head), the run is that
  # commit's: the host shows the job's end on it, and the status goes on
  # it. HEAD is it, or the merge the CI says it made of it (ci_merge, in a
  # clone of any depth); any other is what the job checked out since, a
  # branch by its name after it moved, which the pull request's author
  # can make a merge of that head with anything. A gate or a status would
  # say of the head what was read of another commit: refused, the job
  # fails, and the status, if one is asked for, is a failure on the head
  # the CI says, saying why, so that no earlier run's success or pending
  # there stands for this one. So is the CI's merge whose second parent,
  # where the clone has it, isn't that head: a merge of an earlier head,
  # made before the event that says the later one.
  if [ -n "${ci_queue:-}" ] && [ "$head" != "${ci_head:-}" ]; then
    # A merge queue's run is of its head alone, gates or not: there is no
    # pull request's commit beside it to read instead.
    strayed=1
    refused="HEAD isn't the merge group's head as the CI says"
    trouble "HEAD $head isn't the merge group's head as the CI says, ${ci_head:-}: the gates and the status would say of that head what was read of another commit. Check out the merge group's head, the commit GitHub's event names (GITHUB_SHA)"
    return 1
  elif [ -n "${ci_head:-}" ] && [ "$head" != "$ci_head" ] && [ "$head" != "${ci_merge:-}" ]; then
    strayed=1
    if [ -n "$strict$held$required$missed_gate$room_gate$status_on" ]; then
      refused="HEAD isn't the pull request's head as the CI says, nor the CI's merge of it"
      trouble "HEAD $head is neither the pull request's head as the CI says, $ci_head, nor the CI's merge of it: the gates and the status would say of that head what was read of another commit. Check out the pull request's head commit, or the merge commit the CI made of it"
      return 1
    fi
  elif [ -n "${ci_head:-}" ] && [ "$head" = "${ci_merge:-}" ] && of=$(git -C "$repo" rev-parse --verify -q "HEAD^2^{commit}" 2>/dev/null) && [ "$of" != "$ci_head" ]; then
    strayed=1
    if [ -n "$strict$held$required$missed_gate$room_gate$status_on" ]; then
      refused="HEAD is the CI's merge of another head than the pull request's as the CI says"
      trouble "HEAD $head is the CI's merge of $of, not of the pull request's head as the CI says, $ci_head: the gates and the status would say of that head what was read of another commit. Run the job again, once the CI has merged the head, or check out the pull request's head commit"
      return 1
    fi
  fi
  # Under Buildkite's merge refspec (ci_refspec) HEAD is its merge of the
  # pull request's head, the second parent, which it names
  # (ci_second_parent), or that head itself: a gate or a status takes no
  # other, and none where no head is named.
  if [ -n "${ci_refspec:-}" ] && [ -n "$strict$held$required$missed_gate$room_gate$status_on" ] &&
    { [ -z "${ci_second_parent:-}" ] || { [ "$head" != "$ci_second_parent" ] &&
      [ "$(git -C "$repo" rev-parse --verify -q "HEAD^2^{commit}" 2>/dev/null)" != "$ci_second_parent" ]; }; }; then
    refused="HEAD isn't Buildkite's merge of the pull request's head"
    trouble "HEAD $head isn't Buildkite's merge of the pull request's head, BUILDKITE_PULL_REQUEST_HEAD_COMMIT (${ci_second_parent:-none it names as a full hash}): the gates and the status would say of that head what was read of another commit. Check out what Buildkite checked out, with its parents"
    return 1
  fi
  # Where the base is said of the CI's merge alone, its first parent
  # (ci_merge_only: GitLab's merge trains), HEAD must be that merge, its
  # second parent the head the CI says, gates or not: of any other
  # commit, nothing says the base.
  if [ -n "${ci_merge_only:-}" ] && ! ci_merged; then
    refused="HEAD isn't the CI's merge of the pull request's head as the CI says"
    trouble "HEAD $head isn't the merge the CI says it made, ${ci_merge:-}, of the pull request's head as the CI says, ${ci_head:-}, its second parent: the base, its first parent, is said of that merge alone. Check out the pipeline's own commit, or leave the job out of the pipelines that make such a merge"
    return 1
  fi
  # HEAD^1 is the first parent of a merge the CI made: of HEAD that isn't
  # one, the pull request's own commit, which it would be judged against,
  # INCIDENTS read from it, a gate passed and a status set by it; and so is
  # it of a pull request's head that is a merge of its own (an "Update
  # branch", a merge --no-ff), checked out as it is. A TARGET of HEAD's
  # first parent, however written (HEAD^1, HEAD~1, HEAD^, its hash), is
  # taken for the CI's merge's only when it is one: where the CI says the
  # pull request's head (ci_head), HEAD the commit it says it merged it in
  # (ci_merged), or, where the CI says none, HEAD a merge. A TARGET the job
  # gave where the CI says the base itself (ci_base) is the job's, as one
  # the script took from the CI is. Otherwise the branch the CI says it
  # goes into is taken instead; or, with none, a gate or a status is
  # refused: the job fails, its status a failure saying why. A HEAD whose
  # parent the clone hasn't (a depth of 1) has no HEAD^1: said below.
  if [ -z "${TARGET_BRANCH:-}" ] && { [ -z "$target_given" ] || [ -z "${ci_base:-}" ]; } && own_parent "$TARGET"; then
    merged=
    if [ -n "${ci_head:-}" ]; then
      ! ci_merged || merged=1
    elif [ -n "${ci_merges:-}" ]; then
      # A CI that says its merge (ci_merges: GitHub's Actions, in an event
      # of no pull request, push or workflow_run; Gitea's and Forgejo's
      # Actions, in any event) made none: HEAD a merge is one its author
      # made, its first parent any commit they chose.
      if [ "$(git -C "$repo" rev-list --parents -n 1 HEAD 2>/dev/null | wc -w)" -gt 2 ] && [ -n "$strict$held$required$missed_gate$room_gate$status_on" ] && [ -z "${ci_branch:-}" ]; then
        refused="TARGET is HEAD's first parent, and the CI made no merge of a pull request"
        trouble "TARGET $TARGET is HEAD's first parent, and HEAD a merge, but the CI made no merge of a pull request (GitHub's Actions makes one in a pull request's event alone, Gitea's and Forgejo's in none): that parent is whatever commit the merge's author chose, which the gates and the status would judge the pull request against. Give TARGET or TARGET_BRANCH, the branch it goes into"
        return 1
      fi
    elif [ "$(git -C "$repo" rev-list --parents -n 1 HEAD 2>/dev/null | wc -w)" -ne 2 ]; then
      merged=1 # a merge, or a commit whose parents the clone hasn't
    fi
    if [ -z "$merged" ] && [ -n "${ci_branch:-}" ]; then
      TARGET_BRANCH=$ci_branch
      say "HEAD isn't the CI's merge of the pull request: compared with the branch it goes into, $TARGET_BRANCH"
    elif [ -z "$merged" ] && [ -n "$strict$held$required$missed_gate$room_gate$status_on" ]; then
      refused="TARGET is the pull request's own commit, not the branch it goes into"
      trouble "TARGET $TARGET is HEAD's first parent, but HEAD isn't the CI's merge of the pull request: that parent is the pull request's own commit, which the gates and the status would judge it against. Give TARGET or TARGET_BRANCH, the branch it goes into, or check out the merge commit"
      return 1
    fi
  fi
  if [ -n "${TARGET_BRANCH:-}" ]; then
    # As the checkout fetched it, when it did (a full clone fetches every
    # branch): a fetch needs the credentials a checkout may have dropped.
    if git -C "$repo" rev-parse --verify -q "refs/remotes/origin/$TARGET_BRANCH^{commit}" >/dev/null; then
      TARGET=refs/remotes/origin/$TARGET_BRANCH
    elif git -C "$repo" fetch --quiet --no-tags origin "refs/heads/$TARGET_BRANCH" 2>"$tmp/git.log"; then
      TARGET=FETCH_HEAD
    else
      trouble "the branch $TARGET_BRANCH isn't in the clone, and couldn't be fetched from origin: check out every branch, or let the job fetch (the recipes' README says how, CI by CI)" "$tmp/git.log"
      return 1
    fi
  fi
  # A name git would read as a tag before the branch the job means: refused,
  # a gate passed and a status set by it being whoever pushed the tag's.
  if ! ref=$(target_ref "$TARGET"); then
    if [ -n "$strict$held$required$missed_gate$room_gate$status_on" ]; then
      refused="TARGET names a tag too, which git would take for it"
    fi
    trouble "TARGET $TARGET names a tag too (refs/tags/${TARGET%%[~^]*}), which git takes before a branch of that name: give the branch in full, such as refs/remotes/origin/main, or the commit's full hash"
    return 1
  fi
  TARGET=$ref
  if ! target=$(git -C "$repo" rev-parse --verify -q "$TARGET^{commit}"); then
    trouble "TARGET $TARGET isn't a commit the clone has: fetch it, or all of the history (fetch-depth: 0)"
    return 1
  fi
  if ! base=$(git -C "$repo" merge-base "$head" "$target" 2>"$tmp/git.log"); then
    trouble "HEAD and TARGET $TARGET share no commit in the clone: fetch all of the history (fetch-depth: 0)" "$tmp/git.log"
    return 1
  fi
  # A merge queue's head is made on its base: compared from another
  # commit, the change judged would be more, or other, than the queue's.
  if [ -n "${ci_queue:-}" ] && [ "$base" != "$target" ]; then
    refused="the merge group's base isn't an ancestor of its head in the clone"
    trouble "the merge group's base, $target, isn't an ancestor of its head, $head, in the clone, which the queue made it on: fetch all of the history (fetch-depth: 0)"
    return 1
  fi
  say "the rules of $head, beside those of $base"
  if [ -z "${RENDER:-}" ]; then
    # A path neither commit has is a mistake in PATHS (or LOKI_PATHS): its
    # rules, if it has any, would never be compared, and nothing would say
    # so.
    set -f
    for list in "PATHS $PATHS" "LOKI_PATHS ${LOKI_PATHS:-}"; do
      missing=
      for p in ${list#* }; do
        p=${p%/}
        if ! git -C "$repo" cat-file -e "$head:$p" 2>/dev/null && ! git -C "$repo" cat-file -e "$base:$p" 2>/dev/null; then
          missing="$missing $p"
        fi
      done
      if [ -n "$missing" ]; then
        stop "${list%% *}:$missing: in neither commit: say where the rules are"
      fi
    done
    set +f
  fi
}

# folds_case: whether the file system the commits are written to takes two
# names that differ only in case as one.
folds_case() {
  : >"$tmp/case-probe" && [ -e "$tmp/CASE-PROBE" ]
}

# files COMMIT DIR WHAT: COMMIT's files into DIR, as git keeps them: all of
# them with RENDER, those PATHS names without, an empty directory in place
# of each it hasn't. With the attributes of an empty work tree and an empty
# index, run from it, so the commit's own .gitattributes don't leave a file
# out (export-ignore), rewrite one (export-subst) or run a filter on it.
# WHAT names the commit, to say what went wrong.
files() {
  c=$1 d=$2 what=$3
  mkdir -p "$d"
  set -f
  set --
  if [ -z "${RENDER:-}" ]; then
    for p in $PATHS ${LOKI_PATHS:-}; do
      p=${p%/}
      if git -C "$repo" cat-file -e "$c:$p" 2>/dev/null; then
        set -- "$@" "$p"
      else
        mkdir -p "$d/$p"
      fi
    done
    set +f
    [ $# -gt 0 ] || return 0
  fi
  set +f
  big=$(git -C "$repo" ls-tree -r -l "$c" -- "$@" | awk -v files="$tree_files" -v bytes="$tree_bytes" '
    { n++; if ($4 != "-") s += $4 }
    END { if (n > files || s > bytes) printf "%d files of %d bytes, more than MAX_TREE_FILES (%d) or MAX_TREE_BYTES (%d)", n, s, files, bytes }')
  if [ -n "$big" ]; then
    trouble "$what is too big to read: $big"
    return 1
  fi
  if [ -z "${RENDER:-}" ] && folds_case; then
    # Two files whose paths differ only in case, or a file and a directory
    # so, are one on a file system that folds case (a macOS or Windows
    # runner's): written one over the other, one's rules would never be
    # backtested, and the gates would pass. Refused where this machine's
    # file system folds case, the pair in the job's log alone: their names
    # are the pull request's. Elsewhere both are written, and read, as
    # Prometheus reads them.
    pair=$(git -C "$repo" ls-tree -r --name-only "$c" -- "$@" | awk '
      {
        f = $0; k = tolower(f)
        if ((k in file) && file[k] != f) { print file[k] " and " f; exit }
        if (k in dir) { print dir[k] " and " f; exit }
        file[k] = f
        n = split(f, part, "/"); p = ""
        for (i = 1; i < n; i++) {
          p = (i == 1 ? part[i] : p "/" part[i]); q = tolower(p)
          if (q in file) { print file[q] " and " p; exit }
          if (!(q in dir)) dir[q] = p
        }
      }')
    if [ -n "$pair" ]; then
      say "two paths that differ only in case, in $what: $pair"
      trouble "$what holds two paths that differ only in case, which a file system that folds case (macOS's, Windows') writes as one: not read (the job's log says which)"
      return 1
    fi
  fi
  if ! (cd "$tmp/empty" && GIT_INDEX_FILE=$tmp/index git --git-dir="$gitdir" --work-tree=. archive --worktree-attributes \
    --format=tar -o "$tmp/c.tar" "$c" -- "$@") 2>"$tmp/git.log" || ! tar -x -f "$tmp/c.tar" -C "$d" 2>>"$tmp/git.log"; then
    trouble "$what couldn't be read" "$tmp/git.log"
    return 1
  fi
  if [ -z "${RENDER:-}" ]; then
    # And whatever else this file system takes as one name (a letter
    # past ASCII in another case, or written in other code points):
    # fewer files written than the commit holds. Counted without reading
    # a name, a line each, as a name may hold a line's end: find prints a
    # dot a file; ls-tree quotes a name with one, on a line of its own.
    listed=$(git -C "$repo" ls-tree -r "$c" -- "$@" | awk '$2 == "blob" { n++ } END { print n + 0 }')
    written=$(find "$d" \( -type f -o -type l \) -exec sh -c 'for f do echo .; done' sh {} + | awk 'END { print NR }')
    if [ "$written" -lt "$listed" ]; then
      say "$what: $listed files, $written of them once written here"
      trouble "$what holds files whose names this machine's file system takes as one, as one that folds case does (macOS's, Windows'): not read (the job's log says how many)"
      return 1
    fi
  fi
  l=$(find "$d" -type l | head -n 1)
  if [ -n "$l" ]; then
    # Its path is the pull request's: in the job's log, not the comment.
    say "a symbolic link in $what: ${l#"$d/"}"
    trouble "$what holds a symbolic link, which could lead to any file the job can read: not read (the job's log says where)"
    return 1
  fi
}

# incidents: INCIDENTS, as the commit the pull request goes into has it,
# TARGET itself, into $tmp/incidents.yaml: a file, not a link, of 8 MiB at
# most. Not as the commit the rules are compared against has it, where the
# pull request branched from TARGET's branch, which its author picks: a
# pull request branched from before an incident was recorded would be
# judged without it.
incidents() {
  [ -n "${INCIDENTS:-}" ] || return 0
  mode=$(git -C "$repo" ls-tree "$target" -- "$INCIDENTS" | awk '{ print $1 }')
  case $mode in
    100644 | 100755) ;;
    '') trouble "INCIDENTS $INCIDENTS isn't in the commit the pull request goes into"; return 1 ;;
    *) trouble "INCIDENTS $INCIDENTS isn't a file in the commit the pull request goes into"; return 1 ;;
  esac
  if [ "$(git -C "$repo" cat-file -s "$target:$INCIDENTS")" -gt 8388608 ]; then
    trouble "INCIDENTS $INCIDENTS is more than 8 MiB"
    return 1
  fi
  git -C "$repo" cat-file blob "$target:$INCIDENTS" >"$tmp/incidents.yaml" ||
    { trouble "INCIDENTS $INCIDENTS couldn't be read from the commit the pull request goes into"; return 1; }
  guard_add "$tmp/incidents.yaml"
}

# guard_same: what was guarded is as it was before the rules were rendered.
guard_same() {
  [ "$(guard_sum)" = "$guard_before" ] || {
    refused="a file of incidents or impact signals changed while the rules were rendered"
    trouble "a file of incidents or impact signals changed while the rules were rendered (RENDER): nothing is judged by it"
    return 1
  }
}

# incidents_down: the action's first step couldn't read the incidents from
# the incident tool (INCIDENTS_FAILED, set by the action, with no text of the
# recipe's): the run is refused, so that the job fails, and with STATUS the
# status says so, as it does for any run refused, never an earlier run's.
incidents_down() {
  [ -z "${INCIDENTS_FAILED:-}" ] || {
    refused="the incidents couldn't be read from the incident tool"
    trouble "the incidents couldn't be read from the incident tool (incidents-from): nothing is judged by what it didn't give; the job's log says why"
    return 1
  }
}

# impact_file: IMPACT_FILE, as the commit the pull request goes into has it,
# for the same reason INCIDENTS is, into $tmp/impact.yaml: a file, not a
# link, of 8 MiB at most.
impact_file() {
  [ -n "${IMPACT_FILE:-}" ] || return 0
  mode=$(git -C "$repo" ls-tree "$target" -- "$IMPACT_FILE" | awk '{ print $1 }')
  case $mode in
    100644 | 100755) ;;
    '') trouble "IMPACT_FILE $IMPACT_FILE isn't in the commit the pull request goes into"; return 1 ;;
    *) trouble "IMPACT_FILE $IMPACT_FILE isn't a file in the commit the pull request goes into"; return 1 ;;
  esac
  if [ "$(git -C "$repo" cat-file -s "$target:$IMPACT_FILE")" -gt 8388608 ]; then
    trouble "IMPACT_FILE $IMPACT_FILE is more than 8 MiB"
    return 1
  fi
  git -C "$repo" cat-file blob "$target:$IMPACT_FILE" >"$tmp/impact.yaml" ||
    { trouble "IMPACT_FILE $IMPACT_FILE couldn't be read from the commit the pull request goes into"; return 1; }
  guard_add "$tmp/impact.yaml"
}

# alertmanager_config: ALERTMANAGER_CONFIG, as each commit has it, into
# $tmp/am.head.yml (the pull request's) and $tmp/am.base.yml (the commit it
# goes into's), files of 8 MiB at most, for --alertmanager-config and
# --alertmanager-config-before. The pull request's is required; the base's
# may be missing (a file the pull request adds), and the before side is then
# worked out with the pull request's.
alertmanager_config() {
  [ -n "${ALERTMANAGER_CONFIG:-}" ] || return 0
  for side in head base; do
    if [ "$side" = head ]; then commit=$head what="the pull request's commit"; else commit=$base what="the commit it goes into"; fi
    mode=$(git -C "$repo" ls-tree "$commit" -- "$ALERTMANAGER_CONFIG" | awk '{ print $1 }')
    case $mode in
      100644 | 100755) ;;
      '') [ "$side" = base ] && continue; trouble "ALERTMANAGER_CONFIG $ALERTMANAGER_CONFIG isn't in $what"; return 1 ;;
      *) trouble "ALERTMANAGER_CONFIG $ALERTMANAGER_CONFIG isn't a file in $what"; return 1 ;;
    esac
    if [ "$(git -C "$repo" cat-file -s "$commit:$ALERTMANAGER_CONFIG")" -gt 8388608 ]; then
      trouble "ALERTMANAGER_CONFIG $ALERTMANAGER_CONFIG is more than 8 MiB in $what"
      return 1
    fi
    git -C "$repo" cat-file blob "$commit:$ALERTMANAGER_CONFIG" >"$tmp/am.$side.yml" ||
      { trouble "ALERTMANAGER_CONFIG $ALERTMANAGER_CONFIG couldn't be read from $what"; return 1; }
  done
  # The same file twice is one: the before side is worked out with it anyway.
  if [ -f "$tmp/am.base.yml" ] && cmp -s "$tmp/am.head.yml" "$tmp/am.base.yml"; then
    rm -f "$tmp/am.base.yml"
  fi
}

# expectations: EXPECT, as each commit has it, into
# $tmp/expect.head.yaml (the pull request's, for the rules it proposes) and
# $tmp/expect.base.yaml (the commit the rules are compared against's, for
# the rules in place): files, not links, of 1 MiB at most. Both sides as
# the pull request's branch has them, so that what it says changed is
# what it changed: a pull request is held to the expectations of its own
# commit, the target's where the job checks out a merge (merged results,
# or a branch rebased). The pull request may add the file, and the rules
# in place are held to its; or take it away, as if it held none: what it
# held is shown, taken away. In neither commit, it is said.
expectations() {
  [ -n "${EXPECT:-}" ] || return 0
  for side in head base; do
    if [ "$side" = head ]; then commit=$head what="the pull request's commit"; else commit=$base what="the commit it goes into"; fi
    mode=$(git -C "$repo" ls-tree "$commit" -- "$EXPECT" | awk '{ print $1 }')
    case $mode in
      100644 | 100755) ;;
      '') continue ;;
      *) trouble "EXPECT $EXPECT isn't a file in $what"; return 1 ;;
    esac
    if [ "$(git -C "$repo" cat-file -s "$commit:$EXPECT")" -gt 1048576 ]; then
      trouble "EXPECT $EXPECT is more than 1 MiB in $what"
      return 1
    fi
    git -C "$repo" cat-file blob "$commit:$EXPECT" >"$tmp/expect.$side.yaml" ||
      { trouble "EXPECT $EXPECT couldn't be read from $what"; return 1; }
  done
  if [ ! -f "$tmp/expect.head.yaml" ] && [ ! -f "$tmp/expect.base.yaml" ]; then
    trouble "EXPECT $EXPECT is in neither the pull request's commit nor the commit it goes into"
    return 1
  fi
  [ -f "$tmp/expect.head.yaml" ] || printf 'expectations: []\n' >"$tmp/expect.head.yaml"
  # With PROMTOOL, each beside the directory it is in, as its commit has it:
  # its scenarios' test files are read there.
  [ -n "$promtool" ] || return 0
  expect_tree head "$head" "the pull request's commit" && expect_tree base "$base" "the commit it goes into"
}

# expect_tree SIDE COMMIT WHAT: the directory EXPECT is in, as COMMIT has
# it, into $tmp/expect/SIDE, read as files reads a commit (MAX_TREE_FILES,
# MAX_TREE_BYTES, its own .gitattributes passed over, a symbolic link
# refused); EXPECT there as expectations() wrote it. None when the side has
# no EXPECT, but the pull request's, held to none.
expect_tree() {
  s=$1 c=$2 what=$3
  [ -f "$tmp/expect.$s.yaml" ] || return 0
  d=$tmp/expect/$s
  mkdir -p "$d"
  dir=$(dirname -- "$EXPECT")
  set --
  [ "$dir" = . ] || set -- "$dir"
  if git -C "$repo" cat-file -e "$c:$EXPECT" 2>/dev/null; then
    big=$(git -C "$repo" ls-tree -r -l "$c" -- "$@" | awk -v files="$tree_files" -v bytes="$tree_bytes" '
      { n++; if ($4 != "-") s += $4 }
      END { if (n > files || s > bytes) printf "%d files of %d bytes, more than MAX_TREE_FILES (%d) or MAX_TREE_BYTES (%d)", n, s, files, bytes }')
    if [ -n "$big" ]; then
      trouble "the directory of EXPECT in $what is too big to read: $big"
      return 1
    fi
    if ! (cd "$tmp/empty" && GIT_INDEX_FILE=$tmp/index git --git-dir="$gitdir" --work-tree=. archive --worktree-attributes \
      --format=tar -o "$tmp/e.tar" "$c" -- "$@") 2>"$tmp/git.log" || ! tar -x -f "$tmp/e.tar" -C "$d" 2>>"$tmp/git.log"; then
      trouble "the directory of EXPECT couldn't be read from $what" "$tmp/git.log"
      return 1
    fi
    l=$(find "$d" -type l | head -n 1)
    if [ -n "$l" ]; then
      # Its path is the pull request's: in the job's log, not the comment.
      say "a symbolic link beside EXPECT in $what: ${l#"$d/"}"
      trouble "$what holds a symbolic link beside EXPECT, which could lead to any file the job can read: not read (the job's log says where)"
      return 1
    fi
  fi
  mkdir -p "$d/$dir"
  cp "$tmp/expect.$s.yaml" "$d/$EXPECT"
}

# in_tree SIDE COMMAND: RENDER or RENDER_PREPARE, in a commit's files, with
# the render environment, a HOME of that commit's own (what Helm caches
# there is fetched once a commit) and REPO, the clone: none of the job's
# tokens or cloud and registry credentials, nor GitHub Actions' files a step
# writes its summary, outputs, environment, PATH and state to (a report of
# the pull request's own made to look like Lapilli's, a summary filled to its
# 1 MiB, a fence left open before the report). It runs what the pull request
# holds, with the job's rights: a command can still find the job's files, and
# read a parent process's environment, so this is defence in depth and no
# boundary. It runs with the PATH the job had (LAPILLI_RENDER_PATH, as
# github.sh found it before making its own safe), as the repository's own
# commands are meant to.
in_tree() {
  mkdir -p "$tmp/$1-home"
  (cd "$tmp/$1" || exit 1
    with_environment "$2" HOME="$tmp/$1-home" PATH="${LAPILLI_RENDER_PATH:-$PATH}" REPO="$clone" GIT_TERMINAL_PROMPT=0)
}

# render SIDE WHAT: RENDER_PREPARE, then RENDER, in $tmp/SIDE, what RENDER
# writes into $tmp/rules/SIDE, a directory, in which a rendering without
# rules is no rules, not an error.
render() {
  mkdir -p "$tmp/rules/$1"
  if [ -n "${RENDER_PREPARE:-}" ]; then
    if ! in_tree "$1" "$RENDER_PREPARE" >"$tmp/render.log" 2>&1; then
      logged "$tmp/render.log"
      trouble "RENDER_PREPARE failed in $2" "$tmp/render.log"
      return 1
    fi
    logged "$tmp/render.log"
    l=$(find "$tmp/$1" -type l | head -n 1)
    if [ -n "$l" ]; then
      say "a symbolic link RENDER_PREPARE left in $2: ${l#"$tmp/$1/"}"
      trouble "RENDER_PREPARE left a symbolic link in $2: not read (the job's log says where)"
      return 1
    fi
  fi
  if ! in_tree "$1" "$RENDER" >"$tmp/rules/$1/rules.yaml" 2>"$tmp/render.log"; then
    logged "$tmp/render.log"
    trouble "RENDER failed in $2" "$tmp/render.log"
    return 1
  fi
  logged "$tmp/render.log"
  rule_groups_only "$tmp/rules/$1/rules.yaml" "$2"
}

# rule_groups_only FILE WHERE: FILE, when it is the JSON `terraform show
# -json` writes of a plan or a state, as the same document holding only what
# Lapilli reads of it: its format_version and, under planned_values and
# values, a root_module of the managed grafana_rule_group resources (each as
# its address, mode, type, name, index and values) and the child modules
# with theirs, each with its address. A plan holds every resource's values,
# the sensitive ones among them, which nothing is told of beyond the job:
# not the ledger, not the log. Any other file is left as it is.
rule_groups_only() {
  jq -e 'type == "object" and has("format_version")
    and (((.planned_values.root_module? // .values.root_module?) | type) == "object")' "$1" >/dev/null 2>&1 || return 0
  if ! jq -c '
    def rule_groups: [(.resources // [])[] | select(.mode == "managed" and .type == "grafana_rule_group")
      | {address, mode, type, name} + (if has("index") then {index} else {} end) + {values}];
    def keep: {resources: rule_groups}
      + (if has("address") then {address} else {} end)
      + (if (.child_modules | type) == "array" then {child_modules: [.child_modules[] | keep]} else {} end);
    {format_version}
      + (if (.planned_values.root_module | type) == "object" then {planned_values: {root_module: (.planned_values.root_module | keep)}} else {} end)
      + (if (.values.root_module | type) == "object" then {values: {root_module: (.values.root_module | keep)}} else {} end)
  ' "$1" >"$1.kept" 2>/dev/null; then
    rm -f "$1.kept"
    # jq's error is not shown: it can quote the values it was reading.
    trouble "the Terraform JSON RENDER wrote in $2 couldn't be cut to its rule groups"
    return 1
  fi
  mv "$1.kept" "$1"
}

# hidden ARG...: of lapilli's arguments, what says where the history and
# the rules are read from, a line each, the longest first: the URLs, the
# user names in them, their hosts, the tenants, a Google Cloud project.
# Taken out of what goes in the comment.
hidden() {
  while [ $# -gt 0 ]; do
    v=
    case $1 in
      --prometheus | --loki | --grafana | --ruler | --google-project | --gcp-project | --alarms | --ruler-tenant | --loki-tenant | --prometheus-tenant)
        if [ $# -ge 2 ]; then
          v=$2
          shift
        fi
        ;;
      --prometheus=* | --loki=* | --grafana=* | --ruler=* | --google-project=* | --gcp-project=* | --alarms=* | --ruler-tenant=* | --loki-tenant=* | --prometheus-tenant=*) v=${1#*=} ;;
    esac
    shift
    [ -n "$v" ] || continue
    printf '%s\n' "$v"
    case $v in
      *://*)
        h=${v#*://}
        h=${h%%/*}
        case $h in
          *@*)
            u=${h%%@*}
            printf '%s\n' "${u%%:*}"
            h=${h##*@}
            ;;
        esac
        printf '%s\n%s\n' "$h" "${h%:*}"
        ;;
    esac
  done | awk 'length($0) >= 2 { print length($0), $0 }' | sort -rn | cut -d ' ' -f 2-
}

# fenced WHAT LOG CHARS: WHAT, then LOG's last lines, CHARS characters of
# them at most, as a fenced block: what hidden wrote taken out (each a
# whole word), and URLs' user names and IP addresses, with no backtick,
# which could end the block, and no control or format character, line or
# paragraph separator, which could hide or reorder what is shown. Taken out
# first and cut after, so nothing is cut in two before it is found. Inside
# a fence, no host reads Markdown, HTML, a mention or a link.
fenced() {
  printf '```text\n'
  {
    [ ! -s "$2" ] || tail -n 40 "$2" | tail -c 1048576
  } | jq -Rrs --arg what "$1" --argjson most "$3" --rawfile hide "$tmp/hidden" '
    def esc: gsub("(?<c>[\\\\^$.|?*+()\\[\\]{}/-])"; "\\\(.c)");
    def clean:
      reduce ($hide | split("\n")[] | select(length > 0)) as $h (.;
        gsub("(?<![A-Za-z0-9._-])" + ($h | esc) + "(?![A-Za-z0-9_-]|\\.[A-Za-z0-9_-])"; "[hidden]"))
      | gsub("(?<s>[A-Za-z][A-Za-z0-9+.-]*://)[^/@\\s\"]*@"; "\(.s)")
      | gsub("\\[[0-9A-Fa-f:.]*:[0-9A-Fa-f:.]*\\](:[0-9]+)?"; "[address]")
      | gsub("\\b([0-9]{1,3}\\.){3}[0-9]{1,3}(:[0-9]+)?\\b"; "[address]")
      | gsub("\t"; " ") | gsub("[\\p{Cc}\\p{Cf}\\p{Zl}\\p{Zp}]"; "") | gsub("`"; "'"'"'");
    ($what + "." | clean),
    if $most > 0 and length > 0 then split("\n") | map(clean) | join("\n") | .[-$most:] else empty end'
  printf '\n```\n'
}

# summary FIELD: the report's summary's FIELD, as its first line says.
summary() {
  head -n 1 "$tmp/report.md" | sed -n 's/^\[\/\/\]: # (lapilli-compare \({.*}\))$/\1/p' | jq -r ".$1 // empty" 2>/dev/null
}

# recording_not_replayed: how many rules that read a recording rule the
# change alters were replayed against what it recorded before the change,
# not with its change written in; 0 when the report doesn't say, and with
# FAIL_ON_RECORDING=false, which leaves it out of the gates.
recording_not_replayed() {
  [ -n "$recording_gate" ] || { echo 0; return; }
  n=$(summary recording_not_replayed)
  case $n in '' | *[!0-9]*) echo 0 ;; *) echo "$n" ;; esac
}

# recording_unsaid: whether the report says recording rules differ but not
# how many of the rules that read them were replayed against what was
# recorded (recording_changed is there from lapilli 0.32.0,
# recording_not_replayed from 0.75.3): a gate on it can't be held.
recording_unsaid() {
  [ -n "$recording_gate" ] || return 1
  case $(summary recording_changed) in '' | 0 | *[!0-9]*) return 1 ;; esac
  [ -z "$(summary recording_not_replayed)" ]
}

# recording_unsaid_trouble: trouble, saying which lapilli the report needs.
recording_unsaid_trouble() {
  if [ -n "$serve" ]; then
    trouble "lapilli serve's report doesn't say how many rules that read a recording rule the change alters couldn't be replayed with its change ($1): it needs lapilli 0.75.3 or later"
  else
    trouble "the report doesn't say how many rules that read a recording rule the change alters couldn't be replayed with its change ($1): give LAPILLI_VERSION 0.75.3 or later" "$tmp/lapilli.said"
  fi
}

# backtest ARG...: lapilli verdict on the rules of both commits, with the
# arguments given, or lapilli serve, with what it is sent of them; the
# report in $tmp/report.md, lapilli's exit status in $verdict (0 for a
# report serve gave); then what the report says of the expectations, and
# of the rules that couldn't be replayed.
verdict=
backtest() {
  if [ -n "$serve" ]; then
    : >"$tmp/lapilli.said"
    through_serve || :
  else
    run_lapilli "$@"
  fi
  judge
}

# run_lapilli ARG...: lapilli verdict, run here, as backtest says.
run_lapilli() {
  # MATCH's labels, the last first, so that each lands in its order.
  rest=$match
  while [ -n "$rest" ]; do
    set -- --match "${rest##*,}" "$@"
    case $rest in *,*) rest=${rest%,*} ;; *) rest= ;; esac
  done
  if [ -n "${IMPACT_FOR:-}" ]; then
    set -- --impact-for "$IMPACT_FOR" "$@"
  fi
  # One argument, as it is.
  if [ -n "${IMPACT:-}" ]; then
    set -- --impact "$IMPACT" "$@"
  fi
  if [ -n "${INCIDENTS:-}" ]; then
    set -- --incidents "$tmp/incidents.yaml" "$@"
  fi
  if [ -n "${IMPACT_FILE:-}" ]; then
    set -- --impact-file "$tmp/impact.yaml" "$@"
  fi
  if [ -f "$tmp/am.head.yml" ]; then
    set -- --alertmanager-config "$tmp/am.head.yml" "$@"
    if [ -f "$tmp/am.base.yml" ]; then
      set -- --alertmanager-config-before "$tmp/am.base.yml" "$@"
    fi
  fi
  if [ -n "$missed_gate" ]; then
    set -- --fail-missed "$@"
  fi
  if [ -n "$by_week" ]; then
    set -- --by-week "$@"
  fi
  if [ -n "$intervals" ]; then
    set -- --intervals "$@"
  fi
  if [ -n "$room" ]; then
    set -- --room "$@"
  fi
  if [ -n "$sweep_grid" ]; then
    set -- --sweep-grid "$@"
  fi
  if [ -n "$sweep" ]; then
    set -- --sweep-changed "$@"
  fi
  if [ -n "$room_gate" ]; then
    set -- --fail-little-room "$@"
  fi
  if [ -n "$incident" ]; then
    set -- --incident "$incident" "$@"
  fi
  if [ -n "$promtool" ] && [ -f "$tmp/expect.head.yaml" ]; then
    # Read beside their test files, as each commit has them.
    set -- --expect "$tmp/expect/head/$EXPECT" --promtool "$promtool" "$@"
    if [ -f "$tmp/expect.base.yaml" ]; then
      set -- --expect-before "$tmp/expect/base/$EXPECT" "$@"
    fi
  elif [ -f "$tmp/expect.head.yaml" ]; then
    set -- --expect "$tmp/expect.head.yaml" "$@"
    if [ -f "$tmp/expect.base.yaml" ]; then
      set -- --expect-before "$tmp/expect.base.yaml" "$@"
    fi
  fi
  if [ -n "${RENDER:-}" ]; then
    set -- --rules "$tmp/rules/head" --compare "$tmp/rules/base" "$@"
  else
    set -f
    for p in $PATHS; do
      p=${p%/}
      set -- --rules "$tmp/head/$p" --compare "$tmp/base/$p" "$@"
    done
    set +f
  fi
  verdict=0
  rm -f "$tmp/verdict.status"
  # One incident's hours are cheap to replay whole, and a rule left alone may
  # catch it: lapilli refuses --changed-only with --incident.
  only=--changed-only
  [ -z "$incident" ] || only=
  { "$bin" verdict "$@" ${only:+"$only"} --markdown 2>&1 >"$tmp/report.md" || echo "$?" >"$tmp/verdict.status"; } | live "$tmp/lapilli.log"
  [ ! -s "$tmp/verdict.status" ] || verdict=$(cat "$tmp/verdict.status")
  # Held to the incidents (FAIL_MISSED), lapilli exits 1 once its report
  # says the change leaves one caught by no rule, and says so: that is the
  # gate's, which judge reads from the report, not a run that failed.
  # Unless a rule's replay didn't finish too, which it says, or a report
  # was sent elsewhere (--slack-webhook-file), whose failure it says only
  # in its own words: then exit 1 can't be told the gate's alone.
  # So does a change that leaves catches with little room now
  # (FAIL_ROOM): its own line, read the same way.
  gated=
  if [ -n "$missed_gate" ] && grep -qE -e '^lapilli verdict: the change leaves [0-9]+ incidents a rule caught before it caught by no rule \(--fail-missed\)$' -e '^lapilli verdict: the change leaves incident .*, which a rule caught before it, caught by no rule \(--fail-missed\)$' "$tmp/lapilli.log"; then
    gated=1
  fi
  if [ -n "$room_gate" ] && grep -qE '^lapilli verdict: the change leaves [0-9]+ catches with little room now that they didn.t have before \(--fail-little-room\)$' "$tmp/lapilli.log"; then
    gated=1
  fi
  if [ "$verdict" = 1 ] && [ -n "$gated" ] && [ -z "$sends" ] && [ -s "$tmp/report.md" ] &&
    ! grep -q "didn't finish within --timeout" "$tmp/lapilli.log"; then
    verdict=0
  fi
  # What of it the comment may show: not why a rule couldn't be replayed,
  # which --markdown keeps to the job's log ("query failed: " begins every
  # reason a query gives, the history unread or the query refused), nor
  # what a server or the network said, which says where the history is and
  # who reads it (an account, a gateway), nor how the run went, its
  # progress lines.
  grep -E -v "couldn't be replayed: |query failed: |HTTP [0-9]{3}: |dial (tcp|udp)|x509: |tls: |^lapilli verdict: after [0-9]" "$tmp/lapilli.log" >"$tmp/lapilli.said" || :
  case $verdict in
    0) ;;
    1) trouble "the backtest failed, or didn't finish (lapilli exited 1)" "$tmp/lapilli.said" ;;
    2)
      if grep -q -e 'unknown flag --expect' "$tmp/lapilli.log"; then
        trouble "the lapilli run has no --expect: give LAPILLI_VERSION (or LAPILLI) a release with it" "$tmp/lapilli.said"
      elif grep -q -e 'unknown flag --fail-missed' "$tmp/lapilli.log"; then
        trouble "the lapilli run has no --fail-missed: give LAPILLI_VERSION (or LAPILLI) a release with it" "$tmp/lapilli.said"
      elif grep -q -e 'unknown flag --promtool' "$tmp/lapilli.log"; then
        trouble "the lapilli run has no --promtool: give LAPILLI_VERSION (or LAPILLI) a release with it" "$tmp/lapilli.said"
      elif grep -q -e 'unknown flag --by-week' "$tmp/lapilli.log"; then
        trouble "the lapilli run has no --by-week: give LAPILLI_VERSION (or LAPILLI) a release with it, or leave BY_WEEK out" "$tmp/lapilli.said"
      elif grep -q -e 'unknown flag --room' "$tmp/lapilli.log"; then
        trouble "the lapilli run has no --room for a comparison: give LAPILLI_VERSION (or LAPILLI) a release with it, or leave ROOM out" "$tmp/lapilli.said"
      elif grep -q -e 'unknown flag --fail-little-room' "$tmp/lapilli.log"; then
        trouble "the lapilli run has no --fail-little-room: give LAPILLI_VERSION (or LAPILLI) a release with it, or leave FAIL_ROOM out" "$tmp/lapilli.said"
      elif grep -q -e 'unknown flag --incident' "$tmp/lapilli.log" && [ -n "$incident" ]; then
        trouble "the lapilli run can't give --incident with --compare --markdown: give LAPILLI_VERSION (or LAPILLI) a release with it, or leave INCIDENT out" "$tmp/lapilli.said"
      elif grep -q -e 'unknown flag --sweep-grid' "$tmp/lapilli.log"; then
        trouble "the lapilli run has no --sweep-grid: give LAPILLI_VERSION (or LAPILLI) a release with it, or give SWEEP true" "$tmp/lapilli.said"
      elif grep -q -e 'unknown flag --sweep-changed' "$tmp/lapilli.log"; then
        trouble "the lapilli run has no --sweep-changed: give LAPILLI_VERSION (or LAPILLI) a release with it, or leave SWEEP out" "$tmp/lapilli.said"
      elif grep -q -e 'unknown flag --intervals' "$tmp/lapilli.log"; then
        trouble "the lapilli run has no --intervals: give LAPILLI_VERSION (or LAPILLI) a release with it, or leave INTERVALS out" "$tmp/lapilli.said"
      elif grep -q -e '--markdown needs a value' -e 'unknown flag --markdown' "$tmp/lapilli.log" && [ -n "${LAPILLI:-}" ]; then
        trouble "the lapilli LAPILLI names has no --markdown: give a later release" "$tmp/lapilli.said"
      elif grep -q -e '--markdown needs a value' -e 'unknown flag --markdown' "$tmp/lapilli.log"; then
        trouble "Lapilli $LAPILLI_VERSION has no --markdown: give LAPILLI_VERSION a later release" "$tmp/lapilli.said"
      else
        trouble "lapilli refused its arguments (it exited 2)" "$tmp/lapilli.said"
      fi
      ;;
    *) trouble "lapilli didn't run (exit status $verdict)" "$tmp/lapilli.said" ;;
  esac
}

# judge: what the report's summary line says decides, whoever wrote it,
# lapilli here or lapilli serve.
judge() {
  # Asked to fail when it does, a backtest of rules that couldn't be
  # replayed is one that failed, whatever why: the history out of reach,
  # or a query it refuses as written, which is the pull request's to mend.
  # The summary's unreplayed counts them, as the comment's "Could not
  # replay" lists them.
  # Held to the expectations, a change that breaks one fails the job, once
  # the comment says which: the report's own table, not a problem of the
  # run's.
  # judged: the report says what became of the expectations, or that
  # nothing changed. Held to them, a run that doesn't fails the job.
  if [ "$verdict" = 0 ] && [ -n "${EXPECT:-}" ]; then
    case $(summary nothing_changed)/$(summary expected) in
      true/* | */true) judged=1 ;;
    esac
  fi
  # Nothing changed is held too when the report held it to expectations:
  # a scenario whose test file the change edited, run before and after.
  if [ -n "$judged" ] && { [ "$(summary nothing_changed)" != true ] || [ "$(summary expected)" = true ]; } && { [ -n "$held" ] || [ -n "$required" ]; }; then
    broken=$(summary expectations_broken)
    unexpected=$(summary unexpected)
    unreplayed=$(summary unreplayed)
    # Scenarios run here, a report that says how many couldn't be.
    unrun=0
    [ -z "$promtool" ] || unrun=$(summary scenarios_unrun)
    case $broken$unexpected$unreplayed$unrun in
      '' | *[!0-9]*)
        judged=
        if [ -n "$serve" ]; then
          trouble "lapilli serve's report doesn't say what became of the expectations"
        else
          trouble "the report doesn't say what became of the expectations: give LAPILLI_VERSION a release with --expect" "$tmp/lapilli.said"
        fi
        ;;
      *)
        if [ -n "$held" ] && [ "$broken" -gt 0 ]; then
          unmet="the change breaks $broken expectations the rules in place meet (FAIL_ON_EXPECTATIONS=true)"
        elif [ -n "$required" ] && [ "$unexpected" -gt 0 ]; then
          unmet="the change adds $unexpected rules no expectation holds (FAIL_NO_EXPECTATION=true)"
        elif [ "$unreplayed" -gt 0 ]; then
          # A rule that couldn't be replayed can't be held: not known isn't met.
          unmet="$unreplayed of the rules that differ couldn't be replayed, so their expectations can't be judged"
        elif [ "$unrun" -gt 0 ]; then
          # Nor a scenario that couldn't be run.
          unmet="$unrun scenarios of the rules that differ couldn't be run, so they can't be judged"
        fi
        ;;
    esac
  fi
  # Held to the incidents (FAIL_MISSED), a change that leaves one a rule
  # caught before caught by no rule fails the job, once the comment says
  # which; so does a rule that differs not replayed, as what it catches
  # can't be judged, and a report that doesn't say.
  if [ -n "$missed_gate" ] && [ "$verdict" = 0 ]; then
    n=$(summary incidents_missed)
    unreplayed=$(summary unreplayed)
    unknown=$(summary missed_not_known)
    case $(summary missed_checked)/$n/$unreplayed/$unknown in
      true/[0-9]*/[0-9]*/[0-9]*)
        case $n$unreplayed$unknown in *[!0-9]*) ;; *) missed_judged=1 ;; esac
        ;;
    esac
    if [ -n "$missed_judged" ] && recording_unsaid; then
      # What the rules that read it catch after the change can't be judged:
      # a gate that can't judge doesn't pass.
      missed_judged=
      recording_unsaid_trouble "FAIL_MISSED=true"
    elif [ -z "$missed_judged" ] && [ -n "$serve" ]; then
      trouble "lapilli serve's report doesn't say which incidents the change leaves caught by no rule: it needs lapilli 0.70.0 or later"
    elif [ -z "$missed_judged" ]; then
      trouble "the report doesn't say which incidents the change leaves caught by no rule: give LAPILLI_VERSION a release with --fail-missed" "$tmp/lapilli.said"
    elif [ "$n" -gt 0 ]; then
      lost="the change leaves $n incidents a rule caught before it caught by no rule (FAIL_MISSED=true)"
    elif [ "$unreplayed" -gt 0 ]; then
      lost="$unreplayed of the rules that differ couldn't be replayed, so what they catch can't be judged (FAIL_MISSED=true)"
    elif [ "$(recording_not_replayed)" -gt 0 ]; then
      # A recording rule the change alters that a rule reading it couldn't
      # be replayed with: it was replayed against what was recorded before
      # the change, so what it catches after isn't known.
      lost="$(recording_not_replayed) of the rules that read a recording rule the change alters couldn't be replayed with its change, so what they catch can't be judged (FAIL_MISSED=true)"
    elif [ "$unknown" -gt 0 ] && [ -n "$serve" ]; then
      # Through serve, a rule left alone that its record can't settle and
      # that couldn't be replayed may catch it too: the comment says which.
      lost="$unknown incidents a rule caught before the change can't be told caught or missed by lapilli serve (FAIL_MISSED=true)"
    elif [ "$unknown" -gt 0 ]; then
      lost="$unknown incidents a rule caught before the change can't be told caught or missed, as a rule after it couldn't be replayed (FAIL_MISSED=true)"
    fi
  fi
  # Held to the rooms (FAIL_ROOM), a change that leaves a catch with little
  # room now that it didn't have before fails the job, once the comment says
  # which. What isn't known (a room before the change that wasn't worked out,
  # rooms cut) fails nothing, and the comment says it.
  if [ -n "$room_gate" ] && [ "$verdict" = 0 ]; then
    case $(summary rooms.looked)/$(summary rooms.new) in
      [0-9]*/ | [0-9]*/[0-9]*)
        room_judged=1
        n=$(summary rooms.new)
        if [ "${n:-0}" -gt 0 ]; then
          lost="${lost:+$lost; }the change leaves $n catches with little room now that they didn't have before (FAIL_ROOM=true)"
        fi
        ;;
    esac
    if [ -z "$room_judged" ] && [ -n "$serve" ]; then
      trouble "lapilli serve's report doesn't say which catches the change leaves with little room: it needs a later lapilli"
    elif [ -z "$room_judged" ]; then
      trouble "the report doesn't say which catches the change leaves with little room: give LAPILLI_VERSION a release with --fail-little-room" "$tmp/lapilli.said"
    fi
  fi
  if [ "$verdict" = 0 ] && [ -n "$strict" ]; then
    n=$(summary unreplayed)
    case $n in
      '' | *[!0-9]*) trouble "the report has no summary line" "$tmp/lapilli.said" ;;
      0)
        if recording_unsaid; then
          recording_unsaid_trouble "FAIL_ON_ERROR=true"
        elif [ "$(recording_not_replayed)" -gt 0 ]; then
          trouble "$(recording_not_replayed) of the rules that read a recording rule the change alters couldn't be replayed with its change (FAIL_ON_ERROR=true)"
        fi
        ;;
      # Which, the report lists; why, the job's log says.
      *) trouble "$n of the rules that differ couldn't be replayed (FAIL_ON_ERROR=true)" ;;
    esac
  fi
}

# text FILE: whether FILE is UTF-8 text, which jq reads back as it is: a
# rule file is sent to lapilli serve as a JSON string.
text() { jq -Rsj . "$1" | cmp -s - "$1"; }

# side SIDE WHAT: a commit's rules as lapilli serve takes them, a JSON
# object a line, {"path", "content"}, in $tmp/SIDE.jsonl: each file
# --rules would read, named by its path under what PATHS names, as --rules
# reads a directory (a file it holds is the directory's, one below it a
# directory's below), a file PATHS names by its own name, and what RENDER
# wrote as rules.yaml. Hidden ones too, a name in their path beginning with
# a dot, as Prometheus's rule_files glob loads alerts/.page.yaml and
# alerts/..page.yaml and --rules reads one holding rules: serve passes over
# those holding none. A hidden one that isn't UTF-8 text, such as a
# .DS_Store, is no rule file, and isn't sent; but one in UTF-16 or UTF-32,
# its BOM first, Prometheus reads as rules, and is said as any file that
# isn't UTF-8 text is. A directory named .git is never sent; names
# beginning with .. are, as a commit's files hold no Kubernetes volume's
# own (the recipe refuses a commit holding a link). LOKI_PATHS's alike, each with
# "loki": true, a Loki ruler's. WHAT names the commit.
side() {
  s=$1 what=$2
  : >"$tmp/$s.jsonl"
  rm -f "$tmp/$s.unsent"
  set -f
  if [ -n "${RENDER:-}" ]; then
    set -- "$tmp/rules/$s"
  else
    set --
    for p in $PATHS; do
      set -- "$@" "$tmp/$s/${p%/}"
    done
  fi
  # LOKI_PATHS's after a mark, which no path under $tmp is.
  set -- "$@" -loki
  for p in ${LOKI_PATHS:-}; do
    set -- "$@" "$tmp/$s/${p%/}"
  done
  set +f
  loki=false
  for root; do
    if [ "$root" = -loki ]; then
      loki=true
      continue
    fi
    [ -e "$root" ] || continue
    # shellcheck disable=SC2016
    if ! find "$root" ! -path "$root" -type d -name .git -prune -o -type f -exec sh -c '
      root=$1 out=$2 loki=$3
      shift 3
      for f; do
        if [ -d "$root" ]; then rel=${f#"$root"/}; else rel=${f##*/}; fi
        if ! jq -Rsj . "$f" | cmp -s - "$f"; then
          # Hidden, and not text: no rule file, unless its BOM says UTF-16
          # or UTF-32, which Prometheus reads.
          case /$rel in
            */.*)
              case $(od -An -tx1 -N4 "$f" | tr -d " \n") in
                fffe* | feff* | 0000feff) ;;
                *) continue ;;
              esac
              ;;
          esac
          printf "%s" "$rel" >"$out.unsent"
          exit 1
        fi
        jq -nc --arg path "$rel" --rawfile content "$f" --argjson loki "$loki" \
          "{path: \$path, content: \$content} | if \$loki then .loki = true else . end" >>"$out.jsonl" || exit 1
      done' sh "$root" "$tmp/$s" "$loki" {} + 2>"$tmp/find.log"; then
      if [ -e "$tmp/$s.unsent" ]; then
        # Its path is the pull request's: in the job's log, not the comment.
        say "not UTF-8 text, in $what: $(cat "$tmp/$s.unsent")"
        trouble "a rule file in $what isn't UTF-8 text, which lapilli serve takes alone: not sent (the job's log says which)"
      else
        trouble "the rules of $what couldn't be read" "$tmp/find.log"
      fi
      return 1
    fi
  done
  dup=$(jq -rs 'group_by(.path) | map(select(length > 1) | .[0].path) | first // empty' "$tmp/$s.jsonl" 2>/dev/null) || dup=
  if [ -n "$dup" ]; then
    say "two of PATHS hold $dup, in $what"
    trouble "two of PATHS hold a file of the same name in $what, which lapilli serve reads as one directory's: name them apart (the job's log says which)"
    return 1
  fi
}

# request: the body of POST /v1/backtests, in $tmp/serve.json, built by jq
# alone: both sides' files, the expectations as expectations() wrote them,
# --rules-select, the period's days, the zone, whether the change is held
# to the incidents (FAIL_MISSED: fail_missed), whether the comment has the
# weeks, the ranges, the room and the sweeps (BY_WEEK: by_week, INTERVALS:
# intervals, ROOM: room, SWEEP: sweep), the pull request's number
# and its commit. 4 MiB at most, as serve takes it: past it, said before
# anything is sent.
request() {
  side base "the commit it goes into" && side head "the pull request's commit" || return 1
  # The pull request's expectations, for the rules it proposes, and the
  # commit it goes into's, for those in place, when it has them.
  expect_head=/dev/null expect_base=/dev/null
  if [ -f "$tmp/expect.head.yaml" ]; then
    expect_head=$tmp/expect.head.yaml
    text "$expect_head" || { trouble "EXPECT $EXPECT isn't UTF-8 text in the pull request's commit, which lapilli serve takes alone"; return 1; }
  fi
  if [ -f "$tmp/expect.base.yaml" ]; then
    expect_base=$tmp/expect.base.yaml
    text "$expect_base" || { trouble "EXPECT $EXPECT isn't UTF-8 text in the commit it goes into, which lapilli serve takes alone"; return 1; }
  fi
  if ! jq -n --slurpfile before "$tmp/base.jsonl" --slurpfile after "$tmp/head.jsonl" \
    --rawfile expect "$expect_head" --rawfile expect_before "$expect_base" \
    --arg expect_given "${expect_head#/dev/null}" --arg before_given "${expect_base#/dev/null}" --arg select "$serve_select" \
    --arg tz "$serve_tz" --arg days "$serve_days" --argjson pr "$PR" --arg commit "$head" --arg missed "$missed_gate" \
    --arg by_week "$by_week" --arg intervals "$intervals" --arg room "$room" --arg sweep "$sweep" --arg sweep_grid "$sweep_grid" --arg fail_room "$room_gate" --arg incident "$incident" '
      {before: $before, after: $after}
      + (if $expect_given != "" then {expect: $expect} else {} end)
      + (if $before_given != "" then {expect_before: $expect_before} else {} end)
      + (if $select != "" then {rules_select: $select} else {} end)
      + (if $days != "" then {days: ($days | tonumber)} else {} end)
      + (if $tz != "" then {tz: $tz} else {} end)
      + (if $missed != "" then {fail_missed: true} else {} end)
      + (if $by_week != "" then {by_week: true} else {} end)
      + (if $intervals != "" then {intervals: true} else {} end)
      + (if $room != "" then {room: true} else {} end)
      + (if $sweep != "" then {sweep: true} else {} end)
      + (if $sweep_grid != "" then {sweep_grid: true} else {} end)
      + (if $fail_room != "" then {fail_room: true} else {} end)
      + (if $incident != "" then {incident: $incident} else {} end)
      + {pull_request: $pr, commit: $commit}' >"$tmp/serve.json" 2>"$tmp/jq.log"; then
    trouble "the request to lapilli serve couldn't be written" "$tmp/jq.log"
    return 1
  fi
  size=$(wc -c <"$tmp/serve.json")
  if [ "$size" -gt 4194304 ]; then
    trouble "the rules and expectations are $(((size + 1048575) / 1048576)) MiB as lapilli serve's request, past the 4 MiB it takes: backtest fewer files"
    return 1
  fi
  say "sending lapilli serve $(jq -s length "$tmp/head.jsonl") files of the pull request's commit, and $(jq -s length "$tmp/base.jsonl") of the commit it goes into"
}

# serve_ask METHOD PATH BEARER [FILE]: asks lapilli serve's port, the
# bearer token (the CI's, or a backtest's key) given to curl on stdin; the
# answer in $tmp/serve.out, 2 MiB at most, its headers in
# $tmp/serve.headers, what curl said in $tmp/serve.curl. Writes the HTTP
# status, or "failed". curl reads no .curlrc (-q), follows no redirect, and
# speaks only the URL's own scheme.
serve_ask() {
  rm -f "$tmp/failed"
  : >"$tmp/serve.headers"
  if { serve_curl "$@" 2>"$tmp/serve.curl" || : >"$tmp/failed"; } | capped 2097152 "$tmp/serve.out" && [ ! -e "$tmp/failed" ]; then
    code=$(sed -n 's/^HTTP\/[0-9.]* \([0-9][0-9][0-9]\).*/\1/p' "$tmp/serve.headers" | tail -n 1)
    echo "${code:-failed}"
  else
    echo failed
  fi
}

# Plain http goes through no proxy (--noproxy '*', whatever http_proxy
# says): the token would cross it in the clear, and leave the cluster.
serve_curl() {
  sc_method=$1 sc_path=$2 sc_bearer=$3
  if [ $# -ge 4 ]; then
    set -- --max-time 60 -H 'Content-Type: application/json' --data-binary "@$4"
  else
    set -- --max-time 30
  fi
  case $serve in http://*) set -- "$@" --noproxy '*' ;; esac
  printf 'Authorization: Bearer %s\n' "$sc_bearer" | curl -q -sS --connect-timeout 10 --max-filesize 2097152 --proto "$serve_proto" \
    -X "$sc_method" -H @- -H 'Accept: application/json' "$@" -D "$tmp/serve.headers" -o - "$serve$sc_path"
}

# serve_field FIELD: the answer's FIELD, a string, or nothing.
serve_field() { jq -r --arg f "$1" '.[$f] // empty | strings' "$tmp/serve.out" 2>/dev/null | head -n 1; }
# serve_number FIELD: the answer's FIELD, a whole number, or nothing.
serve_number() {
  jq -r --arg f "$1" '.[$f] // empty | numbers | floor | tostring' "$tmp/serve.out" 2>/dev/null | head -n 1 | sed -n '/^[0-9][0-9]*$/p'
}
# serve_said: what serve's answer says went wrong, its error, into
# $tmp/serve.said, and in the job's log, made inert: of an answer that
# isn't serve's JSON, a proxy's page say, the job's log alone has it.
serve_said() {
  jq -r 'if type == "object" and (.error | type) == "string" then .error else empty end' "$tmp/serve.out" >"$tmp/serve.said" 2>/dev/null ||
    : >"$tmp/serve.said"
  if [ -s "$tmp/serve.said" ]; then
    logged "$tmp/serve.said"
  elif [ -s "$tmp/serve.out" ]; then
    say "lapilli serve answered: $(shown "$tmp/serve.out")"
  fi
}
# retry_after DEFAULT: the seconds serve's Retry-After says, or DEFAULT
# without one; 300 at most, and at least SERVE_RETRY_MIN (5), or
# SERVE_POLL if longer, and a second whatever they say: a Retry-After of 0
# isn't a loop of requests.
retry_after() {
  tr -d '\r' <"$tmp/serve.headers" | sed -n 's/^[Rr][Ee][Tt][Rr][Yy]-[Aa][Ff][Tt][Ee][Rr]: *\([0-9][0-9]*\) *$/\1/p' | tail -n 1 |
    awk -v def="$1" -v least="$retry_min" '{ v = $1 + 0 } END { n = (NR ? v : def); if (n > 300) n = 300; if (n < least) n = least; print n }'
}
# pause SECONDS: sleeps, no further than the deadline.
pause() {
  left=$((deadline - $(date +%s)))
  [ "$left" -gt 0 ] || return 0
  sleep "$((${1:-0} < left ? ${1:-0} : left))"
}

# actions_token: an ID token for LAPILLI_SERVE_AUDIENCE, asked of GitHub's
# or Forgejo's Actions as core.getIDToken asks it, in serve_token: the
# request's token given to curl on stdin, the audience URL-encoded, the
# answer's value read with jq.
actions_token() {
  aud=$(jq -rn --arg a "$LAPILLI_SERVE_AUDIENCE" '$a | @uri')
  case $ACTIONS_ID_TOKEN_REQUEST_URL in
    *\?*) u="$ACTIONS_ID_TOKEN_REQUEST_URL&audience=$aud" ;;
    *) u="$ACTIONS_ID_TOKEN_REQUEST_URL?audience=$aud" ;;
  esac
  case $u in https://*) proto='=https' ;; *) proto='=http' ;; esac
  rm -f "$tmp/failed"
  : >"$tmp/oidc.headers"
  if ! { printf 'Authorization: Bearer %s\nAccept: application/json\n' "$ACTIONS_ID_TOKEN_REQUEST_TOKEN" |
    curl -q -sS --max-time 30 --max-filesize 65536 --proto "$proto" -H @- -D "$tmp/oidc.headers" -o - "$u" 2>"$tmp/curl.log" ||
    : >"$tmp/failed"; } | capped 65536 "$tmp/oidc.json" || [ -e "$tmp/failed" ]; then
    logged "$tmp/curl.log"
    trouble "the CI gave the job no ID token for LAPILLI_SERVE_AUDIENCE (the job's log says why)"
    return 1
  fi
  code=$(sed -n 's/^HTTP\/[0-9.]* \([0-9][0-9][0-9]\).*/\1/p' "$tmp/oidc.headers" | tail -n 1)
  serve_token=$(jq -r '.value // empty | strings' "$tmp/oidc.json" 2>/dev/null) || serve_token=
  # Masked in GitHub Actions' log, before anything could log it, as
  # core.getIDToken masks the token it gets: on stdout, % as %25, as the
  # runner reads a command's value. Only a token that could be sent: one
  # line of visible characters.
  if [ "${ci_masks:-}" = github ] && [ "${GITHUB_ACTIONS:-}" = true ] && token_ok "$serve_token"; then
    printf '::add-mask::%s\n' "$(printf '%s' "$serve_token" | sed 's/%/%25/g')"
  fi
  case $code in
    2??) ;;
    *)
      say "the CI didn't give an ID token (${code:-failed}): $(shown "$tmp/oidc.json")"
      serve_token=
      ;;
  esac
  if ! token_ok "$serve_token"; then
    serve_token=
    trouble "the CI gave the job no ID token for LAPILLI_SERVE_AUDIENCE (the job's log says why)"
    return 1
  fi
}

# through_serve: the rules of both commits, and the expectations, sent to
# lapilli serve's backtest port, which replays them with its own access to
# the history, judged by its record, in a queue of its own; then read back
# every SERVE_POLL seconds, saying where it is in the job's log, until it
# ends or SERVE_WAIT does. Its report in $tmp/report.md, where lapilli
# verdict would have written it, and $verdict 0; what went wrong is
# trouble, in serve's words where it has them.
through_serve() {
  request || return 1
  asked_again=0
  deadline=$(($(date +%s) + serve_wait))
  # The token is asked for, or read, for each request: an ID token is
  # taken within its hour, and a plain one may be rotated.
  while :; do
    case $token_from in
      actions) actions_token || return 1 ;;
      LAPILLI_SERVE_TOKEN_FILE)
        serve_token=$(tr -d '\r\n' <"$LAPILLI_SERVE_TOKEN_FILE" 2>/dev/null) || serve_token=
        if ! token_ok "$serve_token"; then
          trouble "LAPILLI_SERVE_TOKEN_FILE holds no token lapilli serve could take: visible characters, no space, 8 KiB at most"
          return 1
        fi
        ;;
    esac
    code=$(serve_ask POST /v1/backtests "$serve_token" "$tmp/serve.json")
    case $code in
      202) break ;;
      200)
        trouble "lapilli serve had this request already, from this token, and gave the key to read it by to the first: a job asks once"
        return 1
        ;;
      400)
        serve_said
        # A serve before 0.70.0 reads the request strictly, and has no
        # fail_missed.
        if [ -n "$missed_gate" ] && grep -q 'unknown field "fail_missed"' "$tmp/serve.said"; then
          trouble "lapilli serve doesn't hold a change to the incidents (FAIL_MISSED): it needs lapilli 0.70.0 or later" "$tmp/serve.said"
          return 1
        fi
        # One before the incident or the failing on room can't hold them: a
        # request asked again without either would answer another question
        # or fail nothing.
        if [ -n "$incident" ] && grep -q 'unknown field "incident"' "$tmp/serve.said"; then
          trouble "lapilli serve doesn't answer for one incident (INCIDENT): it needs a later lapilli" "$tmp/serve.said"
          return 1
        fi
        if [ -n "$room_gate" ] && grep -Eq 'unknown field "(room|fail_room)"' "$tmp/serve.said"; then
          trouble "lapilli serve doesn't hold a change to the rooms (FAIL_ROOM): it needs a later lapilli" "$tmp/serve.said"
          return 1
        fi
        # Likewise one before the weeks, the ranges, the room or the sweeps: the comment is
        # as it was without what it doesn't know, and the request asked again
        # without that field alone, each said, five times at most.
        unknown_field=$(grep -Eo 'unknown field "(by_week|intervals|room|sweep|sweep_grid)"' "$tmp/serve.said" | head -n 1 | sed -e 's/^unknown field "//' -e 's/"$//')
        if [ -n "$unknown_field" ] && [ "$asked_again" -lt 5 ] && [ "$(jq --arg f "$unknown_field" 'has($f)' "$tmp/serve.json")" = true ]; then
          asked_again=$((asked_again + 1))
          case $unknown_field in
            by_week) setting=BY_WEEK what="cut a backtest by week" ;;
            intervals) setting=INTERVALS what="give a precision its range" ;;
            room) setting=ROOM what="say which catches have little room" ;;
            sweep) setting=SWEEP what="sweep the numbers around a change" ;;
            sweep_grid) setting=SWEEP=grid what="sweep every number with every \"for\"" ;;
          esac
          say "lapilli serve doesn't $what ($setting): it needs a later lapilli; asking again without it"
          if ! jq -c --arg f "$unknown_field" 'del(.[$f])' "$tmp/serve.json" >"$tmp/serve.again" || ! mv "$tmp/serve.again" "$tmp/serve.json"; then
            trouble "the request to lapilli serve couldn't be written again"
            return 1
          fi
          continue
        fi
        trouble "lapilli serve refused the backtest" "$tmp/serve.said"
        return 1
        ;;
      401)
        trouble "lapilli serve didn't take the job's token: the entry of its --backtest-trust for this repository says what it takes (its log says why)"
        return 1
        ;;
      409)
        serve_said
        trouble "the job's token started another backtest in lapilli serve: a job asks once, with a token of its own" "$tmp/serve.said"
        return 1
        ;;
      413)
        serve_said
        trouble "the request is past what lapilli serve takes" "$tmp/serve.said"
        return 1
        ;;
      429 | 503)
        serve_said
        wait_s=$(retry_after 60)
        if [ $(($(date +%s) + wait_s)) -lt "$deadline" ]; then
          say "lapilli serve can't take the backtest yet ($code): asking again in ${wait_s}s"
          pause "$wait_s"
          continue
        fi
        if [ "$code" = 429 ]; then
          trouble "lapilli serve had no room for the backtest within SERVE_WAIT ($serve_wait_given)" "$tmp/serve.said"
        else
          trouble "lapilli serve couldn't take the backtest within SERVE_WAIT ($serve_wait_given)" "$tmp/serve.said"
        fi
        return 1
        ;;
      failed)
        logged "$tmp/serve.curl"
        trouble "lapilli serve couldn't be reached (the job's log says why)"
        return 1
        ;;
      *)
        serve_said
        trouble "lapilli serve answered HTTP $code" "$tmp/serve.said"
        return 1
        ;;
    esac
  done
  serve_token=
  bt_id=$(serve_field id)
  bt_key=$(serve_field key)
  case $bt_id in '' | *[!0-9a-f]*) bt_id= ;; esac
  case $bt_key in '' | *[!A-Za-z0-9_-]*) bt_key= ;; esac
  if [ "${#bt_id}" -ne 32 ] || [ -z "$bt_key" ] || [ "${#bt_key}" -gt 256 ]; then
    trouble "lapilli serve took the backtest, but gave no id and key to read it by"
    return 1
  fi
  bt_live=1
  of=$(serve_number requests) p=$(serve_number position)
  say "lapilli serve took the backtest ($bt_id): ${of:-?} requests to the history, ${p:-?} before it in the queue"
  said_at=$(date +%s) said_state='' failures=0
  while :; do
    pause "$serve_poll"
    code=$(serve_ask GET "/v1/backtests/$bt_id" "$bt_key")
    case $code in
      200 | 202)
        failures=0
        state=$(serve_field state)
        case $code/$state in
          202/waiting)
            p=$(serve_number position)
            what="waiting in lapilli serve's queue, ${p:-?} before it"
            ;;
          202/running)
            asked=$(serve_number asked) of=$(serve_number requests)
            what="running in lapilli serve: ${asked:-?} of its ${of:-?} requests to the history asked"
            ;;
          200/done)
            bt_live=
            serve_report
            return
            ;;
          200/failed)
            bt_live=
            serve_said
            trouble "lapilli serve couldn't backtest the rules" "$tmp/serve.said"
            return 1
            ;;
          200/superseded)
            bt_live=
            if [ -n "${ci_queue:-}" ]; then
              # serve read the group's pull request from the token's ref.
              trouble "the merge queue built this pull request's group again: the newer group's backtest took this one's place in lapilli serve's queue"
            else
              trouble "a newer commit's backtest took this one's place in lapilli serve's queue"
            fi
            return 1
            ;;
          200/cancelled)
            bt_live=
            trouble "the backtest was cancelled in lapilli serve"
            return 1
            ;;
          *)
            say "lapilli serve said the backtest is $(printf '%s' "$state" | head -c 64) ($code)"
            serve_cancel
            trouble "lapilli serve said the backtest is in a state the recipe doesn't know: cancelled"
            return 1
            ;;
        esac
        # Where it is, when that changes, and every 30 seconds.
        now=$(date +%s)
        if [ "$state" != "$said_state" ] || [ $((now - said_at)) -ge 30 ]; then
          say "$what"
          said_at=$now said_state=$state
        fi
        ;;
      404)
        bt_live=
        trouble "lapilli serve has no such backtest: kept a day after it ends, or another serve's"
        return 1
        ;;
      429 | 503)
        pause "$(retry_after "$serve_poll")"
        ;;
      *)
        # A request lost on the way, or a replica restarting: asked again,
        # five times in a row at most.
        failures=$((failures + 1))
        if [ "$code" = failed ]; then logged "$tmp/serve.curl"; else serve_said; fi
        if [ "$failures" -ge 5 ]; then
          serve_cancel
          trouble "lapilli serve couldn't be read while it backtested (the job's log says why)"
          return 1
        fi
        ;;
    esac
    if [ "$(date +%s)" -ge "$deadline" ]; then
      serve_cancel
      trouble "the backtest didn't come back within SERVE_WAIT ($serve_wait_given): cancelled in lapilli serve"
      return 1
    fi
  done
}

# serve_report: the report of a backtest done, as lapilli verdict would
# have written it, its summary line first.
serve_report() {
  if ! jq -e '.markdown | type == "string"' "$tmp/serve.out" >/dev/null 2>&1; then
    trouble "lapilli serve's answer holds no report"
    return 1
  fi
  if ! report_of_serve >"$tmp/report.json" 2>/dev/null || ! jq -e '.markdown | strings' "$tmp/report.json" >/dev/null 2>&1; then
    trouble "lapilli serve's report doesn't begin with the summary line lapilli writes: not shown"
    return 1
  fi
  jq -j '.markdown' "$tmp/report.json" >"$tmp/report.md"
  if jq -e '.long' "$tmp/report.json" >/dev/null 2>&1; then
    say "lapilli serve's report is longer than lapilli writes one (64000 bytes): read to its first 65536 characters, the rest left out"
  fi
  n=$(jq '.leaving' "$tmp/report.json" 2>/dev/null) || n=
  case $n in '' | *[!0-9]*) n=0 ;; esac
  if [ "$n" -gt 0 ]; then
    say "lapilli serve's report has $n lines of Markdown lapilli doesn't write (HTML, a link, a mention, a reference, a command): each left out of the comment, the first of them here"
    jq -r '.left[]' "$tmp/report.json" >"$tmp/left.log" 2>/dev/null || :
    logged "$tmp/left.log"
  fi
  note=$(serve_field note)
  [ -z "$note" ] || say "lapilli serve: $note"
  say "lapilli serve backtested the rules"
  verdict=0
}

# report_of_serve: the Markdown in serve's answer ($tmp/serve.out), as
# {markdown, leaving, left, long}: its first line, the summary line, as
# serve wrote it, or nothing when it isn't one (no report, then); and each
# line after it as serve wrote it when it is one lapilli writes, any other
# left out, a line saying so in place of each run of them, leaving counting
# them and left holding the first five, 300 characters of each. Past
# 65,536 characters, more than lapilli writes (64,000 bytes), it is read
# no further (long), what is past it left out too. Lapilli writes what
# came from the rules as code spans, each closed on its own line, and
# outside them only its own text: letters, digits, spaces and the
# punctuation of its tables, times and counts (the quotes of a "for", the
# arrow of a row marked as the change); a # only to start a heading;
# <details><summary>...</summary> (N changed rules ..., Week by week, Still
# caught, with little room now (N), Around a changed rule (N rows): lapilli's
# own words and counts) and </details>, each opened
# and then closed, each with a blank line after it, as an HTML block runs
# to one. Not what a host reads as a
# mention (@), a reference (#1, !1, ~x, $1, &1, %x, GH-1), HTML or an
# entity (<, &), a link or an image ([, //, www., mailto:), an escape (\),
# a fence, or a quick action (a / first on a line, as GitLab runs one from
# a note with the job's token); nor, even in a code span, a character that
# doesn't show or moves the text around it. In a table, which every host
# splits into cells at each | before it reads a code span, a code span's |
# is \|, and no | has two backslashes or more before it, which hosts read
# differently (a line that starts with |, a delimiter row and the line
# above it, and each line after one until a blank line). A line is let
# through, or left out, whole: what each host makes of a line changed in
# part isn't known here. jq alone reads it.
report_of_serve() {
  # shellcheck disable=SC2016
  jq -c '
    # A line as {plain, code}, the text outside its code spans and in
    # them, each joined by spaces; or null when a run of backticks is left
    # open on it. A run of n opens a span, the next run of n closes it, as
    # CommonMark reads them. Split at each backtick, an empty part is one
    # more of a run.
    def spans:
      split("`") as $p
      | [foreach ($p[1:][], null) as $q ({run: 0, open: 0};
          if $q == null then
            (if .run == 0 then . elif .open == .run then .open = 0 else .open = -1 end)
            | .k = (if .open == 0 then "closed" else "open" end)
          else
            .run += 1
            | if $q == "" then .k = "" else
                (if .open == 0 then .open = .run elif .run == .open then .open = 0 else . end)
                | .k = (if .open == 0 then "plain" else "code" end) | .run = 0
              end
          end;
          [.k, $q])] as $t
      | if $t[-1][0] != "closed" then null
        else {plain: ([$p[0]] + [$t[] | select(.[0] == "plain") | .[1]] | join(" ")), code: ([$t[] | select(.[0] == "code") | .[1]] | join(" "))} end;
    def plain:
      test("^[A-Za-z0-9 |:;,.\u0027\"+%?()*/_\u2190\u2192\u2013\u2717\u25cb\u25cf-]*$")
      and (test("//|www\\.|mailto:|gh-[0-9]|\\*iteration:|%[a-z0-9_\"]"; "i") | not);
    # Nothing that does not show, or moves the text around it: control
    # and format characters, line and paragraph separators, spaces but the
    # space (every other of Zs), Hangul fillers, as lapilli shows them.
    def shows:
      test("[\\p{Cc}\\p{Cf}\\p{Zl}\\p{Zp}\u00a0\u1680\u2000-\u200a\u202f\u205f\u3000\u115f\u1160\u3164\uffa0\u2800]") | not;
    # In a table, a | with no backslash before it ends a cell, one with
    # one is in it; one with two or more is read either way by one host
    # or another (comrak 1.0 takes \\| for the end of the cell), and
    # lapilli writes none: a backslash right before a | is \u{5c}.
    def ours($table):
      shows and (test("^ */") | not)
      and (($table | not) or (test("\\\\\\\\[|]") | not))
      and ((if test("^#{1,6} ") then sub("^#{1,6} "; "") else . end | spans) as $s
        | $s != null and ($s.plain | plain) and (($table | not) or ($s.code | test("(?<!\\\\)[|]") | not)));
    def kind($table):
      if test("^<details><summary>([0-9]+ [a-z ]+|Week by week|Still caught, with little room now \\([0-9]+\\)|Around a changed rule \\([0-9]+ rows?\\))</summary>$") then "open"
      elif . == "</details>" then "close"
      elif ours($table) then "ours"
      else "left" end;
    (.markdown | strings) as $md
    | ($md | length > 65536) as $long
    | (if $long then $md[:65536] | split("\n") | .[:-1] else $md | split("\n") end) as $all
    | ($all[0] // "") as $first
    | if ($first | test("^\\[//\\]: # \\(lapilli-compare \\{[A-Za-z0-9_\":,.+{}\\[\\]-]*\\}\\)$"))
        and ($first | ltrimstr("[//]: # (lapilli-compare ") | rtrimstr(")") | (try fromjson catch null) | type == "object")
      then
        $all[1:] as $rest
        | ($rest | length) as $n
        | [$rest[] | test("^ *[|]")] as $piped
        | [$rest[] | test("^ *[|]? *:?-+:? *([|] *:?-+:? *)*[|]? *$")] as $delim
        | [$rest[] | test("^ *$")] as $blank
        | (reduce range(0; $n) as $i ([];
            . + [$piped[$i] or $delim[$i] or ($delim[$i + 1] // false) or ($i > 0 and .[$i - 1] and ($blank[$i] | not))])) as $table
        | [range(0; $n) as $i | $rest[$i] | kind($table[$i])] as $tags
        # A <details> line, or </details>, starts an HTML block, which only
        # a blank line ends: a line after one before a blank line is in
        # it, its code spans read as nothing, its HTML as HTML. Lapilli
        # writes a blank line after each; a tag with none after it is left
        # out, and the lines after it up to a blank line.
        | (reduce range(0; $n) as $i ({html: false, out: []};
            if ($tags[$i] == "open" or $tags[$i] == "close") and $i + 1 < $n and ($blank[$i + 1] | not) then .html = true | .out += [true]
            elif .html and ($blank[$i] | not) then .out += [true]
            else .html = false | .out += [false] end) | .out) as $glued
        | [range(0; $n) as $i | if $glued[$i] then "left" else $tags[$i] end] as $kind
        | (reduce range(0; $n) as $i ({open: null, odd: [range(0; $n) | false]};
            if $kind[$i] == "open" then (if .open == null then .open = $i else .odd[$i] = true end)
            elif $kind[$i] == "close" then (if .open == null then .odd[$i] = true else .open = null end)
            else . end)
          | if .open == null then .odd else (.odd[.open] = true | .odd) end) as $odd
        | [range(0; $n) as $i | $kind[$i] == "left" or $odd[$i]] as $out
        | "(what lapilli serve wrote here isn\u0027t Markdown lapilli writes: left out, the job\u0027s log has it)" as $left
        | {markdown: ([$first] + [range(0; $n) as $i | if ($out[$i] | not) then $rest[$i] elif $i > 0 and $out[$i - 1] then empty else $left end]
              + (if $long and ($n == 0 or ($out[$n - 1] | not)) then [$left] else [] end)
            | join("\n") | if endswith("\n") then . else . + "\n" end), long: $long,
           left: [limit(5; range(0; $n) as $i | select($out[$i]) | $rest[$i][:300])], leaving: ([$out[] | select(.)] | length)}
      else {unusable: true} end' "$tmp/serve.out"
}

# serve_cancel: the backtest serve took, waiting or running, cancelled
# (DELETE): a job that stops waiting leaves serve nothing to do.
serve_cancel() {
  [ -n "$bt_live" ] || return 0
  bt_live=
  c=$(serve_ask DELETE "/v1/backtests/$bt_id" "$bt_key") || c=failed
  case $c in
    2??) say "cancelled the backtest in lapilli serve" ;;
    *) say "the backtest couldn't be cancelled in lapilli serve ($c)" ;;
  esac
}

# nothing_changed: whether the report says nothing that decides when a rule
# fires changed, on its first line, from a run that went well, and held
# nothing to expectations (as it holds a scenario whose test file the
# change edited).
nothing_changed() {
  [ "$verdict" = 0 ] && [ -z "$problem" ] && [ -s "$tmp/report.md" ] && [ "$(summary nothing_changed)" = true ] && [ "$(summary expected)" != true ]
}

# compose: the comment, in $tmp/comment.md: the marker; the report, if
# lapilli wrote one; what went wrong, if anything did, in a fenced block.
# Under comment_max, by default 65,000 bytes, within the 65,536 characters
# GitHub takes: a shorter log, or none, beside a long report; and a report
# too long even so (lapilli's is 64,000 bytes at most, serve's isn't taken
# on trust) cut to its first lines, within twelve thirteenths of it (60,000
# bytes) with the rest, saying so.
compose() {
  case ${comment_max:-} in '' | *[!0-9]*) comment_max=65000 ;; esac
  for logged_bytes in 4000 1000 0; do
    comment "$tmp/report.md" "$logged_bytes"
    [ "$(wc -c <"$tmp/comment.md")" -gt "$comment_max" ] || return 0
  done
  comment /dev/null 0
  # A thirteenth under the most: 60000 of 65000.
  cut_to=$((comment_max - comment_max / 13))
  room=$((cut_to - 200 - $(wc -c <"$tmp/comment.md")))
  # Whole lines, a <details> left open closed: each line is one lapilli
  # writes, or one in place of what serve wrote that it doesn't.
  LC_ALL=C awk -v room="$room" '
    { n += length($0) + 1; if (n > room) exit; print }
    /^<details>/ { open = 1 }
    $0 == "</details>" { open = 0 }
    END { if (open) printf "\n</details>\n" }' "$tmp/report.md" >"$tmp/report.cut"
  printf '\n**Cut short** by the recipe, to keep the comment under %s bytes: the rest of the report isn'"'"'t shown.\n' "$cut_to" >>"$tmp/report.cut"
  comment "$tmp/report.cut" 0
}

# comment REPORT BYTES: the comment, in $tmp/comment.md, with REPORT and
# BYTES of the problem's log at most.
comment() {
  {
    printf '%s\n' "$marker"
    if [ -s "$1" ] && [ -s "$tmp/report.md" ] && [ "${verdict:-0}" -le 1 ]; then
      cat "$1"
    fi
    if [ -n "${INCIDENTS_EMPTY:-}" ] && [ -s "$1" ] && [ -s "$tmp/report.md" ]; then
      printf '\n> **No incidents.** The incident tool (incidents-from) gave none for the period and the two weeks before it, so no firing is judged by an incident. A quiet period is legitimate; a mistyped label, filter or a token that sees nothing looks the same.\n'
    fi
    if [ -n "$problem" ]; then
      printf '\n### Lapilli backtest failed\n\n'
      if [ "$2" -gt 0 ]; then
        fenced "$problem" "$tmp/problem.log" "$2"
      else
        fenced "$problem" /dev/null 0
      fi
      printf '\nThe rest is in the job'"'"'s log.\n'
    fi
    # The commit this is of, so that a comment left from another head shows.
    of=${ci_head:-${head:-}}
    if full_hash "$of"; then
      printf '\nCommit `%.12s`.\n' "$of"
    fi
  } >"$tmp/comment.md"
}

# post: the comment on the pull request, in place of the one posted
# before, if there is one. Of a merge queue's run, which has no pull
# request, the comment as it would be, in the job's log. And, either way,
# in the step's summary (job_summary).
post() {
  job_summary
  if [ -n "${ci_queue:-}" ]; then
    say "a merge queue's run, of no pull request to comment on: the report, as a comment would have it"
    sed 1d "$tmp/comment.md" >"$tmp/queue.md"
    logged "$tmp/queue.md"
    return 0
  fi
  me=
  if ! me=$(host_me) || [ -z "$me" ]; then
    say "the host didn't say who the token is: an earlier comment can't be told from someone else's, so none is looked for"
    me=
  fi
  id=
  if [ -n "$me" ] && ! id=$(find_comment "$me"); then
    return 1
  fi
  if nothing_changed && [ -z "$id" ]; then
    say "nothing that decides when a rule fires changed, and there is no comment to update: none posted"
    return 0
  fi
  if [ -n "$id" ]; then
    edit_comment "$id" "$tmp/comment.md" || return 1
    if [ "${host_edits:-}" != no ]; then
      say "updated comment $id on pull request $PR"
    elif [ -z "${posted_none:-}" ]; then
      say "posted a new message on pull request $PR"
    fi
  else
    post_comment "$tmp/comment.md" || return 1
    say "commented on pull request $PR"
  fi
}

# job_summary: where the CI shows a step's summary (ci_summary=github,
# GitHub Actions' GITHUB_STEP_SUMMARY, when the job has one), the comment
# compose made, but its hidden first line, added to it: GitHub shows it on
# the run's page, to whoever can read the repository, a merge queue's run's
# where no comment is posted, a pull request's beside the comment, and one
# whose comment wasn't posted (nothing changed, or the host refused it)
# all the same. It is the comment's own Markdown, as made safe for the
# comment (what comes from the rules in code spans, what went wrong in a
# fenced block, serve's report its lines lapilli writes), and nothing
# else, so that it does no more there than the comment does. GitHub takes
# 1 MiB of a step's summary at most, and shows none of a step past it:
# with what the step wrote there already, the report is added within it,
# or not at all, the job's log saying so. A summary that isn't a file the
# job can read gets none, nor one that is a symbolic link, which could
# lead the report to another file, or make one where it leads. Never
# fails: the comment, or the job's log, has the report.
job_summary() {
  [ "${ci_summary:-}" = github ] && [ -n "${GITHUB_STEP_SUMMARY:-}" ] || return 0
  if [ -L "$GITHUB_STEP_SUMMARY" ]; then
    say "GITHUB_STEP_SUMMARY is a symbolic link: the report isn't added to the step's summary"
    return 0
  fi
  had=0
  if [ -e "$GITHUB_STEP_SUMMARY" ]; then
    had=
    # Never read but as a file: a FIFO would hold the job.
    [ ! -f "$GITHUB_STEP_SUMMARY" ] || [ ! -r "$GITHUB_STEP_SUMMARY" ] || had=$(wc -c <"$GITHUB_STEP_SUMMARY" | tr -d ' ')
    case $had in
      '' | *[!0-9]*)
        say "GITHUB_STEP_SUMMARY isn't a file the job can read: the report isn't added to the step's summary"
        return 0
        ;;
    esac
  fi
  {
    # After what the step wrote there, a block of its own: a blank line
    # first, as the summary line, a link reference definition, would else
    # be read on in a paragraph left open, and shown.
    [ "$had" -eq 0 ] || printf '\n\n'
    sed 1d "$tmp/comment.md"
  } >"$tmp/summary.md"
  if [ $((had + $(wc -c <"$tmp/summary.md" | tr -d ' '))) -gt 1048576 ]; then
    say "the report isn't added to the step's summary: with the $had bytes the step wrote there, it would pass the 1 MiB GitHub takes of one"
    return 0
  fi
  if cat "$tmp/summary.md" 2>/dev/null >>"$GITHUB_STEP_SUMMARY"; then
    say "the report added to the step's summary (GITHUB_STEP_SUMMARY), as the comment has it"
  else
    say "the report couldn't be added to the step's summary (GITHUB_STEP_SUMMARY)"
  fi
}

main() {
  hidden "$@" >"$tmp/hidden"
  # Where lapilli serve is, too: an address inside a cluster, say.
  [ -z "$serve" ] || hidden --prometheus "$serve" >>"$tmp/hidden"
  # The base first, then the pull request's: what the pull request runs
  # comes last. Once the commits are found, the status says the backtest
  # runs, until it ends.
  if commits && status_start && incidents_down && fetch_lapilli && files "$base" "$tmp/base" "the commit it goes into" &&
    files "$head" "$tmp/head" "the pull request's commit" && incidents && impact_file && expectations && alertmanager_config; then
    if [ -z "${RENDER:-}" ] || { guard_before=$(guard_sum) && render base "the commit it goes into" && render head "the pull request's commit" && guard_same; }; then
      backtest "$@"
    fi
  fi
  compose
  # Held to the expectations, or to the incidents, a run that couldn't
  # judge them (the file unreadable, a rule that differs not replayed, no
  # report) fails the job, as does one that broke them whose comment
  # couldn't be posted: a gate that can't judge doesn't pass. What else
  # goes wrong fails it only with FAIL_ON_ERROR, as before. why says it,
  # for the status.
  gate=$held$required
  rc='' why=''
  # A run refused (commits) fails the job whatever else is on, and its
  # status, if one is asked for, says why: STATUS alone is a gate too.
  if [ -n "$refused" ]; then
    rc=1 why="refused: $refused"
  fi
  if ! post; then
    say "the comment couldn't be posted"
    for m in "$unmet" "$lost"; do [ -z "$m" ] || say "$m"; done
    if [ -n "$strict$unmet$lost" ]; then
      rc=1 why=${unmet:-$lost}
      [ -n "$why" ] || why=$status_unposted
    fi
  fi
  if [ -z "$rc" ] && [ -n "$problem" ] && [ -n "$strict" ]; then
    rc=1 why="$status_failed: the comment says why"
  fi
  if [ -z "$rc" ] && [ -n "$gate" ] && [ -z "$judged" ]; then
    say "the expectations couldn't be judged (FAIL_ON_EXPECTATIONS or FAIL_NO_EXPECTATION)"
    rc=1 why="the expectations $status_unjudged: the comment says why"
  fi
  if [ -z "$rc" ] && [ -n "$missed_gate" ] && [ -z "$missed_judged" ]; then
    say "the incidents the change leaves caught by no rule couldn't be judged (FAIL_MISSED)"
    rc=1 why="the incidents the change leaves caught by no rule $status_unjudged: the comment says why"
  fi
  if [ -z "$rc" ] && [ -n "$room_gate" ] && [ -z "$room_judged" ]; then
    say "the catches the change leaves with little room now couldn't be judged (FAIL_ROOM)"
    rc=1 why="the catches the change leaves with little room now $status_unjudged: the comment says why"
  fi
  if [ -z "$rc" ] && [ -n "$unmet$lost" ]; then
    for m in "$unmet" "$lost"; do [ -z "$m" ] || say "$m"; done
    rc=1 why=${unmet:-$lost}
  fi
  if [ -z "$rc" ]; then
    rc=0
    if [ -n "$problem" ]; then
      why="$status_failed, which fails no job without FAIL_ON_ERROR: the comment says why"
    elif nothing_changed; then
      why="nothing that decides when a rule fires changed"
    else
      why="backtested: $(summary changed) changed, $(summary added) added, $(summary removed) taken away"
    fi
  fi
  # A host whose status is the gate (status_required): the pending one
  # refused, the end is no success.
  if [ "$rc" = 0 ] && [ -n "${status_required:-}" ] && [ -n "$status_refused" ]; then
    rc=1 why="the pending status was refused: the job's log says why"
  fi
  if ! status "$rc" "$why" && [ -n "$strict${status_required:-}" ]; then
    rc=1
  fi
  exit "$rc"
}

# status RC WHY: with STATUS, the commit status on the pull request's head
# commit, success when the job ends with RC 0, failure otherwise, WHY its
# description, 140 characters at most; it fails when none could be set.
status() {
  [ -n "$status_on" ] || return 0
  # Ended, as the job does: the trap leaves the status to this.
  status_left=
  # A run refused is a failure, whatever RC says.
  state=success
  if [ "$1" != 0 ] || [ -n "$refused$strayed" ]; then
    state=failure
  fi
  if ! status_on_commit && ! { [ "$state" = failure ] && failure_commit; }; then
    say "the commit status $status_context wasn't set"
    return 1
  fi
  desc=$(printf '%s' "$2" | cut -c 1-140)
  if ! post_status "$state" "$desc"; then
    say "the commit status $status_context couldn't be set on $status_sha"
    return 1
  fi
  say "set the commit status $status_context on $status_sha: $state, $desc"
}

# failure_commit: where status_on_commit finds no commit the backtest read
# to set the status on (a clone of depth 1, whose merge's parents it
# hasn't), the commit a failure goes on all the same, into status_sha: the
# pull request's head as the CI says (ci_head), or STATUS_SHA, or the head
# as the CI says otherwise (status_commit), a full hash, but the commit it
# goes into and the one compared against. A failure says nothing was
# judged well of it, which needs no proof the commit was read; it keeps an
# earlier run's success or pending there from standing for this one.
failure_commit() {
  [ -z "$status_unnamed" ] || return 1
  for c in "${ci_head:-}" "${STATUS_SHA:-}" "${status_commit:-}"; do
    full_hash "$c" || continue
    if [ "$c" != "${head:-}" ] && { [ "$c" = "${target:-}" ] || [ "$c" = "${base:-}" ]; }; then
      continue
    fi
    status_sha=$c
    say "the failure goes on $c, the pull request's head as the CI says, or STATUS_SHA, all the same"
    return 0
  done
  return 1
}

# status_start: with STATUS, the commit status pending (in the host's
# words: GitHub's, Gitea's and Azure DevOps' pending, GitLab's running,
# Bitbucket's INPROGRESS) once the commits are found, so that while the
# job runs, and once it died, the status reads as no verdict: not an
# earlier run's success on the same commit. On a commit status would
# refuse, none (status says why, at the end). One the host refuses is
# said, and the run goes on: the end's is set all the same, and so is the
# failure of a job that dies after, which may have found an earlier run's
# success on the commit. Never fails.
status_start() {
  [ -n "$status_on" ] || return 0
  # A run refused has no backtest under way.
  [ -z "$refused$strayed" ] || return 0
  status_on_commit 2>/dev/null || return 0
  # Left before it is asked: a signal while it is set ends the job with a
  # failure, not with a status that may be pending.
  status_left=1
  if post_status pending "the backtest is running"; then
    say "set the commit status $status_context on $status_sha: pending, until the backtest ends"
  else
    status_refused=1
    say "the commit status $status_context couldn't be set pending on $status_sha: the job's end sets it all the same"
  fi
}

# status_died: the job ends before it set the status to how it ends (a
# signal, a command that failed outside a test), the status pending: set
# failure, saying so. A job killed outright leaves it pending.
status_died() {
  status_left=
  if post_status failure "$status_died_text"; then
    say "set the commit status $status_context on $status_sha: failure, as the job ended before the backtest did"
  else
    say "the commit status $status_context on $status_sha stays pending: the job ended before the backtest did"
  fi
}

# status_on_commit: the commit the status goes on, into status_sha:
# STATUS_SHA, or the pull request's head commit as the CI says
# (status_commit), or else HEAD when it isn't a merge. Of a run that read
# the commits, it must be the commit read, or a parent of it, which a
# merge the CI made of the pull request is, but the one it goes into,
# TARGET, or the one compared against: no other commit is said to be what
# it judged. Where HEAD is neither the head the CI says nor the CI's merge
# of it (strayed), the run was refused (commits), and the commit is that
# head, for the refusal's failure alone (status): the commit the host
# shows this job's end on, where an earlier run's success or pending
# would else stand for this one. Never HEAD, another event's to judge, nor
# STATUS_SHA, which may name it.
status_on_commit() {
  if [ -n "$status_unnamed" ]; then
    say "$status_unnamed"
    return 1
  fi
  if [ -n "$strayed" ]; then
    if ! full_hash "$ci_head"; then
      say "the pull request's head commit, as the CI says, isn't a full hash: no status set"
      return 1
    fi
    status_sha=$ci_head
    return 0
  fi
  status_sha=${STATUS_SHA:-${status_commit:-}}
  if [ -z "$status_sha" ] && [ -n "${head:-}" ]; then
    if [ "$(git -C "$repo" rev-list --parents -n 1 "$head" | wc -w)" -gt 2 ]; then
      say "HEAD is a merge, and the CI doesn't say which of its parents is the pull request's: give STATUS_SHA"
      return 1
    fi
    status_sha=$head
  fi
  if [ -z "$status_sha" ]; then
    say "no commit to set the status on: give STATUS_SHA"
    return 1
  fi
  [ -n "${head:-}" ] || return 0
  if [ "$status_sha" != "$head" ] && { [ "$status_sha" = "${target:-}" ] || [ "$status_sha" = "${base:-}" ]; }; then
    say "$status_sha is the commit the pull request goes into, or the one it was compared against, not the pull request's: no status set on it"
    return 1
  fi
  for c in $(git -C "$repo" rev-list --parents -n 1 "$head"); do
    [ "$c" != "$status_sha" ] || return 0
  done
  say "$status_sha isn't the commit the backtest read, $head, nor a parent of it: no status set on it"
  return 1
}
