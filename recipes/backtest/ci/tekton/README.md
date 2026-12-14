# Tekton

`task.yaml` is a Task for a PipelineRun that Pipelines-as-Code or a
TriggerBinding fills in: `pr` (`{{ pull_request_number }}`),
`target-branch` (`{{ target_branch }}`), `repository`, `prometheus-url`,
and, for a commit status, `status: "true"` with `head` (`{{ revision }}`).
The token is a Secret `backtest-token` with a key `token`, mounted as a
file. Keep `lib.sh`, `safe-path.sh` and `github.sh` in `ci/backtest/`.

Keep a fork's pull request out with Pipelines-as-Code's access rules, or,
with Triggers, with the interceptor's `secretRef` and a filter of your own:
it gets no backtest and no status. See
[On other CI runners](../../README.md#tekton).
