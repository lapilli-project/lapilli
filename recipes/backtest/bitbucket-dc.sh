#!/bin/sh
# Backtests the alert rules a pull request on Bitbucket Data Center (once
# Bitbucket Server) changes, and comments the report on it (see lib.sh for
# the rest). The arguments are lapilli verdict's: --prometheus URL, --since
# 14d, and the like.
#
# Checked against a stand-in built from Atlassian's API description, not
# against a real server: see the list at the end of this header.
#
#   BITBUCKET_DC_URL         the server's base, such as
#                            https://bitbucket.example.com (a context path
#                            is taken: https://example.com/bitbucket)
#   BITBUCKET_DC_PROJECT     the project's key, such as TEAM: letters,
#                            digits, dots, dashes and underscores (a
#                            personal project's ~user is refused)
#   BITBUCKET_DC_REPO        the repository's slug, such as alerts
#   BITBUCKET_DC_TOKEN_FILE  a file holding an HTTP access token: a
#                            repository token with repository read, or
#                            write where the server refuses read
#   BITBUCKET_DC_USER_ID     the account the token comments as, a number:
#                            the API has no way to ask. The first comment it
#                            posts says it in the job's log; without it,
#                            each run posts a comment of its own
#   BITBUCKET_DC_HEAD        optional: the pull request's head commit, its
#                            full hash, as what started the job says it
#                            (default: the pull request's latestCommit, read
#                            as the job runs)
#   MAX_BYTES                what is read of the pull request's activities
#                            in all, at most (default 268435456, 256 MiB):
#                            past it, the comment isn't looked for, and the
#                            job says so
#   PR                       the pull request's id
#   TARGET_BRANCH            default, without TARGET (or with HEAD^1,
#                            lib.sh's default, written out), the branch the
#                            pull request goes into, fetched from origin
#
# The job checks out the pull request's own head commit, not a merge: a
# merge made on the runner is a commit Bitbucket never saw. Without
# BITBUCKET_DC_HEAD, a checkout other than the latest commit ends the job
# failed, with no report and no status: a push since has its own run to say
# it.
#
# The comment is one general comment for each KEY, found again by its hidden
# first line and its author among the pull request's activities, and edited
# with its version.
#
# With STATUS=true (see lib.sh), a build status on the commit (POST
# .../commits/SHA/builds), INPROGRESS, SUCCESSFUL or FAILED, its key
# lapilli-backtest (with KEY, lapilli-backtest-KEY; into a branch other
# than the default, "lapilli-backtest (into BRANCH)", the branch's / written
# :) and its parent the
# same, which the required builds merge check asks for; linking to
# STATUS_URL, or else the pull request's page. A repository admin lists the
# key in that check: the recipe never sets it.
#
# A pull request from another repository (a fork) gets no status and no gate,
# the job failing where either is asked; one that goes into another
# repository than the one configured is refused.
#
# The build status is no boundary against anyone who can read the
# repository: posting one takes only that, and its key is public, so they can
# post SUCCESSFUL over the recipe's FAILED. A reviewer must read the comment.
# A status the server refuses, pending or final, fails the job whatever
# FAIL_ON_ERROR says.
#
# Through lapilli serve (LAPILLI_SERVE, see lib.sh), a plain token,
# LAPILLI_SERVE_TOKEN_FILE: Bitbucket Data Center gives no ID token.
#
# What the documentation doesn't settle, and only a real server can, with
# what the recipe does meanwhile:
#
#   - whether a token with repository read may comment and set statuses:
#     the README says read, and write where the server refuses it; a refusal
#     is said in the job's log;
#   - which account a project or repository token comments as: the recipe
#     asks none, and takes BITBUCKET_DC_USER_ID from the first comment;
#   - whether INPROGRESS, or no status at all, stops a merge under the
#     required builds check: the recipe leaves INPROGRESS or sets FAILED on
#     a job that doesn't end well, never SUCCESSFUL;
#   - the characters a build status key may hold (the spaces, parentheses
#     and : of "(into BRANCH)"): a status the server refuses is said
#     in the job's log;
#   - whether the marker line is hidden, and how the report's tables show:
#     the marker is found either way;
#   - the pull request page's link, and whether the activities come newest
#     first: a wrong link leads nowhere and the status is set all the same,
#     and the comment with the highest id is taken whatever the order.
recipe=bitbucket-dc.sh
# Where this file is, by builtins alone, and PATH made safe before a program
# runs with the job's token in reach (safe-path.sh): no empty, relative or
# checkout directory, which a pull request's jq, curl or git could be in.
# What RENDER and RENDER_PREPARE run is given the PATH the job had
# (LAPILLI_RENDER_PATH): the repository's own commands are theirs to run.
case $0 in */*) here=${0%/*} ;; *) here=. ;; esac
here=$(CDPATH= cd -- "$here" && pwd -P)
[ -r "$here/safe-path.sh" ] || { echo "$recipe: safe-path.sh is missing beside it: keep it with lib.sh and this script (recipes/backtest/README.md)" >&2; exit 1; }
[ -n "${LAPILLI_RENDER_PATH+x}" ] || LAPILLI_RENDER_PATH=$PATH
export LAPILLI_RENDER_PATH
# shellcheck source=/dev/null
. "$here/safe-path.sh"
: "${BITBUCKET_DC_URL:?the server, such as https://bitbucket.example.com}"
: "${BITBUCKET_DC_PROJECT:?the project key, such as TEAM}"
: "${BITBUCKET_DC_REPO:?the repository slug, such as alerts}"
: "${BITBUCKET_DC_TOKEN_FILE:?a file holding an HTTP access token}"
[ -r "$BITBUCKET_DC_TOKEN_FILE" ] || { echo "bitbucket-dc.sh: BITBUCKET_DC_TOKEN_FILE $BITBUCKET_DC_TOKEN_FILE can't be read" >&2; exit 1; }
for v in "BITBUCKET_DC_PROJECT $BITBUCKET_DC_PROJECT" "BITBUCKET_DC_REPO $BITBUCKET_DC_REPO"; do
  case ${v#* } in
    . | .. | *[!A-Za-z0-9._-]*) echo "bitbucket-dc.sh: ${v%% *} ${v#* }: want letters, digits, dots, dashes and underscores" >&2; exit 1 ;;
  esac
  [ "${#v}" -le 160 ] || { echo "bitbucket-dc.sh: ${v%% *}: too long" >&2; exit 1; }
done
base_url=${BITBUCKET_DC_URL%/}
case $base_url in *\?* | *\#* | *' '*) echo "bitbucket-dc.sh: BITBUCKET_DC_URL $BITBUCKET_DC_URL: want the server's base, with no query" >&2; exit 1 ;; esac
case ${BITBUCKET_DC_USER_ID:-} in
  '') ;;
  *[!0-9]* | 0* | ???????????????????*) echo "bitbucket-dc.sh: BITBUCKET_DC_USER_ID $BITBUCKET_DC_USER_ID: want the account's number" >&2; exit 1 ;;
esac
case ${BITBUCKET_DC_HEAD:-} in
  '') ;;
  *[!0-9a-f]*) echo "bitbucket-dc.sh: BITBUCKET_DC_HEAD $BITBUCKET_DC_HEAD: want the commit's full hash, in lowercase hex" >&2; exit 1 ;;
  *) [ "${#BITBUCKET_DC_HEAD}" -eq 40 ] || [ "${#BITBUCKET_DC_HEAD}" -eq 64 ] || { echo "bitbucket-dc.sh: BITBUCKET_DC_HEAD $BITBUCKET_DC_HEAD: want the commit's full hash, in lowercase hex" >&2; exit 1; } ;;
esac
max_bytes=${MAX_BYTES:-268435456}
case $max_bytes in
  '' | *[!0-9]* | 0* | ???????????????????*) echo "bitbucket-dc.sh: MAX_BYTES $max_bytes: want a number of bytes, from 1, of at most 18 digits" >&2; exit 1 ;;
esac
host_api=$base_url/rest/api/latest
repo_api=$host_api/projects/$BITBUCKET_DC_PROJECT/repos/$BITBUCKET_DC_REPO
pr_api=$repo_api/pull-requests/${PR:-}
status_link=
# A status refused fails the job (lib.sh): without it the gate isn't this
# job's.
status_required=yes

host_auth() {
  printf 'Authorization: Bearer %s\nAccept: application/json\n' "$(cat "$BITBUCKET_DC_TOKEN_FILE")"
}

# same_repo PROJECT/SLUG: whether it is the repository configured, whose
# names Bitbucket takes in any case.
same_repo() {
  [ "$(printf '%s' "$1" | tr 'ABCDEFGHIJKLMNOPQRSTUVWXYZ' 'abcdefghijklmnopqrstuvwxyz')" = \
    "$(printf '%s/%s' "$BITBUCKET_DC_PROJECT" "$BITBUCKET_DC_REPO" | tr 'ABCDEFGHIJKLMNOPQRSTUVWXYZ' 'abcdefghijklmnopqrstuvwxyz')" ]
}

# forked: the pull request comes from another repository. A job that clones
# that one has its author's branches as origin, so what the backtest compares
# against is theirs to choose: no status and no gate, the report alone.
forked() {
  gated=
  for v in "${FAIL_ON_ERROR:-}" "${FAIL_ON_EXPECTATIONS:-}" "${FAIL_NO_EXPECTATION:-}" "${FAIL_MISSED:-}" "${FAIL_ROOM:-}"; do
    case $v in '' | false | 0) ;; *) gated=1 ;; esac
  done
  if [ -n "$status_on$gated" ]; then
    say "pull request $PR comes from another repository (a fork): no STATUS and no gate (FAIL_ON_ERROR, FAIL_ON_EXPECTATIONS, FAIL_NO_EXPECTATION, FAIL_MISSED, FAIL_ROOM) for it, as origin's branches in its clone may be its author's"
    exit 1
  fi
  say "pull request $PR comes from another repository (a fork): origin's branches in its clone, which the report compares against, may be its author's"
}

# host_first reads the pull request, for the head, the branch it goes into
# and the status's name. A read that fails fails the job (ci_wrong), with a
# failure status on the head this job has, never a success.
host_first() {
  tmp=$(mktemp -d) || exit 1
  trap 'rm -rf "$tmp"' EXIT
  out=$tmp/out
  head_here=$(git -C "${REPO:-.}" rev-parse --verify -q 'HEAD^{commit}' 2>/dev/null) || head_here=
  ci_head=${BITBUCKET_DC_HEAD:-$head_here}
  status_commit=$ci_head
  from_ref=
  into=
  latest=
  from_repo=
  to_repo=
  code=$(host_patient GET "$pr_api")
  case $code in
    2??)
      from_repo=$(jq -r '.fromRef.repository | "\(.project.key)/\(.slug)"' "$out" 2>/dev/null) || from_repo=
      to_repo=$(jq -r '.toRef.repository | "\(.project.key)/\(.slug)"' "$out" 2>/dev/null) || to_repo=
      same_repo "$to_repo" || {
        say "pull request $PR doesn't go into $BITBUCKET_DC_PROJECT/$BITBUCKET_DC_REPO, as Bitbucket says: nothing is said of it"
        exit 1
      }
      same_repo "$from_repo" || forked
      latest=$(jq -r '.fromRef.latestCommit // empty | strings' "$out" 2>/dev/null) || latest=
      into=$(jq -r '.toRef.displayId // empty | strings' "$out" 2>/dev/null) || into=
      from_ref=$(jq -r '.fromRef.id // empty | strings' "$out" 2>/dev/null) || from_ref=
      ;;
  esac
  case $latest in *[!0-9a-f]*) latest= ;; esac
  case $from_ref in refs/*) [ -z "$(printf '%s' "$from_ref" | tr -d '\041-\176')" ] && [ "${#from_ref}" -le 1024 ] || from_ref= ;; *) from_ref= ;; esac
  case $into in *[[:cntrl:]]*) into= ;; esac
  [ "${#into}" -le 255 ] || into=
  if [ -z "$latest" ] || [ -z "$into" ]; then
    ci_wrong="Bitbucket didn't give the pull request's head and target ($code): $(shown "$out")"
  else
    if [ -z "${BITBUCKET_DC_HEAD:-}" ]; then
      # Read now, the latest commit may be a push after the one checked
      # out: a status on it would be on a commit this job never read.
      if [ -n "$head_here" ] && [ "$head_here" != "$latest" ]; then
        say "the pull request moved on to $latest since this job checked out $head_here: $latest's own run says it (check out the pull request's own head commit, not a merge; or give BITBUCKET_DC_HEAD, the commit the job was started for)"
        exit 1
      fi
      ci_head=$latest
      status_commit=$latest
    fi
    case ${TARGET:-HEAD^1} in HEAD^1) TARGET_BRANCH=${TARGET_BRANCH:-$into} ;; esac
    ci_base=1
    ci_into=$into
  fi
  # For the status's name: (into BRANCH), of a pull request into a branch
  # other than the default one.
  if [ -n "$status_on" ] && [ -z "${ci_wrong:-}" ]; then
    code=$(host_patient GET "$repo_api/default-branch")
    default=
    case $code in 2??) default=$(jq -r '.displayId // empty | strings' "$out" 2>/dev/null) || default= ;; esac
    case $default in *[[:cntrl:]]*) default= ;; esac
    if [ -n "$default" ]; then
      ci_default=$default
    else
      default_unread="Bitbucket didn't say the repository's default branch ($code), so the status's name isn't known: none set"
      say "$default_unread"
    fi
  fi
  rm -rf "$tmp"
  trap - EXIT
}

# host_me writes the account the token is: BITBUCKET_DC_USER_ID. The API
# description has no way to ask, so without it none is said.
host_me() {
  printf '%s' "${BITBUCKET_DC_USER_ID:-}"
}

# for_bitbucket_dc FILE: the comment as Bitbucket Data Center shows it, which
# shows HTML as text: a <details> Lapilli writes, alone on its lines, its
# summary in bold.
for_bitbucket_dc() {
  sed -e 's|^<details><summary>\(.*\)</summary>$|**\1**|' -e '/^<\/details>$/d' "$1"
}

# The pull request's activities, 500 a page, ten pages at most, by start,
# while Bitbucket says there is a next one: of the comments added by the
# account, whose first line is the marker, the one with the highest id,
# whatever order they come in.
find_comment() {
  n=0
  start=0
  best=
  read_bytes=0
  while [ "$n" -lt 10 ]; do
    code=$(host_patient GET "$pr_api/activities?start=$start&limit=500")
    case $code in 2??) ;; *) say "Bitbucket didn't list the pull request's activities ($code): $(shown "$out")"; return 1 ;; esac
    read_bytes=$((read_bytes + $(wc -c <"$out")))
    if [ "$read_bytes" -gt "$max_bytes" ]; then
      say "Bitbucket's activities are more than MAX_BYTES, $max_bytes bytes, together: the comment isn't looked for (raise MAX_BYTES)"
      return 1
    fi
    id=$(jq -r --arg me "$1" --arg m "$marker" '[.values[]? | objects | select(.action == "COMMENTED" and .commentAction == "ADDED")
      | .comment | objects | select((.author.id | tostring) == $me and ((.text // "") | split("\n")[0] | rtrimstr("\r")) == $m)
      | .id | numbers] | max // ""' "$out") || return 1
    case $id in *[!0-9]* | ???????????????????*) say "Bitbucket gave a comment with no number"; return 1 ;; esac
    if [ -n "$id" ] && { [ -z "$best" ] || [ "$id" -gt "$best" ]; }; then
      best=$id
    fi
    next=$(jq -r 'if .isLastPage == false then (.nextPageStart | tostring) else "" end' "$out") || return 1
    [ -n "$next" ] || break
    case $next in *[!0-9]* | ??????????*) say "Bitbucket gave no next page to ask for"; return 1 ;; esac
    [ "$next" -gt "$start" ] || { say "Bitbucket gave a next page that isn't after this one"; return 1; }
    start=$next
    n=$((n + 1))
  done
  printf '%s' "$best"
}

post_comment() {
  for_bitbucket_dc "$1" | jq -Rs '{text: .}' >"$tmp/body"
  code=$(host_patient POST "$pr_api/comments" "$tmp/body")
  case $code in 2??) ;; *) say "Bitbucket didn't take the comment ($code): $(shown "$out")"; return 1 ;; esac
  posted=$(jq -r '.id // "" | tostring' "$out" 2>/dev/null) || posted=
  if [ -z "${BITBUCKET_DC_USER_ID:-}" ]; then
    who=$(jq -r '.author.id // "" | tostring' "$out" 2>/dev/null) || who=
    case $who in
      '' | *[!0-9]*) ;;
      *) say "posted as account $who: set BITBUCKET_DC_USER_ID to it, and later runs edit this comment rather than post another" ;;
    esac
  fi
}

# A comment is edited with the version it has: read it first, its author and
# marker checked again, and once more when the server says it changed (409).
edit_comment() {
  for_bitbucket_dc "$2" >"$tmp/comment.dc"
  tries=0
  while :; do
    code=$(host_patient GET "$pr_api/comments/$1")
    if [ "$code" = 404 ]; then
      say "comment $1 is gone: a new one is posted"
      post_comment "$2" || return 1
      [ -z "$posted" ] || id=$posted
      return 0
    fi
    case $code in 2??) ;; *) say "Bitbucket didn't give comment $1 ($code): $(shown "$out")"; return 1 ;; esac
    version=$(jq -r --arg me "${BITBUCKET_DC_USER_ID:-}" --arg m "$marker" 'select((.author.id | tostring) == $me
      and ((.text // "") | split("\n")[0] | rtrimstr("\r")) == $m) | .version | numbers' "$out") || return 1
    case $version in '' | *[!0-9]* | ???????????????????*) say "comment $1 isn't the account's with its marker and a version: it isn't edited"; return 1 ;; esac
    jq -Rs --argjson v "$version" '{text: ., version: $v}' "$tmp/comment.dc" >"$tmp/body"
    code=$(host_patient PUT "$pr_api/comments/$1" "$tmp/body")
    case $code in
      2??) return 0 ;;
      409) [ "$tries" -eq 0 ] && { tries=1; continue; } ;;
    esac
    say "Bitbucket didn't take the comment ($code): $(shown "$out")"
    return 1
  done
}

# A build status: INPROGRESS, SUCCESSFUL or FAILED, as lib.sh says pending,
# success or failure, keyed by the status's name, its parent the same, as
# the required builds check asks.
post_status() {
  [ -z "${default_unread:-}" ] || { say "$default_unread"; return 1; }
  case $1 in
    success) st=SUCCESSFUL ;;
    pending) st=INPROGRESS ;;
    *) st=FAILED ;;
  esac
  # The name's slashes turned to -, and the branch's, in (into BRANCH), to :,
  # which no branch's name has: release/1.x and release-1.x are two keys.
  name=${status_context%% (into *}
  key=$(printf '%s' "$name" | tr / -)$(printf '%s' "${status_context#"$name"}" | tr / :)
  [ "${#key}" -le 255 ] || { say "the status's key, $key, is longer than the 255 characters Bitbucket takes: none set"; return 1; }
  url=${status_url:-$base_url/projects/$BITBUCKET_DC_PROJECT/repos/$BITBUCKET_DC_REPO/pull-requests/$PR}
  [ "${#url}" -le 450 ] || { say "the status's link is longer than the 450 characters Bitbucket takes: none set"; return 1; }
  jq -n --arg state "$st" --arg key "$key" --arg name "$status_context" --arg text "$2" --arg url "$url" --arg ref "${from_ref:-}" \
    '{key: $key, parent: $key, state: $state, name: $name, description: $text, url: $url}
      + (if $ref != "" then {ref: $ref} else {} end)' >"$tmp/body"
  code=$(host_patient POST "$repo_api/commits/$status_sha/builds" "$tmp/body")
  case $code in 2??) ;; *) say "Bitbucket didn't take the status ($code): $(shown "$out")"; return 1 ;; esac
}

# shellcheck source=lib.sh
. "$here/lib.sh"
main "$@"
