# AWS CodeBuild

`buildspec.yml` is for a pull request webhook, with the token in Secrets
Manager as `backtest/github-token` (`env: secrets-manager:` wasn't checked
against an account) and the source's Git clone depth "Full". Keep `lib.sh`,
`safe-path.sh` and `github.sh` in `ci/backtest/`, from a release after
v0.76.0 (earlier ones don't read CodeBuild's variables).

What CodeBuild does with a fork's pull request isn't documented where it
was read: filter the webhook's events to your own contributors, so that a
fork's pull request gets no backtest and no status. See
[On other CI runners](../../README.md#aws-codebuild).
