#!/usr/bin/env bash
# Which of CI's end-to-end jobs, and whether its replaydiff job, a pull
# request's changes reach (.github/workflows/ci.yml, changes): the changed paths on stdin, a line
# each; on stdout, a line for each job, its id=true or id=false, as
# $GITHUB_OUTPUT takes them. On a pull request, a job runs only when
# reached; on main, on the schedule and when asked, every job runs,
# whatever this says.
#
# A job is reached by what its script builds, runs, sources or mounts:
# lapilli itself, which each one builds (go.mod, go.sum, cmd/ and
# internal/, but their tests and testdata), the script, and what it reads
# of the repository. e2e-compat, which replays against Thanos and
# VictoriaMetrics, is reached by the packages that read the history and
# replay it alone (internal/prom, internal/replay, internal/rules and
# internal/source), not by the rest of lapilli; e2e-kubernetes, which checks
# the replay of a real rule set against what Prometheus fired, by those and
# by what sets the replay beside it (internal/verdict, internal/firing, and
# the verdict command, cmd/lapilli/check.go and verdict.go); e2e-rollouts,
# which checks the changes read from a real kube-state-metrics, by what reads
# the history (internal/prom, internal/source), internal/response and the
# commands that use it (cmd/lapilli/responses.go, and those above);
# e2e-routing, which holds the notifications worked out from an alert
# manager's configuration to a real one's, by what works them out
# (internal/routing, internal/content, cmd/lapilli/notifications.go), by
# what replays the rules and sets the firings beside them (as e2e-kubernetes
# is reached) and by what reads the history. A path that reaches none
# is named so (Markdown, docs/, site/, assets/, Go's tests,
# test/shard.sh, test/parts.sh and test/fuzz.sh, test/parsediff, test/promqldiff,
# recipes/backtest/marketplace, other
# workflows); a path named nowhere here reaches every job.
# What serve's pages are drawn with alone (its templates, stylesheet, icons
# and translations) reaches the jobs that read a page: e2e, e2e-service,
# e2e-signin and e2e-serve-lb; and the templates a proposal's page and the
# new rule's form are drawn with, those that fill in their forms too
# (e2e-changes, e2e-loki, e2e-elasticsearch and e2e-gerrit;
# TestWorkflowPagesRead works out which templates). The others ask the API alone. On main every job runs.
# replaydiff, which replays the public rule sets (test/rulesets) beside
# promtool, is reached by itself and them, by every package of lapilli it
# builds (internal/prom, internal/replay, internal/rules, internal/firing,
# internal/scenario, internal/verdict, internal/routing, internal/content,
# internal/incident, internal/graph, internal/sse and internal/egress: go
# list -deps -test ./... in test/replaydiff), by the chart's alerts on lapilli
# itself (charts/lapilli/files/alerts.yaml, which it runs promtool over), and by
# what reaches every job.
# shellcheck disable=SC2086 # a list of jobs, split into its ids
set -euo pipefail

lapilli="e2e e2e-replicas e2e-serve-lb e2e-service e2e-postgres e2e-signin e2e-changes e2e-backtest e2e-backtest-jenkins e2e-gerrit e2e-loki e2e-elasticsearch e2e-rendered e2e-dashboard e2e-ratelimit"
e2es="$lapilli e2e-compat e2e-kubernetes e2e-rollouts e2e-routing"
jobs="$e2es replaydiff"
chart="e2e e2e-replicas e2e-serve-lb e2e-service e2e-rendered e2e-dashboard"
image="e2e e2e-replicas e2e-serve-lb e2e-service"
pages="e2e e2e-serve-lb e2e-service e2e-signin"

reached=" "
to() {
  for j in "$@"; do reached="$reached$j "; done
}

while IFS= read -r f || [ -n "$f" ]; do
  case $f in
    '') ;;
    # lapilli, which every job builds, and what runs the jobs
    go.mod | go.sum | .github/workflows/ci.yml | test/e2e/reached.sh) to $jobs ;;
    *.md | docs/* | site/* | assets/* | .github/* | LICENSE | .gitignore) ;;
    # the Marketplace action's generator, run by Go's tests alone
    recipes/backtest/marketplace/*) ;;
    # test/replaydiff, a module of its own, and the rule sets it replays
    test/replaydiff/* | test/rulesets/*) to replaydiff ;;
    # test/parsediff and test/promqldiff, modules of their own, run by their own jobs
    *_test.go | */testdata/* | test/shard.sh | test/parts.sh | test/fuzz.sh | test/screenshots/* | test/parsediff/* | test/promqldiff/*) ;;
    # what reads the history, which e2e-compat and e2e-rollouts check too
    internal/prom/*) to $jobs ;;
    internal/source/*) to $e2es ;;
    # what replays it, which e2e-compat checks too
    internal/replay/* | internal/rules/*) to $lapilli e2e-compat e2e-kubernetes e2e-routing replaydiff ;;
    # what sets the replay beside what really fired
    internal/firing/*) to $lapilli e2e-kubernetes e2e-rollouts e2e-routing replaydiff ;;
    internal/verdict/*) to $lapilli e2e-kubernetes e2e-rollouts e2e-routing replaydiff ;;
    cmd/lapilli/check.go | cmd/lapilli/verdict.go) to $lapilli e2e-kubernetes e2e-rollouts e2e-routing ;;
    # what works out who a firing reached from the alert manager's configuration
    internal/routing/* | internal/content/*) to $lapilli e2e-routing replaydiff ;;
    cmd/lapilli/notifications.go) to $lapilli e2e-routing ;;
    # what reads the changes made to workloads from the history
    internal/response/* | cmd/lapilli/responses.go) to $lapilli e2e-rollouts ;;
    # promtool is run through it, in replaydiff too
    internal/scenario/*) to $lapilli replaydiff ;;
    # the rest of what replaydiff builds
    internal/incident/* | internal/graph/* | internal/sse/* | internal/egress/*) to $lapilli replaydiff ;;
    # a notification's link to its firing, which e2e-routing opens too
    internal/serve/firinglink.go | internal/ledger/firinglink.go) to $lapilli e2e-routing ;;
    recipes/links/*.tmpl) to e2e-routing e2e-service ;;
    # what the pages alone are drawn with
    internal/serve/templates/firstuse.html | internal/serve/templates/flow.html | internal/serve/templates/layout.html | \
      internal/serve/templates/proposals.html | internal/serve/templates/rule.html | internal/serve/templates/work.html) to $pages e2e-changes e2e-gerrit e2e-loki e2e-elasticsearch e2e-rendered ;;
    internal/serve/templates/*.html | internal/serve/static/* | internal/serve/icons/*.svg | internal/serve/i18n/*.json) to $pages ;;
    cmd/* | internal/*) to $lapilli ;;
    # the chart's alerts on lapilli itself, which replaydiff runs promtool over
    charts/lapilli/files/alerts.yaml) to $chart replaydiff ;;
    charts/*) to $chart ;;
    Dockerfile | .dockerignore) to $image ;;
    test/e2e/stack.yaml) to e2e e2e-replicas e2e-serve-lb ;;
    # sourced by run.sh and service.sh, which take their images through it
    test/e2e/images.sh) to e2e e2e-service ;;
    test/e2e/signin-lib.sh) to e2e-signin e2e-serve-lb e2e-service ;;
    test/e2e/run.sh) to e2e ;;
    test/e2e/replicas.sh) to e2e-replicas ;;
    test/e2e/serve-lb.sh) to e2e-serve-lb ;;
    # the browser's pages: browse.mjs, with test/a11y's packages
    test/e2e/service.sh | test/e2e/service.yaml | test/e2e/browse.mjs | test/a11y/*) to e2e-service ;;
    test/e2e/postgres.sh) to e2e-postgres ;;
    test/e2e/signin.sh) to e2e-signin ;;
    recipes/changes/gerrit.sh) to e2e-gerrit ;;
    recipes/changes/lib.sh) to e2e-changes e2e-gerrit e2e-rendered ;;
    recipes/changes/gitea.sh) to e2e-changes e2e-rendered ;;
    test/e2e/changes.sh | recipes/changes/*) to e2e-changes ;;
    test/e2e/backtest.sh | recipes/watch/*) to e2e-backtest ;;
    test/e2e/gerrit.sh | recipes/backtest/gerrit.sh) to e2e-gerrit ;;
    # the Gitea and Prometheus both backtest tests run against, and the recipes
    test/e2e/backtest-lib.sh) to e2e-backtest e2e-backtest-jenkins ;;
    recipes/backtest/lib.sh | recipes/backtest/safe-path.sh) to e2e-backtest e2e-backtest-jenkins e2e-gerrit ;;
    recipes/backtest/*) to e2e-backtest e2e-backtest-jenkins ;;
    test/e2e/backtest-jenkins.sh | test/e2e/jenkins/*) to e2e-backtest-jenkins ;;
    test/e2e/loki.sh) to e2e-loki ;;
    test/e2e/elasticsearch.sh) to e2e-elasticsearch ;;
    # the chart's git.sh, checked to be recipes/versions/git.sh
    test/e2e/rendered.sh | recipes/versions/*) to e2e-rendered ;;
    test/e2e/dashboard.sh) to e2e-dashboard ;;
    test/e2e/ratelimit.sh) to e2e-ratelimit ;;
    test/e2e/compat.sh) to e2e-compat ;;
    test/e2e/kubernetes-rules.sh) to e2e-kubernetes ;;
    # the missed evaluations counted by the scripts that read a real server's period (and measure.sh, by hand)
    test/e2e/missed.sh) to e2e-loki e2e-elasticsearch e2e-compat e2e-kubernetes ;;
    # the replay's measurements, taken by hand (.github/workflows/measure.yml)
    test/e2e/measure.sh | test/e2e/measure-feed/*) ;;
    test/e2e/rollouts.sh) to e2e-rollouts ;;
    test/e2e/kps-lib.sh) to e2e-kubernetes e2e-rollouts ;;
    test/e2e/routing.sh | test/e2e/routing/*) to e2e-routing ;;
    # the other recipes are run by Go's tests, against stand-ins
    recipes/firings/* | recipes/incidents/* | recipes/trackers/*) ;;
    *) to $jobs ;;
  esac
done

for j in $jobs; do
  case $reached in
    *" $j "*) echo "$j=true" ;;
    *) echo "$j=false" ;;
  esac
done
