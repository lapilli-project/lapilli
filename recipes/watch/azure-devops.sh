#!/bin/sh
# Watches the active pull requests of repositories in Azure Repos (Azure
# DevOps) and backtests each head it hasn't, with
# recipes/backtest/azure-devops.sh, through lapilli serve (see lib.sh for
# the rest, and README.md). No pipeline is needed.
#
#   AZURE_DEVOPS_ORG_URL     such as https://dev.azure.com/example
#   AZURE_DEVOPS_TOKEN_FILE  a file holding a personal access token with
#                            Code (read), Code (status) and Contribute to
#                            pull requests (vso.code_write covers them)
#
# Each repository of WATCH_CONFIG names "project", "repository" (their
# names) and "id", the repository's id (a GUID).
recipe=watch/azure-devops.sh
# Where this file is, by builtins alone, and PATH made safe before a program
# runs with a token in reach (../backtest/safe-path.sh).
case $0 in */*) here=${0%/*} ;; *) here=. ;; esac
here=$(CDPATH= cd -- "$here" && pwd -P)
[ -r "$here/../backtest/safe-path.sh" ] || { echo "$recipe: ../backtest/safe-path.sh is missing: keep recipes/backtest beside recipes/watch" >&2; exit 1; }
# shellcheck source=/dev/null
. "$here/../backtest/safe-path.sh"
script=azure-devops.sh
git_user=lapilli
entry_keys=project

: "${AZURE_DEVOPS_ORG_URL:?such as https://dev.azure.com/example}"
: "${AZURE_DEVOPS_TOKEN_FILE:?a file holding a personal access token}"
[ -r "$AZURE_DEVOPS_TOKEN_FILE" ] || { echo "$recipe: AZURE_DEVOPS_TOKEN_FILE $AZURE_DEVOPS_TOKEN_FILE can't be read" >&2; exit 1; }
org=${AZURE_DEVOPS_ORG_URL%/}
git_base=$org
token_file=$AZURE_DEVOPS_TOKEN_FILE
me=

uri() { printf '%s' "$1" | jq -sRr @uri; }
entry_check() {
  project=$(field "$1" project)
  [ -n "$project" ] || return 1
  case $project$name in */* | *\\* | *'?'* | *'#'* | *%*) return 1 ;; esac
  case $rid in *[!0-9a-fA-F-]* | '') return 1 ;; esac
  [ "${#rid}" -eq 36 ] || return 1
  # Kept in lower case, as Azure DevOps writes a GUID.
  rid=$(printf '%s' "$rid" | tr 'A-F' 'a-f')
  printf '%s\n' "$rid" >"$work/e$1/id"
  printf '%s\n' "$project" >"$work/e$1/project"
}
clone_url() { printf '%s/%s/_git/%s' "$git_base" "$(uri "$(cat "$work/e$1/project")")" "$(uri "$(cat "$work/e$1/name")")"; }
host_auth() {
  printf 'Authorization: Basic %s\nAccept: application/json\n' "$(printf ':%s' "$(cat "$token_file")" | base64 | tr -d '\n')"
}
# The identity the token is, asked once: its statuses alone count.
watch_token() {
  token_file_ok AZURE_DEVOPS_TOKEN_FILE || return 1
  [ -z "$me" ] || return 0
  paused && return 1
  request GET "$org/_apis/connectionData"
  case $code in 2??) ;; *) say "Azure DevOps didn't say whose the token is ($code): $(shown "$out")"; return 1 ;; esac
  me=$(jq -r '.authenticatedUser.id | strings' "$out" 2>/dev/null) || me=
  [ -n "$me" ] || { say "Azure DevOps didn't say whose the token is"; return 1; }
}

# repo_of I: the entry's name, id, project and the repository's API.
repo_of() {
  name=$(cat "$work/e$1/name")
  rid=$(cat "$work/e$1/id")
  project=$(cat "$work/e$1/project")
  repo_api=$org/$(uri "$project")/_apis/git/repositories/$rid
}
# The default branch, and that the names are the configuration's.
host_repo() {
  repo_of "$1"
  request GET "$repo_api?api-version=7.1"
  case $code in 2??) ;; *) say "repository $rid: Azure DevOps didn't give the repository ($code): $(shown "$out")"; return 1 ;; esac
  is=$(jq -r --arg n "$name" --arg p "$project" '(.name // "" | ascii_downcase) == ($n | ascii_downcase)
    and (.project.name // "" | ascii_downcase) == ($p | ascii_downcase)' "$out" 2>/dev/null) || is=
  if [ "$is" != true ]; then
    say "repository $rid: the repository of this id isn't of the configuration's names: renamed or moved; put the configuration right"
    return 1
  fi
  repo_default=$(jq -r '.defaultBranch // "" | strings | ltrimstr("refs/heads/")' "$out")
  case $repo_default in '' | *[!A-Za-z0-9._/-]*) say "repository $rid: Azure DevOps names no default branch a status's name can hold"; return 1 ;; esac
}

# Azure DevOps' list takes no order: it is read as it comes, which is the
# newest made first, not the newest updated.
list_url() { printf '%s/pullrequests?searchCriteria.status=active&$top=%s&$skip=%s&api-version=7.1' "$repo_api" "$size" "$((($1 - 1) * size))"; }
# shellcheck disable=SC2016 # jq's
list_jq='def at($k): if type == "object" then .[$k] else null end;
  def branch: if type == "string" and startswith("refs/heads/") then ltrimstr("refs/heads/") else null end;
  if type != "object" or (.value | type) != "array" then error("not a list") else .value[] end
  | if type != "object" then null
    else {n: .pullRequestId, head: (.lastMergeSourceCommit | at("commitId")), base: (.targetRefName | branch), def: null,
      draft: (.isDraft // false), from: (if .forkSource != null then "fork" else (.repository | at("id")) end),
      into: (.repository | at("id")), src: (.sourceRefName | branch)} end'
list_more() { [ "$2" -ge "$size" ]; }

head_refspec() {
  [ "$2" != - ] || return 1
  printf 'refs/heads/%s' "$2"
}

# The statuses of a head: the pull request's, on its current iteration
# alone (a head pushed back is a new iteration, which a policy that resets
# on new changes wants a status of), those of this name set by the watch's
# identity, newest first by id. Fails when the current iteration isn't at
# the head, the list being behind: at a later round.
head_statuses() {
  request GET "$repo_api/pullRequests/$1/iterations?api-version=7.1"
  case $code in 2??) ;; *) say "repository $rid: Azure DevOps didn't list the iterations of pull request $1 ($code): $(shown "$out")"; return 1 ;; esac
  its=$(jq -c --arg c "$2" '[.value[] | select(.id | type == "number")] | max_by(.id)
    | if . != null and (.sourceRefCommit.commitId // "" | ascii_downcase) == $c then [.id] else [] end' "$out" 2>/dev/null) ||
    { say "repository $rid: Azure DevOps' iterations aren't as its reference has them"; return 1; }
  if [ "$its" = '[]' ]; then
    say "repository $rid: pull request $1's current iteration isn't at $2: at a later round"
    return 1
  fi
  request GET "$repo_api/pullRequests/$1/statuses?api-version=7.1"
  case $code in 2??) ;; *) say "repository $rid: Azure DevOps didn't list the statuses of pull request $1 ($code): $(shown "$out")"; return 1 ;; esac
  jq -r --arg me "$me" --arg name "${status_context#lapilli/}" --argjson its "$its" "$jq_epoch"'
    .value[] | select(.context.genre == "lapilli" and .context.name == $name and (.createdBy.id // "") == $me
      and (.iterationId as $i | $its | index([$i])) != null)
    | (.state) as $s
    | [(.id | floor | tostring), (if $s == "pending" then "pending" elif $s == "succeeded" then "success" elif $s == "failed" or $s == "error" then "failure" else "other" end),
       (.creationDate | epoch | floor | tostring), ((.description // "") | gsub("[\\t\\n\\r]"; " "))] | join("\t")' "$out" >"$work/unsorted" 2>/dev/null ||
    { say "repository $rid: Azure DevOps' statuses aren't as its reference has them"; return 1; }
  sort -t "$tab" -k1,1nr "$work/unsorted" | cut -f 2- >>"$4"
}

# drive DIR ASSIGNMENT...: azure-devops.sh as a pull request's build runs
# it.
drive() {
  shift
  repo_of "$entry"
  exec_script "$@" "SYSTEM_PULLREQUEST_TARGETBRANCH=refs/heads/$base" "SYSTEM_PULLREQUEST_SOURCECOMMITID=$head" "PR=$number" \
    "AZURE_DEVOPS_ORG_URL=$org" "AZURE_DEVOPS_PROJECT=$project" "AZURE_DEVOPS_REPO=$rid" "AZURE_DEVOPS_TOKEN_FILE=$token_file"
}

# shellcheck source=lib.sh
. "$here/lib.sh"
