#!/bin/sh
# Writes ServiceNow's incidents to stdout, as Lapilli's incidents file takes
# them, read through the Table API, GET /api/now/table/incident:
# https://www.servicenow.com/docs/r/zurich/api-reference/rest-apis/c_TableAPI.html
# (read 2026-12-14). Written from its reference, not checked against a real
# instance.
#
#   SERVICENOW_URL            the instance, such as
#                             https://example.service-now.com
#   SERVICENOW_USER           with SERVICENOW_PASSWORD_FILE, basic
#                             authentication
#   SERVICENOW_PASSWORD_FILE  a file holding that user's password
#   SERVICENOW_TOKEN_FILE     or, in their place, a file holding an OAuth
#                             access token
#   SERVICENOW_QUERY          an encoded query that narrows the incidents,
#                             such as priority=1 or
#                             major_incident_state=accepted; with no ^NQ, no
#                             ORDERBY, and no OR or ^ first
#   SINCE                     only incidents opened at or after this: a date
#                             such as 2026-10-01, taken as UTC, or an
#                             RFC 3339 time
#   SERVICENOW_START_FIELD    the field an incident starts at, such as
#                             u_outage_start (default opened_at); several,
#                             comma-separated, are tried in turn
#   SERVICENOW_END_FIELD      the same for its end (default
#                             resolved_at,closed_at)
#   SERVICENOW_LABELS         more labels from fields, such as
#                             team=assignment_group,priority=priority; the
#                             label service is business_service, or cmdb_ci
#                             where that is empty, unless this names service
#   PLAIN_HTTP                true takes an address over plain http, to any
#                             host, for a self-managed tool reached inside a
#                             cluster (default false: https, or this
#                             machine's)
#   MAX_PAGES                 of 100 incidents, at most (default 1000)
#   MAX_BYTES                 of the incidents of all pages, at most (default
#                             268435456, 256 MiB)
#
# Times are read as ServiceNow keeps them, in UTC (the value, never the
# display value, which is in the account's time zone). ServiceNow ignores a
# part of a query it can't read, such as a field spelled wrong, unless the
# instance's glide.invalid_query.returns_no_rows says otherwise: check what
# SERVICENOW_QUERY finds in the instance's own list first.
#
# A date is never taken for a time. An incident whose start isn't a time is
# skipped; one whose end isn't is kept with no end. Canceled incidents are
# left out. Each is said on stderr as a count, by why. When every incident
# found is skipped, it writes nothing and exits 1. It writes no alerts
# (README.md, "ServiceNow").
set -eu
here=$(dirname "$0")
die() {
  printf 'servicenow.sh: %s\n' "$*" >&2
  exit 1
}
: "${SERVICENOW_URL:?the instance, such as https://example.service-now.com}"
# PLAIN_HTTP=true takes an address over plain http, to any host, for an
# instance reached through something inside a cluster: the password or token
# is read by whatever is on the way there. Off by default.
case ${PLAIN_HTTP:-false} in
  true | false) ;;
  *) die "PLAIN_HTTP is true or false" ;;
esac
# The password or token goes where SERVICENOW_URL points: over https, or to
# this machine, for tests, and curl speaks no other scheme (proto). Neither
# is said: a user and password before @ would be in the log. The scheme may
# be in capitals, as curl takes it. This machine is 127.0.0.1, [::1] or
# localhost, with a port or not, and no name that only starts with one.
base=$SERVICENOW_URL
while :; do
  case $base in
    */) base=${base%/} ;;
    *) break ;;
  esac
done
proto=
case $base in
  *@*) die "SERVICENOW_URL holds a user or token before @, refused" ;;
  *[?#]* | *[[:space:][:cntrl:]]*) die "SERVICENOW_URL is the instance's address alone, with no query, fragment or space" ;;
  [Hh][Tt][Tt][Pp][Ss]://?*) proto='=https' ;;
  [Hh][Tt][Tt][Pp]://*)
    case ${base#*://} in
      127.0.0.1 | '[::1]' | [Ll][Oo][Cc][Aa][Ll][Hh][Oo][Ss][Tt]) proto='=http' ;;
      127.0.0.1[/:]* | '[::1]'[/:]* | [Ll][Oo][Cc][Aa][Ll][Hh][Oo][Ss][Tt][/:]*) proto='=http' ;;
    esac
    [ "${PLAIN_HTTP:-false}" = false ] || proto='=http'
    ;;
esac
[ -n "$proto" ] || die "SERVICENOW_URL is not https (PLAIN_HTTP=true takes plain http, to any host)"

# secret NAME FILE ENDS: what FILE holds, one line, with the characters of
# ENDS (a case pattern's class) that it ends in dropped: a line's end for a
# password, whose spaces are part of it, and any space for a token. Neither
# the secret nor what else the file holds is said.
secret() {
  s=$(cat "$2")
  while :; do
    case $s in
      *[$3]) s=${s%?} ;;
      *) break ;;
    esac
  done
  case $s in
    '' | *[[:cntrl:]]*) die "$1 doesn't hold one line" ;;
  esac
  printf '%s' "$s"
}
if [ -n "${SERVICENOW_TOKEN_FILE:-}" ]; then
  [ -z "${SERVICENOW_USER:-}${SERVICENOW_PASSWORD_FILE:-}" ] ||
    die "give SERVICENOW_TOKEN_FILE, or SERVICENOW_USER and SERVICENOW_PASSWORD_FILE, not both"
  token=$(secret SERVICENOW_TOKEN_FILE "$SERVICENOW_TOKEN_FILE" '[:space:]')
  case $token in
    *[!A-Za-z0-9._~+/=-]*) die "SERVICENOW_TOKEN_FILE doesn't hold a token: one line of letters, digits and - . _ ~ + / =" ;;
  esac
  auth="Bearer $token"
else
  [ -n "${SERVICENOW_USER:-}" ] && [ -n "${SERVICENOW_PASSWORD_FILE:-}" ] ||
    die "give SERVICENOW_USER and SERVICENOW_PASSWORD_FILE, or SERVICENOW_TOKEN_FILE"
  case $SERVICENOW_USER in
    *:* | *[[:cntrl:]]*) die "SERVICENOW_USER is a user name: basic authentication takes none with : in it" ;;
  esac
  password=$(secret SERVICENOW_PASSWORD_FILE "$SERVICENOW_PASSWORD_FILE" "$(printf '\r')
")
  auth="Basic $(printf '%s:%s' "$SERVICENOW_USER" "$password" | base64 | tr -d '\n')"
fi

max=${MAX_PAGES:-1000}
case $max in
  '' | *[!0-9]* | 0* | ???????????????????*) die "MAX_PAGES is a number of pages, from 1, of at most 18 digits, not $max" ;;
esac
# The pages together are read whole by jq at the end.
max_bytes=${MAX_BYTES:-268435456}
case $max_bytes in
  '' | *[!0-9]* | 0* | ???????????????????*) die "MAX_BYTES is a number of bytes, from 1, of at most 18 digits, not $max_bytes" ;;
esac
# SINCE checked before it reaches the query: as seconds since 1970.
since=
if [ -n "${SINCE:-}" ]; then
  since=$(printf '%s' "$SINCE" | jq -sRr -L "$here" 'include "bounds";
    (if test("\\A[0-9]{4}-[0-9]{2}-[0-9]{2}\\z") then . + "T00:00:00Z" else . end)
    | [time_of] | if . == [] then error("SINCE") else .[0] | epoch end' 2>/dev/null) ||
    die "SINCE is a date such as 2026-10-01, or an RFC 3339 time"
fi
narrow=${SERVICENOW_QUERY:-}
case $narrow in
  *[[:cntrl:]]*) die "SERVICENOW_QUERY is one line" ;;
  # It is put after the term that keeps to SINCE and before the order the
  # pages are read in: ^NQ starts a query that term is no part of, a leading
  # OR or ^ joins it, and an ORDERBY would sort ahead of that order, so that
  # pages could pass records over.
  '^'* | OR* | NQ* | *'^NQ'* | *'^ORDERBY'*)
    die "SERVICENOW_QUERY only narrows the incidents: it takes no ^NQ and no ORDERBY, and doesn't start with OR or ^" ;;
esac
# The instance, which the ids carry, since two instances number their
# incidents alike: the first label of a name under service-now.com, and else
# the whole host. A name that wouldn't fit an id, or holds another character,
# is cut, with a checksum of the whole of it.
instance=${base#*://}
instance=${instance%%/*}
case $instance in
  '['*) ;;
  *) instance=${instance%%:*} ;;
esac
instance=$(printf '%s' "$instance" | LC_ALL=C tr '[:upper:]' '[:lower:]')
instance=${instance%.}
case $instance in
  *.service-now.com) instance=${instance%%.*} ;;
esac
short=$(printf '%s' "$instance" | LC_ALL=C tr -c 'a-z0-9._-' '-' | cut -c1-26)
if [ "$short" != "$instance" ]; then
  short=$(printf '%s' "$short" | cut -c1-15)-$(printf '%s' "$instance" | cksum | cut -d' ' -f1)
fi
instance=$short
start=${SERVICENOW_START_FIELD:-}
end=${SERVICENOW_END_FIELD:-}
labels=${SERVICENOW_LABELS:-}
# The settings checked, and only the fields they name asked for. An unset
# start or end is the default, and not one to look for in the answers.
set -- --arg labels "$labels" --arg since "$since"
[ -z "$start" ] || set -- "$@" --arg start "$start"
[ -z "$end" ] || set -- "$@" --arg end "$end"
fields=$(jq -nr -L "$here" "$@" -f "$here/servicenow.jq") || exit 1

# The query asks from a day before SINCE, since ServiceNow reads a date in a
# query in the account's time zone; servicenow.jq keeps to SINCE exactly.
query=
add() { query=${query:+$query^}$1; }
if [ -n "$since" ]; then
  add "opened_at>=$(jq -nr --argjson t "$since" '$t - 86400 | floor | strftime("%Y-%m-%d %H:%M:%S")')"
fi
[ -z "$narrow" ] || add "$narrow"
add ORDERBYopened_at
add ORDERBYsys_id
query=$(printf '%s' "$query" | jq -sRr @uri)

all=$(mktemp)
out=$(mktemp)
got=$(mktemp)
heads=$(mktemp)
failed=$(mktemp)
trap 'rm -f "$all" "$out" "$got" "$heads" "$failed"' EXIT
trap 'exit 1' INT TERM HUP
# into FILE CURL-ARGUMENTS: curl's answer into FILE, 16 MiB of it at most
# whatever curl's version (before 8.4.0, --max-filesize caps only an
# answer that says its length first), and its HTTP status, as the headers
# curl wrote to $heads (-D) say, on stdout. It fails when curl does, or
# past 16 MiB. curl's stdin is its own, it reads no .curlrc (-q), and takes
# no [ or { in an address as a range of them (-g).
into() {
  i_file=$1
  shift
  : >"$failed"
  { curl -q -g "$@" -o - || echo x >"$failed"; } | head -c 16777217 >"$i_file"
  if [ "$(wc -c <"$i_file")" -gt 16777216 ]; then
    printf 'servicenow.sh: an answer is more than 16 MiB; writing nothing\n' >&2
    return 1
  fi
  [ ! -s "$failed" ] || return 1
  i_code=$(sed -n 's/^HTTP\/[0-9.]* \([0-9][0-9][0-9]\).*/\1/p' "$heads" | tail -n 1)
  printf '%s' "${i_code:-000}"
}
# get URL: the answer in $got, its status in $code. A 429 is waited out as
# its Retry-After says, two minutes at most, five times a request and ten
# minutes in all a run; without one, 5 seconds, then twice as long each
# time. Called in this shell, not in $(...), which would forget the code.
naps=0
waited=0
get() {
  waits=0
  backoff=5
  while :; do
    code=$(printf 'Authorization: %s\n' "$auth" |
      into "$got" -sS --proto "$proto" --max-time 60 --max-filesize 16777216 -H @- -H 'Accept: application/json' -D "$heads" "$1") || exit 1
    [ "$code" = 429 ] || return 0
    waits=$((waits + 1))
    wait=$(tr -d '\r' <"$heads" | awk 'tolower($1) == "retry-after:" { v = $2 } END { print v }')
    case $wait in
      '' | *[!0-9]*)
        wait=$backoff
        backoff=$((backoff * 2))
        ;;
    esac
    # Leading zeros off: $((...)) would read 08 as octal, and fail.
    wait=${wait#"${wait%%[!0]*}"}
    wait=${wait:-0}
    [ "${#wait}" -le 3 ] && [ "$wait" -le 120 ] || wait=120
    if [ "$waits" -gt 5 ] || [ $((waited + wait)) -gt 600 ]; then
      die "ServiceNow still says too many requests after $naps waits, $waited seconds in all; stopping, writing nothing"
    fi
    sleep "$wait"
    naps=$((naps + 1))
    waited=$((waited + wait))
  done
}
# header NAME: the values of the answer's headers of that name.
header() { tr -d '\r' <"$heads" | awk -v n="$1:" 'tolower($1) == n { sub(/^[^:]*:[ \t]*/, ""); print }'; }

offset=0
pages=0
rows=0
total=
was=
while :; do
  pages=$((pages + 1))
  [ "$pages" -le "$max" ] || die "more than $max pages; stopping, writing nothing (raise MAX_PAGES, set SINCE later, or narrow SERVICENOW_QUERY)"
  get "$base/api/now/table/incident?sysparm_display_value=all&sysparm_exclude_reference_link=true&sysparm_limit=100&sysparm_offset=$offset&sysparm_fields=$fields&sysparm_query=$query"
  case $code in
    2??) ;;
    *) die "ServiceNow answered $code; writing nothing" ;;
  esac
  jq -se 'length == 1 and (.[0] | type == "object" and (.result | type == "array" and all(type == "object")))' "$got" >/dev/null 2>&1 ||
    die "ServiceNow answered something that is not a list of incidents; writing nothing (is SERVICENOW_URL the instance, and is it awake?)"
  n=$(jq '.result | length' "$got")
  if [ "$n" -gt 0 ]; then
    this=$(jq -c '.result[0]' "$got" | cksum)
    [ "$this" != "$was" ] || die "the API gave the same page again; stopping, writing nothing"
    was=$this
  fi
  jq -c '.result[]' "$got" >>"$all"
  [ "$(wc -c <"$all")" -le "$max_bytes" ] || die "the incidents are more than $max_bytes bytes in all; stopping, writing nothing (set SINCE later, narrow SERVICENOW_QUERY, or raise MAX_BYTES)"
  rows=$((rows + n))
  # There is a next page when the Link header names one; with no such
  # header, while X-Total-Count says there are more, or else while a page is
  # full. The address in the header is never asked: the token is sent to
  # SERVICENOW_URL alone.
  links=$(header link)
  count=$(header x-total-count | tail -n 1)
  case $count in
    '' | *[!0-9]*) ;;
    *) [ "${#count}" -gt 9 ] || total=${count#"${count%%[!0]*}"} ;;
  esac
  offset=$((offset + 100))
  case $links in
    '')
      if [ -n "$total" ]; then
        [ "$offset" -lt "$total" ] || break
      else
        [ "$n" -ge 100 ] || break
      fi
      ;;
    *'rel="next"'*) ;;
    *) break ;;
  esac
done
# What the search counted and the account wasn't given: ServiceNow counts
# before its access rules leave records out.
if [ -n "$total" ] && [ "$rows" -lt "$total" ]; then
  [ "$rows" -gt 0 ] || die "the search counted $total incidents and gave none: can the account read them? writing nothing"
  printf 'servicenow.sh: the search counted %s incidents and gave %s: the account may not read the others\n' "$total" "$rows" >&2
fi

set -- --arg labels "$labels" --arg since "$since" --arg instance "$instance"
[ -z "$start" ] || set -- "$@" --arg start "$start"
[ -z "$end" ] || set -- "$@" --arg end "$end"
jq -s -L "$here" "$@" -f "$here/servicenow.jq" "$all" >"$out"
# Counts alone: nothing an incident holds is said.
jq -r 'def by: [group_by(.)[] | "\(.[0]) (\(length))"] | join("; ");
  (select(.canceled > 0) | "servicenow.sh: left out \(.canceled) canceled incidents"),
  (select(.twice > 0) | "servicenow.sh: left out \(.twice) incidents whose number another has"),
  (select(.skipped != []) | "servicenow.sh: skipped \(.skipped | length) of \(.found) incidents: \(.skipped | by)"),
  (select(.noend != []) | "servicenow.sh: kept \(.noend | length) of \(.found) incidents with no end: \(.noend | by)"),
  (select(.cut != []) | "servicenow.sh: kept \(.cut | length) of \(.found) incidents with label values left out: \(.cut | by)"),
  (.unknown[] | "servicenow.sh: no incident has the field \(.): is it spelled as the column is?")' "$out" >&2
if [ "$(jq '.found > 0 and .incidents == []' "$out")" = true ]; then
  die "every incident found was skipped; writing nothing (see SERVICENOW_START_FIELD, or narrow SERVICENOW_QUERY to incidents whose start is filled in)"
fi
jq '{incidents}' "$out"
