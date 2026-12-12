#!/usr/bin/env bash
# Fuzzes the fuzz tests (go test -fuzz), each for FUZZTIME (2m when unset):
# the main module's, test/parsediff's and test/promqldiff's, found by their names (func
# FuzzX(f *testing.F)), so a new one is fuzzed with no list here to keep.
#
#   test/fuzz.sh                 every one, in name order
#   test/fuzz.sh PART/PARTS      every PARTS-th of them, from the PART-th:
#                                CI's weekly fuzzing, in parts
#   test/fuzz.sh --changed       those that the paths on stdin, a line
#                                each, reach: CI's, on a pull request
#   test/fuzz.sh --list          the fuzz tests, as DIR NAME, run with
#                                --changed to see which a change reaches
#
# A change reaches a fuzz test through a package of this repository that
# its tests build, its own among them: a file in that package's directory,
# or under its testdata. Its module's go.mod or go.sum reaches every one of
# the module, and this script every one.
#
# Each runs whatever another does, and the script fails when one has: a
# failing input is in its package's testdata/fuzz, where go test writes it
# (`go test -run 'FuzzX/NAME'` runs it again).
set -euo pipefail
cd "$(dirname "$0")/.."

fuzztime=${FUZZTIME:-2m}
mode=all part=1 parts=1
if [[ ${1:-} =~ ^([1-9][0-9]*)/([1-9][0-9]*)$ ]]; then
  part=${BASH_REMATCH[1]} parts=${BASH_REMATCH[2]}
  if [ "$part" -gt "$parts" ]; then
    echo "test/fuzz.sh: part $part of $parts" >&2
    exit 2
  fi
elif [ "${1:-}" = --changed ] || [ "${1:-}" = --list ]; then
  mode=${1#--}
elif [ -n "${1:-}" ]; then
  echo "usage: test/fuzz.sh [PART/PARTS | --changed | --list]" >&2
  exit 2
fi

# module DIR: the module DIR is in.
module() {
  case $1 in
    test/parsediff | test/parsediff/*) echo test/parsediff ;;
    test/promqldiff | test/promqldiff/*) echo test/promqldiff ;;
    *) echo . ;;
  esac
}

# gotest MODULE ARGS...: go, in MODULE. test/parsediff and test/promqldiff
# take their modules' requirements as they find them (-mod=mod), as
# CONTRIBUTING.md runs them.
gotest() {
  local mod=$1
  shift
  if [ "$mod" = . ]; then
    go "$@"
  else
    (cd "$mod" && GOFLAGS=-mod=mod go "$@")
  fi
}

# pkg DIR: DIR as a package path in its module.
pkg() {
  local mod
  mod=$(module "$1")
  if [ "$mod" = . ]; then
    echo "./$1"
  elif [ "$1" = "$mod" ]; then
    echo .
  else
    echo "./${1#"$mod"/}"
  fi
}

# The fuzz tests, a line each: DIR NAME, in order.
fuzztests() {
  grep -rlE '^func Fuzz[A-Za-z0-9_]*\(f \*testing\.F\)' --include='*_test.go' cmd internal test/parsediff test/promqldiff |
    while IFS= read -r f; do
      grep -oE '^func Fuzz[A-Za-z0-9_]*\(f \*testing\.F\)' "$f" | sed -e 's/^func //' -e 's/(.*//' -e "s|^|${f%/*} |"
    done | LC_ALL=C sort -u
}

# deps DIR: the directories of this repository's packages that DIR's tests
# build, DIR's own among them.
deps() {
  local mod root
  mod=$(module "$1")
  root=$PWD
  gotest "$mod" list -test -deps \
    -f '{{with .Module}}{{if or (eq .Path "lapilli.dev") (eq .Path "lapilli.dev/test/parsediff") (eq .Path "lapilli.dev/test/promqldiff")}}{{$.Dir}}{{end}}{{end}}' \
    "$(pkg "$1")" | sed "s|^$root/||" | LC_ALL=C sort -u
}

all=$(fuzztests)
if [ -z "$all" ]; then
  echo "test/fuzz.sh: no fuzz tests found" >&2
  exit 1
fi
if [ "$mode" = list ]; then
  printf '%s\n' "$all"
  exit 0
fi

picked=
if [ "$mode" = changed ]; then
  changed=$(cat)
  everything=false
  while IFS= read -r p; do
    [ "$p" = test/fuzz.sh ] && everything=true
  done <<<"$changed"
  # reaches DIR: whether a changed path reaches DIR's fuzz tests.
  reaches() {
    local mod deps d p
    $everything && return 0
    mod=$(module "$1")
    deps=$(deps "$1")
    while IFS= read -r p; do
      [ -n "$p" ] || continue
      if [ "$mod" = . ]; then
        case $p in go.mod | go.sum) return 0 ;; esac
      else
        case $p in "$mod/go.mod" | "$mod/go.sum") return 0 ;; esac
      fi
      while IFS= read -r d; do
        [ "${p%/*}" = "$d" ] && return 0
        case $p in "$d"/testdata/*) return 0 ;; esac
      done <<<"$deps"
    done <<<"$changed"
    return 1
  }
  dirs=$(printf '%s\n' "$all" | cut -d' ' -f1 | uniq)
  while IFS= read -r d; do
    if reaches "$d"; then
      picked=$picked$(printf '%s\n' "$all" | awk -v d="$d" '$1 == d')$'\n'
    fi
  done <<<"$dirs"
else
  i=0
  while IFS= read -r t; do
    i=$((i + 1))
    if [ $(((i - part) % parts)) -eq 0 ]; then
      picked=$picked$t$'\n'
    fi
  done <<<"$all"
fi

picked=$(printf '%s' "$picked" | sed '/^$/d')
if [ -z "$picked" ]; then
  echo "no fuzz test to run"
  exit 0
fi
echo "fuzzing, $fuzztime each:"
printf '%s\n' "$picked" | sed 's/^/  /'

failed=
while IFS=' ' read -r dir name; do
  [ -z "${GITHUB_ACTIONS:-}" ] || echo "::group::$dir $name"
  mod=$(module "$dir")
  if ! gotest "$mod" test -run '^$' -fuzz "^$name\$" -fuzztime "$fuzztime" "$(pkg "$dir")"; then
    failed="$failed $dir:$name"
  fi
  [ -z "${GITHUB_ACTIONS:-}" ] || echo "::endgroup::"
done <<<"$picked"

if [ -n "$failed" ]; then
  echo "failed:$failed" >&2
  exit 1
fi
