# Buildkite

`pipeline.yml` goes at `.buildkite/pipeline.yml`. It reads the pipeline's
secret `BACKTEST_TOKEN` (a token that may comment on the pull request) with
`buildkite-agent secret get`, which wasn't checked against a real agent.
Keep `lib.sh`, `safe-path.sh` and `github.sh` in `ci/backtest/`, from a
release after v0.76.0 (earlier ones don't read Buildkite's variables).

Through `lapilli serve`, set `LAPILLI_SERVE` in the step's `env`: it asks
`buildkite-agent oidc request-token` for a token of that audience, which a
trust entry of `ci: buildkite` takes. The entry pins a pipeline, not a
repository: whoever may edit the pipeline may change its repository.

A fork's pull request gets no backtest and no status: the step's condition
skips it. Keep "Build pull requests from third-party forked repositories"
off. See [On other CI runners](../../README.md#buildkite).
