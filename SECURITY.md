# Security

Report a vulnerability privately through
[GitHub Security Advisories](https://github.com/lapilli-project/lapilli/security/advisories/new),
not in a public issue.

`lapilli verdict` reads rule, incident and firing files, and queries the
Prometheus-compatible API it is given, with the token it is given or, with
`--auth`, the AWS, Azure or Google Cloud credentials the machine already
has. With `--grafana` it reads the alert rules a Grafana holds, with the
token in `--grafana-token-file`; with `--ruler`, those a Mimir or Cortex
ruler, Amazon Managed Service for Prometheus or Azure's Prometheus rule
groups hold, with `--ruler-token-file` or the cloud's credentials; with
`--alarms`, a cloud's own alarms (CloudWatch, Azure Monitor, Google Cloud
Monitoring, OCI Monitoring), with that cloud's credentials. With `--loki`,
it queries that Loki with `--loki-token-file`; with `--on-call`, it fetches
the iCalendar feeds the file names, whose URLs hold their secret; with
`--promtool`, it runs promtool on the test files an expectations file
names. It sends
its report only where it is told
to: a Pushgateway (`--push`) and a Slack webhook (`--slack-webhook-file`). Of
particular interest:

- a way to make it send a query, a token, a credential or a signature
  anywhere other than the API, the Grafana, the ruler or the cloud it was
  given (a redirect, an Azure `nextLink` elsewhere, a name or an ID read
  from a ruler or a cloud that escapes its path), or the report
  anywhere other than where it was told;
- a way to make it show a Slack webhook's URL or a token, or a report make
  Slack notify people (a mention, `<!channel>`);
- a way for a rule file, an incident file, a firing file or an API answer to
  make it write a file, run a command, or send escape sequences to your
  terminal;
- a rule or answer that makes it use memory or time far out of proportion.

`lapilli serve` does the same every hour, and serves a web UI and API that
read and write its ledger (one SQLite file, or a Postgres database that
replicas share). It listens on localhost unless
told otherwise, takes changes without roles only there (or with
`--everyone-admin`), and learns who is asking one way of three: the headers
named by `--user-header` and `--groups-header`, which it trusts; an OpenID
Connect provider it signs people in with (`--oidc-issuer`), keeping a
session in a cookie it signs, and taking the provider's ID tokens as bearer
tokens; or the JWT a sign-in in front signs (`--proxy-jwt`), checked against
that sign-in's keys. It gives them the role `--editors` and `--admins` do,
refuses posts from other sites, and with `--read-only` takes no changes. It sends notices to the URLs in
`--notify-webhook-file`, `--slack-webhook-file`, each `--webhook-dest` and
each `--report-dest`, and follows no redirects. With `--jobs-listen`,
it takes incidents on a port of its own with `--incidents-token-file`, and,
each with a token of its own, firings copied in (`--firings-token-file`)
and a tracker's tasks (`--tasks-token-file`). With `--notifications-listen`, it
takes notifications from Alertmanager, Grafana, Amazon SNS, Azure and
Google Cloud, each with its token or signature, and makes one request, to
confirm an SNS subscription, at an SNS host only. `--metrics-listen` serves
`/metrics` and the health checks alone. Whoever can write the file
`--config` names gives roles (`grants`), teams, routes and reports: guard
it as you guard the ledger. `lapilli preflight` reads what serve would
meet, with serve's flags and credentials, through an allowlist, and writes
nothing. Whoever can write its ledger, as a Postgres user or in the
SQLite file, can make it query the history and the rule sources with its
tokens (the impact signals set in the UI, the versions of the rules and the
proposals are kept there), carry out with `--changes` a change the ledger
holds as approved, and send the notices it holds: so guard the ledger as
you guard the tokens. Of
particular interest besides the above:

- a way for a page to run script, or for a rule, label or incident to
  change what a page shows beyond its own text;
- a way past a port's token or signature, or to reach on one port what
  another serves; a body read, or memory or time used, before its token is
  checked; the SNS confirmation sent anywhere but an SNS host; one token
  doing what another's does;
- a way for a test file an agent or a pull request gives to make promtool
  read or write outside its directory, or use memory or time far out of
  proportion; a way to make `lapilli preflight` write, or show a token;
- a way to make it change the ledger without a request to it, through a
  page from another site, or with `--read-only` (but for who signed out,
  which signing out keeps there, for people a role lets in, as
  docs/design/signin.md says). That record is bounded, failing closed:
  with `--viewers '*'`, or a provider people sign up to and a broad
  `*@DOMAIN`, 10,001 accounts signing in and out within
  `--session-max-age` sign everyone out who signed in before, which is
  known, and a way to make people sign in again, not a way in;
- a way to read or write files outside its ledger's directory, or to make
  it show a token or a webhook's URL;
- a request, or a ledger, that makes it use memory or time far out of
  proportion;
- a way to change someone else's comment, to make a runbook or tracker
  link run script, or to make a form go back to another site;
- a way to change what a role doesn't allow, or to get a role without the
  proxy's headers (including as whoever it didn't name);
- with `--oidc-issuer` or `--proxy-jwt`: a way in for someone no role
  names (`--viewers`, `--editors`, `--admins`, `--approvers`, a role given
  in the UI), or a way to be taken for someone the provider or the sign-in
  in front didn't sign in (a token for another
  client or audience, expired, unsigned, signed with a secret, a key made
  up, a nonce or state not the sign-in's, a callback replayed, a cookie
  changed or kept after signing out), to make lapilli fetch keys from
  anywhere but the URLs it was given, or often, to send a browser to
  another site after signing in, to sign someone in as another (login
  CSRF) or out from another site, or to approve a change with a bearer
  token; a way to make a session without the session key (which is never
  kept in the ledger);
- a way to make a notice show a webhook's URL, notify everyone in Slack
  (`<!channel>`), or go somewhere other than the URL in its file.

`lapilli serve` reads by default, and changes only what a person approves.
With `--changes`, a change to an alert rule that an approver (`--approvers`,
or the admins) approved on its page is checked again, then handed to a
recipe that opens a pull request, with the token in `--changes-recipe-token-file`
on `--jobs-listen`, or, for a rule read from Grafana, applied through
Grafana's provisioning API with the token in `--changes-grafana-token-file`,
or, for a rule read from a ruler in a namespace `--changes-in` names,
through the ruler's API with its write credential
(`--changes-ruler-token-file`, `--changes-aws-role`,
`--changes-azure-client-id`), or, for a rule read from Loki's ruler with
`--loki-loaded-rules` in a namespace `--changes-in` names as
`loki:NAMESPACE`, through Loki's ruler's API with
`--changes-loki-token-file`, or, for a cloud's own alarm read with
`--alarms` that `--changes-in` names as `SOURCE:NAME`, through the cloud's
API with its write identity (`--changes-aws-role`,
`--changes-azure-client-id`, `--changes-google-service-account`,
`--changes-oci-config`, an OCI API key in a file). Lapilli holds no
repository credentials.

An approver can approve a change's undo in advance, should the change miss an
incident the rule as it was would have caught. Lapilli then makes that undo
itself, once. So whoever may write an incident down can bring such a rule back
as it was, and nothing else. Of particular interest:

- a way to approve a change other than as an approver, on the proposal's
  page, in a browser: through the API, MCP, a token, a page from another
  site, as whoever made the proposal, or twice as one person where two are
  asked for;
- a way to apply or hand out a change that wasn't approved, while changes
  are off or paused, past `--changes-limits`, or after the rule changed or
  its backtest got worse;
- a way to make it change a rule other than the one a proposal names, write
  anything but alert rules, or write to anywhere but the Grafana or the
  ruler it reads from; to write in a ruler's namespace or rule group
  `--changes-in` doesn't name, or one tagged as another tool's; to write a
  Loki rule's change to `--ruler`, or a Mimir rule's to Loki, or either in
  another tenant than it was proposed in; to change,
  in a unit it writes whole (a group, an Amazon namespace, an Azure rule
  group), any other rule than as the ruler held it just before; or to make
  a recipe push, or write a file, other than the one the proposal was made
  against, anything but a rule file there, or over a branch already
  pushed;
- a way to make it write, turn off or delete a cloud's alarm `--changes-in`
  doesn't name, one tagged as another tool's, one in another account,
  region, subscription, project or compartment than `--alarms` names or
  than its changes are written in, or one whose actions do more than tell
  (CloudWatch's Auto Scaling or EC2 actions); to make an alarm it deleted
  a second time in undoing the deletion; to delete an alarm it doesn't
  replay; to rewrite an alarm losing a field it didn't know; to turn a
  rule off or delete it while it fires, as the ledger or the cloud says
  (the firings token alone can't say it stopped); or to silence an alarm
  (a mute rule, a suppression, a snooze, its notifications taken away)
  rather than change it;
- a way for the text of a fix to what a rule says to be written as anything
  but the value of the one annotation it names, or to change Grafana's own
  annotations;
- a way for the changes token to do anything but read the changes handed
  out and say what became of them;
- a way for an agent's words to pass as a person's, for an agent to do
  more than read, backtest, propose and draft, or to approve, accept or
  apply anything, or for its proposal to be kept as anyone's but the
  person's it acts for (whom its request to `/mcp` came from, however they
  signed in), which they could then approve, or whose limit it wouldn't
  count against; or for a proposal's refusals to read the rules from
  where they are kept more than 60 times an hour for a person, and as
  many for their agents, apart (per replica; where no one is named,
  everyone is "anonymous" and shares them, as they share the twenty
  proposals an hour); or for the backtests an agent or a person asks for
  apart from a proposal (`compare`, `test_expectation`,
  `propose_expectation`, `incident`, `sweep`, and the pages' sweeps and
  incident backtests) to run more than 60 times an hour for each, or to
  hold the one comparison more than 15 minutes in an hour, an agent's
  counted apart from its person's.

With `--backtest-listen`, `lapilli serve` takes a pull request's rules from
a CI job on a port of its own, and backtests them against the history with
its own access: the job's ID token is checked against the issuers, the
audiences and the claims `--backtest-trust` names, or a plain token against
the file the trust file names, and the job reads its backtest back, or
cancels it, by an id and a key given once. The backtest recipes
(`recipes/backtest/`, and the action) run in the pull request's CI job: they
read its files without running them (but for `RENDER`, which runs what it
is told), and send them either to `lapilli` run there or to serve, with the
job's ID token or `LAPILLI_SERVE_TOKEN_FILE`. Of particular interest:

- a way to be taken at the backtest port without a token its trust file
  names: another issuer's, another audience's, claims that don't match,
  a token expired, replayed with another body, or made up;
- a way for a pull request's rules to read past the port's bounds: a
  metric named by a pattern or not at all, further back than the reach, at
  a time of its own (`@`), a subquery of more points than it takes, or a
  data source no rule in effect reads, however its text is written
  (comments, quotes, escapes);
- a way to keep another job from reading or cancelling its backtest, or to
  read or cancel one without its key;
- for the recipes: a way for a pull request's files or their names to run
  a command in the CI job, to send the job's ID token or a token anywhere
  but serve, or to get a rule Prometheus would load past the gates
  (`FAIL_NO_EXPECTATION`, `FAIL_ON_EXPECTATIONS`, `FAIL_ON_ERROR`)
  unbacktested.

With `--grafana`, `lapilli serve` copies in what Grafana's own alert state
history says the rules it can't replay fired, and judges them by it
(docs/design/grafanajudged.md), unless `--grafana-history=false`. That
history is taken as Grafana wrote it. Where Grafana keeps it in Loki,
whoever can push to that Loki tenant writes these rules' record: their
firings, under a rule's uid, or, with no uid, under its name alone; with
a change to a state Grafana has no name for, no record for the rule of
its uid, or with no uid every rule of its name; and, with changes of
more than 1,000 rules, every day a gap. A change is taken for a judged
rule only where the history says it is that rule's, by its uid (Loki) or
its id (annotations), the one Grafana's provisioning API lists the
rule's uid with, and a change the read passes over leaves out, for the
period, the rule it says it is of alone: whoever may make a rule of a
judged rule's title, in a folder Lapilli reads or one its token doesn't,
paused or not, at a round or between two, its changes read or passed
over, writes nothing into that rule's record and takes nothing away.
Past 1,000 rules a read passed over changes of, it can't say which, and
judges none: whoever may make that many rules that fire, with labels
Grafana's tags keep under one name (`team:a` and `team_a`), in any
folder, makes that day a gap for every rule. Where the history says no
rule's uid or id (a Loki line without one; Grafana's annotations of
alerts always carry one), the rule is judged by its title: a title two
rules have in any version of the rules in effect across what a round
writes leaves the judged rule out alone, shown as having no record for
the period, a rule of the title no read of the rules saw, in a folder
the token doesn't read or there between two rounds, is taken for it,
and such a change passed over leaves out every rule of its title. Guard
the tenant as you guard the Grafana; neither is a way past what this
says, which a report is welcome of.

## Versions

Only the latest release gets fixes, in the next release: a patch release,
or a minor one when one is ready. Fixed vulnerabilities are published as
[advisories](https://github.com/lapilli-project/lapilli/security/advisories),
each naming the versions affected and the release that fixed it. Each release is
checked with [govulncheck](https://go.dev/doc/security/vuln/) before it is
published, the code and each binary, and the latest release is checked again
every day: a binary holds the Go standard library and modules it was built
with, so a vulnerability found in them later is fixed by the next release.
To check the binary you have (v0.5.1 and later):

```sh
govulncheck -mode=binary "$(command -v lapilli)"
```

## Checking a release

Each release's archives, `SHA256SUMS`, chart and image are attested by the
workflow that built them (`.github/workflows/release.yml`), with
[Sigstore](https://www.sigstore.dev): the attestations are kept in GitHub's
attestation store and, from v0.28.0 on, as an asset of the release itself,
`lapilli-vX.Y.Z.intoto.jsonl`: two Sigstore bundles, a line each, the first
for the archives, `SHA256SUMS` and the chart, the second for the image. A
release has seven assets from then: the four archives (macOS and Linux,
amd64 and arm64), the chart (`lapilli-X.Y.Z.tgz`), `SHA256SUMS` and the
bundles.

With the [GitHub CLI](https://cli.github.com), against GitHub's store:

```sh
gh attestation verify lapilli-v0.28.0-linux-amd64.tar.gz --repo lapilli-project/lapilli \
  --signer-workflow lapilli-project/lapilli/.github/workflows/release.yml \
  --source-ref refs/tags/v0.28.0
```

Without it, from the release's own asset: fetch Sigstore's trusted root once,
online, and then check offline as often as needed:

```sh
gh attestation trusted-root > trusted_root.jsonl
gh attestation verify lapilli-v0.28.0-linux-amd64.tar.gz \
  --bundle lapilli-v0.28.0.intoto.jsonl --custom-trusted-root trusted_root.jsonl \
  --repo lapilli-project/lapilli \
  --signer-workflow lapilli-project/lapilli/.github/workflows/release.yml \
  --source-ref refs/tags/v0.28.0
```

`--signer-workflow` holds the attestation to this repository's release
workflow, not just any of its workflows, and `--source-ref` to the release's
own tag: without it, an older genuine archive, renamed, would pass. The same
works for `SHA256SUMS` and the chart (`lapilli-0.28.0.tgz`), and for the
image, `oci://ghcr.io/lapilli-project/lapilli:v0.28.0`, though that asks the
registry for the image's digest.

[cosign](https://github.com/sigstore/cosign) reads the same bundles, a line
at a time, against Sigstore's public trusted root (one of the two `gh`
gives; without `--trusted-root`, cosign fetches it):

```sh
gh attestation trusted-root | jq -c 'select(.certificateAuthorities[0].subject.organization == "sigstore.dev")' > sigstore_root.json
head -1 lapilli-v0.28.0.intoto.jsonl > provenance.sigstore.json
cosign verify-blob-attestation --bundle provenance.sigstore.json --trusted-root sigstore_root.json \
  --certificate-identity https://github.com/lapilli-project/lapilli/.github/workflows/release.yml@refs/tags/v0.28.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --type slsaprovenance1 lapilli-v0.28.0-linux-amd64.tar.gz
```

Both were checked against v0.27.0's attestation, as `gh attestation
download` gives it (gh 2.92.0, cosign 3.1.4): each passes with v0.27.0's
tag, and fails with v0.26.0's.

How the project meets the OpenSSF Best Practices criteria, each with what
it rests on: [bestpractices.dev/projects/16891](https://www.bestpractices.dev/projects/16891).

There is one maintainer today ([MAINTAINERS.md](MAINTAINERS.md)), so fixes
are best effort.
