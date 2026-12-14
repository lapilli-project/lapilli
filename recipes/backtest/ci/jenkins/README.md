# Jenkins

`Jenkinsfile` backtests a pull request's alert rules in a multibranch
pipeline or an organization folder. Keep `lib.sh`, `safe-path.sh` and the
host's script in `ci/backtest/`, from a release after v0.76.0 (earlier ones
don't read Jenkins' variables).

It expects, in the branch source:

- the strategy "Merging the pull request with the current target branch
  revision"; with "The current pull request revision" only, add the
  "Specify ref specs" trait with `+refs/heads/*:refs/remotes/@{remote}/*`;
- trust "From users with Admin or Write permission", or narrower: of a pull
  request from anyone else Jenkins takes this `Jenkinsfile` from the base
  branch;
- with GitHub Branch Source, 1989.v8b_98b_d4859b_7 or later (Jenkins'
  advisory SECURITY-3876, 2026-12-09).

A fork's pull request gets no backtest and no status. The gate is the job's
own result, which Jenkins reports on the head. See
[On other CI runners](../../README.md#jenkins).
