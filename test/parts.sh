#!/usr/bin/env bash
# The tests in two parts, as CI runs them on macOS and on the latest Go
# (.github/workflows/ci.yml, test-macos and latest-go): serve's package,
# which takes the most, and every other package. What isn't serve's is the
# rest's, so a new package is in a part without being named here.
#
#   test/parts.sh serve|"the rest" [go test flags]
set -euo pipefail
cd "$(dirname "$0")/.."

serve=lapilli.dev/internal/serve
part=${1:-}
case $part in
  serve)
    shift
    exec go test "$@" "$serve"
    ;;
  "the rest")
    shift
    all=$(go list ./...)
    rest=$(grep -vxF "$serve" <<<"$all")
    # One fewer than all, or serve's package has another name now.
    if [ "$(wc -l <<<"$rest")" -ne "$(($(wc -l <<<"$all") - 1))" ]; then
      echo "FAILED: $serve isn't a package" >&2
      exit 1
    fi
    # shellcheck disable=SC2086 # a list of packages, split into its paths
    exec go test "$@" $rest
    ;;
  *)
    echo 'usage: test/parts.sh serve|"the rest" [go test flags]' >&2
    exit 2
    ;;
esac
