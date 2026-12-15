#!/bin/sh
# Writes the versions of rule files that git keeps, as lapilli's
# --rules-history reads them: one directory each, named by when it took
# effect, holding the files as they stood then. A first lapilli serve start
# then replays each day of its backfill with that day's rules.
#
#   REPO    a clone with its history (default: the directory this runs in)
#   PATHS   the rule files or directories in it, space-separated, as
#           --rules reads them: alerts/ or rules/shop.yaml
#   SINCE   from when: 2026-10-06 (the start of that day, in UTC) or
#           2026-10-06T00:00:00Z. The rules as they stood then are written
#           too, from the commit that last changed them before then
#   OUT     the directory to write, which must not exist yet or be empty
#   RENDER  optional: a command that writes the rules on its stdout, run in
#           each commit's files, for rules rendered from a chart:
#           RENDER='helm template monitoring charts/monitoring', or from a
#           Kustomize overlay: RENDER='kustomize build overlays/prod'. What
#           else it writes (Deployments, Services) lapilli passes over, and
#           --rules-select keeps only labelled rules
#   RENDER_PREPARE
#           optional: a command run in each commit's files before RENDER,
#           for what a commit lacks, such as a chart's dependencies that
#           older commits don't vendor: 'helm dependency build
#           charts/monitoring' (with 'helm repo add' first for a chart
#           repository; Chart.lock pins the versions). Its output is shown,
#           not taken as rules. Both run with REPO the clone's full path,
#           a HOME of their own and, of the environment, PATH, TMPDIR, the
#           locale, proxy and CA settings and Helm's own directories (what
#           "helm repo add" and "helm registry login" kept there) alone
#   RENDER_ENV
#           names of more environment variables RENDER and RENDER_PREPARE
#           are given, space-separated, such as a private chart registry's
#           login; never TOKEN_FILE
#   UNRENDERED
#           what to do with a commit that can't be rendered, or read: git
#           can't read it, RENDER_PREPARE or RENDER fails, RENDER writes
#           nothing, it holds a symbolic link, or its files are more than
#           MAX_TREE_FILES or MAX_TREE_BYTES. fail (the default) writes
#           nothing and says which; skip passes it over, saying which and
#           why, and the version before stays in effect until the next
#           commit that renders
#   MAX     the most versions written (default 500): commits, or with
#           DEPLOYS the deploys that changed the rules
#   MAX_TREE_FILES, MAX_TREE_BYTES
#           the most files, and bytes, a commit is read with (default 20000
#           and 268435456, 256 MiB): with RENDER, all of the commit's
#           files; without, those PATHS names. What git keeps once can be
#           named many times in a tree, and be far more once written out
#   DEPLOYS optional: a file of the revisions deployed and when, "REVISION
#           TIME" a line, as argocd.sh and flux.sh write it. The versions
#           are then the rules each deploy put in place, named by when: when
#           they reached Prometheus, not when they were committed
#   AFTER   optional, as follow.sh gives it: a commit; only the commits on
#           the branch after it are written, each named after SINCE, the
#           time of the version it wrote. With none, it says so, writes
#           nothing and succeeds. If the branch was rewritten since, from
#           where the two parted
#   LATE    with AFTER, seconds (default 360): a commit is named no earlier
#           than when the clone's branch first held it, by the branch's
#           reflog, less LATE, the time between fetches and a margin. A
#           commit dated back, by its committer's clock or because it waited
#           in a branch, takes effect when it was fetched, not days before
#   FOLLOWING
#           1, as follow.sh gives it (and AFTER implies): never stop on a
#           commit. One that can't be rendered is passed over, saying why,
#           whatever UNRENDERED says; one dated after now is named now; and
#           of more than MAX, the newest MAX are written
#
# Each version holds .commit, the full name of the commit it is (a hidden
# file holding no rules, which lapilli passes over), for follow.sh to go on
# from.
#
# A version is named by its commit's time, in UTC: for a merge, the merge's,
# as only the commits on the branch are taken (git log --first-parent). A
# commit's time is what its committer's clock said, so each version is
# named at least a second after the one before it: one dated back can't
# reorder them. A commit with a symbolic link among the files read (with
# RENDER, anywhere in it, and again after RENDER_PREPARE) can't be read: a
# link could lead to any file this can read. A commit is read as it is:
# git runs with no configuration but the clone's (GIT_CONFIG_NOSYSTEM,
# GIT_CONFIG_GLOBAL=/dev/null: an image's own, such as one turning Git LFS
# on, isn't taken), and the commit's .gitattributes don't change what is
# read (export-ignore, export-subst, filters). RENDER and RENDER_PREPARE
# are given only what RENDER's lines above say and a HOME of their own, kept
# from one commit to the next (what Helm caches there is fetched once): not
# the token the clone was made with, nor other credentials. It reads
# the clone and changes nothing in it. Nothing is written to OUT until
# every version has been: what fails leaves OUT as it was.
#
# With DEPLOYS, the deploys are walked in time, from the last at or before
# SINCE (the rules in effect then) on: each that changed the rules from
# what the deploy before it put in place is a version, a rollback too, and
# commits deployed together are one, the others never in effect. A deploy
# is never dated before its revision's commit (a Flux snapshot brought back
# by a revert keeps its first time). With no deploy at or before SINCE,
# the rules as they stood then are the commit's, as without DEPLOYS. A
# revision is taken only as the commit whose full name starts with it,
# found among the clone's objects, not its refs: a tag or a branch named
# like it isn't it, and two commits that start alike are passed over. A
# deploy that changed nothing (Flux before 2.7 writes one each reconcile)
# isn't a version, and MAX doesn't count it.
#
#   REPO=~/src/monitoring PATHS=alerts/ SINCE=2026-10-06 OUT=/tmp/history ./git.sh
#   lapilli serve --rules ~/src/monitoring/alerts --rules-history /tmp/history ...
set -eu
say() { printf 'git.sh: %s\n' "$*" >&2; }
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
# What RENDER is never given, though RENDER_ENV names it: the file of the
# token the clone was made with, and the recipes' and the CIs' tokens.
RENDER_NEVER="$RENDER_TOKENS TOKEN_FILE"
# git as the clone has it, nothing more.
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null GIT_ATTR_NOSYSTEM=1
repo=${REPO:-.}
: "${PATHS:?the rule files or directories, such as alerts/}"
: "${SINCE:?from when, such as 2026-10-06}"
: "${OUT:?the directory to write}"
max=${MAX:-500}
case $max in *[!0-9]* | '' | 0) say "MAX $max: want a number of commits"; exit 1 ;; esac
unrendered=${UNRENDERED:-fail}
case $unrendered in
  fail | skip) ;;
  *) say "UNRENDERED $unrendered: want fail or skip"; exit 1 ;;
esac
following=
[ -z "${FOLLOWING:-}" ] && [ -z "${AFTER:-}" ] || following=1
late=${LATE:-360}
tree_files=${MAX_TREE_FILES:-20000}
tree_bytes=${MAX_TREE_BYTES:-268435456}
for n in "LATE $late" "MAX_TREE_FILES $tree_files" "MAX_TREE_BYTES $tree_bytes"; do
  case ${n#* } in *[!0-9]* | '') say "$n: want a number"; exit 1 ;; esac
done
[ -z "${RENDER:-}" ] || render_names
if [ -n "${RENDER_PREPARE:-}" ] && [ -z "${RENDER:-}" ]; then
  say "RENDER_PREPARE prepares each commit's files for RENDER: give RENDER too"
  exit 1
fi
# grep reads lines: a second line could carry anything past it.
c=$SINCE
case $SINCE in *[!0-9TZ:+-]* | '') c=x ;; esac
if ! printf '%s' "$c" | grep -Eq '^[0-9]{4}-[0-9]{2}-[0-9]{2}(T[0-9]{2}:[0-9]{2}(:[0-9]{2})?(Z|[+-][0-9]{2}:[0-9]{2}))?$'; then
  say "SINCE $SINCE: want a date or a time, such as 2026-10-06 or 2026-10-06T00:00:00Z"
  exit 1
fi
# A date is the start of that day, in UTC: git would read it at the time of
# day it is now, where this runs.
case $SINCE in
  ????-??-??) SINCE=${SINCE}T00:00:00Z ;;
esac
for p in $PATHS; do
  # Paths in the clone, as git names them: nothing outside it, no options.
  case $p in
    -* | /* | *[!A-Za-z0-9._/-]*) say "PATHS: $p isn't a path in the clone"; exit 1 ;;
  esac
  case /$p/ in */../*) say "PATHS: $p isn't a path in the clone"; exit 1 ;; esac
done
if [ -e "$OUT" ] && [ -n "$(ls -A "$OUT")" ]; then
  say "OUT $OUT holds something: give a new or empty directory"
  exit 1
fi
if [ "$(git -C "$repo" rev-parse --is-inside-work-tree 2>/dev/null)" != true ]; then
  say "REPO $repo isn't a git clone"
  exit 1
fi
after=
if [ -n "${AFTER:-}" ]; then
  if [ -n "${DEPLOYS:-}" ]; then
    say "AFTER goes on from a commit, and DEPLOYS names versions by deploys: give one"
    exit 1
  fi
  # Checked before git sees it: a commit's name, not an option or a ref.
  case $AFTER in *[!0-9a-f]* | '') c= ;; *) c=$AFTER ;; esac
  if [ "${#c}" -lt 7 ] || [ "${#c}" -gt 64 ] || ! after=$(git -C "$repo" rev-parse --verify -q "$c^{commit}"); then
    say "AFTER $AFTER isn't a commit in the clone"
    exit 1
  fi
  if [ "$(git -C "$repo" rev-parse --is-shallow-repository)" = true ]; then
    say "REPO $repo is a shallow clone, with no history to go on from AFTER: clone it whole"
    exit 1
  fi
  # A branch rewritten since: AFTER..HEAD is the commits since where the
  # two parted.
  if ! git -C "$repo" merge-base --is-ancestor "$after" HEAD; then
    if ! base=$(git -C "$repo" merge-base "$after" HEAD); then
      say "AFTER $AFTER shares no history with the branch"
      exit 1
    fi
    say "AFTER $AFTER isn't on the branch any more (it was rewritten): the commits since where they parted, $base, are written"
  fi
fi
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' INT TERM HUP
mkdir "$tmp/out" "$tmp/home" "$tmp/empty"
# fetched: each commit the clone's branch came to hold after the oldest of
# its last 200 reflog entries (the clone, or the oldest kept), and when it
# first did: what fetching wrote, which RENDER, without write access to the
# clone, can't. Read only with AFTER, following.
: >"$tmp/fetched"
if [ -n "$after" ] && ref=$(git -C "$repo" symbolic-ref -q HEAD); then
  git -C "$repo" log -g -n 200 --date=unix --format='%H %gd' "$ref" 2>/dev/null |
    sed -n 's/^\([0-9a-f]*\) .*@{\([0-9]*\)}$/\1 \2/p' | awk '{ l[NR] = $0 } END { for (i = NR; i > 0; i--) print l[i] }' >"$tmp/reflog"
  was=
  while read -r sha at; do
    if [ -n "$was" ]; then
      git -C "$repo" rev-list --first-parent "$was..$sha" 2>/dev/null | while read -r c; do
        grep -q "^$c " "$tmp/fetched" || printf '%s %s\n' "$c" "$at" >>"$tmp/fetched"
      done
    fi
    was=$sha
  done <"$tmp/reflog"
fi
# basic SECONDS: a time in UTC, in the basic form; date's flags for it
# differ between GNU and BusyBox (-d) and BSD (-r).
basic() { date -u -d "@$1" +%Y%m%dT%H%M%SZ 2>/dev/null || date -u -r "$1" +%Y%m%dT%H%M%SZ; }
prev=
now=$(date -u +%s)
skipped=0
# link DIR: the first symbolic link in DIR, if any.
link() { find "$1" -type l | head -n 1; }
# archive COMMIT DIR [PATH...]: the files of COMMIT (those PATHS name) into
# DIR, as the commit has them: with the attributes of an empty work tree
# and an empty index, run from it, so the commit's own .gitattributes (or
# a checkout's) don't leave a file out (export-ignore), rewrite one
# (export-subst) or run a filter on it.
gitdir=$(git -C "$repo" rev-parse --absolute-git-dir)
archive() {
  c=$1 d=$2
  shift 2
  (cd "$tmp/empty" && GIT_INDEX_FILE=$tmp/index git --git-dir="$gitdir" --work-tree=. archive --worktree-attributes --format=tar -o "$tmp/c.tar" "$c" -- "$@") &&
    tar -x -f "$tmp/c.tar" -C "$d"
}
# toobig COMMIT [PATH...]: why the files are too many or too large to read,
# by what git says of them, before any is written.
toobig() {
  c=$1
  shift
  git -C "$repo" ls-tree -r -l "$c" -- "$@" | awk -v files="$tree_files" -v bytes="$tree_bytes" '
    { n++; if ($4 != "-") s += $4 }
    END { if (n > files || s > bytes) printf "%d files of %d bytes, more than MAX_TREE_FILES (%d) or MAX_TREE_BYTES (%d)", n, s, files, bytes }'
}
# run COMMAND: RENDER or RENDER_PREPARE, in the commit's files, with the
# render environment and a HOME of its own; REPO is the clone, wherever this
# runs.
clone=$(cd "$repo" && pwd)
run() {
  (cd "$tmp/tree" && with_environment "$1" HOME="$tmp/home" REPO="$clone" GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GIT_ATTR_NOSYSTEM=1 GIT_TERMINAL_PROMPT=0)
}
# unrendered COMMIT NAME WHY: a commit that can't be rendered (or read),
# passed over with UNRENDERED=skip or following, or else the end.
what='read'
[ -z "${RENDER:-}" ] || what=rendered
unrendered() {
  rm -rf "${tmp:?}/out/$2"
  if [ "$unrendered" = skip ] || [ -n "$following" ]; then
    skipped=$((skipped + 1))
    say "$1 ($2) can't be $what: $3. Passed over: the version before stays in effect until the next"
    return
  fi
  say "$1 ($2) can't be $what: $3. Nothing is written; UNRENDERED=skip passes such a commit over"
  exit 1
}
# write COMMIT [SECONDS]: the files PATHS name as COMMIT left them, or what
# RENDER writes from them, into a directory named by its time: SECONDS, when
# it was deployed, or its commit's.
write() {
  # Its time, at least a second after the version before: kept here, not in
  # a $(...), whose assignments don't outlast it.
  t=${2:-$(git -C "$repo" log -1 --format=%ct "$1")}
  # A committer's clock can be wrong: a commit dated after now would name
  # every later version after it too, and lapilli passes those over.
  if [ "$t" -gt "$now" ] && [ -n "$following" ]; then
    say "$1 is dated after now ($(basic "$t")): a committer's clock was wrong; it is named now"
    t=$now
  elif [ "$t" -gt "$now" ]; then
    say "$1 is dated after now ($(basic "$t")): a committer's clock was wrong; nothing is written"
    exit 1
  fi
  # Not before the clone's branch first held it, less LATE: a commit dated
  # back takes effect when it was fetched.
  f=$(awk -v c="$1" -v now="$now" '$1 == c { print ($2 < now ? $2 : now); exit }' "$tmp/fetched")
  if [ -n "$f" ] && [ "$t" -lt $((f - late)) ]; then
    say "$1 is dated $(basic "$t"), before the branch held it ($(basic "$f")): it is named when it was fetched"
    t=$((f - late))
  fi
  if [ -n "$prev" ] && [ "$t" -le "$prev" ]; then
    t=$((prev + 1))
  fi
  prev=$t
  name=$(basic "$t")
  dir=$tmp/out/$name
  mkdir "$dir"
  if [ -n "${RENDER:-}" ]; then
    rm -rf "$tmp/tree"
    mkdir "$tmp/tree"
    # RENDER reads what it likes of the commit: a link anywhere in it could
    # lead to any file this can read, and end up in what it writes.
    if big=$(toobig "$1") && [ -n "$big" ]; then
      unrendered "$1" "$name" "its files are $big"
    elif ! archive "$1" "$tmp/tree"; then
      unrendered "$1" "$name" "git couldn't read it"
    elif l=$(link "$tmp/tree") && [ -n "$l" ]; then
      unrendered "$1" "$name" "it holds a symbolic link, ${l#"$tmp/tree/"}"
    # What prepares the files shows its output; only RENDER's is rules.
    elif [ -n "${RENDER_PREPARE:-}" ] && ! run "$RENDER_PREPARE" >&2; then
      unrendered "$1" "$name" "RENDER_PREPARE failed"
    elif l=$(link "$tmp/tree") && [ -n "$l" ]; then
      unrendered "$1" "$name" "RENDER_PREPARE left a symbolic link, ${l#"$tmp/tree/"}"
    elif ! run "$RENDER" >"$dir/rules.yaml"; then
      unrendered "$1" "$name" "RENDER failed"
    elif [ ! -s "$dir/rules.yaml" ]; then
      unrendered "$1" "$name" "RENDER wrote nothing"
    else
      git -C "$repo" rev-parse --verify "$1^{commit}" >"$dir/.commit"
    fi
    return
  fi
  there=
  for p in $PATHS; do
    if git -C "$repo" cat-file -e "$1:${p%/}" 2>/dev/null; then
      there="$there ${p%/}"
    fi
  done
  if [ -z "$there" ]; then
    # The rules weren't there then: nothing stood to replay.
    rmdir "$dir"
    say "$1 ($name) has none of PATHS: passed over"
    return
  fi
  # shellcheck disable=SC2086 # $there is the paths, one word each
  if big=$(toobig "$1" $there) && [ -n "$big" ]; then
    unrendered "$1" "$name" "the files PATHS names are $big"
  elif ! archive "$1" "$dir" $there; then
    unrendered "$1" "$name" "git couldn't read it"
  elif l=$(link "$dir") && [ -n "$l" ]; then
    unrendered "$1" "$name" "it holds a symbolic link among PATHS, ${l#"$dir/"}: a version is files, not links to elsewhere"
  else
    git -C "$repo" rev-parse --verify "$1^{commit}" >"$dir/.commit"
  fi
}
# The deploys, as SECONDS COMMIT, the earliest first: each line checked
# before git sees it, so a revision can't be an option or a path and a time
# can't be anything git would guess at.
: >"$tmp/deploys"
if [ -n "${DEPLOYS:-}" ]; then
  if [ ! -f "$DEPLOYS" ]; then
    say "DEPLOYS $DEPLOYS isn't a file"
    exit 1
  fi
  if grep -Ev '^[0-9a-f]{7,64} [0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$' "$DEPLOYS" | grep -q .; then
    say "DEPLOYS $DEPLOYS has a line that isn't REVISION TIME, such as 4f2a9c1 2026-10-14T16:40:31Z"
    exit 1
  fi
  if [ "$(($(wc -l <"$DEPLOYS")))" -gt 10000 ]; then
    say "DEPLOYS $DEPLOYS has more than 10,000 deploys: keep the last ones"
    exit 1
  fi
  elsewhere=0
  late=0
  # The last line is read too when the file doesn't end with a newline.
  alike=0
  while read -r rev at || [ -n "$rev" ]; do
    # The commit whose name starts with the revision, among the objects:
    # a tag or a branch named like it isn't it, and doesn't hide it.
    full=$(git -C "$repo" rev-parse --disambiguate="$rev" 2>/dev/null |
      git -C "$repo" cat-file --batch-check='%(objecttype) %(objectname)' 2>/dev/null |
      awk '$1 == "commit" { print $2 }')
    case $(printf '%s' "$full" | grep -c .) in
      0)
        elsewhere=$((elsewhere + 1))
        continue
        ;;
      1) ;;
      *)
        alike=$((alike + 1))
        continue
        ;;
    esac
    s=$(git -C "$repo" rev-parse --since="$at")
    s=${s#--max-age=}
    case $s in *[!0-9]* | '') say "DEPLOYS: $at isn't a time"; exit 1 ;; esac
    if [ "$s" -gt "$now" ]; then
      say "DEPLOYS: a deploy at $at is after now; nothing is written"
      exit 1
    fi
    # Not before its commit: Flux dates a snapshot brought back by a revert
    # by when it was first applied.
    c=$(git -C "$repo" log -1 --format=%ct "$full")
    if [ "$s" -lt "$c" ]; then
      s=$c
      late=$((late + 1))
    fi
    printf '%s %s\n' "$s" "$full" >>"$tmp/deploys"
  done <"$DEPLOYS"
  [ "$late" -eq 0 ] || say "$late deploys dated before their commits (a Flux snapshot a revert brought back) are dated by their commits"
  [ "$elsewhere" -eq 0 ] || say "$elsewhere deploys of revisions this clone doesn't have (another branch, a shallow clone) are passed over"
  [ "$alike" -eq 0 ] || say "$alike deploys of revisions that more than one commit's name starts with are passed over: give more of them"
  sort -n -o "$tmp/deploys" "$tmp/deploys"
  if [ ! -s "$tmp/deploys" ]; then
    say "no deploy in DEPLOYS is of this clone: versions are named by their commits"
  fi
fi
# rules COMMIT: what the rules are at COMMIT, as git names the files and
# trees PATHS name there: the same for two commits whose rules are the same.
rules() {
  for p in $PATHS; do
    git -C "$repo" rev-parse --verify -q "$1:${p%/}" 2>/dev/null || echo -
  done | tr '\n' ' '
}
if [ -n "$after" ]; then
  # shellcheck disable=SC2086 # PATHS are the paths, one word each
  git -C "$repo" log --first-parent --reverse --format=%H "$after..HEAD" -- $PATHS >"$tmp/commits"
  n=$(($(wc -l <"$tmp/commits")))
  if [ "$n" -gt "$max" ]; then
    say "$n commits changed PATHS since $AFTER, more than MAX ($max): the newest $max are written"
    tail -n "$max" "$tmp/commits" >"$tmp/newest" && mv "$tmp/newest" "$tmp/commits"
  fi
  # Each named after the version AFTER is, at SINCE.
  prev=$(git -C "$repo" rev-parse --since="$SINCE")
  prev=${prev#--max-age=}
  while read -r commit; do
    write "$commit"
  done <"$tmp/commits"
elif [ "$(git -C "$repo" rev-parse --is-shallow-repository)" = true ]; then
  say "REPO $repo is a shallow clone, with no history: only the rules as they are now are written. Clone it whole, or with --shallow-since"
  write HEAD
elif [ -s "$tmp/deploys" ]; then
  since=$(git -C "$repo" rev-parse --since="$SINCE")
  since=${since#--max-age=}
  # From the last deploy at or before SINCE, the rules in effect then; with
  # none, the rules as committed then stand for them.
  from=$(awk -v s="$since" '$1 <= s { n = NR } END { print n + 0 }' "$tmp/deploys")
  : >"$tmp/plan"
  # was is the rules the deploy before put in place (prev is write's: the
  # time of the version before).
  was=
  if [ "$from" -eq 0 ]; then
    # shellcheck disable=SC2086 # PATHS are the paths, one word each
    before=$(git -C "$repo" log --first-parent -1 --format=%H --before="$SINCE" HEAD -- $PATHS)
    if [ -n "$before" ]; then
      say "no deploy at or before SINCE: the rules as committed then stand for those deployed"
      printf '%s %s\n' "$before" "$(git -C "$repo" log -1 --format=%ct "$before")" >>"$tmp/plan"
      was=$(rules "$before")
    fi
    from=1
  fi
  # Each deploy that changed the rules, a rollback too; the same revision
  # deployed again, one after another, changes nothing and isn't looked at.
  tail -n "+$from" "$tmp/deploys" | awk '$2 != last { print; last = $2 }' >"$tmp/walk"
  while read -r d rev; do
    r=$(rules "$rev")
    [ "$r" != "$was" ] || continue
    was=$r
    printf '%s %s\n' "$rev" "$d" >>"$tmp/plan"
  done <"$tmp/walk"
  n=$(($(wc -l <"$tmp/plan")))
  if [ "$n" -gt "$max" ]; then
    say "$n deploys since $SINCE changed the rules, more than MAX ($max): give a later SINCE"
    exit 1
  fi
  # write sets t and commit's like: these are the plan's own.
  while read -r c when; do
    write "$c" "$when"
  done <"$tmp/plan"
else
  # shellcheck disable=SC2086 # PATHS are the paths, one word each
  before=$(git -C "$repo" log --first-parent -1 --format=%H --before="$SINCE" HEAD -- $PATHS)
  # shellcheck disable=SC2086
  git -C "$repo" log --first-parent --reverse --format=%H --since="$SINCE" HEAD -- $PATHS >"$tmp/commits"
  n=$(($(wc -l <"$tmp/commits")))
  if [ "$n" -gt "$max" ] && [ -n "$following" ]; then
    say "$n commits changed PATHS since $SINCE, more than MAX ($max): the newest $max are written"
    tail -n "$max" "$tmp/commits" >"$tmp/newest" && mv "$tmp/newest" "$tmp/commits"
    before=
  elif [ "$n" -gt "$max" ]; then
    say "$n commits changed PATHS since $SINCE, more than MAX ($max): give a later SINCE"
    exit 1
  fi
  [ -z "$before" ] || write "$before"
  while read -r commit; do
    write "$commit"
  done <"$tmp/commits"
fi
written=$(($(find "$tmp/out" -mindepth 1 -maxdepth 1 | wc -l)))
case $skipped in
  0) ;;
  1) say "1 commit that couldn't be $what was passed over" ;;
  *) say "$skipped commits that couldn't be $what were passed over" ;;
esac
if [ "$written" -eq 0 ] && [ -n "$after" ]; then
  say "nothing new on the branch since $AFTER: nothing written"
  exit 0
fi
if [ "$written" -eq 0 ]; then
  say "no version of PATHS since $SINCE: nothing written"
  exit 1
fi
mkdir -p "$OUT"
for v in "$tmp/out"/*; do
  mv "$v" "$OUT/"
done
say "$written versions of $PATHS into $OUT"
