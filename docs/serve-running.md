# Running lapilli serve

What to check before `lapilli serve` is deployed, how it is installed and
upgraded, what its ledger keeps and where, and who may sign in and change
what. What it does is in [Keep judging](serve.md).

## Before it is deployed

`lapilli preflight` takes serve's flags, as serve reads them, and says
what serve will meet, before it is deployed: whether it reads the rules
and how many it can replay, whether it reaches the history and signs in to
it, whether Grafana's token reads what serve reads, what the files and the
tokens hold, the ledger it would open, and how many requests an hourly
run, the backfill and what is asked beside them will make, how long they
take under `--max-rate`, over how many nights of `--catch-up-hours`, and
how much memory to give the pod (docs/design/preflight.md). Each item is
ok, a problem or unknown, with why, and for a problem what to change:

```sh
lapilli preflight --rules alert-rules/ --prometheus http://prometheus:9090 \
  --max-rate 0.5 --catch-up-hours 01:00-06:00 --catch-up-rate 0.5
```

```
lapilli preflight: 12 items: 10 ok, 0 problems, 2 unknown; 4 requests asked
ok       rules.read          203 alert rules (Prometheus), 40 recording rules, from --rules
ok       rules.replayable    203 can be replayed
ok       history.reach       [--prometheus] answered vector(1) in 38ms, with no credentials
unknown  history.alerts      no firing alert in the last day, or no ALERTS kept: memory is the caps'
                             bound
...
ok       ledger.sqlite       a new ledger: serve makes it, at schema 019
Estimates
ok       hourly run          about 253 requests a run, the most 430, 6,054 a day: at --max-rate 0.5
                             a run takes 8m at least, the most 14m; once caught up, with what is
                             asked beside them, 14% of --max-rate
ok       backfill            12,040 requests over 28d, 28 pieces of a day at most, the most 430: at
                             least 6h41m at 0.5 a second
                             why: each day's in 14m at most, within --timeout 50m
ok       nights              2 nights at least, in 01:00-06:00 at 0.5 a second, 9,000 of the
                             backfill's requests a night
ok       memory              no firing read: at most 5.2 GB, the caps' bound (8 x 10,000,000 x 64
                             bytes, beside 64 MB of caches), which --parallel and --max-samples
                             set: the most a run can take, not what one takes, which is worked
                             out from a day of the history's alerts when it has any
```

Memory is the item to read twice. `lapilli preflight --offline` reads no
firing, so it gives the caps' bound: `--parallel` times `--max-samples`
times 64 bytes, beside the caches. That is the most a run can take, not an
estimate of what it will. Run `lapilli preflight` against the history for
what the rules take, and set the chart's `resources` from it (its defaults
are a request of 256Mi and a limit of 1Gi, under the bound at the default caps).

It writes nothing and replays nothing, held by the code: every request it
sends goes through an allowlist that refuses any other before it is sent
(the history's `vector(1)` and a day's count of ALERTS; the rules, the data
sources and the notifications Grafana is read for; the sign-in's discovery
and keys; the clouds' credentials; and, with `--changes`, what a token or a
cloud's identity may write: Grafana's list of the token's actions, IAM's
policy simulator, Cloud Resource Manager's `testIamPermissions`, Azure's
permissions, deny assignments and locks, OCI's policies), the ledger is
read through a probe that
opens SQLite read-only and Postgres in read-only transactions, and no rule,
`--impact` nor `--guard` is evaluated. What the clouds' credential chains
do of their own is outside the allowlist: Google's metadata server (and
whether it is there, off Google Cloud), the Azure CLI (which may write its
token cache), OCI's instance and resource principals and OKE's workload
identity (its auth service's POST among them), and the processes AWS's
`credential_process` and Google's executable credentials start. What it prints is redacted as a
pull request's backtest comment is. It exits 0 with no problem, 1 with
one (or an unknown, with `--fail-unknown`), 2 when the flags are wrong;
`--json` gives the report with ids and fields that stay the same
(docs/numbers.md). Run it where serve runs, with its service account and
volume, as a Job or `kubectl run` of the image; in CI, `--offline` asks
nothing, reads no secret's file nor `--ledger-url-file`, and works out what
needs no credential: the flags, the rule files, `--config` and the
estimates of requests and time. With `--changes`, it asks what
`--changes-grafana-token-file`'s token and each `--changes-*` identity may
write, of an API that says so without anything being written
(`grafana.write`, `changes.aws`, `changes.azure`, `changes.google`,
`changes.oci`): AWS's needs `iam:SimulatePrincipalPolicy` on the role's own
ARN, Azure's `Microsoft.Authorization/permissions/read`,
`denyAssignments/read` and `locks/read`, and OCI's that the user may
inspect groups, users, compartments and policies in the tenancy, or the
item is unknown; an OCI policy with a condition is never counted as a
grant. A Mimir's or a Cortex's `rules:write` can't be known without
writing: unknown. With `--backtest-listen`
([Pull request backtests](serve-connecting.md#pull-request-backtests)),
it reads `--backtest-trust` as serve reads it at start and says what serve
does with it (`backtest.trust`: the entries by their names, CIs and the
claims they pin, never what a claim is pinned to; or why serve stops), asks
each issuer the file names for its discovery document and keys, once, as a
token's first check would (`backtest.issuers`; GETs of those alone, the
keys at the issuer's own origin or the entry's `jwks_url`), and estimates
the lane: the hourly runs timed at `--max-rate` less `--backtest-share`
too, as while a backtest runs, and how many requests a backtest, and how
many days of ten of the rules changed, fit in `--backtest-timeout`
(`estimate.backtests`). The trust file needs no credential, and is read
with `--offline` too; a plain token's file isn't, then.

## Installing and upgrading

In the chart, `mode: serve` runs it as one replica with the ledger on a
PersistentVolumeClaim, behind a ClusterIP Service:

```sh
helm install lapilli oci://ghcr.io/lapilli-project/charts/lapilli -n monitoring \
  --set mode=serve --set prometheus.url=http://prometheus:9090 \
  --set 'rules.configMaps={alert-rules}' --set 'match={service}'
kubectl -n monitoring port-forward svc/lapilli 8080
```

A release that changes the ledger's schema upgrades the ledger as it
starts, and the releases before can't open it after. A SQLite ledger is
copied first, on its volume (`--ledger-copies`), to go back to; a Postgres
ledger isn't, so back the database up before such an upgrade
([Going back after a schema upgrade](../charts/lapilli/README.md#going-back-after-a-schema-upgrade)).

The log goes to stderr as text lines. `--log-format=json` (chart:
`serve.logFormat: json`) writes one JSON object a line instead, with `time`,
`level`, `severity` (`DEBUG`, `INFO`, `WARNING` or `ERROR`, the words Google
Cloud's log reads), `message` and then the line's own attributes, so that a
log collector that reads JSON tells INFO from WARN. net/http's own errors are
lines of the log in either format. A line written before the log starts (a
wrong flag, a renamed flag's notice, a failure to start) is plain text on
stderr, as is a crash.

## What the ledger keeps

The ledger is one SQLite file (`--ledger DIR`), or a Postgres database
(`--ledger-url-file FILE`, below). It keeps each firing's stones
and each rule's by day and by week, so reading twelve weeks costs what
reading one does, and a change gives stones and responses again to the
firings of what it was made to (its workload's, or those a deploy's labels
fit) in its week, and those on when it came, a firing at a time, not
to every firing near it. The tests hold it to budgets over twelve weeks of 200,000 firings: an
hourly run within two seconds, and each page to a few statements a rule,
never one a firing.
`LAPILLI_SCALE=10 go test ./internal/ledger ./internal/serve -run Scale -v`
measures it with two million, on your own machine.

### Sizing

How much disk the ledger takes and how much memory serve needs, measured
with SQLite and with Postgres, by how many rules there are, how many
firings a week and how many weeks are kept. The ledger was written as
hourly runs write it, a week at a time, and measured after weeks 1, 4 and
12 of the same ledger (1 and 4 at a million firings a week); serve was
then started on it, in a process of its own, and asked for what a visit
asks for: the overview, the rules over twelve weeks, a rule's page over
twelve weeks and a week's report, each worked out afresh.

SQLite:

| Rules | Firings a week | Weeks kept | Firings kept | Ledger on disk | Bytes a firing | Heap at rest | Heap at most while reading | Process memory at most |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 100 | 10,000 | 1 | 10,000 | 3 MB | 255 | 8 MB | 20 MB | 95 MB |
| 100 | 10,000 | 4 | 40,000 | 7 MB | 179 | 8 MB | 22 MB | 100 MB |
| 100 | 10,000 | 12 | 120,000 | 16 MB | 134 | 8 MB | 27 MB | 103 MB |
| 100 | 100,000 | 1 | 100,000 | 14 MB | 136 | 9 MB | 26 MB | 106 MB |
| 100 | 100,000 | 4 | 400,000 | 42 MB | 104 | 8 MB | 27 MB | 104 MB |
| 100 | 100,000 | 12 | 1,200,000 | 117 MB | 97 | 8 MB | 26 MB | 104 MB |
| 100 | 1,000,000 | 1 | 1,000,000 | 101 MB | 101 | 8 MB | 27 MB | 108 MB |
| 100 | 1,000,000 | 4 | 4,000,000 | 393 MB | 98 | 8 MB | 26 MB | 108 MB |
| 1,000 | 10,000 | 1 | 10,000 | 3 MB | 304 | 8 MB | 42 MB | 121 MB |
| 1,000 | 10,000 | 4 | 40,000 | 10 MB | 256 | 8 MB | 51 MB | 130 MB |
| 1,000 | 10,000 | 12 | 120,000 | 28 MB | 237 | 8 MB | 53 MB | 131 MB |
| 1,000 | 100,000 | 1 | 100,000 | 22 MB | 216 | 8 MB | 44 MB | 125 MB |
| 1,000 | 100,000 | 4 | 400,000 | 70 MB | 175 | 8 MB | 46 MB | 127 MB |
| 1,000 | 100,000 | 12 | 1,200,000 | 161 MB | 134 | 8 MB | 51 MB | 140 MB |
| 1,000 | 1,000,000 | 1 | 1,000,000 | 137 MB | 137 | 8 MB | 48 MB | 138 MB |
| 1,000 | 1,000,000 | 4 | 4,000,000 | 433 MB | 108 | 8 MB | 49 MB | 138 MB |

Postgres:

| Rules | Firings a week | Weeks kept | Firings kept | Ledger on disk | Bytes a firing | Heap at rest | Heap at most while reading | Process memory at most |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 100 | 10,000 | 1 | 10,000 | 7 MB | 747 | 8 MB | 20 MB | 95 MB |
| 100 | 10,000 | 4 | 40,000 | 21 MB | 513 | 8 MB | 23 MB | 99 MB |
| 100 | 10,000 | 12 | 120,000 | 49 MB | 405 | 8 MB | 27 MB | 101 MB |
| 100 | 100,000 | 1 | 100,000 | 42 MB | 420 | 8 MB | 27 MB | 101 MB |
| 100 | 100,000 | 4 | 400,000 | 143 MB | 357 | 9 MB | 27 MB | 102 MB |
| 100 | 100,000 | 12 | 1,200,000 | 412 MB | 342 | 9 MB | 27 MB | 103 MB |
| 100 | 1,000,000 | 1 | 1,000,000 | 327 MB | 326 | 8 MB | 27 MB | 102 MB |
| 100 | 1,000,000 | 4 | 4,000,000 | 1,267 MB | 316 | 8 MB | 26 MB | 103 MB |
| 1,000 | 10,000 | 1 | 10,000 | 10 MB | 973 | 8 MB | 43 MB | 121 MB |
| 1,000 | 10,000 | 4 | 40,000 | 40 MB | 1,001 | 8 MB | 50 MB | 128 MB |
| 1,000 | 10,000 | 12 | 120,000 | 96 MB | 798 | 8 MB | 54 MB | 130 MB |
| 1,000 | 100,000 | 1 | 100,000 | 58 MB | 575 | 9 MB | 53 MB | 129 MB |
| 1,000 | 100,000 | 4 | 400,000 | 202 MB | 504 | 8 MB | 48 MB | 125 MB |
| 1,000 | 100,000 | 12 | 1,200,000 | 507 MB | 422 | 8 MB | 52 MB | 133 MB |
| 1,000 | 1,000,000 | 1 | 1,000,000 | 377 MB | 377 | 8 MB | 48 MB | 133 MB |
| 1,000 | 1,000,000 | 4 | 4,000,000 | 1,322 MB | 330 | 8 MB | 58 MB | 143 MB |

Measured on GitHub's `ubuntu-latest` runner (Ubuntu 26.04, amd64), Go
1.26.11, with Postgres 18.6 in a service container on the same runner, at
commit `60e1f1d1`, by `.github/workflows/sizing.yml` run by hand with
`big`. The SQLite ledger is its file with its WAL, after the checkpoint,
and was not vacuumed (serve doesn't vacuum it either; SQLite reuses the
pages rows leave). The Postgres ledger is its schema's tables with their
indexes and TOAST (`pg_total_relation_size`); the server's own files (its
WAL, the catalogs, other databases) are not in it. Each hourly run writes
the rows of the days and the week it falls in again, which leaves the old
ones dead until the table is vacuumed: a server's autovacuum does it in
the hour between two runs, but the test writes a week in seconds, so it
runs `VACUUM` (not `VACUUM FULL`) on the tables itself after each run.
Without it, a thousand rules at 10,000 firings a week took 54 MB at one
week, not 10. Autovacuum's defaults wait until about a fifth of a table's
rows are dead, so a server's tables may hold up to about that much more
than these (computed, not measured); with autovacuum off they keep
growing.

Heap is Go's heap in use, after a garbage collection at rest, and the most
sampled while the pages were read, above the 28 MB the test binary held
before serve opened the ledger; it counts garbage not yet collected, so a
`GOMEMLIMIT` holds it lower. Process memory is the process's peak resident
set (`VmHWM`), which holds that binary and, on SQLite, SQLite's page
cache: a pod's `resources.limits.memory` counts it, not the heap alone. A
Postgres server's own memory isn't in it. The firings are spread evenly
over the rules, each with a `service` of six, a `pod` of 50 and a
`severity`, and 40 incidents a week: a ledger of more labels, or longer
ones, takes more a firing.

What grows the ledger is the firings kept: on SQLite the bytes a firing
fall from about 250 to 100 as the weeks pile up, since a rule's rows for
each day and week are spread over more firings. A thousand rules cost more
a firing than a hundred: at 12 weeks, 37 bytes more at 100,000 firings a
week (134 against 97) and 103 more at 10,000 (237 against 134). Postgres
takes about three times SQLite's a firing: at 12 weeks and 100,000 a week
342 bytes against 97, and 422 against 134; at a million a week and 4 weeks
316 against 98, and 330 against 108. Incidents (40 a week here) are in the
sizes above; tasks, comments and teams were not written, and are rows of
people's own, not of each firing. The heap at the most grows with the
rules, not with the firings kept: 20 to 27 MB at a hundred rules and 42 to
58 at a thousand, on every row of either ledger, four weeks of a million
firings a week included (26 and 49 MB on SQLite, 26 and 58 on Postgres).
The process memory at the most was 95 to 143 MB on every row.

How long it keeps: `--keep` (default 400 days) drops firings older than
that, and `--keep-activity` (default 800 days, never less than `--keep`)
the activity log's; `--keep 0` keeps everything. The grid stops at 12
weeks, and at 4 at a million firings a week; past that, the default's 400
days (57 weeks) included, the disk is computed from the bytes a firing of
the longest row, not measured. At 100,000 firings a week the 400 days hold
about 5.7 million firings: some 0.55 to 0.76 GB on SQLite (97 to 134
bytes), 1.9 to 2.4 GB on Postgres (342 to 422). At a million a week they
hold about 57 million: some 5.6 to 6.2 GB on SQLite (98 to 108 bytes), 18
to 19 GB on Postgres (316 to 330).

The replay's own memory is on top of this, and is what `lapilli preflight`
estimates ([above](#before-it-is-deployed)): what it says a run takes is
not in the numbers here. To set the chart, from the nearest row:
`serve.ledger.size` (SQLite's volume) is the weeks kept times a week's
firings times the bytes a firing, and half as much again for growth (the
default `2Gi` holds about 10 million firings at 135 bytes with the half to
spare, computed), and room for a copy of the ledger, which an upgrade of its
schema keeps on the same volume (`--ledger-copies`, 1 by default: the copies plus one times the
ledger, and a quarter more, while it is upgraded); a Postgres ledger (`serve.ledger.postgres`) is sized the
same way from its own table, with autovacuum's fifth on top.
`resources.requests.memory` is the process memory above, and
`resources.limits.memory` that and what `lapilli preflight` says a run
takes. The chart's defaults (a request of `256Mi`, a limit of `1Gi`) are
above the process memory of every row here, without a run's replay.

Reproduce it, on your machine (SQLite, without the million a week: about
nine to eleven minutes, and the ledgers under `TMPDIR`, deleted as each is
measured, the largest 161 MB):

```sh
LAPILLI_SIZING=1 LAPILLI_SIZING_OUT=sizing.md \
  go test ./internal/serve -run '^TestSizing$' -v -timeout 60m
```

`LAPILLI_SIZING_BIG=1` adds the million a week (the largest ledger then
433 MB on SQLite), and `LAPILLI_TEST_POSTGRES=postgres://...` measures
Postgres ledgers instead, each in a schema of its own made and dropped in
the database it names. The tables above are the workflow's: `gh workflow
run sizing.yml -f big=true` took about an hour for SQLite and 45 minutes
for Postgres on the runner.

## The ledger in Postgres

A SQLite file is one disk's. To keep the ledger where you keep the rest, with
its backups, point in time recovery and failover, give `lapilli serve` a
Postgres database, 15 or later (docs/design/postgres.md):

```sh
umask 077   # the file only you can read
cat >ledger-url <<'URL'
postgres://lapilli:PASSWORD@db.example:5432/lapilli?sslmode=verify-full
URL
lapilli ledger copy --ledger lapilli-ledger --to-url-file ledger-url   # once, with serve stopped
lapilli serve --ledger-url-file ledger-url --rules rules/ --prometheus http://prometheus:9090
```

The connection string is read from the file, as pgx reads one, and said
nowhere: not in a flag, a log, an error, a page, `/metrics` or an answer to
an agent. To another machine, say `sslmode=verify-full`: a string that says no
`sslmode`, or pgx's default `prefer`, which checks no certificate and falls
back to none, is refused at start; `require` or `disable` is taken at its word,
and serve warns. Give the database to the ledger's role alone (`REVOKE CONNECT
... FROM PUBLIC`). Every page, report and answer is what the
SQLite ledger gives from the same writes, and the tests run on both.
`lapilli ledger copy` copies a ledger into an empty one, a SQLite ledger
into Postgres or one back, in one transaction, and reads both back to
check; it is refused while serve holds the ledger. In the chart,
`serve.ledger.postgres.secret` names the Secret holding the string, and no
PersistentVolumeClaim is made.

## Several replicas

On a Postgres ledger, `lapilli serve` runs as several replicas
(docs/design/replicas.md). One leads, on a lease the database keeps, and
runs what must run once: the runs and the backfill, the jobs, the digest
and the reports, the outbox, changes carried out, the rules watched, the
on-call feeds. Every replica serves the UI, the API, MCP, sign-in and the
ports that take alerts and incidents, and writes what it is sent. A
follower takes the lease within some 17 seconds of the leader being killed
or cut off (15 s measured, the leader `SIGKILL`ed), within 2 when it
stops; the old leader stops first, by its own clock, and what it would
still write as the leader is refused in the database. Notices are claimed
one at a time, so two leaders for a moment send none twice. A write on one
replica shows on the next request to any other. In the chart:

```sh
helm upgrade lapilli ... --set serve.ledger.postgres.secret.name=lapilli-ledger --set serve.replicas=3
```

They roll one at a time, with a PodDisruptionBudget; `/readyz` and
`lapilli_serve_leader` say which pod leads. More than one replica needs
Postgres: the chart refuses `serve.replicas` above 1 on a SQLite ledger,
and a sign-in of lapilli's own needs the session key from a Secret of your
own, which every pod mounts. From 0.35 or before, upgrade with one
replica first: its pod holds the ledger alone, and refuses new ones until
it stops.

A pod told to stop gives the lease up at once, and with `--shutdown-delay`
(the chart's `serve.shutdownDelaySeconds`, 5 s with more than one replica)
answers on every port for that long, `/readyz` answering 503, while the
Service's endpoints and a load balancer learn it is going; then it lets
the requests under way finish, 10 s at most. A request whose time runs
out, or that a ledger lost ends, is answered 503, to be asked again.

## Signing people in

It listens on `127.0.0.1:8080`. To serve it at a URL people open, sign them
in, one way of three ([docs/design/signin.md](design/signin.md)):

- `--oidc-issuer`, `--oidc-client-id` and `--oidc-client-secret-file`:
  lapilli signs people in itself with any OpenID Connect provider, as
  Grafana and Argo CD do, and keeps a session in a signed cookie;
  `POST /auth/logout` ends it. Register `--external-url`'s `/auth/callback`
  as the client's redirect URI. An API client or an agent sends an ID token
  the provider gave this client as a bearer token, or, with no person
  behind it, a service account's token (below).
- `--proxy-jwt google-iap`, `aws-alb` or `jwks`: the JWT a sign-in in front
  signs (Google Cloud's Identity-Aware Proxy, an AWS Application Load
  Balancer's sign-in, oauth2-proxy and the rest), checked against its keys
  on every request.
- `--user-header`: the plain header a proxy that signs people in sets, so
  changes are recorded under it; the proxy must then be the only way in.

With the first two, every page and API call but the health checks needs
someone signed in, and only those a role names come in: an identity
provider signs in whoever it knows, which for a public one (Google's for
any account, GitLab.com, GitHub through Dex, a multi-tenant Entra ID app)
is anyone. `--viewers` names who may look; `--editors` and `--admins` who
may change. `--user-claim` (`email`) and `--groups-claim` (`groups`) name
the person and their groups, and `--oidc-hosted-domains` checks Google's
Workspace domain. `--read-only` takes no changes. With `--editors` and
`--admins`, people or groups (`--groups-header`, `--groups-claim`), only
editors may write and only admins may change the settings and the teams;
the rest may only look. Lists take `*@DOMAIN`, everyone whose name ends in
`@DOMAIN`, and `*`, everyone signed in, which with a sign-in of lapilli's
own gives a role only once `--viewers` says who comes in. Write
`user:NAME` or `group:NAME` where someone could pick a name that is a
group's. A name that begins `sa:` is no person's: it is a service account's
(below). Sessions are signed with `--session-key-file`'s key, or one made
for the process; with an http `--external-url` (this machine only), give
it a name of its own under `.localhost`, as cookies aren't kept to a
port.

## Who may change what

With no roles, who may change what depends on where it listens. On
loopback alone (`127.0.0.1`, `localhost`, the default), everyone who
reaches it is an admin: that is this machine's users. Beyond it (`:8080`,
as the chart listens, a pod's address), everyone may only look, since every
pod or machine that shares its network can reach it; give roles behind the
proxy, or `--everyone-admin` to let everyone change anything anyway. The
log says at start which applies. (Before 0.28.1, everyone was an admin
wherever it listened.) With `--oidc-issuer` or `--proxy-jwt`, loopback
makes no one an admin: everyone signed in may only look until roles say
otherwise, and `--everyone-admin` is refused.

With `--admins`, admins can also give roles on the Roles page (from the
Teams page) or with `/api/v1/roles`, kept in the ledger: an editor's, of
every team or of one, to `user:NAME` or `group:NAME`. A team's editors
change that team's tasks, quiet windows and reports, notes on the rules it
owns, and comments on what is its, and nothing of another team's or of
everyone's; the ledger checks each in the write. The UI never makes an
admin or an approver, and can't take away a role the flags give: those stay
`--admins`, `--editors` and `--approvers`. An approver may also comment
on the proposals they may approve, with no editor's role. Only admins see who
holds a role. A team removed takes its editors with it. A team's name is unique in
any letter case. With `--config`, the roles it declares (`grants`) are
taken away there alone.

A role given in the UI or the API may end: give it an end date on the Roles
page, or `expires` (RFC 3339) to `POST /api/v1/roles`. Past it the role is
not applied, and the Roles page lists it as ended until an admin takes it
away. The date's own day is the role's last. In `--config`, `until:` beside
`user:` or `group:` does the same (a day, `2026-12-31`, or a time); a file
whose `until:` doesn't parse is refused whole, as the rest of its mistakes
are. The roles the flags give don't end.

### Service accounts

A CI job, a script or an agent with no person behind it signs in with a
service account's token. A service account is a name of its own, `sa:NAME`
(lower-case letters, digits and `-`, up to 64), with a role: a viewer, or
an editor of every team or of one, as a role given in the UI is. It is never
an admin or an approver. It may end, and then none of its tokens is taken.
Admins make them on the Roles page or with `/api/v1/service-accounts`
([docs/api.md](api.md#service-accounts)), only with `--admins` and a
sign-in that names people (the same as roles given in the UI).

A token is `lapilli_sa_` and 52 characters. It is shown once, when an admin
makes it, on a page that is not kept; Lapilli keeps its SHA-256 and its last
four characters, to tell it apart in a list, never the token. It ends in 7,
30, 90 or 365 days (90 unless another is chosen), or never; the Roles page
says who made it, when it was last used (at most once a minute is written)
and when it was taken back. A token taken back, or ended, is refused from
the next request on every replica.

```
curl -H "Authorization: Bearer lapilli_sa_..." https://lapilli.example.com/api/v1/me
```

A token is told by its prefix before anything is read as an ID token, with
`--oidc-issuer` (where it takes the place of an ID token as the bearer, and
`--oidc-bearer=false` doesn't refuse it), `--proxy-jwt` and `--user-header`.
A token that isn't one the ledger holds, has ended or was taken back, or is
of an account that ended or was removed, is refused with 401 and
`WWW-Authenticate: Bearer error="invalid_token"` with one of a few fixed
descriptions, never what the token held. Where roles aren't kept, it is
refused too, with a description that says service accounts aren't on. A
request that a sign-in in front also names someone in (`--user-header`,
`--groups-header`, the JWT of `--proxy-jwt`) and that carries a token is
refused with 400: two identities, and no way to tell which it is. A machine
let through an Identity-Aware Proxy or a load balancer as its own identity
needs no token: give that identity a role as anyone's.

What a token may do is what its account's role may, as for a person, but:

- it never approves or undoes a change;
- what it proposes (through MCP, or the API) is kept under `sa:NAME`, counts
  against the account's own proposals an hour, and can't be approved by the
  person who made the token it came with;
- it never sees the Roles page, or who holds a role.

A team removed takes the service accounts of its own, and their tokens,
with it. The activity log notes each account and token made and taken away,
under the admin who did it, and what an account writes under `sa:NAME`.
`--config` declares none: a file holds no secret, and a token made from one
would be one.

`--proposals-expire 30d` closes a proposal nobody approved within thirty
days as expired, so its rule can have another; off by default.

## Behind a proxy

With `--user-header`, the proxy must be the only way in. The chart's
`serve.networkPolicy` lets in only the proxy (or the ingress controller,
the Gateway, the load balancer in front), and Prometheus only to
`/metrics` on a port of its own (`--metrics-listen`). With
`serve.userHeader`, the chart refuses to go without it. The chart serves
the UI at a URL with `serve.service` (a LoadBalancer or NodePort),
`serve.ingress` or `serve.httpRoute` (Gateway API), and `serve.signIn`;
its README has each cloud's load balancer. A proposal's backtest takes up
to `--timeout`; a proposal for many rules starts none after twenty seconds
and says which weren't tried. Where the proxy in front gives a request less
than `--timeout` (30 seconds by default for some load balancers' backends),
raise it for `POST /proposals` and `POST /rules/bulk`, or lower
`--timeout`.

Posts from other sites are refused, and the pages run no scripts. Only host
names it is reached by are answered, so a page elsewhere can't point a name
of its own at it (DNS rebinding):

- an address, `localhost`, and names under `.svc`, `.cluster.local` or
  `.internal`;
- the name in `--external-url`;
- what `--allowed-hosts` adds, such as the name a proxy passes on.

Others get 421.
