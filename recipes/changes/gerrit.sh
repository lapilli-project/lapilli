#!/bin/sh
# Opens a change on Gerrit for each change Lapilli was approved to make, and
# tells Lapilli what became of it (see lib.sh for the rest).
#
#   GERRIT_URL         the server's base, such as https://review.example.com
#   GERRIT_PROJECT     the project, such as team-a/alerts
#   GERRIT_USER        the account's user name
#   GERRIT_TOKEN_FILE  a file holding that account's HTTP token
#   GIT_EMAIL          an email address registered to that account: Gerrit
#                      refuses a commit whose committer is someone else
#
# CLONE is the project over git, with git's credentials as the CI gives
# them. BASE is a branch's name, never a ref.
#
# A change is a push to refs/for/BASE, never a branch: its Change-Id is made
# from the account's token and the proposal's own name, so that no one else
# can make it ahead of the run, and is looked for before anything is pushed.
# A change found is taken only when the account owns it, open, merged or
# abandoned: one owned by someone else is a failure, never a link. An open
# one must hold this very change: one holding another, as after a person's
# patch set, is never pushed to, and Lapilli is told it failed. One merged or
# abandoned is never pushed to. No push option is set.
#
# The account needs Read, and Push on refs/for/refs/heads/BASE; never Forge
# Committer.
recipe=gerrit.sh
here=$(dirname "$0")
: "${GERRIT_URL:?the server, such as https://review.example.com}"
: "${GERRIT_PROJECT:?the project, such as team-a/alerts}"
: "${GERRIT_USER:?the user name of the account that uploads}"
: "${GERRIT_TOKEN_FILE:?a file holding that account HTTP token}"
: "${GIT_EMAIL:?an email address registered to the account: Gerrit refuses a commit by anyone else}"
case $GERRIT_PROJECT in *[!A-Za-z0-9._/-]* | /* | */ | *//*) echo "gerrit.sh: GERRIT_PROJECT $GERRIT_PROJECT: want the project's name, such as team-a/alerts" >&2; exit 1 ;; esac
case /$GERRIT_PROJECT/ in */../* | */./*) echo "gerrit.sh: GERRIT_PROJECT $GERRIT_PROJECT: want the project's name, such as team-a/alerts" >&2; exit 1 ;; esac
case $GERRIT_USER in *[!A-Za-z0-9._@-]*) echo "gerrit.sh: GERRIT_USER $GERRIT_USER: want the account's user name" >&2; exit 1 ;; esac
# refs/for/refs/meta/config proposes a change to the project's own
# configuration, its access rights included.
case ${BASE:-main} in refs/*) echo "gerrit.sh: BASE $BASE: want a branch's name, not a ref" >&2; exit 1 ;; esac
base_url=${GERRIT_URL%/}
# https, or plain http to this machine: the token goes with each request.
case $base_url in
  *\?* | *\#* | *' '* | *@*) echo "gerrit.sh: GERRIT_URL: want the server's base, with no user or query" >&2; exit 1 ;;
  https://?*) ;;
  http://127.0.0.1 | http://127.0.0.1[:/]* | http://localhost | http://localhost[:/]* | 'http://[::1]' | 'http://[::1]'[:/]*) ;;
  *) echo "gerrit.sh: GERRIT_URL $GERRIT_URL: want https" >&2; exit 1 ;;
esac
project=$(printf '%s' "$GERRIT_PROJECT" | sed 's|/|%2F|g')

host_auth() {
  printf 'Authorization: Basic %s\nAccept: application/json\n' "$(printf '%s:%s' "$GERRIT_USER" "$(cat "$GERRIT_TOKEN_FILE")" | base64 | tr -d '\n')"
}

# gerrit PATH: asks Gerrit, writing the status; a 2xx answer is left in $out
# without the )]}' line Gerrit writes, and one without that line isn't
# Gerrit's (a proxy's sign-in page, a wrong URL): failed, not data.
gerrit() {
  got=$(host GET "$base_url/a/$1")
  case $got in
    2??)
      if [ "$(head -n 1 "$out" | tr -d '\r')" = ")]}'" ]; then
        sed 1d "$out" >"$tmp/gerrit.json" && mv "$tmp/gerrit.json" "$out"
      else
        say "$base_url answered without Gerrit's first line, so it isn't Gerrit's answer: $(shown "$out")"
        got=failed
      fi
      ;;
  esac
  echo "$got"
}

# The Change-Id: the same on every run for the same branch of Lapilli's and
# the same token. The branch's name alone is on every change of Lapilli's, so
# one made from it could be taken by anyone's change ahead of the run. The
# token goes to git on stdin, never in argv.
change_id() {
  printf 'I%s' "$(printf '%s\n%s' "$(cat "$GERRIT_TOKEN_FILE")" "$1" | git hash-object --stdin | cut -c1-40)"
}

change_footer() {
  printf '\nChange-Id: %s\n' "$(change_id "$1")"
}

# look ID: the change of this project and BASE with that Change-Id, into
# $tmp/change; 1 when there is none, 2 when Gerrit didn't say.
look() {
  got=$(gerrit "changes/$project~$(printf '%s' "$BASE" | jq -sRr @uri)~$1?o=CURRENT_REVISION")
  case $got in
    2??) ;;
    404) return 1 ;;
    *) say "Gerrit didn't say whether there is a change $1 ($got): $(shown "$out")"; return 2 ;;
  esac
  jq -e --arg p "$GERRIT_PROJECT" --arg b "$BASE" --arg id "$1" \
    '.project == $p and .branch == $b and .change_id == $id' "$out" >/dev/null 2>&1 || {
    say "Gerrit's answer isn't the change $1: $(shown "$out")"
    return 2
  }
  cp "$out" "$tmp/change"
}

# take_change: writes the link of the change in $tmp/change, when it is the
# one to tell Lapilli of; status 3 with why it isn't.
take_change() {
  number=$(jq -r '._number // empty | numbers' "$tmp/change") || return 1
  case $number in '' | *[!0-9]*) say "Gerrit gave a change with no number"; return 1 ;; esac
  link=$base_url/c/$GERRIT_PROJECT/+/$number
  state=$(jq -r '.status // ""' "$tmp/change") || return 1
  case $state in
    NEW | MERGED | ABANDONED) ;;
    *) say "Gerrit didn't say change $number's status"; return 1 ;;
  esac
  got=$(gerrit accounts/self)
  case $got in 2??) ;; *) say "Gerrit didn't say who the token is ($got): $(shown "$out")"; return 1 ;; esac
  self=$(jq -r '._account_id // empty | numbers' "$out") || return 1
  [ -n "$self" ] || { say "Gerrit didn't say who the token is"; return 1; }
  if [ "$(jq -r '.owner._account_id // empty | numbers' "$tmp/change")" != "$self" ]; then
    printf "change %s has the Change-Id of this proposal and belongs to another account: it is neither pushed to nor taken as this proposal's. Propose the change again" "$number"
    return 3
  fi
  case $state in MERGED | ABANDONED) printf '%s\n' "$link"; return 0 ;; esac
  ref=$(jq -r '.revisions[.current_revision // ""].ref // ""' "$tmp/change") || return 1
  case $ref in
    refs/changes/*[!0-9/]*) ref= ;;
    refs/changes/[0-9]*) ;;
    *) ref= ;;
  esac
  [ -n "$ref" ] || { say "Gerrit didn't say change $number's current patch set"; return 1; }
  git -C "$work" fetch --quiet --no-tags origin "$ref" || return 1
  if [ "$(git -C "$work" rev-parse 'FETCH_HEAD^{tree}')" != "$(git -C "$work" rev-parse 'HEAD^{tree}')" ]; then
    printf 'change %s holds another change already, as after a patch set someone pushed: it is never pushed over. Abandon it, then propose the change again' "$number"
    return 3
  fi
  printf '%s\n' "$link"
}

# push_change B: the change committed on branch B, offered for review.
push_change() {
  # The same commit on every run while BASE hasn't moved, its dates BASE's,
  # so that pushed again it is "no new changes".
  when=$(git -C "$work" log -1 --format=%cI "$BASE") || return 1
  GIT_AUTHOR_NAME=${GIT_NAME:-Lapilli} GIT_AUTHOR_EMAIL=$GIT_EMAIL GIT_AUTHOR_DATE=$when \
    GIT_COMMITTER_NAME=${GIT_NAME:-Lapilli} GIT_COMMITTER_EMAIL=$GIT_EMAIL GIT_COMMITTER_DATE=$when \
    git -C "$work" commit --quiet --amend --no-edit --reset-author --no-verify || return 1
  cid=$(change_id "$1")
  lk=0
  look "$cid" || lk=$?
  case $lk in
    0) take_change; return ;;
    1) ;;
    *) return 1 ;;
  esac
  if ! git -C "$work" push --quiet origin "HEAD:refs/for/$BASE" >&2; then
    say "$1: the change wasn't pushed to refs/for/$BASE"
    return 1
  fi
  look "$cid" || { say "$1: pushed, and Gerrit doesn't give the change back yet: the next run looks for it"; return 1; }
  take_change
}

# A change merged is the proposal merged only when no one else's code is in
# it: Gerrit lets any registered user add a patch set, by default. Every
# patch set that changes code is to be the account's; the kinds that change
# none are left out, as a submit that rebases adds one under the submitter's
# name.
pr_state() {
  got=$(gerrit "changes/$project~$1?o=ALL_REVISIONS&o=DETAILED_ACCOUNTS")
  case $got in 2??) ;; *) say "Gerrit didn't give change $1 ($got)"; return 1 ;; esac
  cp "$out" "$tmp/asked"
  became=$(jq -er 'if .status == "MERGED" then "merged" elif .status == "ABANDONED" then "closed" elif .status == "NEW" then "open" else false end' "$tmp/asked") || return 1
  if [ "$became" = merged ]; then
    got=$(gerrit accounts/self)
    case $got in 2??) ;; *) say "Gerrit didn't say who the token is ($got): $(shown "$out")"; return 1 ;; esac
    self=$(jq -r '._account_id // empty | numbers' "$out") || return 1
    [ -n "$self" ] || { say "Gerrit didn't say who the token is"; return 1; }
    others=$(jq -er --arg me "$self" '[.revisions | if . == {} then error("none") else .[] end
      | select((.kind // "") as $k | ["TRIVIAL_REBASE", "TRIVIAL_REBASE_WITH_MESSAGE_UPDATE", "NO_CODE_CHANGE", "NO_CHANGE"] | index($k) | not)
      | select((.uploader._account_id | tostring) != $me)] | length' "$tmp/asked") || {
      say "Gerrit didn't give change $1's patch sets"
      return 1
    }
    if [ "$others" != 0 ]; then
      printf 'change %s was merged with a patch set another account uploaded, so what was merged may not be what was approved: check the change on Gerrit' "$1"
      return 3
    fi
  fi
  printf '%s\n' "$became"
}

# shellcheck source=lib.sh
. "$here/lib.sh"
main
