# Google Cloud Build

`cloudbuild.yaml` is for a pull request trigger, which gives `_PR_NUMBER`
and `_BASE_BRANCH`, with the token in Secret Manager as `backtest-token`
(`availableSecrets` wasn't checked against an account). Keep `lib.sh`,
`safe-path.sh` and `github.sh` in `ci/backtest/`. The clone's `origin` must
be able to fetch the branch the pull request goes into, which wasn't
checked for a private repository.

Set the trigger's comment control, so that an outside contributor's pull
request waits for an owner's `/gcbrun`: until then it gets no backtest and
no status. See [On other CI runners](../../README.md#google-cloud-build).
