#!/bin/sh
# Writes when Amazon CloudWatch alarms were in ALARM to stdout, from their
# history, as lapilli verdict --firings takes them: one firing a line. It uses
# the AWS CLI, signed in however it is.
#
#   SINCE, UNTIL  the period (ISO 8601; UNTIL defaults to now). CloudWatch
#                 keeps 30 days of history.
#   AWS_REGION    or the AWS CLI's own configuration
#   MAX_PAGES     of 100 records, at most for each of the two listings
#                 (default 1000)
#   MAX_BYTES     read in all, at most (default 268435456, 256 MiB)
#
# It needs cloudwatch:DescribeAlarmHistory and cloudwatch:DescribeAlarms.
set -eu
here=$(dirname "$0")
: "${SINCE:?the start of the period, such as 2026-11-01T00:00:00Z}"
until=${UNTIL:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}
for t in "$SINCE" "${UNTIL:-$SINCE}"; do
  # grep reads lines: a second line could carry anything past it.
  c=$t
  case $t in *[!0-9TZ:.+-]* | '') c=x ;; esac
  if ! printf '%s' "$c" | grep -Eq '^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?(Z|[+-][0-9]{2}:[0-9]{2})$'; then
    printf '%s: %s is not a time such as 2026-11-01T00:00:00Z\n' "cloudwatch.sh" "$t" >&2
    exit 1
  fi
done
# What is read is held by jq whole at the end, so it is held to MAX_BYTES
# in all.
max_bytes=${MAX_BYTES:-268435456}
case $max_bytes in
  '' | *[!0-9]* | 0* | ???????????????????*)
    printf 'cloudwatch.sh: MAX_BYTES is a number of bytes, from 1, of at most 18 digits, not %s\n' "$max_bytes" >&2
    exit 1
    ;;
esac
max_pages=${MAX_PAGES:-1000}
case $max_pages in
  '' | *[!0-9]* | 0* | ???????????????????*)
    printf 'cloudwatch.sh: MAX_PAGES is a number of pages, from 1, of at most 18 digits, not %s\n' "$max_pages" >&2
    exit 1
    ;;
esac
history=$(mktemp)
alarms=$(mktemp)
page=$(mktemp)
seen=$(mktemp)
trap 'rm -f "$history" "$alarms" "$page" "$seen"' EXIT
trap 'exit 1' INT TERM HUP
# every FILE ARGUMENT...: aws cloudwatch ARGUMENTs, a page of CloudWatch's a
# call, each answer one after another in FILE. Left to itself the CLI would
# read every page into memory before it wrote any, however many there were.
# Its own --max-items isn't used: resuming with --starting-token, it leaves
# composite alarms out of describe-alarms.
every() {
  into=$1
  shift
  next=
  pages=0
  : >"$seen"
  while :; do
    pages=$((pages + 1))
    if [ "$pages" -gt "$max_pages" ]; then
      printf 'cloudwatch.sh: more than %s pages; stopping, writing nothing (raise MAX_PAGES, or read a shorter period)\n' "$max_pages" >&2
      exit 1
    fi
    # To a file first: in a pipe, an aws that failed would go unnoticed.
    aws cloudwatch "$@" --max-records 100 --no-paginate ${next:+"--next-token=$next"} --output json >"$page"
    cat "$page" >>"$into"
    if [ $(($(wc -c <"$history") + $(wc -c <"$alarms"))) -gt "$max_bytes" ]; then
      printf 'cloudwatch.sh: more than %s bytes read in all; stopping, writing nothing (read a shorter period, or raise MAX_BYTES)\n' "$max_bytes" >&2
      exit 1
    fi
    next=$(jq -r '.NextToken // empty' "$page")
    [ -n "$next" ] || break
    # As JSON, on one line whatever it holds.
    mark=$(jq -c '.NextToken' "$page")
    if grep -Fxq -e "$mark" "$seen"; then
      printf 'cloudwatch.sh: a page token given before; stopping, writing nothing\n' >&2
      exit 1
    fi
    printf '%s\n' "$mark" >>"$seen"
  done
}
every "$history" describe-alarm-history --history-item-type StateUpdate --alarm-types MetricAlarm CompositeAlarm \
  --start-date "$SINCE" --end-date "$until" --scan-by TimestampAscending
every "$alarms" describe-alarms --alarm-types MetricAlarm CompositeAlarm
jq -c -n --arg since "$SINCE" --arg until "$until" --slurpfile history "$history" --slurpfile alarms "$alarms" -f "$here/cloudwatch.jq"
