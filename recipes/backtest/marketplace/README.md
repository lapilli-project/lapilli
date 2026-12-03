# Lapilli alert rules backtest

Backtests the Prometheus, Loki and Grafana alert rules a pull request
changes against the metric history, and comments the report on the pull
request. This repository is the GitHub Action of [Lapilli](https://lapilli.dev),
released with each Lapilli release; its code and its full documentation are
in [lapilli-project/lapilli](https://github.com/lapilli-project/lapilli/tree/main/recipes/backtest),
`recipes/backtest`.

```yaml
on:
  pull_request:
    paths: ['alerts/**']
permissions:
  contents: read
  pull-requests: write
jobs:
  backtest:
    # Never for a fork's pull request.
    if: github.event.pull_request.head.repo.full_name == github.repository
    runs-on: ubuntu-latest # one that can reach your Prometheus
    steps:
      - uses: actions/checkout@v4
        with: {fetch-depth: 2, persist-credentials: false}
      - uses: lapilli-project/backtest-action@COMMIT-OF-THE-vX.Y.Z-TAG # vX.Y.Z
        with:
          paths: alerts
          incidents: incidents.yaml
          prometheus-url: ${{ vars.PROMETHEUS_URL }}
          since: 14d
```

Pin the action by the commit of a release's tag. That pins the Lapilli
release it installs too, and Dependabot moves both.

The inputs are those of
[recipes/backtest/action.yml](https://github.com/lapilli-project/lapilli/blob/main/recipes/backtest/action.yml),
without the old names `gcp-project` and `expect-required`.

The full README covers the
[inputs](https://github.com/lapilli-project/lapilli/blob/main/recipes/backtest/README.md),
other CI systems, the backtest through `lapilli serve`, pull requests from
forks, and safety.

Report issues in [lapilli-project/lapilli](https://github.com/lapilli-project/lapilli/issues),
and vulnerabilities as [SECURITY.md](SECURITY.md) says.

License: Apache-2.0.
