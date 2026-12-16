# shellcheck shell=sh
# What every change recipe does, sourced by each host's script, which sets
# recipe and defines four things for its host:
#
#   host_auth      writes the host's auth header line(s) to stdout
#   find_pr B [anyone]
#                  writes the link of the open pull request from branch B,
#                  if there is one of the recipe's own: from the repository
#                  itself, never a fork, into $BASE, opened by the account
#                  the token is (host_me); none when the host can't say who
#                  that is. With anyone, opened by anyone: the host refused
#                  to open another from B, and only one from the repository
#                  itself can be on B, which a fork can't push to
#   create_pr B J  opens a pull request from branch B into $BASE, J a file
#                  holding {title, body}, and writes its link
#   pr_state N     writes open, merged or closed for pull request N; status 3
#                  with a reason written instead, to tell Lapilli it failed
#
# A host that takes a change as a commit pushed for review, not a pull
# request from a branch (Gerrit), defines these too, and needs no find_pr
# or create_pr:
#
#   change_footer B  writes what the commit of branch B's change ends its
#                    message with
#   push_change B    offers the commit checked out, on branch B, and writes
#                    its change's link, ending in its number; status 3 with
#                    a reason written instead, to tell Lapilli it failed; any
#                    other to try again on the next run
#
# It asks lapilli serve, on --jobs-listen with --changes-recipe-token-file's
# token, for the changes approved and checked for a pull request; clones
# the repository; finds the file each was made against by the hash of the
# document Lapilli read; writes the change Lapilli wrote; pushes a branch
# of Lapilli's own (lapilli/LEDGER/proposal-ID; lapilli/proposal-ID from a
# Lapilli before 0.28.1, which names no ledger) and opens a pull request
# with the evidence as its description; and tells Lapilli its link. It
# also looks at the pull requests open and tells Lapilli which were merged
# or closed.
#
#   LAPILLI_URL         where --jobs-listen is, such as http://lapilli:8082
#   LAPILLI_TOKEN_FILE  a file holding the token in --changes-recipe-token-file
#   CLONE               the repository to clone, as git takes it; git pushes
#                       with the credentials it has (a CI job's, a credential
#                       helper), never ones written in CLONE
#   RULES_PATHS         where in the repository the rules are, space-separated
#                       directories or files (alerts, rules/shop.yaml): a
#                       change is written to a file under one of them, never
#                       elsewhere, only to a file of alert rules
#                       (rule_file), never to what a CI system runs
#                       (.github/, .gitlab-ci.yml and the like), and only
#                       its rules (fits)
#   BASE                the branch to open pull requests into (default main)
#   GIT_NAME, GIT_EMAIL who the commits are by (default Lapilli,
#                       lapilli@localhost)
#   MAX_CHANGES         the most branches a run pushes (default 10); the
#                       changes past it wait for the next run
#   EXPECT              the expectations file in the repository that lapilli
#                       serve's --expect is made from (alerts/expectations.yaml),
#                       to open a pull request for each draft of expectations
#                       a person accepted (docs/design/expectations.md):
#                       written only to that file, only while it is the file
#                       Lapilli read (by its hash, a newline more or less at
#                       its end aside, as a chart's ConfigMap gives it), and
#                       only as an expectations file, one document whose
#                       only key is expectations, never what a CI system
#                       runs. Without it, the drafts accepted wait
#   EXPECT_FILE         old name of EXPECT, read as it until the next major
#                       release
#   RENDER              for rules rendered from a Helm chart: a command,
#                       run by sh in a clone of BASE, that writes the
#                       rendered manifests, such as helm template rules
#                       charts/alerts -f values/team-a.yaml. With it, a for
#                       or a threshold of a rule no file is the document of
#                       is written into the values its template reads
#                       (docs/design/rendered-changes.md). Needs lapilli on
#                       the PATH
#   RENDER_PREPARE      a command run once before, such as
#                       helm dependency build charts/alerts
#   RENDER_ENV          names of more environment variables RENDER and
#                       RENDER_PREPARE are given, space-separated, such as
#                       DOCKER_CONFIG KUBECONFIG (or HELM_REGISTRY_CONFIG,
#                       to share a registry login kept elsewhere than in
#                       helm's config directory): what it names, the
#                       commands can read. A name the recipe's or the CI's tokens are kept
#                       in (GITHUB_TOKEN, ...) is refused
#   RENDER_VALUES       the values files RENDER reads, in the order it reads
#                       them, space-separated: a change is written into one
#                       of them, and into nothing else; each must be under
#                       RULES_PATHS
#   RENDER_PATCHES      instead of RENDER_VALUES, for Kustomize: RENDER is
#                       then such as kubectl kustomize overlays/prod, and
#                       these are the patch and resource files a change may
#                       be written to, each under RULES_PATHS
#   RENDER_1, RENDER_VALUES_1, RENDER_PATCHES_1
#                       instead of RENDER and its files, one of each for
#                       every environment, _1, _2 and on
#   RENDER_VALUES_ADD   true to add a key no values file sets, to the last
#                       of RENDER_VALUES (default false)
#   RENDER_SHARED       true to write a value that changes the rule in more
#                       environments than the proposal's (default false); the
#                       pull request lists them
#   RENDER_TEMPLATES    for Helm, template files a for written as text (for:
#                       5m) may be changed in, space-separated, each a *.yml
#                       or *.yaml under RULES_PATHS. None by default: no
#                       template is written. Tried only when the for isn't
#                       traced to a values key. Which line sets the rule's for
#                       is found by rendering, not by reading the template
#   RENDER_TEMPLATES_SHARED
#                       true to write a line that sets the for of other rules
#                       too, as a range does (default false); the pull request
#                       lists them all
#
# A document no file in the clone is (rules rendered from a chart, read
# back from a cluster) gets no edit without RENDER: Lapilli is told it
# failed, and why, and the proposal's page keeps its diff for a person.
# RENDER and RENDER_PREPARE render what the repository holds, and they run
# as the job does: they can read every file it can, the tokens' and git's
# credentials among them, and what they print can end up in a pull request.
# Nothing Lapilli sends is in them, and their environment holds only PATH, a
# HOME of its own, TMPDIR, the locale, proxy and CA settings, Helm's cache,
# data and plugin directories and what RENDER_ENV names, none of the job's
# tokens or credentials, which keeps no file from them. So give
# them only commands that a repository's content can't make run a program
# or read outside the repository, such as helm template, helm dependency
# build and kubectl kustomize: never --enable-alpha-plugins,
# --enable-exec, --enable-helm, --enable-dns or --load-restrictor
# LoadRestrictionsNone. A repository holding a symbolic link, which Helm
# and Kustomize follow, isn't rendered. They fetch what the repository
# names, such as a remote base or a chart's dependency: keep the job's
# egress to the hosts it needs.
# Tokens are read from
# files and given to curl on stdin, never on a command line; curl reads no
# .curlrc. A link Lapilli or the host gives is never fetched: a pull
# request is asked about by its number, checked, at the API given. Nothing
# is told to Lapilli when the host fails: the next run tries again. What
# Lapilli sends is not trusted
# to name the file, or to be a rule file: a Lapilli someone took over could
# otherwise push a workflow, a script or a build's configuration to the
# repository, which a push runs with its secrets before anyone reviews it.
# Nor to name a branch that may be pushed over: a branch is pushed only
# where there is none, so a pull request people reviewed never changes
# under them. What Lapilli or the host says is shown as JSON, so no escape
# sequence reaches a terminal or a CI log.

set -eu
# inert: text as a CI's log can take it: no control character but the tab
# and the line's end, and Azure's ##vso[ and GitHub's older ##[ made
# inert. What is said may hold what the repository does.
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
renamed EXPECT_FILE EXPECT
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
# rendering ARG...: the lapilli command, what it says on stderr said as
# the rest is: it may name what the repository holds.
rendering() {
  rd=0
  command lapilli "$@" 2>"$tmp/lapilli.log" || rd=$?
  [ ! -s "$tmp/lapilli.log" ] || say "$(head -c 2000 "$tmp/lapilli.log")"
  return "$rd"
}
# shown FILE: what a server answered, as a JSON string of 300 bytes at
# most, to be said.
shown() { head -c 300 "$1" | jq -Rsc . 2>/dev/null || echo '"(unreadable)"'; }
: "${LAPILLI_URL:?where --jobs-listen is, such as http://lapilli:8082}"
: "${LAPILLI_TOKEN_FILE:?a file holding the token in --changes-recipe-token-file}"
: "${CLONE:?the repository to clone}"
: "${RULES_PATHS:?where in the repository the rules are, such as alerts}"
BASE=${BASE:-main}
MAX_CHANGES=${MAX_CHANGES:-10}
case $MAX_CHANGES in
  '' | *[!0-9]* | 0*) say "MAX_CHANGES $MAX_CHANGES: want how many branches a run may push, such as 10"; exit 1 ;;
esac

# ci PATH: whether a path in the repository is, or is under, what a CI
# system or a tool a push sets off runs, in any letter case, at any depth:
# never written, whatever else holds. fits keeps the rest out; this is a
# second lock.
ci() {
  set -- "/$(printf '%s' "$1" | tr '[:upper:]' '[:lower:]')"
  case $1 in
    */.github/* | */.gitea/* | */.forgejo/* | */.gitlab/* | */.azuredevops/* | */.azure-pipelines/* | */.circleci/* | \
      */.buildkite/* | */.woodpecker/* | */.tekton/* | */.drone/* | */.travis/* | */.semaphore/* | */.harness/* | \
      */.teamcity/* | */.devcontainer/* | */.husky/* | */.githooks/* | */.git/* | \
      */.github | */.gitea | */.forgejo | */.gitlab | */.azuredevops | */.azure-pipelines | */.circleci | */.buildkite | \
      */.woodpecker | */.tekton | */.drone | */.travis | */.semaphore | */.harness | */.teamcity | */.devcontainer | \
      */.husky | */.githooks | */.git | \
      */zuul.d/* | */.zuul.d/* | */bamboo-specs/* | */zuul.d | */.zuul.d | */bamboo-specs | */zuul.yaml | */.zuul.yaml | \
      *gitlab-ci.yml | *gitlab-ci.yaml | */azure-pipelines*.yml | */azure-pipelines*.yaml | */bitbucket-pipelines.yml | \
      */jenkinsfile* | */.drone.yml | */.drone.yaml | */.woodpecker.yml | */.woodpecker.yaml | */.travis.yml | \
      */cloudbuild*.yaml | */cloudbuild*.yml | */cloudbuild*.json | */buildspec*.yml | */buildspec*.yaml | \
      */appveyor.yml | */.appveyor.yml | */.cirrus.yml | */codemagic.yaml | */bitrise.yml | */codefresh.yml | \
      */wercker.yml | */.pre-commit-config.yaml | */.pre-commit-hooks.yaml | */package.json | */renovate.json | \
      */.renovaterc* | */taskfile.yml | */taskfile.yaml | */skaffold.yaml | */.goreleaser.yml | */.goreleaser.yaml | \
      */makefile | */*.sh)
      return 0 ;;
  esac
  return 1
}

set -f
rps=0
for rp in $RULES_PATHS; do
  case /$rp/ in
    //* | */../* | */./* | /-*) say "RULES_PATHS $rp: want a directory or file in the repository, such as alerts"; exit 1 ;;
  esac
  if ci "${rp%/}"; then
    say "RULES_PATHS $rp: it is what a CI system runs, which is never written"
    exit 1
  fi
  rps=$((rps + 1))
done
set +f
[ "$rps" -gt 0 ] || { say "RULES_PATHS: want where in the repository the rules are, such as alerts"; exit 1; }
if [ -n "${EXPECT:-}" ]; then
  case /$EXPECT in
    //* | */../* | */./* | /-* | */) say "EXPECT $EXPECT: want the expectations file in the repository, such as alerts/expectations.yaml"; exit 1 ;;
  esac
  if ci "$EXPECT"; then
    say "EXPECT $EXPECT: it is what a CI system runs, which is never written"
    exit 1
  fi
fi
# The environments rules are rendered in, and the values files of each.
envs=0
if [ -n "${RENDER:-}" ]; then
  if [ -n "${RENDER_1:-}" ]; then
    say "give RENDER, or RENDER_1, RENDER_2 and on, not both"
    exit 1
  fi
  envs=1
else
  while [ "$envs" -lt 20 ]; do
    eval "next=\${RENDER_$((envs + 1)):-}"
    [ -n "$next" ] || break
    envs=$((envs + 1))
  done
fi
# render_of N, values_of N: the Nth environment's command and values files.
kustomize=
files_var=RENDER_VALUES
if [ -n "${RENDER_PATCHES:-}${RENDER_PATCHES_1:-}" ]; then
  if [ -n "${RENDER_VALUES:-}${RENDER_VALUES_1:-}" ]; then
    say "give RENDER_VALUES, for a chart, or RENDER_PATCHES, for Kustomize, not both"
    exit 1
  fi
  kustomize=1
  files_var=RENDER_PATCHES
fi
render_of() {
  if [ -n "${RENDER:-}" ]; then printf '%s' "$RENDER"; else eval "printf '%s' \"\${RENDER_$1}\""; fi
}
values_of() {
  if [ -n "${RENDER:-}" ]; then eval "printf '%s' \"\${$files_var:-}\""; else eval "printf '%s' \"\${${files_var}_$1:-}\""; fi
}
if [ -n "${RENDER_TEMPLATES:-}" ]; then
  if [ -n "$kustomize" ]; then
    say "RENDER_TEMPLATES is for a Helm chart: don't give it with RENDER_PATCHES"
    exit 1
  fi
  set -f
  for v in $RENDER_TEMPLATES; do
    case /$v/ in
      //* | */../* | */./* | /-*) say "RENDER_TEMPLATES $v: want a template in the repository, such as charts/alerts/templates/rules.yaml"; exit 1 ;;
    esac
  done
  set +f
fi
for flag in "RENDER_VALUES_ADD=${RENDER_VALUES_ADD:-false}" "RENDER_SHARED=${RENDER_SHARED:-false}" \
  "RENDER_TEMPLATES_SHARED=${RENDER_TEMPLATES_SHARED:-false}"; do
  case ${flag#*=} in
    true | false) ;;
    *) say "$flag: want true or false"; exit 1 ;;
  esac
done
if [ "$envs" -gt 0 ]; then
  i=1
  while [ "$i" -le "$envs" ]; do
    files=$(values_of "$i")
    set -f
    count=0
    for v in $files; do
      case /$v/ in
        //* | */../* | */./* | /-*) say "$files_var $v: want a file in the repository, such as values/team-a.yaml"; exit 1 ;;
      esac
      count=$((count + 1))
    done
    set +f
    [ "$count" -gt 0 ] || { say "$files_var: want the files a change may be written to, for each RENDER (environment $i has none)"; exit 1; }
    i=$((i + 1))
  done
  RENDER_NEVER=$RENDER_TOKENS
  RENDER_NEVER_REFUSED=true
  render_names
  command lapilli version >/dev/null 2>&1 || { say "RENDER needs lapilli on the PATH, to read and write values files"; exit 1; }
fi

# The URL's authority, user and password and all. An http URL with a user
# in it holds a token (https://TOKEN@host/...), which ps shows and git keeps
# in the clone's .git/config; ssh's user is no secret.
authority=
case $CLONE in
  *://*) authority=${CLONE#*://}; authority=${authority%%/*} ;;
esac
case $CLONE in
  -*) say "CLONE $CLONE: want a repository, not an option"; exit 1 ;;
  [Hh][Tt][Tt][Pp]://* | [Hh][Tt][Tt][Pp][Ss]://*)
    case $authority in
      *@*) say "CLONE: give git its credentials as your CI does, not in the URL, where ps shows them"; exit 1 ;;
    esac
    ;;
esac
case $authority in
  *:*@*) say "CLONE: give git its credentials as your CI does, not in the URL, where ps shows them"; exit 1 ;;
esac
case $BASE in
  -* | *[!A-Za-z0-9._/-]* | '') say "BASE $BASE: want a branch name"; exit 1 ;;
esac
case $LAPILLI_URL in
  http://* | https://*) ;;
  *) say "LAPILLI_URL $LAPILLI_URL: want an http or https URL"; exit 1 ;;
esac

# mdcut: jq's cut($n), a description in Markdown cut to $n characters at
# most at a line's end, never within one, so that no code span is cut open
# and what it holds read as Markdown after it; a fenced block cut open is
# closed.
# shellcheck disable=SC2034,SC2016 # the recipes use it; $n is jq's
mdcut='def cut($n): if length <= $n then . else .[0:$n - 4]
  | (if test("\n") then sub("\n[^\n]*$"; "\n") else "" end)
  | if ([scan("(?m)^```")] | length) % 2 == 1 then . + "```\n" else . end end;'

ltoken=$(cat "$LAPILLI_TOKEN_FILE")
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' INT TERM HUP
out=$tmp/out

# lapilli METHOD PATH [FILE]: asks Lapilli, the answer in $out; writes the
# HTTP status.
lapilli() {
  if [ $# -ge 3 ]; then
    printf 'Authorization: Bearer %s\n' "$ltoken" |
      curl -q -sS --max-time 30 --proto '=http,https' -X "$1" -H @- -H 'Content-Type: application/json' \
        --data-binary "@$3" -o "$out" -w '%{http_code}' "$LAPILLI_URL$2" || echo failed
  else
    printf 'Authorization: Bearer %s\n' "$ltoken" |
      curl -q -sS --max-time 30 --proto '=http,https' -X "$1" -H @- -o "$out" -w '%{http_code}' "$LAPILLI_URL$2" || echo failed
  fi
}

# host METHOD URL [FILE]: asks the host's API, the answer in $out; writes
# the HTTP status.
host() {
  if [ $# -ge 3 ]; then
    host_auth | curl -q -sS --max-time 30 --proto '=http,https' -X "$1" -H @- -H 'Content-Type: application/json' \
      --data-binary "@$3" -o "$out" -w '%{http_code}' "$2" || echo failed
  else
    host_auth | curl -q -sS --max-time 30 --proto '=http,https' -X "$1" -H @- -o "$out" -w '%{http_code}' "$2" || echo failed
  fi
}

# tell ID JSON: tells Lapilli what became of a change.
tell() {
  printf '%s' "$2" >"$tmp/tell"
  code=$(lapilli PATCH "/api/v1/changes/$1" "$tmp/tell")
  case $code in
    2??) ;;
    *) say "Lapilli didn't take what became of change $1 ($code): $(shown "$out")"; failed=1 ;;
  esac
}


# tell_draft ID JSON: tells Lapilli what became of a draft of expectations
# accepted.
tell_draft() {
  printf '%s' "$2" >"$tmp/tell"
  code=$(lapilli PATCH "/api/v1/changes/expectations/$1" "$tmp/tell")
  case $code in
    2??) ;;
    *) say "Lapilli didn't take what became of the draft of expectations $1 ($code): $(shown "$out")"; failed=1 ;;
  esac
}

# expect_doc FILE: whether FILE is an expectations file, read here as YAML
# reads it: one document (a --- before it, or none), whose only key is
# expectations, read one way only (doc_read), with nothing after it.
expect_doc() {
  nobom "$1" "$tmp/ed"
  plain_text "$tmp/ed" || return 1
  rm -rf "$tmp/ed.d"
  ed_n=$(split_docs "$tmp/ed" "$tmp/ed.d")
  ed_i=0
  ed_seen=
  while [ "$ed_i" -lt "$ed_n" ]; do
    case $(doc_read "$tmp/ed.d/$ed_i") in
      empty) ;;
      'other expectations')
        [ -z "$ed_seen" ] || return 1
        ed_seen=1
        ;;
      *) return 1 ;;
    esac
    ed_i=$((ed_i + 1))
  done
  [ -n "$ed_seen" ]
}

# in_rules PATH: whether a tracked file is under RULES_PATHS.
in_rules() {
  set -f
  for rp in $RULES_PATHS; do
    rp=${rp%/}
    case $1 in
      "$rp" | "$rp"/*) set +f; return 0 ;;
    esac
  done
  set +f
  return 1
}

# writable PATH MODE: whether a change may be written to a tracked file
# under RULES_PATHS, as git keeps it: a regular file (mode 100644, not one
# that runs), named as rules are (*.yml, *.yaml, *.json, *.rules), and not
# what a CI system runs (ci), at any depth (GitLab's and Azure Pipelines'
# can be anywhere a project says), in any letter case. What it holds is
# rule_file's, and what a change may do to it fits'.
writable() {
  [ "$2" = 100644 ] || return 1
  case $(printf '%s' "${1##*/}" | tr '[:upper:]' '[:lower:]') in
    *.yml | *.yaml | *.json | *.rules) ;;
    *) return 1 ;;
  esac
  ! ci "$1"
}

# What a change may write is read here document by document, as YAML reads
# a file apart, with nothing but sh, awk and jq: a document a CI system, a
# GitOps controller or kubectl reads must be read the same way here, or
# refused. fits says whether what Lapilli wrote may be written over the
# file it was made against.

# nobom IN OUT: IN without a UTF-8 byte order mark at its start, which
# YAML and JSON readers pass over.
nobom() {
  if [ "$(head -c 3 "$1" | od -An -tx1 | tr -d ' \n')" = efbbbf ]; then
    tail -c +4 "$1" >"$2"
  else
    cp "$1" "$2"
  fi
}

# plain_text FILE: whether FILE has no NUL, and breaks lines only where awk
# does: YAML 1.1 also breaks them at a CR alone, NEL, LS and PS.
plain_text() {
  [ "$(tr -d '\000' <"$1" | wc -c)" -eq "$(wc -c <"$1")" ] || return 1
  LC_ALL=C awk '
    BEGIN { nel = "\302\205"; ls = "\342\200\250"; ps = "\342\200\251" }
    { sub(/\r$/, "") }
    index($0, "\r") || index($0, nel) || index($0, ls) || index($0, ps) { bad = 1; exit }
    END { exit bad }' "$1"
}

# split_docs FILE DIR: FILE's documents as YAML reads them apart, into
# DIR/0, DIR/1 and on, and writes how many (more than 100: refused). A
# line of --- or ..., alone or followed by a space or a tab, is YAML's
# marker wherever it is, in a block or a quoted text too: --- starts the
# next document, the line in it; after ..., the next line does. ---# is
# no marker.
split_docs() {
  mkdir -p "$2"
  LC_ALL=C awk -v dir="$2" '
    function next_doc() { close(f); n++; f = dir "/" n; printf "" > f }
    BEGIN { n = 0; f = dir "/0"; printf "" > f }
    /^---([ \t]|\r?$)/ { next_doc() }
    { print > f }
    /^\.\.\.([ \t]|\r?$)/ { next_doc() }
    END { close(f); if (n >= 100) print -1; else print n + 1 }' "$1"
}

# doc_read DOC [FRAME]: one document, as split_docs wrote it, read by the
# keys at its top, line by line. Writes what it is, then those keys:
#
#   bad    what YAML could read in more than one way, or awk not as YAML
#          does: a document whose first line is indented (its top unseen
#          here), a key at the top quoted, in braces, merged, anchored,
#          tagged or twice, a value at the top quoted or in brackets over
#          more than one line, a directive, a tab leading a line, a
#          marker followed by more than a comment
#   empty  comments, or nothing
#   other  keys, but not alert rules
#   plain  a Prometheus rule file: groups, a list (and a ruler's
#          namespace), or a Grafana alerting provisioning file
#   crd    a PrometheusRule, or Google Cloud's Rules, ClusterRules or
#          GlobalRules: apiVersion, kind, metadata, spec
#   cm     a ConfigMap: apiVersion, kind, metadata, data, immutable
#
# With FRAME, for one of the last three, also writes the document with its
# rules taken out (FRAME): the lines under groups, spec, or each of data's
# entries, each such run as one line \001. A ConfigMap's entries go to
# FRAME.N, one a file, and how each is written (|, |-, a value) to
# FRAME.list, N and it a line.
doc_read() {
  LC_ALL=C awk -v q="'" -v frame="${2:-}" '
    function value(v) {
      sub(/^[ \t]+/, "", v); sub(/[ \t]+#.*$/, "", v); sub(/[ \t]+$/, "", v)
      if (v ~ /^"[A-Za-z0-9._\/-]*"$/ || substr(v, 1, 1) == q && substr(v, length(v), 1) == q && length(v) > 1 &&
        substr(v, 2, length(v) - 2) ~ /^[A-Za-z0-9._\/-]*$/) return substr(v, 2, length(v) - 2)
      if (v ~ /^[A-Za-z0-9][A-Za-z0-9._\/-]*$/) return v
      bad = 1
      return ""
    }
    function balanced(v,   s, o, c) {
      s = v; gsub(/"[^"]*"/, "", s); gsub(q "[^" q "]*" q, "", s)
      if (index(s, "\"") || index(s, q)) return 0
      o = gsub(/[[{]/, "", s); c = gsub(/[]}]/, "", s)
      return o == c
    }
    function metaflow(v,   n, i, p, kv) {
      sub(/[ \t]+#.*$/, "", v); sub(/[ \t]+$/, "", v)
      if (v !~ /^\{ *([A-Za-z0-9_.\/-]+ *: *[A-Za-z0-9._\/-]+( *, *[A-Za-z0-9_.\/-]+ *: *[A-Za-z0-9._\/-]+)*)? *\}$/) { bad = 1; return }
      v = substr(v, 2, length(v) - 2)
      n = split(v, p, ",")
      for (i = 1; i <= n; i++) {
        split(p[i], kv, ":"); gsub(/ /, "", kv[1]); gsub(/ /, "", kv[2])
        if (kv[1] == "name" || kv[1] == "namespace") {
          if (kv[1] in meta) bad = 1
          meta[kv[1]] = kv[2]
        }
      }
    }
    function metaline(   n, k) {
      match($0, /^ +/); n = RLENGTH
      if (mind < 0) mind = n
      if (n < mind) { bad = 1; return }
      if (n > mind) return
      if ($0 !~ /^ +[A-Za-z0-9_.\/-]+:([ \t]|$)/) { bad = 1; return }
      k = substr($0, n + 1, index($0, ":") - n - 1)
      if (k == "name" || k == "namespace") {
        if (k in meta) bad = 1
        meta[k] = value(substr($0, index($0, ":") + 1))
      }
    }
    function dataline(   n, k, r) {
      match($0, /^ +/); n = RLENGTH
      if (dind < 0) dind = n
      if (n < dind) { bad = 1; return }
      if (n > dind) { E[NR] = ne; return }
      if ($0 !~ /^ +[A-Za-z0-9._-]+:([ \t]|$)/) { bad = 1; return }
      k = substr($0, n + 1, index($0, ":") - n - 1)
      if (k in entry) bad = 1
      entry[k] = ++ne
      r = substr($0, index($0, ":") + 1); sub(/^[ \t]+/, "", r); sub(/[ \t]+#.*$/, "", r); sub(/^#.*$/, "", r)
      style[ne] = r
      E[NR] = "key"
    }
    function only(set,   k) { for (k in seen) if (index(set, " " k " ") == 0) return 0; return 1 }
    BEGIN { mind = -1; dind = -1 }
    { sub(/\r$/, ""); L[NR] = $0 }
    NR == 1 && /^(---|\.\.\.)([ \t]|$)/ { if ($0 !~ /^(---|\.\.\.)[ \t]*(#.*)?$/) bad = 1; O[NR] = "!"; next }
    /^\.\.\.([ \t]|$)/ { if ($0 !~ /^\.\.\.[ \t]*(#.*)?$/) bad = 1; O[NR] = "!"; next }
    /^[ \t]*(#.*)?$/ { O[NR] = cur; if (cur == "data" && ne) E[NR] = ne; next }
    expect { expect = 0; if ($0 ~ /^ *-([ \t]|$)/) list = 1 }
    /^-([ \t]|$)/ { if (!seq || cur == "metadata" || cur == "data") bad = 1; O[NR] = cur; next }
    /^\t/ { bad = 1; next }
    /^ / {
      if (nkeys == 0) { bad = 1; next }
      O[NR] = cur
      if (cur == "metadata") metaline()
      if (cur == "data") dataline()
      next
    }
    {
      if ($0 !~ /^[A-Za-z][A-Za-z0-9_]*:([ \t]|$)/) { bad = 1; next }
      key = substr($0, 1, index($0, ":") - 1)
      if (key in seen) bad = 1
      seen[key] = 1; K[++nkeys] = key; cur = key; O[NR] = key ":"
      rest = substr($0, index($0, ":") + 1); sub(/^[ \t]+/, "", rest)
      if (rest ~ /^#/) rest = ""
      seq = rest == ""
      c = substr(rest, 1, 1)
      if (c ~ /[&*!<%@`]/) bad = 1
      if (c == "\"" || c == q) { v = rest; sub(/[ \t]+#.*$/, "", v); sub(/[ \t]+$/, "", v); if (length(v) < 2 || substr(v, length(v), 1) != c) bad = 1 }
      if ((c == "[" || c == "{") && !balanced(rest)) bad = 1
      if (key == "groups") { if (rest == "") expect = 1; else if (c == "[") list = 1 }
      if (key == "kind") kind = value(rest)
      if (key == "apiVersion") api = value(rest)
      if (key == "metadata" && rest != "") metaflow(rest)
      if (key == "data" && rest != "") datainline = 1
    }
    END {
      if (bad) { print "bad"; exit }
      if (nkeys == 0) { print "empty"; exit }
      type = "other"
      if (kind ~ /^(PrometheusRule|Rules|ClusterRules|GlobalRules)$/ && only(" apiVersion kind metadata spec ") && ("spec" in seen)) {
        type = "crd"; block = "spec"
      } else if (kind == "ConfigMap" && only(" apiVersion kind metadata data immutable ") && ("data" in seen) && !datainline) {
        type = "cm"; block = "data"
      } else if (!("kind" in seen) && list && ("groups" in seen) &&
        only(" groups namespace apiVersion deleteRules contactPoints deleteContactPoints policies resetPolicies templates deleteTemplates muteTimes deleteMuteTimes ")) {
        type = "plain"; block = "groups"
      }
      s = type
      for (i = 1; i <= nkeys; i++) s = s " " K[i]
      print s
      if (frame == "" || type == "other") exit
      printf "" > (frame ".list")
      for (i = 1; i <= NR; i++) {
        if (O[i] != block) { print L[i] > frame; was = ""; continue }
        if (type != "cm") { if (was != "rules") print "\001" > frame; was = "rules"; continue }
        if (E[i] == "key") { print L[i] > frame; was = ""; continue }
        if (E[i] == "") { print L[i] > frame; was = ""; continue }
        if (was != E[i]) { print "\001" > frame; printf "" > (frame "." E[i]); was = E[i] }
        print L[i] > (frame "." E[i])
      }
      for (i = 1; i <= ne; i++) print i "\t" style[i] > (frame ".list")
    }' "$1"
}

# is_json FILE NAME: whether FILE, named NAME, is read as JSON: NAME is
# *.json, or FILE is one JSON object (JSON is YAML too).
is_json() {
  case $(printf '%s' "$2" | tr '[:upper:]' '[:lower:]') in *.json) return 0 ;; esac
  case $(tr -d ' \t\r\n' <"$1" | head -c 1) in
    '{') jq -e -s 'length == 1 and (.[0] | type == "object")' "$1" >/dev/null 2>&1 ;;
    *) return 1 ;;
  esac
}

# json_read FILE: what one JSON object is, as doc_read writes it, with no
# key twice anywhere in it (jq keeps the last, other readers the first).
json_read() {
  jq -n --stream -e '[inputs | if length == 2 then .[0] else .[0][:-1] end | select(length > 0)] |
    length == (unique | length)' "$1" >/dev/null 2>&1 || { echo bad; return; }
  jq -s -r 'def only($allowed): (keys - $allowed) == [];
    if length != 1 or (.[0] | type) != "object" then "bad" else .[0] |
    if (.kind | type) == "string" and (.kind | test("^(PrometheusRule|Rules|ClusterRules|GlobalRules)$"))
      and has("spec") and only(["apiVersion", "kind", "metadata", "spec"]) then "crd"
    elif .kind == "ConfigMap" and (.data | type) == "object" and only(["apiVersion", "kind", "metadata", "data", "immutable"]) then "cm"
    elif (has("kind") | not) and (.groups | type) == "array" and only(["groups", "namespace", "apiVersion", "deleteRules",
      "contactPoints", "deleteContactPoints", "policies", "resetPolicies", "templates", "deleteTemplates", "muteTimes",
      "deleteMuteTimes"]) then "plain"
    else "other" end end' "$1" 2>/dev/null || echo bad
}

# rule_file FILE NAME: whether a change may be written to FILE, named NAME:
# each of its documents read here as YAML reads it (none bad), and one at
# least alert rules. Its others (a ServiceMonitor, a Deployment) are left
# as they are: fits holds a change to that.
rule_file() {
  nobom "$1" "$tmp/rf"
  if is_json "$tmp/rf" "$2"; then
    case $(json_read "$tmp/rf") in plain | crd | cm) return 0 ;; *) return 1 ;; esac
  fi
  plain_text "$tmp/rf" || return 1
  rm -rf "$tmp/rf.d"
  rf_n=$(split_docs "$tmp/rf" "$tmp/rf.d")
  [ "$rf_n" -gt 0 ] || return 1
  rf_rules=
  rf_i=0
  while [ "$rf_i" -lt "$rf_n" ]; do
    case $(doc_read "$tmp/rf.d/$rf_i") in
      bad*) return 1 ;;
      plain* | crd* | cm*) rf_rules=1 ;;
    esac
    rf_i=$((rf_i + 1))
  done
  [ -n "$rf_rules" ]
}

# rules_only FILE: whether FILE, YAML, holds alert rules and nothing else:
# every document a rule file's, or empty. A ConfigMap's entry is held to it.
rules_only() {
  plain_text "$1" || return 1
  rm -rf "$1.d"
  ro_n=$(split_docs "$1" "$1.d")
  [ "$ro_n" -gt 0 ] || return 1
  ro_rules=
  ro_i=0
  while [ "$ro_i" -lt "$ro_n" ]; do
    case $(doc_read "$1.d/$ro_i") in
      empty) ;;
      plain*) ro_rules=1 ;;
      *) return 1 ;;
    esac
    ro_i=$((ro_i + 1))
  done
  [ -n "$ro_rules" ]
}

# entry FILE OUT: a ConfigMap's entry written as a literal block (|), its
# lines less their indentation, as the file a pod mounts holds it.
entry() {
  LC_ALL=C awk '
    { sub(/\r$/, ""); L[NR] = $0 }
    ind == "" && /[^ ]/ { match($0, /^ */); ind = RLENGTH }
    END { for (i = 1; i <= NR; i++) print substr(L[i], ind + 1) }' "$1" >"$2"
}

# fits OLD NEW NAME: whether NEW may be written over OLD, a file named NAME.
# Each document of NEW is OLD's, in the same order and as many: as it was,
# byte for byte, whatever it is; or, both alert rules of one kind, the
# same but for its rules (doc_read's frame): a rule file's groups, a
# PrometheusRule's spec, a ConfigMap's entries, each as it was or, written
# as a literal block in both, a file of alert rules alone in both. What a
# document is, its kind, apiVersion, name and namespace, its other keys
# and what they hold, a ConfigMap's entries and their names, never change.
fits() {
  nobom "$1" "$tmp/fit-old"
  nobom "$2" "$tmp/fit-new"
  if is_json "$tmp/fit-old" "$3" || is_json "$tmp/fit-new" "$3"; then
    json_fits "$tmp/fit-old" "$tmp/fit-new"
    return
  fi
  plain_text "$tmp/fit-new" || return 1
  rm -rf "$tmp/fit-o" "$tmp/fit-n"
  fi_n=$(split_docs "$tmp/fit-old" "$tmp/fit-o")
  [ "$fi_n" -gt 0 ] && [ "$fi_n" = "$(split_docs "$tmp/fit-new" "$tmp/fit-n")" ] || return 1
  fi_i=0
  while [ "$fi_i" -lt "$fi_n" ]; do
    fi_o=$tmp/fit-o/$fi_i
    fi_m=$tmp/fit-n/$fi_i
    fi_i=$((fi_i + 1))
    cmp -s "$fi_o" "$fi_m" && continue
    fi_a=$(doc_read "$fi_o" "$fi_o.frame")
    case $fi_a in plain* | crd* | cm*) ;; *) return 1 ;; esac
    [ "$fi_a" = "$(doc_read "$fi_m" "$fi_m.frame")" ] || return 1
    cmp -s "$fi_o.frame" "$fi_m.frame" || return 1
    cmp -s "$fi_o.frame.list" "$fi_m.frame.list" || return 1
    while IFS='	' read -r fi_e fi_how; do
      cmp -s "$fi_o.frame.$fi_e" "$fi_m.frame.$fi_e" && continue
      case $fi_how in '|' | '|-' | '|+') ;; *) return 1 ;; esac
      entry "$fi_o.frame.$fi_e" "$fi_o.e$fi_e"
      entry "$fi_m.frame.$fi_e" "$fi_m.e$fi_e"
      rules_only "$fi_o.e$fi_e" && rules_only "$fi_m.e$fi_e" || return 1
    done <"$fi_o.frame.list"
  done
}

# json_fits OLD NEW: fits, for a JSON object: alert rules of one kind in
# both, the same but for groups, spec, or data's entries, each a file of
# alert rules alone in both where it changed.
json_fits() {
  jf_a=$(json_read "$1")
  case $jf_a in plain | crd | cm) ;; *) return 1 ;; esac
  [ "$jf_a" = "$(json_read "$2")" ] || return 1
  case $jf_a in plain) jf_block=groups ;; crd) jf_block=spec ;; *) jf_block=data ;; esac
  [ "$(jq -cS --arg b "$jf_block" 'del(.[$b])' "$1")" = "$(jq -cS --arg b "$jf_block" 'del(.[$b])' "$2")" ] || return 1
  [ "$jf_a" = cm ] || return 0
  [ "$(jq -c '.data | keys_unsorted' "$1")" = "$(jq -c '.data | keys_unsorted' "$2")" ] || return 1
  jq -r '.data | keys_unsorted[]' "$1" >"$tmp/fit-keys"
  jf_k=0
  while IFS= read -r jf_e; do
    jf_k=$((jf_k + 1))
    [ "$(jq -c --arg e "$jf_e" '.data[$e]' "$1")" = "$(jq -c --arg e "$jf_e" '.data[$e]' "$2")" ] && continue
    jq -e -r --arg e "$jf_e" '.data[$e] | strings' "$1" >"$tmp/fit-je$jf_k-o" 2>/dev/null || return 1
    jq -e -r --arg e "$jf_e" '.data[$e] | strings' "$2" >"$tmp/fit-je$jf_k-n" 2>/dev/null || return 1
    rules_only "$tmp/fit-je$jf_k-o" && rules_only "$tmp/fit-je$jf_k-n" || return 1
  done <"$tmp/fit-keys"
}

# sha256 FILE: its hash, as Lapilli writes it.
sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d ' ' -f 1
  else
    shasum -a 256 "$1" | cut -d ' ' -f 1
  fi
}

# same_doc FILE HASH: FILE is the document whose hash is HASH, or that
# document with one newline more or less at its end and nothing else, as
# a chart's ConfigMap gives a file to lapilli serve (a |- block takes its
# last newline off, a | block gives it one).
same_doc() {
  [ "$(sha256 "$1")" = "$2" ] && return 0
  { cat "$1" && printf '\n'; } >"$tmp/same-doc"
  [ "$(sha256 "$tmp/same-doc")" = "$2" ] && return 0
  [ "$(tail -c 1 "$1" | od -An -tx1 | tr -d ' \n')" = 0a ] || return 1
  head -c "$(($(wc -c <"$1") - 1))" "$1" >"$tmp/same-doc"
  [ "$(sha256 "$tmp/same-doc")" = "$2" ]
}

# on_remote BRANCH: the tree the branch holds on the remote; nothing when
# there is no such branch.
on_remote() {
  if ! git -C "$work" ls-remote --exit-code --heads origin "refs/heads/$1" >/dev/null 2>&1; then
    return 0
  fi
  git -C "$work" fetch --quiet --no-tags origin "refs/heads/$1" && git -C "$work" rev-parse 'FETCH_HEAD^{tree}'
}

# link_ok LINK: a link the host gave is an http or https URL.
link_ok() {
  case $1 in
    https://* | http://*) [ ${#1} -le 2048 ] ;;
    *) return 1 ;;
  esac
}

# commit_change PATH FILE: commits, on the change's branch from BASE, FILE
# as PATH, with the change's title and description as its message.
commit_change() {
  git -C "$work" checkout --quiet -B "$branch" "$BASE"
  cp "$2" "$work/$1"
  jq -r '.title' "$tmp/one" >"$tmp/msg"
  printf '\n' >>"$tmp/msg"
  jq -r '.body' "$tmp/one" >>"$tmp/msg"
  footer
  git -C "$work" add -- "$1"
  git -C "$work" -c user.name="${GIT_NAME:-Lapilli}" -c user.email="${GIT_EMAIL:-lapilli@localhost}" \
    commit --quiet --no-verify -F "$tmp/msg"
}

# footer: adds a host's own lines, if it has any, to the commit's message.
footer() {
  ! command -v change_footer >/dev/null 2>&1 || change_footer "$branch" >>"$tmp/msg"
}

# became TELL N: what became of pull request N, into st. One the host says
# failed (status 3, with why) is told Lapilli, and st left empty.
became() {
  of=0
  st=$(pr_state "$2") || of=$?
  case $of in
    0) return 0 ;;
    3) "$1" "$id" "$(printf '%s' "$st" | head -c 500 | jq -Rsc '{state: "failed", reason: .}')"; st=; return 0 ;;
  esac
  return 1
}

# offer TELL WRITTEN: a host with push_change takes the change committed
# itself; TELL (tell or tell_draft) says what became of it.
offer() {
  of=0
  link=$(push_change "$branch") || of=$?
  case $of in
    0) ;;
    3) "$1" "$id" "$(printf '%s' "$link" | head -c 500 | jq -Rsc '{state: "failed", reason: .}')"; return 0 ;;
    *) failed=1; return 0 ;;
  esac
  if ! link_ok "$link"; then
    say "$branch: the host gave no link for its change"
    failed=1
    return 0
  fi
  "$1" "$id" "$(jq -cn --arg link "$link" --argjson written "$2" '{state: "opened", link: $link} + (if $written then {written: $written} else {} end)')"
}

# publish pushes the change committed, opens its pull request, and tells
# Lapilli its link, and where it was written when that is $written.
publish() {
  if command -v push_change >/dev/null 2>&1; then
    offer tell "$written"
    return 0
  fi
  # A branch is pushed only where there is none: never over one, which a
  # pull request people reviewed, approved or set to merge may be from.
  # One holding this very change is a run's that stopped: its pull
  # request is found, or opened. A recipe before 0.28.1 pushed to
  # lapilli/proposal-ID, the ledger unnamed: such a branch holding this
  # change is taken; holding another, it is left as it is.
  mine=$(git -C "$work" rev-parse 'HEAD^{tree}')
  there=$(on_remote "$branch") || { failed=1; return 0; }
  if [ -z "$there" ] && [ "$branch" != "lapilli/proposal-$id" ]; then
    old=$(on_remote "lapilli/proposal-$id") || { failed=1; return 0; }
    if [ -n "$old" ] && [ "$old" = "$mine" ]; then
      branch=lapilli/proposal-$id there=$old
    elif [ -n "$old" ]; then
      say "change $id: lapilli/proposal-$id, from a recipe before 0.28.1 or another ledger, holds another change and is left as it is; this one goes on $branch"
    fi
  fi
  if [ -z "$there" ]; then
    if ! git -C "$work" push --quiet --force-with-lease="refs/heads/$branch:" origin "HEAD:refs/heads/$branch"; then
      say "change $id: $branch wasn't pushed"
      failed=1
      return 0
    fi
  elif [ "$there" != "$mine" ]; then
    tell "$id" "$(jq -cn --arg b "$branch" '{state: "failed", reason: ("the branch " + $b + " holds another change already, which a pull request may be open from and people may have reviewed: it is never pushed over. Close its pull request and delete the branch, then propose the change again")}')"
    return 0
  fi
  link=$(find_pr "$branch") || { failed=1; return 0; }
  if [ -z "$link" ]; then
    jq '{title, body}' "$tmp/one" >"$tmp/pr"
    if ! link=$(create_pr "$branch" "$tmp/pr"); then
      # Refused, as when one is open from the branch already (a run that
      # stopped after opening it, with a token the host can't say whose
      # it is): that one is the change's, whoever opened it, since it is
      # from Lapilli's branch in the repository itself, into BASE.
      link=$(find_pr "$branch" anyone) || { failed=1; return 0; }
      if [ -z "$link" ]; then
        failed=1
        return 0
      fi
      say "change $id: the pull request open from $branch already is taken as its own"
    fi
  fi
  if ! link_ok "$link"; then
    say "change $id: the host gave no link for its pull request"
    failed=1
    return 0
  fi
  tell "$id" "$(jq -cn --arg link "$link" --argjson written "$written" '{state: "opened", link: $link} + (if $written then {written: $written} else {} end)')"
}

# in_render COMMAND: runs a person's render command in the clone made for
# it, with the render environment, a HOME of its own and no git settings of
# the job's: no token or credential of the job's is in it, and what it
# fetches is what the repository names.
in_render() {
  mkdir -p "$tmp/render-home"
  (cd "$tmp/render" || exit 1
    with_environment "$1" HOME="$tmp/render-home" REPO="$tmp/render" GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GIT_TERMINAL_PROMPT=0)
}

# render_all DIR: what each environment renders now, into DIR/N.
render_all() {
  mkdir -p "$1"
  ra_i=1
  while [ "$ra_i" -le "$envs" ]; do
    if ! in_render "$(render_of "$ra_i")" >"$1/$ra_i" 2>"$tmp/render.log"; then
      say "RENDER failed (environment $ra_i): $(tail -c 2000 "$tmp/render.log" | jq -Rsc .)"
      return 1
    fi
    ra_i=$((ra_i + 1))
  done
}

# no_links: whether the clone the renders run in holds no symbolic link,
# which a render could follow to any file the job can read. Where one is,
# is said in the job's log alone.
no_links() {
  l=$(find "$tmp/render" -type l | head -n 1)
  [ -n "$l" ] || return 0
  say "change $id: a symbolic link ${1}: ${l#"$tmp/render/"}"
  return 2
}

# prepare_render makes the clone the renders run in and renders BASE, once
# a run; 2 when a symbolic link keeps it from being rendered.
prepare_render() {
  [ ! -d "$tmp/before" ] || return 0
  rm -rf "$tmp/render"
  git clone --quiet --branch "$BASE" -- "$work" "$tmp/render" || return 1
  no_links "in the repository" || return 2
  if [ -n "${RENDER_PREPARE:-}" ]; then
    if ! in_render "$RENDER_PREPARE" >"$tmp/render.log" 2>&1; then
      say "RENDER_PREPARE failed: $(tail -c 2000 "$tmp/render.log" | jq -Rsc .)"
      return 1
    fi
    no_links "left by RENDER_PREPARE" || return 2
  fi
  if ! render_all "$tmp/before.new"; then
    rm -rf "$tmp/before.new"
    return 1
  fi
  mv "$tmp/before.new" "$tmp/before"
}

# refused FILE: tells Lapilli the change failed, for the reason in FILE.
refused() {
  tell "$id" "$(head -c 470 "$1" | jq -Rsc '{state: "failed", reason: (gsub("\\s+"; " ") | sub(" $"; "") + ". Make the change where it is written")}')"
}

# input FILE: writes what lapilli rendered reads into FILE.
input() {
  jq -c '.rendered' "$tmp/one" >"$tmp/change"
  : >"$tmp/envs"
  in_i=1
  while [ "$in_i" -le "$envs" ]; do
    name=
    [ -n "${RENDER:-}" ] || name=$in_i
    jq -cn --arg name "$name" --arg values "$(values_of "$in_i")" --arg before "$tmp/before/$in_i" --arg after "$tmp/after/$in_i" \
      '{name: $name, values: [$values | splits("[ \t\n]+") | select(. != "")], before: $before, after: $after}' >>"$tmp/envs"
    in_i=$((in_i + 1))
  done
  jq -n --slurpfile change "$tmp/change" --slurpfile envs "$tmp/envs" --arg repo "$work" \
    --argjson add "${RENDER_VALUES_ADD:-false}" --argjson shared "${RENDER_SHARED:-false}" \
    --arg templates "${RENDER_TEMPLATES:-}" --argjson tshared "${RENDER_TEMPLATES_SHARED:-false}" \
    '{change: $change[0], repo: $repo, envs: $envs, add: $add, shared: $shared,
      templates: [$templates | splits("[ \t\n]+") | select(. != "")], templates_shared: $tshared}' >"$1"
}

# values_file PATH: whether PATH, which lapilli picked, is one of
# RENDER_VALUES or RENDER_PATCHES, tracked, under RULES_PATHS and a file a change may be
# written to.
values_file() {
  vf_named=
  vf_i=1
  while [ "$vf_i" -le "$envs" ]; do
    vf_list=$(values_of "$vf_i")
    set -f
    for v in $vf_list; do
      [ "$v" != "$1" ] || vf_named=1
    done
    set +f
    vf_i=$((vf_i + 1))
  done
  [ -n "$vf_named" ] || return 1
  tracked_yaml "$1"
}

# template_file PATH: whether PATH, the template lapilli found the rule in,
# is one of RENDER_TEMPLATES and, as values_file's, a file a change may be
# written to.
template_file() {
  tf_named=
  set -f
  for v in ${RENDER_TEMPLATES:-}; do
    [ "$v" != "$1" ] || tf_named=1
  done
  set +f
  [ -n "$tf_named" ] || return 1
  tracked_yaml "$1"
}

# tracked_yaml PATH: whether PATH is a tracked *.yml or *.yaml file under
# RULES_PATHS that a change may be written to, not a link.
tracked_yaml() {
  case $(printf '%s' "$1" | tr '[:upper:]' '[:lower:]') in *.yml | *.yaml) ;; *) return 1 ;; esac
  vf_line=$(git -C "$work" -c core.quotePath=false ls-files -s -- ":(literal)$1")
  [ -n "$vf_line" ] && [ "${vf_line#*	}" = "$1" ] || return 1
  in_rules "$1" && writable "$1" "${vf_line%% *}" && [ -f "$work/$1" ] && [ ! -L "$work/$1" ]
}

# render_with FILE NEW: what each environment renders with NEW as FILE,
# into $tmp/after; FILE is put back.
render_with() {
  rm -rf "$tmp/after"
  rm -f "$tmp/render/$1"
  cp "$2" "$tmp/render/$1"
  rw=0
  render_all "$tmp/after" || rw=1
  rm -f "$tmp/render/$1"
  cp "$work/$1" "$tmp/render/$1"
  return "$rw"
}

# not_writable FILE [VARIABLE]: says why FILE, which lapilli picked, isn't
# written to.
not_writable() {
  printf '%s is not a file a change is written to: one of %s, tracked, under RULES_PATHS, named *.yml or *.yaml, not executable, and not what a CI system runs' "$1" "${2:-$files_var}" >"$tmp/why"
  refused "$tmp/why"
}

# helm_change writes the value into the values file the rule's template
# reads it from, leaving the file in $tmp/values, where it is in $tmp/plan
# and what renders otherwise in $tmp/check; 1 when there is nothing to push.
helm_change() {
  rc=0
  rendering rendered plan --input "$tmp/input" >"$tmp/plan" || rc=$?
  case $rc in
    0) ;;
    3)
      # A for no values key holds may be written in a template, where that
      # is asked for.
      if [ -n "${RENDER_TEMPLATES:-}" ] && [ "$(jq -r '.rendered.field' "$tmp/one")" = for ]; then
        template_change
        return
      fi
      refused "$tmp/plan"
      return 1
      ;;
    *) failed=1; return 1 ;;
  esac
  vfile=$(jq -r '.file' "$tmp/plan")
  if ! values_file "$vfile"; then
    not_writable "$vfile"
    return 1
  fi
  cp "$work/$vfile" "$tmp/values"
  # A rule held as data in the values: lapilli has written it already.
  if [ "$(jq -r 'has("content")' "$tmp/plan")" = true ]; then
    jq -j '.content' "$tmp/plan" >"$tmp/values"
    helm_checked
    return
  fi
  add=
  [ "$(jq -r '.added' "$tmp/plan")" != true ] || add=--add
  rc=0
  # shellcheck disable=SC2086 # --add or nothing
  rendering edit-values --kind "$(jq -r '.kind' "$tmp/plan")" $add "$tmp/values" "$(jq -r '.key' "$tmp/plan")" \
    "$(jq -r '.value' "$tmp/plan")" >"$tmp/why" || rc=$?
  case $rc in
    0) ;;
    3) refused "$tmp/why"; return 1 ;;
    *) failed=1; return 1 ;;
  esac
  helm_checked
}

# helm_checked renders with $tmp/values as $vfile and holds it to what
# renders without.
helm_checked() {
  render_with "$vfile" "$tmp/values" || { failed=1; return 1; }
  rc=0
  rendering rendered check --input "$tmp/input" >"$tmp/check" || rc=$?
  case $rc in
    0) ;;
    3) refused "$tmp/check"; return 1 ;;
    *) failed=1; return 1 ;;
  esac
}

# untold FILE: why no line of a template is written, or, when the for is
# traced to a values key, what would add it.
untold() {
  if grep -q 'RENDER_VALUES_ADD=true' "$tmp/untraced"; then refused "$tmp/untraced"; else refused "$1"; fi
}

# template_change writes a for written as text in one of RENDER_TEMPLATES:
# the template is rendered with a duration of its own on each line that
# writes the rule's, the render says which line the rule reads, and that line
# alone is written, then held to the render without it. It leaves what
# helm_change leaves, the template as $vfile. A key the for is traced to that
# no values file sets is what is told of when no line is found either.
template_change() {
  cp "$tmp/plan" "$tmp/untraced"
  rc=0
  rendering rendered probe --input "$tmp/input" >"$tmp/probe" || rc=$?
  case $rc in
    0) ;;
    3) untold "$tmp/probe"; return 1 ;;
    *) failed=1; return 1 ;;
  esac
  vfile=$(jq -r '.file' "$tmp/probe")
  if ! template_file "$vfile"; then
    not_writable "$vfile" RENDER_TEMPLATES
    return 1
  fi
  jq -j '.content' "$tmp/probe" >"$tmp/values"
  render_with "$vfile" "$tmp/values" || { failed=1; return 1; }
  rc=0
  rendering rendered line --input "$tmp/input" >"$tmp/plan" || rc=$?
  case $rc in
    0) ;;
    3) untold "$tmp/plan"; return 1 ;;
    *) failed=1; return 1 ;;
  esac
  [ "$(jq -r '.file' "$tmp/plan")" = "$vfile" ] || { failed=1; return 1; }
  jq -j '.content' "$tmp/plan" >"$tmp/values"
  jq '.literal = true' "$tmp/input" >"$tmp/input.literal"
  mv "$tmp/input.literal" "$tmp/input"
  helm_checked
}

# kustomize_change is helm_change for Kustomize, which doesn't say where a
# line it builds came from: each place of RENDER_PATCHES that writes the
# field is tried, and the one the build takes, alone, is written.
kustomize_change() {
  rc=0
  rendering rendered places --input "$tmp/input" >"$tmp/places" || rc=$?
  case $rc in
    0) ;;
    3) refused "$tmp/places"; return 1 ;;
    *) failed=1; return 1 ;;
  esac
  places=$(jq '.candidates | length' "$tmp/places")
  k=0
  passed=0
  : >"$tmp/why"
  while [ "$k" -lt "$places" ]; do
    vfile=$(jq -r ".candidates[$k].file" "$tmp/places")
    if ! values_file "$vfile"; then
      not_writable "$vfile"
      return 1
    fi
    jq -j ".candidates[$k].content" "$tmp/places" >"$tmp/place"
    render_with "$vfile" "$tmp/place" || { failed=1; return 1; }
    rc=0
    rendering rendered check --input "$tmp/input" >"$tmp/check.one" || rc=$?
    case $rc in
      0)
        passed=$((passed + 1))
        cp "$tmp/place" "$tmp/values"
        cp "$tmp/check.one" "$tmp/check"
        jq -c ".candidates[$k] | {file, key, line}" "$tmp/places" >"$tmp/plan"
        ;;
      # Why none passes: what a place would break says more than one that
      # changes nothing.
      3) if [ ! -s "$tmp/why" ] || grep -q 'changes nothing' "$tmp/why"; then cp "$tmp/check.one" "$tmp/why"; fi ;;
      *) failed=1; return 1 ;;
    esac
    k=$((k + 1))
  done
  case $passed in
    1) vfile=$(jq -r '.file' "$tmp/plan") ;;
    0) refused "$tmp/why"; return 1 ;;
    *)
      printf '%s places of RENDER_PATCHES each set the value alone, so which to write is not known' "$passed" >"$tmp/why"
      refused "$tmp/why"
      return 1
      ;;
  esac
}

# render_change writes a for or a threshold of a rule rendered from a
# template into the file it is read from, holds what renders with it to what
# renders without, and opens its pull request.
render_change() {
  git -C "$work" checkout --quiet "$BASE"
  rp=0
  prepare_render || rp=$?
  case $rp in
    0) ;;
    2)
      printf '%s' "the repository, as RENDER would read it, holds a symbolic link, which could lead to any file the job can read: nothing is rendered (the job's log says where)" >"$tmp/why"
      refused "$tmp/why"
      return 0
      ;;
    *) failed=1; return 0 ;;
  esac
  input "$tmp/input" || { failed=1; return 0; }
  if [ -n "$kustomize" ]; then
    kustomize_change || return 0
  else
    helm_change || return 0
  fi
  written=$(jq -c --slurpfile check "$tmp/check" \
    '{file, key, template, line, added, shared: [$check[0].changed[] | select(.other) | .env] | unique}' "$tmp/plan")
  # The description says where it was written and what renders otherwise;
  # the commit's message too, but for the diff.
  # The names of the other rules a template's line sets are the render's:
  # each is a code span on a line of its own, and past what a description can
  # take, as are their diffs, how many more are said.
  jq --slurpfile w "$tmp/plan" --slurpfile check "$tmp/check" '
    def code: "`" + gsub("`"; "") + "`";
    def named: .[0:200] | gsub("`"; "") | gsub("[[:cntrl:]]"; " ") | if . == "" then "(none)" else . end | "`" + . + "`";
    # fit($most): the strings of a list from its first while they are $most
    # characters together at most.
    def fit($most): reduce .[] as $s ({kept: [], size: 0, full: false};
      if .full or .size + ($s | length) > $most then .full = true
      else .kept += [$s] | .size += ($s | length) end) | .kept;
    ($check[0].rules // []) as $rules |
    .said = (.body + "\n\nWritten to " + ($w[0].file | code) +
      (if $w[0].literal then ", line " else ", at " + ($w[0].key | code) +
        (if $w[0].template then ", which " + ($w[0].template | code) + " reads at line " else ", line " end) end) +
      ($w[0].line | tostring) + "." +
      (if $w[0].added then " No values file set the key before: it is added." else "" end) +
      ([$check[0].changed[] | select(.other) | .env] | unique | if length > 0 then
        " It changes the rule in other environments too: " + join(", ") + "." else "" end) +
      (if ($rules | length) == 0 then "" else
        ([$rules[] | "- " + (.name | named) + " in " + (.group | named) + "\n"] | fit(20000)) as $names |
        "\n\nThis line sets the for of " + ($rules | length | tostring) + " other rule" + (if ($rules | length) == 1 then "" else "s" end) + " too:\n\n" + ($names | join("")) +
        (if ($names | length) < ($rules | length) then "- and " + (($rules | length) - ($names | length) | tostring) + " more\n" else "" end)
      end)) |
    [$check[0].changed[] |
      "\n" + (if .env != "" then "Environment " + .env + ":\n\n" else "" end) +
      "~~~~~~~~~~diff\n" + (.diff | gsub("~~~~~~~~~~"; "~")) + "~~~~~~~~~~\n"] as $diffs |
    (if $w[0].literal then $diffs | fit(20000) else $diffs end) as $shown |
    .diffs = "\n\nAs rendered:\n" + ($shown | join("")) +
      (if ($shown | length) < ($diffs | length) then "\nAnd " + (($diffs | length) - ($shown | length) | tostring) + " more, changed the same way.\n" else "" end)' "$tmp/one" >"$tmp/said"
  jq '.body = .said' "$tmp/said" >"$tmp/one"
  pushed=$((pushed + 1))
  commit_change "$vfile" "$tmp/values"
  jq '.body = .said + .diffs' "$tmp/said" >"$tmp/one"
  publish
}

main() {
  failed=0
  pushed=0
  left=0
  code=$(lapilli GET /api/v1/changes)
  case $code in
    2??) ;;
    *) say "Lapilli didn't give its changes ($code): $(shown "$out")"; exit 1 ;;
  esac
  jq -e '.changes | type == "array"' "$out" >/dev/null 2>&1 || {
    say 'Lapilli gave something other than a list of changes'
    exit 1
  }
  cp "$out" "$tmp/changes"
  work=$tmp/clone
  cloned=
  n=$(jq '.changes | length' "$tmp/changes")
  i=0
  while [ "$i" -lt "$n" ]; do
    jq -c ".changes[$i]" "$tmp/changes" >"$tmp/one"
    i=$((i + 1))
    id=$(jq -r '.id' "$tmp/one")
    case $id in *[!0-9]* | '') say "a change has no id: $(jq -c '.id' "$tmp/one")"; failed=1; continue ;; esac
    state=$(jq -r '.state' "$tmp/one")
    case $state in
      opened)
        link=$(jq -r '.link // ""' "$tmp/one")
        num=${link##*/}
        case $num in *[!0-9]* | '') say "change $id: its link doesn't end in a pull request's number"; failed=1; continue ;; esac
        became tell "$num" || { failed=1; continue; }
        case $st in
          merged) tell "$id" '{"state":"merged"}' ;;
          closed) tell "$id" '{"state":"closed"}' ;;
        esac
        continue
        ;;
      ready) ;;
      *) continue ;;
    esac
    if [ "$pushed" -ge "$MAX_CHANGES" ]; then
      left=$((left + 1))
      continue
    fi
    ledger=$(jq -r '.ledger // ""' "$tmp/one")
    case $ledger in
      '') branch=lapilli/proposal-$id ;;
      *[!0-9a-f]*) say "change $id: its ledger isn't one: $(jq -c '.ledger' "$tmp/one")"; failed=1; continue ;;
      *) branch=lapilli/$ledger/proposal-$id ;;
    esac
    if [ ${#ledger} -gt 32 ]; then
      say "change $id: its ledger isn't one: $(jq -c '.ledger' "$tmp/one")"
      failed=1
      continue
    fi
    if [ -z "$cloned" ]; then
      git clone --quiet --branch "$BASE" -- "$CLONE" "$work"
      cloned=1
    fi
    want=$(jq -r '.doc_hash' "$tmp/one")
    case $want in *[!0-9a-f]* | '') say "change $id: no hash to find its file by"; failed=1; continue ;; esac
    # The tracked files, links left out: one could lead anywhere. Only a
    # file of alert rules may be written: one whose hash is the document's
    # but isn't (a script, a CI system's file, one that runs) is never
    # taken, and in it only the rules may change.
    found=
    many=
    unfit=
    git -C "$work" checkout --quiet "$BASE"
    git -C "$work" -c core.quotePath=false ls-files -s >"$tmp/files"
    while IFS= read -r line; do
      mode=${line%% *}
      path=${line#*	}
      [ "$mode" = 120000 ] && continue
      [ -f "$work/$path" ] || continue
      in_rules "$path" || continue
      [ "$(sha256 "$work/$path")" = "$want" ] || continue
      if writable "$path" "$mode" && rule_file "$work/$path" "$path"; then
        if [ -n "$found" ]; then many=1; fi
        found=$path
      else
        unfit=1
      fi
    done <"$tmp/files"
    if [ -n "$many" ]; then
      tell "$id" '{"state":"failed","reason":"more than one file in the repository is the document the rule was read from: make the change by hand"}'
      continue
    fi
    if [ -z "$found" ] && [ -n "$unfit" ]; then
      tell "$id" '{"state":"failed","reason":"the file in the repository that is the document the rule was read from is not one a change is written to: a file of alert rules (a Prometheus rule file, a Grafana provisioning file, a PrometheusRule or a ConfigMap of rules, beside other documents or not), each document in it read one way only, named *.yml, *.yaml, *.json or *.rules, not executable, and not what a CI system runs. Make the change by hand"}'
      continue
    fi
    if [ -z "$found" ] && [ "$envs" -gt 0 ] && [ "$(jq -r '.rendered | type' "$tmp/one")" = object ]; then
      render_change
      continue
    fi
    if [ -z "$found" ]; then
      tell "$id" '{"state":"failed","reason":"no file in the repository under RULES_PATHS is the document the rule was read from (rules rendered from a chart, or read back from a cluster): make the change where it is written; its diff is on the proposal'"'"'s page"}'
      continue
    fi
    jq -j '.document' "$tmp/one" >"$tmp/document"
    if cmp -s "$tmp/document" "$work/$found"; then
      tell "$id" '{"state":"failed","reason":"the change Lapilli wrote changes nothing in the file: nothing was pushed"}'
      continue
    fi
    if ! fits "$work/$found" "$tmp/document" "$found"; then
      tell "$id" '{"state":"failed","reason":"the change Lapilli wrote changes more than the alert rules in the file: only a rule file'"'"'s groups, a PrometheusRule'"'"'s spec or a rule file in a ConfigMap'"'"'s data may change, every other line and document as it was. Nothing was pushed"}'
      continue
    fi
    pushed=$((pushed + 1))
    written=null
    commit_change "$found" "$tmp/document"
    publish
  done
  drafts
  if [ "$left" -gt 0 ]; then
    say "$left changes ready are left for the next run: a run pushes $MAX_CHANGES branches at most (MAX_CHANGES)"
  fi
  [ "$failed" = 0 ]
}

# drafts opens a pull request to EXPECT for each draft of expectations
# accepted in Lapilli and ready, and tells Lapilli which of those open
# were merged or closed. Without EXPECT they wait, said once a run.
drafts() {
  m=$(jq '.expectations // [] | if type == "array" then length else -1 end' "$tmp/changes")
  case $m in
    -1) say 'Lapilli gave something other than a list of drafts of expectations'; failed=1; return ;;
    0) return ;;
  esac
  if [ -z "${EXPECT:-}" ]; then
    say "$m drafts of expectations accepted in Lapilli wait: give EXPECT, the expectations file lapilli serve's --expect is made from"
    return
  fi
  j=0
  while [ "$j" -lt "$m" ]; do
    jq -c ".expectations[$j]" "$tmp/changes" >"$tmp/one"
    j=$((j + 1))
    id=$(jq -r '.id' "$tmp/one")
    case $id in *[!0-9]* | '') say "a draft of expectations has no id: $(jq -c '.id' "$tmp/one")"; failed=1; continue ;; esac
    state=$(jq -r '.state' "$tmp/one")
    case $state in
      opened)
        link=$(jq -r '.link // ""' "$tmp/one")
        num=${link##*/}
        case $num in *[!0-9]* | '') say "draft $id: its link doesn't end in a pull request's number"; failed=1; continue ;; esac
        became tell_draft "$num" || { failed=1; continue; }
        case $st in
          merged) tell_draft "$id" '{"state":"merged"}' ;;
          closed) tell_draft "$id" '{"state":"closed"}' ;;
        esac
        continue
        ;;
      ready) ;;
      *) continue ;;
    esac
    if [ "$pushed" -ge "$MAX_CHANGES" ]; then
      left=$((left + 1))
      continue
    fi
    ledger=$(jq -r '.ledger // ""' "$tmp/one")
    case $ledger in
      '' | *[!0-9a-f]*) say "draft $id: its ledger isn't one: $(jq -c '.ledger' "$tmp/one")"; failed=1; continue ;;
    esac
    if [ ${#ledger} -gt 32 ]; then
      say "draft $id: its ledger isn't one: $(jq -c '.ledger' "$tmp/one")"
      failed=1
      continue
    fi
    branch=lapilli/$ledger/expectations-$id
    if [ -z "$cloned" ]; then
      git clone --quiet --branch "$BASE" -- "$CLONE" "$work"
      cloned=1
    fi
    want=$(jq -r '.doc_hash' "$tmp/one")
    case $want in *[!0-9a-f]* | '') say "draft $id: no hash to find its file by"; failed=1; continue ;; esac
    git -C "$work" checkout --quiet "$BASE"
    line=$(git -C "$work" -c core.quotePath=false ls-files -s -- "$EXPECT")
    mode=${line%% *}
    if [ -z "$line" ] || [ "${line#*	}" != "$EXPECT" ] || ! writable "$EXPECT" "$mode" || ! expect_doc "$work/$EXPECT"; then
      tell_draft "$id" '{"state":"failed","reason":"EXPECT is not a file a draft is written to: a tracked expectations file, one document whose only key is expectations, named *.yml or *.yaml, not executable, and not what a CI system runs. Take the draft in by hand; its page gives the file"}'
      continue
    fi
    if ! same_doc "$work/$EXPECT" "$want"; then
      tell_draft "$id" '{"state":"failed","reason":"EXPECT in the repository is not the expectations file lapilli serve read when the draft was accepted: it changed since, or lapilli serve reads another. Take the draft in by hand; its page gives the file"}'
      continue
    fi
    jq -j '.document' "$tmp/one" >"$tmp/document"
    if cmp -s "$tmp/document" "$work/$EXPECT"; then
      tell_draft "$id" '{"state":"failed","reason":"the draft changes nothing in the expectations file: nothing was pushed"}'
      continue
    fi
    if ! expect_doc "$tmp/document"; then
      tell_draft "$id" '{"state":"failed","reason":"what Lapilli wrote is not an expectations file, one document whose only key is expectations: nothing was pushed"}'
      continue
    fi
    pushed=$((pushed + 1))
    git -C "$work" checkout --quiet -B "$branch" "$BASE"
    cp "$tmp/document" "$work/$EXPECT"
    jq -r '.title' "$tmp/one" >"$tmp/msg"
    printf '\n' >>"$tmp/msg"
    jq -r '.body' "$tmp/one" >>"$tmp/msg"
    footer
    git -C "$work" add -- "$EXPECT"
    git -C "$work" -c user.name="${GIT_NAME:-Lapilli}" -c user.email="${GIT_EMAIL:-lapilli@localhost}" \
      commit --quiet --no-verify -F "$tmp/msg"
    if command -v push_change >/dev/null 2>&1; then
      offer tell_draft null
      continue
    fi
    # As a rule's change: pushed only where there is no such branch, never
    # over one a pull request people reviewed may be from.
    mine=$(git -C "$work" rev-parse 'HEAD^{tree}')
    there=$(on_remote "$branch") || { failed=1; continue; }
    if [ -z "$there" ]; then
      if ! git -C "$work" push --quiet --force-with-lease="refs/heads/$branch:" origin "HEAD:refs/heads/$branch"; then
        say "draft $id: $branch wasn't pushed"
        failed=1
        continue
      fi
    elif [ "$there" != "$mine" ]; then
      tell_draft "$id" "$(jq -cn --arg b "$branch" '{state: "failed", reason: ("the branch " + $b + " holds another change already, which a pull request may be open from: it is never pushed over")}')"
      continue
    fi
    link=$(find_pr "$branch") || { failed=1; continue; }
    if [ -z "$link" ]; then
      jq '{title, body}' "$tmp/one" >"$tmp/pr"
      if ! link=$(create_pr "$branch" "$tmp/pr"); then
        link=$(find_pr "$branch" anyone) || { failed=1; continue; }
        if [ -z "$link" ]; then
          failed=1
          continue
        fi
      fi
    fi
    if ! link_ok "$link"; then
      say "draft $id: the host gave no link for its pull request"
      failed=1
      continue
    fi
    tell_draft "$id" "$(jq -cn --arg link "$link" '{state: "opened", link: $link}')"
  done
}
