# Versions of the rules from where they are kept

Rules change: a `for` is raised, a rule is added after an incident. A replay
is right only with the rules as they stood at each time. `--rules-history DIR`
reads a directory of earlier versions, one subdirectory each, named by when
it took effect and holding the rule files as they stood then:

```
history/
  20261001T100000Z/alerts/...
  20261020T083000Z/alerts/...
  20261025T120000Z/alerts/...
```

A name is an RFC 3339 time, `2026-10-20T08:30:00Z`, or its basic form,
`20261020T083000Z`. Names starting with a dot are passed over; any other name
that isn't a time is refused.

- **`lapilli verdict`** reads it as each version given as `--rules DIR@TIME`.
- **`lapilli serve`** reads it beside `--rules` on a start whose ledger has
  no version yet, so its first backfill replays each day with that day's
  rules. A ledger with versions of its own keeps them and passes the
  directory over, so the flag can stay. A version that can't be read is
  passed over, saying so, and the one before it stays in effect; one from
  after now is passed over, and an empty directory starts with today's
  rules.

## From git

`git.sh` writes the directory from a clone with its history:

```sh
REPO=~/src/monitoring PATHS=alerts/ SINCE=2026-10-01 OUT=history ./git.sh
```

| Variable | |
|---|---|
| `REPO` | the clone (default: the directory it runs in) |
| `PATHS` | the rule files or directories in it, space-separated, as `--rules` reads them |
| `SINCE` | from when, a date (the start of that day, in UTC) or an RFC 3339 time |
| `OUT` | the directory to write: new, or empty |
| `RENDER` | optional: a command run in each commit's files that writes the rules on its stdout |
| `RENDER_PREPARE` | optional: a command run in each commit's files before `RENDER`, for what a commit lacks, such as a chart's dependencies |
| `UNRENDERED` | `fail` (the default) or `skip`: what to do with a commit that can't be rendered, or read |
| `MAX` | the most versions written (default 500): commits, or with `DEPLOYS` the deploys that changed the rules |
| `MAX_TREE_FILES`, `MAX_TREE_BYTES` | the most files (20000) and bytes (256 MiB) a commit is read with: with `RENDER` all of its files, without those `PATHS` names |
| `AFTER` | optional, as `follow.sh` gives it: only the commits after this one, named after `SINCE` |
| `LATE` | with `AFTER`, seconds (360): a commit is named no earlier than when the clone's branch first held it, less this |
| `FOLLOWING` | `1`, as `follow.sh` gives it: never stop on a commit (below) |

- **Which versions.** The rules as they stood at `SINCE`, from the last
  commit that changed `PATHS` before it, then each commit on the branch that
  changed them. Only the branch's own commits count (`git log
  --first-parent`): a merge is a version at the merge's time, not at the
  times of the commits merged.
- **When.** A version is named by its commit's time, in UTC, and at least a
  second after the version before it: a commit's time is what its
  committer's clock said, and one dated back mustn't reorder them. A commit
  isn't when a change was in effect: if it reached Prometheus or Grafana
  later, rename the directory to that time.
- **Rules rendered from a chart.** `RENDER` runs in a copy of each commit's
  files, and what it writes becomes the version's `rules.yaml`. It runs
  without `TOKEN_FILE` and with a `HOME` of its own. See below.
- **Links.** A version is files: a commit with a symbolic link among
  `PATHS`, or with `RENDER` anywhere in it (or left by `RENDER_PREPARE`),
  can't be read: a link could lead to any file the recipe can read, and
  `RENDER` read it into what it writes.
- **As the commit is.** git runs with no configuration but the clone's
  (`GIT_CONFIG_NOSYSTEM`, `GIT_CONFIG_GLOBAL=/dev/null`,
  `GIT_ATTR_NOSYSTEM`): an image's own, such as one turning Git LFS on, isn't
  taken. A commit is read from an empty work tree and index, with their
  attributes, so its own `.gitattributes` don't leave a file out
  (`export-ignore`), rewrite one (`export-subst`) or run a filter on it. A
  commit with more than `MAX_TREE_FILES` files or `MAX_TREE_BYTES` bytes, as
  `git ls-tree` counts them before anything is written, or one git can't
  read, can't be read.
- **A shallow clone** has no history; it says so and writes only the rules as
  they are. Clone the branch whole, or with `--shallow-since` before `SINCE`.
- It needs `sh` and `git`, reads the clone and changes nothing in it, and
  writes `OUT` only once every version is written: what fails leaves it as it
  was. More than `MAX` versions is refused: give a later `SINCE`.
- Each version holds `.commit`, the full name of its commit, which lapilli
  passes over (a hidden file holding no rules, as every one is) and
  `follow.sh` goes on from.

## Rules rendered from a chart

Alert rules are often kept in a chart: Grafana's as provisioning ConfigMaps
labelled for its sidecar, Prometheus's as `PrometheusRule`s, among the
chart's Deployments and Services. `RENDER` writes each commit's whole
manifest; lapilli keeps of it only the documents of rules (ConfigMaps of
rule files or provisioning files, `PrometheusRule`s, `List`s of them) and
passes the rest over, saying how many. `--rules-select`, a label selector
as `kubectl -l` takes one, keeps only the labelled ones, for `verdict` and
`serve` alike:

```sh
REPO=~/src/platform PATHS=charts/monitoring/ SINCE=2026-10-01 OUT=history \
  RENDER='helm template monitoring charts/monitoring' ./git.sh
lapilli verdict --rules-history history --rules-select grafana_alert=1 ...
```

No `yq` is needed to filter the rendering first. Kustomize is the same:
`RENDER='kustomize build overlays/prod'` (or `kubectl kustomize`), with
`--enable-helm` for the charts an overlay inflates.

- **Dependencies older commits don't vendor.** A chart whose `charts/`
  holds its dependencies today may not have at older commits, and `helm
  template` fails there. `RENDER_PREPARE` runs before `RENDER` in each
  commit's files, its output shown and never taken as rules:

  ```sh
  # from the chart repositories, at the versions Chart.lock pins
  RENDER_PREPARE='helm repo add grafana https://grafana.github.io/helm-charts >&2 && helm dependency build charts/monitoring'
  # or as the newest commit vendors them, from the clone, offline
  RENDER_PREPARE='[ -d charts/monitoring/charts ] || git -C "$REPO" archive HEAD charts/monitoring/charts | tar -x'
  ```

  `HOME` is kept from one commit to the next, so the repositories' indexes
  Helm keeps there are fetched once a run; `HELM_REPOSITORY_CACHE`, set, is
  passed through, and `HELM_REPOSITORY_CONFIG` or `HELM_REGISTRY_CONFIG` when
  `RENDER_ENV` names it, for what was made beforehand. With a NetworkPolicy, the chart repositories must be reachable
  from where it runs.
- **A commit that can't be rendered** (`RENDER_PREPARE` or `RENDER` fails,
  or `RENDER` writes nothing), or read (above), stops the recipe by
  default, saying which commit, and nothing is written. `UNRENDERED=skip`
  passes it over instead, saying which and why, and counting them at the
  end: the version before stays in effect until the next commit that
  renders.
- **The same security** holds: `RENDER_PREPARE` runs as `RENDER` does,
  without `TOKEN_FILE` and with a `HOME` of its own; a commit with a
  symbolic link is refused before either runs.

## Following the branch

`git.sh` writes the versions once. `follow.sh` keeps them up to date: at
each look (every `EVERY` seconds, 300 by default; `0` looks once), it
writes the commits on the branch since the newest version's
(`AFTER=` its `.commit`) and adds them beside it, each named after it,
renamed in from a hidden directory so nothing is read half written. A
history with no version yet is written whole from `SINCE`. A branch
force-pushed since goes on from where the two parted. It fetches nothing:
fetching needs the repository's credentials, which `RENDER` mustn't see, so
fetch apart from it.

- **It never stops on a commit.** `git.sh` runs following (`FOLLOWING=1`):
  a commit that can't be rendered or read is passed over, saying why,
  whatever `UNRENDERED` says; one dated after now is named now; of more than
  `MAX` new commits, the newest `MAX` are written. `HISTORY/.head` is the
  commit the last look got to, so one passed over isn't rendered again.
- **When a commit took effect.** A commit's date is its committer's clock,
  and a commit can wait in a branch for days before it is merged
  (fast-forward, rebase): named by its date, it would take effect, and
  have the hours since judged again, from days before it reached the
  branch. So a commit is named no earlier than when the clone's branch
  first held it, by the branch's reflog, less `LATE` (`EVERY` and a minute):
  a fetch every `EVERY` seconds saw it at most that long after it was
  pushed. The reflog is written by the fetch, in the clone, which the
  side running `RENDER` reads only. A commit dated within that keeps its
  own time; one already in the clone when it was made (the history
  `git.sh` wrote first) is named by its date, as before.
- **It keeps what is needed.** With `KEEP` seconds, the versions older than
  that go after each look, but the newest of them, in effect then; the
  chart keeps the backfill and a day.

```sh
while :; do git -C ~/src/monitoring pull -q --ff-only; sleep 300; done &
REPO=~/src/monitoring PATHS=alerts/ SINCE=2026-10-01 HISTORY=history ./follow.sh &
lapilli serve --rules-history history ...
```

`lapilli serve` given `--rules-history` without `--rules` follows the
directory: its newest version is the rules in effect, and each version
added later is recorded from its own time, the hours since replayed again.

## When a version was deployed

A commit isn't when a change was in effect: Argo CD or Flux deploys it,
minutes or days later. With `DEPLOYS=FILE`, the versions are the rules each
deploy put in place, by when it did. The file is `REVISION TIME` a line,
the earliest first, as these write it, reading only:

| Script | Reads | Needs |
|---|---|---|
| `argocd.sh` | an Argo CD Application's `status.history`: each sync's `revision` (`revisions[ARGOCD_SOURCE]` for several sources) and `deployedAt` | `ARGOCD_URL`, `ARGOCD_TOKEN_FILE` (a token that may `get` applications), `ARGOCD_APP`; or the Application on stdin, with `-` |
| `flux.sh` | a Flux Kustomization's `status.history` (Flux 2.7 on), failed reconciles left out, or before 2.7, its `lastAppliedRevision` at its last reconcile's time (not the revision's first: run it often); a HelmRelease's releases that were deployed (`deployed` or `superseded`, not `failed`, pending, uninstalled or unknown) whose chart version ends `+SHA` (or `+SHA.N`, a chart from values files). A chart from an OCIRepository ends with its digest, which names no commit: `git.sh` passes it over as a revision the clone doesn't have | the resource on stdin, as `kubectl get -o json` writes it |

```sh
kubectl get application alerts -n argocd -o json | DEPLOYS_KEEP=deploys.txt ./argocd.sh - > deploys.new && mv deploys.new deploys.txt
REPO=~/src/monitoring PATHS=alerts/ SINCE=2026-10-01 OUT=history DEPLOYS=deploys.txt ./git.sh
```

- Argo CD keeps ten syncs, Flux five snapshots: run them each time,
  `DEPLOYS_KEEP` keeping what earlier runs saw, each deploy (a revision
  and a time) once; a revision deployed again, a rollback, is a deploy
  again.
- The deploys are walked in time from the last at or before `SINCE`, the
  rules in effect then (with none, the rules as committed at `SINCE`
  stand for them, and it says so). Each deploy that changed the rules from
  the one before is a version, a rollback too; commits deployed together
  are one, and a deploy that changed nothing (Flux before 2.7 writes one
  each reconcile) isn't one, nor counted against `MAX`. A commit no deploy
  holds yet isn't in effect.
- A deploy is never dated before its revision's commit: Flux dates a
  snapshot a revert brought back by when it was first applied.
- A revision reaches git only as 7 to 64 hex digits, taken only as the
  commit whose full name starts with it, found among the clone's objects
  (a tag or a branch named like it is neither taken nor hides it; two
  commits that start alike are passed over, and said), and a time only as `YYYY-MM-DDTHH:MM:SSZ`, not after now:
  anything else in the file is refused, and nothing is written.

In Kubernetes, the chart's `serve.rulesHistory` runs `git.sh` in an init
container on each start, without `DEPLOYS`; with no `rules.configMaps`, it
follows the branch too, `follow.sh` beside lapilli.
