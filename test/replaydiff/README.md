# replaydiff

Is the replay right on the rules people run? Every alerting rule of the
public rule sets ([test/rulesets](../rulesets/README.md)) is given series
made to fire and resolve it, replayed over them by Lapilli, and set beside
what Prometheus's own ruler does over the same series, as `promtool test
rules` runs it: at every evaluation of the period, the same alerts with the
same labels, or the rule differs. No server is run. A module of its own,
with Prometheus as a library; the root `go.mod` doesn't know it.

```sh
cd test/replaydiff
PROMTOOL=/path/to/promtool go test -v ./...            # every rule, a few minutes
PROMTOOL=/path/to/promtool go test ./... -every 2m     # where a group gives no interval, evaluate every 2m
PROMTOOL=/path/to/promtool go test -v ./... -rule '^etcd/|PostgresqlReplicationLag'
```

Without `PROMTOOL` the comparison is skipped. CI's `replaydiff` job runs it
on a pull request that reaches it (`test/e2e/reached.sh`) with the promtool
of the Prometheus release this module requires, and the weekly `upstream`
workflow with the latest release's. After a change to what the main module
requires, `go mod tidy` here.

## How

- **The series** (`generate.go`) are made from each rule's selectors and the
  numbers it compares with: a timeline with quiet and active stretches, a
  burst shorter than the `for`, dips while pending and while firing, and a
  last stretch still firing at the end; each selector given a level or a
  rate while quiet and while active. Choices are tried, seeded by the rule,
  until Prometheus's engine says the expression holds for longer than the
  `for` and stops again. A rule no choice does that for is skipped, and
  listed by `-v` with why.
- **The replay** reads them as it reads a server: `/api/v1/query_range`,
  answered by Prometheus's engine over the series (`store.go`).
- **The witness** (`witness.go`) is a `promtool test rules` file that
  expects Lapilli's firings at every evaluation: it passes when
  Prometheus's ruler has them. The rule it is given is the file's own,
  read apart from Lapilli's reader, less its annotations and its templated
  labels, which the comparison passes over as `--check-replay` does.
- **Other ways of replaying** are then set beside those firings, at each
  evaluation: stepping twice as often as the group evaluates, and over
  periods that start while the rule fires, in a dip, and just after its
  condition stops, on an evaluation and between two.
- **Made-up rules** (`rules/made-up.yml`) go the same way, for what the
  public sets have none of: `keep_firing_for` and group intervals.
- **A floor:** the test fails when fewer public rules are compared than
  `atLeast` (`replay_test.go`).

The chart's alerts on lapilli itself (`charts/lapilli/files/alerts.yaml`) are
checked here too, by `promtool check rules` and `promtool test rules` over
`testdata/alerts_test.yaml` (`alerts_test.go`); a change to the file reaches
this job.

What this doesn't cover: the replay and the witness share Prometheus's
engine, so it checks what Lapilli does with a history's answers (evaluation
times, `for`, `keep_firing_for`, gaps, labels), not how another store
answers (`test/e2e/compat.sh` does), and not Grafana's rules.
