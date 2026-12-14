# TeamCity

`settings.kts` is a `script` step for a build with the Pull Requests build
feature, whose parameters give the pull request and the branch it goes
into. Give it the password parameter `env.BACKTEST_TOKEN` (a token that may
comment on the pull request), and run it on pull request branches alone.
Keep `lib.sh`, `safe-path.sh` and `github.sh` in `ci/backtest/`.

Keep forks out with the build feature's "By authors" filter: a fork's pull
request then gets no backtest and no status. See
[On other CI runners](../../README.md#teamcity).
