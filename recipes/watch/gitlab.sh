#!/bin/sh
# Watches the open merge requests of projects on GitLab and backtests each
# head it hasn't, with recipes/backtest/gitlab.sh, through lapilli serve
# (see lib.sh for the rest, and README.md). No CI job is needed.
#
#   GITLAB_TOKEN_FILE  a file holding a group or project access token with
#                      the scopes api and read_repository and the Developer
#                      role, which a commit status needs
#   GITLAB_API         default https://gitlab.com/api/v4
#   GITLAB_URL         where git fetches from (default GITLAB_API without
#                      /api/v4)
#
# Each repository of WATCH_CONFIG names "repository", the project's path
# (group/project), and "id", its numeric id.
recipe=watch/gitlab.sh
# Where this file is, by builtins alone, and PATH made safe before a program
# runs with a token in reach (../backtest/safe-path.sh).
case $0 in */*) here=${0%/*} ;; *) here=. ;; esac
here=$(CDPATH= cd -- "$here" && pwd -P)
[ -r "$here/../backtest/safe-path.sh" ] || { echo "$recipe: ../backtest/safe-path.sh is missing: keep recipes/backtest beside recipes/watch" >&2; exit 1; }
# shellcheck source=/dev/null
. "$here/../backtest/safe-path.sh"
script=gitlab.sh
git_user=oauth2
entry_keys=

: "${GITLAB_TOKEN_FILE:?a file holding the access token}"
[ -r "$GITLAB_TOKEN_FILE" ] || { echo "$recipe: GITLAB_TOKEN_FILE $GITLAB_TOKEN_FILE can't be read" >&2; exit 1; }
api=${GITLAB_API:-https://gitlab.com/api/v4}
api=${api%/}
git_base=${GITLAB_URL:-${api%/api/v4}}
git_base=${git_base%/}
token_file=$GITLAB_TOKEN_FILE
me=

entry_check() {
  case $name in *[!A-Za-z0-9._/-]* | /* | */ | *//*) return 1 ;; */*) ;; *) return 1 ;; esac
  case $rid in *[!0-9]* | '') return 1 ;; esac
}
clone_url() { printf '%s/%s.git' "$git_base" "$(cat "$work/e$1/name")"; }
host_auth() { printf 'PRIVATE-TOKEN: %s\n' "$(cat "$token_file")"; }
# The account the token is, asked once: its statuses alone count.
watch_token() {
  token_file_ok GITLAB_TOKEN_FILE || return 1
  [ -z "$me" ] || return 0
  paused && return 1
  request GET "$api/user"
  case $code in 2??) ;; *) say "GitLab didn't say whose the token is ($code): $(shown "$out")"; return 1 ;; esac
  me=$(jq -r '.id | numbers | floor | tostring' "$out" 2>/dev/null) || me=
  [ -n "$me" ] || { say "GitLab didn't say whose the token is"; return 1; }
}

# The project's default branch, and that its path is the configuration's.
host_repo() {
  name=$(cat "$work/e$1/name")
  rid=$(cat "$work/e$1/id")
  request GET "$api/projects/$rid"
  case $code in 2??) ;; *) say "repository $rid: GitLab didn't give the project ($code): $(shown "$out")"; return 1 ;; esac
  is=$(jq -r --arg n "$name" '(.path_with_namespace // "" | ascii_downcase) == ($n | ascii_downcase)' "$out" 2>/dev/null) || is=
  if [ "$is" != true ]; then
    say "repository $rid: the project of this id isn't at the configuration's path: moved or renamed; put the configuration right"
    return 1
  fi
  repo_default=$(jq -r '.default_branch // "" | strings' "$out")
  case $repo_default in '' | *[!A-Za-z0-9._/-]*) say "repository $rid: GitLab names no default branch a status's name can hold"; return 1 ;; esac
}

list_url() { printf '%s/projects/%s/merge_requests?state=opened&order_by=updated_at&sort=desc&per_page=%s&page=%s' "$api" "$rid" "$size" "$1"; }
# shellcheck disable=SC2016 # jq's
list_jq='if type != "array" then error("not a list") else .[] end
  | if type != "object" then null
    else {n: .iid, head: .sha, base: .target_branch, def: null, draft: (.draft // false),
      from: .source_project_id, into: .target_project_id, src: null} end'
list_more() { [ -n "$(header x-next-page)" ] || [ "$2" -ge "$size" ]; }

head_refspec() { printf 'refs/merge-requests/%s/head' "$1"; }

# The statuses of a head, those of this name set by the watch's account,
# newest first by id. GitLab sets a status again in place (running, then its
# end).
head_statuses() {
  p=1
  : >"$work/unsorted"
  bytes_start
  while [ "$p" -le 10 ]; do
    request GET "$api/projects/$rid/repository/commits/$2/statuses?all=true&per_page=100&page=$p"
    case $code in 2??) ;; *) say "repository $rid: GitLab didn't list the statuses of $2 ($code): $(shown "$out")"; return 1 ;; esac
    if bytes_over; then
      say "repository $rid: the statuses of $2 are more than MAX_BYTES, $max_bytes bytes, together: no status is judged by them"
      return 1
    fi
    jq -r --arg me "$me" --arg ctx "$status_context" "$jq_epoch"'
      .[] | select(.name == $ctx and (.author.id // "" | tostring) == $me)
      | (.status) as $s
      | [(.id | floor | tostring), (if $s == "running" or $s == "pending" then "pending" elif $s == "success" then "success" elif $s == "failed" then "failure" else "other" end),
         ((if $s == "running" or $s == "pending" then .started_at // .created_at else .finished_at // .created_at end) | epoch | floor | tostring),
         ((.description // "") | gsub("[\\t\\n\\r]"; " "))] | join("\t")' "$out" >>"$work/unsorted" 2>/dev/null ||
      { say "repository $rid: GitLab's statuses aren't as its reference has them"; return 1; }
    [ "$(jq 'length' "$out")" -ge 100 ] || break
    p=$((p + 1))
  done
  sort -t "$tab" -k1,1nr "$work/unsorted" | cut -f 2- >>"$4"
}

# drive DIR ASSIGNMENT...: gitlab.sh as a merge request pipeline's job runs
# it, never a merged results or a merge train's.
drive() {
  shift
  exec_script "$@" "CI_MERGE_REQUEST_IID=$number" "CI_MERGE_REQUEST_SOURCE_BRANCH_SHA=$head" "CI_COMMIT_SHA=$head" \
    "CI_MERGE_REQUEST_TARGET_BRANCH_NAME=$base" "CI_DEFAULT_BRANCH=$default" "PR=$number" "GITLAB_PROJECT=$rid" \
    "GITLAB_API=$api" "GITLAB_TOKEN_FILE=$token_file"
}

# shellcheck source=lib.sh
. "$here/lib.sh"
