# CircleCI

`config.yml` goes at `.circleci/config.yml`. It needs a GitHub App
pipeline with a pull request trigger, whose pipeline values give the pull
request and the branch it goes into, and a context `backtest` with
`BACKTEST_TOKEN` (a token that may comment on the pull request). Keep
`lib.sh`, `safe-path.sh` and `github.sh` in `ci/backtest/`.

A fork's pull request gets no backtest and no status. Keep "Pass secrets to
builds from forked pull requests" off. See
[On other CI runners](../../README.md#circleci).
