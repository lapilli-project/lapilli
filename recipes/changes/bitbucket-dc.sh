#!/bin/sh
# Opens a pull request on Bitbucket Data Center (once Bitbucket Server) for
# each change Lapilli was approved to make, and tells Lapilli what became of
# it (see lib.sh for the rest).
#
# Checked against a stand-in built from Atlassian's API description, not
# against a real server (the recipes' README says what that leaves open).
#
#   BITBUCKET_DC_URL         the server's base, such as
#                            https://bitbucket.example.com (a context path
#                            is taken)
#   BITBUCKET_DC_PROJECT     the project's key, such as TEAM (a personal
#                            project's ~user is refused)
#   BITBUCKET_DC_REPO        the repository's slug, such as alerts
#   BITBUCKET_DC_TOKEN_FILE  a file holding an HTTP access token with
#                            repository write, as it pushes a branch and
#                            opens a pull request
#   BITBUCKET_DC_USER_ID     the account the token is, a number: the API has
#                            no way to ask. Without it, an open pull request
#                            is taken as this recipe's own only when
#                            Bitbucket refuses another
#
# CLONE is the repository over git, with git's credentials as the CI gives
# them. What Data Center's documentation doesn't settle: which permission a
# token needs, and which account a project or repository token is.
recipe=bitbucket-dc.sh
here=$(dirname "$0")
: "${BITBUCKET_DC_URL:?the server, such as https://bitbucket.example.com}"
: "${BITBUCKET_DC_PROJECT:?the project key, such as TEAM}"
: "${BITBUCKET_DC_REPO:?the repository slug, such as alerts}"
: "${BITBUCKET_DC_TOKEN_FILE:?a file holding an HTTP access token}"
for v in "BITBUCKET_DC_PROJECT=$BITBUCKET_DC_PROJECT" "BITBUCKET_DC_REPO=$BITBUCKET_DC_REPO"; do
  case ${v#*=} in
    '~'*) echo "bitbucket-dc.sh: ${v%%=*} ${v#*=}: a personal project is refused: use a project's" >&2; exit 1 ;;
    . | .. | *[!A-Za-z0-9._-]*) echo "bitbucket-dc.sh: ${v%%=*} ${v#*=}: want the key or slug: letters, digits, dots, dashes and underscores" >&2; exit 1 ;;
  esac
done
case ${BITBUCKET_DC_USER_ID:-} in
  *[!0-9]*) echo "bitbucket-dc.sh: BITBUCKET_DC_USER_ID $BITBUCKET_DC_USER_ID: want the account's id, a number" >&2; exit 1 ;;
esac
base_url=${BITBUCKET_DC_URL%/}
# https, or plain http to this machine: the token goes with each request.
case $base_url in
  *\?* | *\#* | *' '* | *@*) echo "bitbucket-dc.sh: BITBUCKET_DC_URL: want the server's base, with no user or query" >&2; exit 1 ;;
  https://?*) ;;
  http://127.0.0.1 | http://127.0.0.1[:/]* | http://localhost | http://localhost[:/]* | 'http://[::1]' | 'http://[::1]'[:/]*) ;;
  *) echo "bitbucket-dc.sh: BITBUCKET_DC_URL $BITBUCKET_DC_URL: want https" >&2; exit 1 ;;
esac
api=$base_url/rest/api/latest/projects/$BITBUCKET_DC_PROJECT/repos/$BITBUCKET_DC_REPO
page=$base_url/projects/$BITBUCKET_DC_PROJECT/repos/$BITBUCKET_DC_REPO/pull-requests

host_auth() {
  printf 'Authorization: Bearer %s\nAccept: application/json\n' "$(cat "$BITBUCKET_DC_TOKEN_FILE")"
}

# pr_link FILE: the page of the pull request whose id FILE's answer gives;
# nothing when it gives none.
pr_link() {
  n=$(jq -r '.id // empty | numbers' "$1") || return 1
  case $n in '') return 0 ;; *[!0-9]*) return 0 ;; esac
  printf '%s/%s\n' "$page" "$n"
}

# A pull request from a fork has the fork as its from repository: only one
# from the repository itself, into BASE, is taken.
find_pr() {
  me=
  if [ "${2:-}" != anyone ]; then
    me=${BITBUCKET_DC_USER_ID:-}
    if [ -z "$me" ]; then
      say "BITBUCKET_DC_USER_ID isn't set: an open pull request is taken as this recipe's own only when Bitbucket refuses another"
      return 0
    fi
  fi
  ref=$(printf 'refs/heads/%s' "$1" | jq -sRr @uri)
  code=$(host GET "$api/pull-requests?at=$ref&direction=OUTGOING&state=OPEN&limit=100")
  case $code in 2??) ;; *) say "Bitbucket didn't list pull requests ($code): $(shown "$out")"; return 1 ;; esac
  jq --arg from "refs/heads/$1" --arg to "refs/heads/$BASE" --arg p "$BITBUCKET_DC_PROJECT" --arg r "$BITBUCKET_DC_REPO" --arg me "$me" '
    def here: (.repository.slug // "" | ascii_downcase) == ($r | ascii_downcase)
      and (.repository.project.key // "" | ascii_downcase) == ($p | ascii_downcase);
    [.values[] | select(.fromRef.id == $from and .toRef.id == $to and (.fromRef | here) and (.toRef | here)
      and ($me == "" or (.author.user.id | tostring) == $me))][0] // {}' "$out" >"$tmp/found" || return 1
  pr_link "$tmp/found"
}

create_pr() {
  jq --arg head "refs/heads/$1" --arg base "refs/heads/$BASE" --arg p "$BITBUCKET_DC_PROJECT" --arg r "$BITBUCKET_DC_REPO" \
    '{title, description: .body,
      fromRef: {id: $head, repository: {slug: $r, project: {key: $p}}},
      toRef: {id: $base, repository: {slug: $r, project: {key: $p}}}}' "$2" >"$tmp/body"
  code=$(host POST "$api/pull-requests" "$tmp/body")
  case $code in 2??) ;; *) say "Bitbucket didn't open a pull request ($code): $(shown "$out")"; return 1 ;; esac
  pr_link "$out"
}

pr_state() {
  code=$(host GET "$api/pull-requests/$1")
  case $code in 2??) ;; *) say "Bitbucket didn't give pull request $1 ($code)"; return 1 ;; esac
  jq -r 'if .state == "MERGED" then "merged" elif .state == "DECLINED" then "closed" else "open" end' "$out"
}

# shellcheck source=lib.sh
. "$here/lib.sh"
main
