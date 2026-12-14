#!/usr/bin/env bash
# The ledger's, serve's and the command's tests in four shards, as CI runs
# them on Postgres (.github/workflows/ci.yml, postgres), where serve's alone
# take some twenty minutes in one job, the ledger's and the command's with
# half of serve's came to the go test limit, and half of serve's alone came
# to it in December 2026.
#
# Shard 1 runs the ledger's and the command's. Shards 2, 3 and 4 run serve's
# tests, in name order, each one of every three: the first, second and third
# of each three. Before running, the shard checks that the pattern it runs
# by lists exactly its tests among serve's: so every test runs in one shard,
# and one only.
#
#   test/shard.sh 1|2|3|4 [go test flags]
#
# With LAPILLI_TEST_POSTGRES naming a server, the ledgers are kept there
# (CONTRIBUTING.md); without, in SQLite.
set -euo pipefail
cd "$(dirname "$0")/.."

shard=${1:-}
case $shard in
  1 | 2 | 3 | 4) shift ;;
  *)
    echo "usage: test/shard.sh 1|2|3|4 [go test flags]" >&2
    exit 2
    ;;
esac

# The tests, examples and fuzz tests of the packages that a pattern lists,
# in name order: -list matches a name as -run and -skip do one without a
# slash.
names() {
  local pattern=$1
  shift
  go test -list "$pattern" "$@" | { grep -E '^(Test|Example|Fuzz)' || true; } | LC_ALL=C sort -u
}

if [ "$shard" = 1 ]; then
  echo "shard 1 runs the ledger's and the command's"
  exec go test "$@" ./internal/ledger ./cmd/lapilli
fi

serve=$(names . ./internal/serve)
# Shard 2 the first of each three of serve's tests, 3 the second, 4 the third.
mine=$(printf '%s\n' "$serve" | awk -v k=$((shard - 2)) 'NF && (NR - 1) % 3 == k')
re="^($(printf '%s\n' "$mine" | paste -sd '|' -))\$"

listed=$(names "$re" ./internal/serve)
if [ "$listed" != "$mine" ]; then
  echo "FAILED: shard $shard's pattern lists other tests of serve's than shard $shard's:" >&2
  diff <(printf '%s\n' "$mine") <(printf '%s\n' "$listed") >&2 || true
  exit 1
fi

total=$(printf '%s\n' "$serve" | grep -c . || true)
n=$(printf '%s\n' "$mine" | grep -c . || true)
echo "serve's $total tests: shard $shard runs $n"
exec go test -run "$re" "$@" ./internal/serve
