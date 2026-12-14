# AWS CodeBuild

`buildspec.yml` is for a pull request webhook, with the token in Secrets
Manager as `backtest/github-token` (`env: secrets-manager:` wasn't checked
against an account) and the source's Git clone depth "Full". Keep `lib.sh`,
`safe-path.sh` and `github.sh` in `ci/backtest/`, from v0.76.2 or later
(earlier releases don't read CodeBuild's variables).

**Forks.** CodeBuild would run a fork's `buildspec.yml` and scripts with
the token and the project's role. Set the project's pull request build
policy
([Pull request comment approval](https://docs.aws.amazon.com/codebuild/latest/userguide/pull-request-build-policy.html)):
`requiresCommentApproval` `FORK_PULL_REQUESTS` (or `ALL_PULL_REQUESTS`),
`approverRoles` `GITHUB_ADMIN`, `GITHUB_MAINTAIN`, `GITHUB_WRITE`. Then a
fork's pull request gets no backtest and no status until one of those
approves it; read what it changes first. A buildspec kept in the project
doesn't help: the scripts come from the checkout. If you also filter on
`ACTOR_ACCOUNT_ID`, our advice (not AWS's) is to anchor the expression,
`^(1111|2222)$`. See
[On other CI runners](../../README.md#aws-codebuild).
