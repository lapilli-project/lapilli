#!/bin/sh
# Copies the recipes the chart runs (recipes/incidents, recipes/changes,
# recipes/responses, recipes/backtest and recipes/watch, the files directly in
# each, without their READMEs or testdata) into
# charts/lapilli/files/recipes, from which serve.jobsAPI.copy (its responses/
# recipes, which need ../incidents beside them), serve.changes.pullRequests
# and serve.backtest.watch (which runs ../backtest) mount them.
# A test fails when the copies differ from recipes/. Run it from anywhere.
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
for dir in incidents changes responses backtest watch; do
  dest=$root/charts/lapilli/files/recipes/$dir
  rm -rf "$dest"
  mkdir -p "$dest"
  for f in "$root/recipes/$dir"/*; do
    [ -f "$f" ] || continue
    [ "$(basename "$f")" = README.md ] && continue
    # The action and its helper are a GitHub job's, not the watch's.
    case $dir/$(basename "$f") in backtest/action.yml | backtest/incidents-from.sh) continue ;; esac
    cp "$f" "$dest/"
  done
done
