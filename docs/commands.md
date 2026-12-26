# Commands

Each command's options, as `lapilli COMMAND -h` prints them. The pages linked
under each say what the options are for; this page is all of them in one
place, to look one up. These pages follow the main branch: `lapilli version`
says which version you have, and its own `-h` is the one to go by.

A flag that is on or off, such as `--json`, is on by itself, and takes
`=true` or `=false` too; any other value is refused.

## `lapilli`

```text
lapilli judges your alert rules against what actually went wrong.

Each firing gets a stone, the way Roman juries voted: white when it caught an
incident, black when nothing was wrong. Count a rule's stones over a week and
you know whether it earns its page; an incident with no stone is one your
alerts missed.

Usage:
  lapilli demo [--serve]             see it on sample data, with nothing
                                     to connect: a report, or serve's
                                     pages on this machine
  lapilli verdict --rules FILE --prometheus URL --incidents FILE
                                     replay rules against history
  lapilli verdict --alerts --prometheus URL --incidents FILE
                                     judge what Prometheus fired
  lapilli serve --rules DIR --prometheus URL
                                     keep judging, every hour, into a
                                     ledger with a web UI
  lapilli preflight [serve's flags]  what serve will meet before it is
                                     deployed: reads, writes nothing
  lapilli ledger copy --ledger DIR --to-url-file FILE
                                     copy a ledger into Postgres
  lapilli impact suggest --prometheus URL
                                     which --impact queries the history
                                     has the metrics of: reads, chooses
                                     nothing
  lapilli hooks --host HOST --repositories FILE --secret-file FILE
                                     the doorbell of the watch: checks a
                                     code host's webhook and wakes it; a
                                     chat command, off unless enabled
  lapilli edit-values FILE KEY VALUE set one key of a values file in place,
                                     as the changes recipes do
  lapilli rendered plan|check --input FILE
                                     for the changes recipes: where a
                                     rendered rule's value is set
  lapilli version

Run "lapilli verdict -h", "lapilli serve -h", "lapilli preflight -h",
"lapilli ledger -h", "lapilli impact -h", "lapilli hooks -h" or
"lapilli demo -h" for the options.
```

## `lapilli verdict`

What it's for: [Use `lapilli verdict`](verdict.md), [How it judges](how-it-judges.md).

```text
lapilli verdict judges every firing in a period against the incidents in
it: white stone when the firing caught one, black when nothing was wrong. It
counts each rule's stones, finds incidents no rule caught, and how long each
took to catch.

Usage:
  lapilli verdict [flags]

Where the firings come from (pick one; --firings may go beside any but --alerts):
  --rules FILE        replay these alert rules against history (repeatable):
                      Prometheus rule files, PrometheusRule resources, Grafana
                      alerting provisioning files, Terraform's JSON of
                      grafana_rule_group (terraform show -json), or ConfigMaps
                      holding them; or a directory of them, such as a mounted
                      ConfigMap
  --rules FILE@TIME   the rules as they stood from TIME (RFC 3339) on, for a
                      period in which they changed; give every file in effect
                      from TIME with the same TIME, and the rules from before
                      the first TIME without one
  --rules-history DIR earlier versions of the rules, one directory each, named
                      by when it took effect (2026-10-14T16:40:31Z or
                      20261014T164031Z): as each given as --rules DIR@TIME.
                      recipes/versions/git.sh writes one from git
  --rules-select SEL  of the Kubernetes objects in the files --rules,
                      --rules-history and --compare read, keep those whose
                      labels match SEL, a label selector as kubectl -l takes
                      it: grafana_alert=1, team in (shop,pay), !draft. A file
                      may be a chart rendered whole, with helm template or
                      kustomize build: its documents that hold no rules are
                      passed over, and counted, with or without it. A rule
                      file that isn't an object has no labels, and is kept
  --loaded-rules      replay the alert rules the API at --prometheus has
                      loaded (GET /api/v1/rules): Prometheus, Thanos, Mimir,
                      vmalert, Amazon Managed Service for Prometheus
  --grafana URL       replay the alert rules this Grafana holds, exported
                      through its provisioning API; the scrape interval
                      each data source says it has is read too, which
                      Grafana puts $__rate_interval in with
  --grafana-token-file FILE
                      a Grafana service account token, to read them with,
                      and its alert state history: a Viewer's reads both
  --grafana-history   judge the rules --grafana holds that can't be replayed
                      (a condition on SQL, Elasticsearch, TestData and the
                      like) by what Grafana's own alert state history says
                      they fired, read from a day before the period, where
                      it keeps one it serves: in annotations, its default,
                      from Grafana 12.4 on, or in Loki. On by default; no
                      longer "for", near misses or --compare for them.
                      =false lists them, with why
  --ruler URL         replay the alert rules a managed Prometheus ruler
                      holds, as written, from the API that writes them:
                        Mimir     http://mimir:8080/prometheus/config/v1/rules
                        Cortex    http://cortex:9009/api/v1/rules
                        Amazon    https://aps.REGION.amazonaws.com/workspaces/ID
                                  (with --auth aws)
                        Azure     https://management.azure.com/subscriptions/SUB
                                  or .../resourceGroups/RG (with --auth azure)
                      Rules of one name in two namespaces are told apart by
                      both: "ScrapeSlow [payments/shop]"
  --ruler-token-file FILE
                      a token that may read a Mimir's or a Cortex's rules,
                      and its Alertmanager's configuration with
                      --alertmanager-config URL
  --ruler-user NAME   send that token as NAME's password, with Basic
                      authentication, not as a bearer token; for
                      --alertmanager-config URL too
  --ruler-tenant ID   the tenant of a Mimir or a Cortex with tenants and no
                      gateway to set it, sent as X-Scope-OrgID to --ruler,
                      --alertmanager-config and, without
                      --prometheus-tenant, --prometheus
  --alarms SOURCE=URL also read a cloud's own alarms through its API, beside
                      any of the above or alone (repeatable): PromQL alarms
                      are replayed, the others listed. SOURCE names them, as
                      their history is copied in (lapilli serve); the URL's
                      host says which cloud, with its credentials, whatever
                      --auth says:
                        CloudWatch  https://monitoring.REGION.amazonaws.com
                        Azure       https://management.azure.com/subscriptions/SUB
                                    or .../resourceGroups/RG
                        Google      https://monitoring.googleapis.com/v3/
                                    projects/PROJECT/alertPolicies
                        OCI         https://telemetry.REGION.oraclecloud.com/
                                    20180401/alarms?compartmentId=OCID
                        New Relic   --newrelic's URL (its NRQL conditions,
                                    read with --newrelic-key-file's key;
                                    lapilli serve replays them too, each
                                    hour, without a --prometheus)
                        Datadog     --datadog's URL (its metric monitors,
                                    read with --datadog's keys; lapilli serve
                                    replays them too, likewise. One SOURCE
                                    of them at most)
                      An alarm and a rule of one name are told apart by the
                      source: "HighCPU [cloudwatch-prod]"
  --loki-rules PATH   also replay Loki ruler rule files, or a directory of
                      them, against --loki (repeatable): Prometheus's rule
                      format with LogQL, beside any of the above or alone
  --loki-loaded-rules also replay the rules the Loki at --loki holds, as
                      written, from its ruler's API, each group where it
                      runs (GET /loki/api/v1/rules, /prometheus/api/v1/rules)
  --alerts            read the ALERTS series Prometheus keeps for its rules
  --firings FILE      read firings recorded elsewhere, one JSON object a line:
                      {"rule":"...","labels":{...},"start":"...","end":"..."};
                      recipes/firings writes each cloud's alarm history in that form.
                      Alone it says where the firings come from; beside one
                      of the above (not --alerts or --compare) they are
                      judged with the firings replayed, over the same period,
                      against the same incidents, as rules of the report,
                      marked as recorded: no longer "for", near misses or
                      backtests for them. A name both have is refused (exit
                      2): a rule's firings come from one place
  --firings-prefix STR
                      put STR before the name of each rule --firings records
                      (default none), to keep it apart from a replayed rule
                      of the name; only beside rules replayed, as --firings
                      alone has no name to clash with

Before a change to the rules:
  --compare FILE      the rules in place, to set --rules beside (repeatable):
                      both are replayed over the same period, and the rules
                      that differ and the incidents caught differently are
                      shown before → after. Without --incidents or --impact,
                      the firings are counted, not judged
  --changed-only      with --compare, replay only the rules that differ:
                      much faster, but an incident shows only their catches
  --by-week           with --compare, add the report cut by week, counted
                      back from the period's end: in each, how many black
                      stones before and after, and the incidents lost or
                      gained, and in how many weeks black stones are fewer
  --sweep-changed     with --compare, sweep the numbers around each rule the
                      change tunes: a rule that moves its number, its "for"
                      or both and nothing else of its condition, or its
                      keep_firing_for alone. As --sweep does, the rule
                      after the change with other numbers and "for"s (a
                      keep_firing_for alone, with other keep_firing_fors),
                      the rule before among them, judged
                      against the incidents, with the last 7 days kept
                      apart to see whether a row better than the change
                      holds. Three rules at most, the first by name; the
                      others are counted. It picks nothing. Needs
                      --incidents or --impact; within --timeout. Not with
                      --sweep, --incident, --metrics or --csv
  --sweep-grid        with --sweep or --sweep-changed, try every number with
                      every "for" of a Grafana rule too, where without it the
                      rule's own "for" is tried with each number and its own
                      numbers with each "for": each pair is a replay of its
                      own, up to 81 for one number, as the report says. A
                      Prometheus or Loki rule's sweep tries every pair already
  --markdown          with --compare, the report as Markdown, to post on a
                      pull request or a merge request: under 64,000
                      characters, and what comes from the rules written so
                      that it can't format, link or mention anything. Its
                      first line, and --json's "summary", say whether
                      anything changed, and how much (see
                      lapilli.dev/docs/pr-backtests)
  --expect FILE       with --compare, hold the rules that differ to what
                      FILE expects of them: a budget of firings a week and
                      while people slept, each whole week of the period,
                      and incidents they must keep catching
                      (docs/design/expectations.md). The report says, of
                      each, before → after, and what the change broke
  --expect-before FILE
                      the expectations as they were, for the rules in
                      place: a budget the change raised is held to its old
                      value before it, and said
  --fail-expectations exit 1 when the change breaks an expectation that the
                      rules in place meet (one broken before too fails
                      nothing)
  --fail-no-expectation
                      exit 1 when the change adds a rule no expectation
                      holds
  --fail-missed       with --compare and --incidents or --impact, exit 1
                      when the change leaves an incident a rule caught
                      before it caught by no rule after it; the report
                      says which. With --changed-only, the rules left
                      alone are replayed too when a rule that differs
                      stops catching one, to see whether one still does
  --promtool PATH     with --expect, run each scenario (scenarios:,
                      promtool's own test files, read in the directory of
                      the expectations file that names them) of a rule the
                      change touches, or whose test file it edits (as
                      --expect-before's directory had it), before and
                      after, with promtool at PATH, against the rule's
                      group as each side has it: met, broken, or not known
                      (couldn't be run, and why).
                      Without it, each scenario is not known. Only rules in
                      Prometheus's format; promtool runs with no
                      environment, 30s a scenario, its rule_files the
                      group alone
  --promtool-memory SIZE
                      the memory one run of --promtool may take, as 256Mi
                      or 1Gi, 64Mi at least (default 256Mi): on Linux,
                      promtool's RLIMIT_DATA, past which the run stops and
                      the scenario is not known. Not set on macOS, where
                      promtool runs without a cap
  --draft-expectations FILE
                      write FILE, an expectations file drafted from the
                      period judged, as each rule is now: the most it fired
                      in a whole week of it, while people slept and
                      re-fired, rounded up, and the incidents it caught
                      (docs/design/expectations.md). Counted, never
                      written by a model: the same period gives the same
                      draft. Without --incidents or --impact, budgets alone

What the rules say:
  --check-content     check what each rule says when it fires, and how it is
                      written, instead of judging: no summary, no runbook, a
                      template that doesn't parse, no severity, the same
                      condition as another rule, as facts; with --prometheus,
                      a template label no firing over the period had, and
                      with --incidents or --impact, a noisy rule with no
                      "for", as measured; guesses (a label an aggregation
                      can't give, a rare severity, a range shorter than two
                      scrapes, absent() with no "for") apart. No history
                      needed for --rules alone. With --grafana, also the
                      notification templates each Grafana rule's contact
                      point is written with: an annotation shown the rule
                      hasn't, a label named its alerts never had. With
                      --alertmanager-config, the same of the templates
                      Alertmanager sends the other rules with, and a
                      template there that doesn't parse. A template is
                      parsed, never run; a link is checked, never visited
  --alertmanager-config FILE|URL
                      Alertmanager's configuration, whose route tree and
                      receivers say which templates each rule written in
                      Prometheus's templates is sent with: alertmanager.yml,
                      its templates: globs read beside it (an absolute one
                      by its last element, as a mounted Secret has them;
                      none outside its directory), or a file of Mimir's,
                      Cortex's or Amazon's format (alertmanager_config and
                      template_files); or Mimir's or Cortex's API, read
                      with --ruler-token-file and --ruler-tenant, on
                      --ruler's host when --ruler is given with its token:
                        Mimir   http://mimir:8080/api/v1/alerts
                        Cortex  http://cortex:9009/api/v1/alerts
                      With --grafana, a Grafana that sends its alerts to an
                      external Alertmanager has its rules checked against it
                      too (Lapilli takes this configuration for the one)
                      Only read: no field that holds a secret is parsed. In a
                      run that judges firings it also says who each firing
                      reached (see "Who a firing reached", below); with
                      --check-content=false it is read for that alone
  --severities LIST   the severities the team uses, comma-separated: any
                      other is a problem of fact. Without it, one fewer than
                      two rules use is a guess
  --text-annotations LIST
                      the annotations that hold what an alert says beside
                      summary and description, comma-separated, such as
                      message: a rule with one of them isn't missing its
                      text, and their templates are checked
  --runbook-annotations LIST
                      the annotations a rule's runbook is read from, the
                      first it has, comma-separated (default
                      runbook_url,runbook,playbook_url,playbook). A runbook
                      is an http or https URL, or a path in the repository
                      the rules are kept in, with an anchor or not
                      (docs/runbooks/disk.md#full)
  --scrape-interval DUR
                      the scrape interval the range check counts with;
                      without it, those Prometheus's /api/v1/status/config
                      gives, when it is served: a range over a selector
                      naming its job counts with the job's own, by its job
                      label, as /api/v1/targets says; one naming none, with
                      the longest of the jobs its series come from, asked
                      once (count by (job)); any other, the global
                      interval. A replay asks the server for Grafana's
                      reduces that don't count points at this resolution;
                      without it, at the shortest interval the series they
                      read are scraped at, as those say, or, where they
                      aren't served, at Grafana's own (1s). A Grafana data
                      source --grafana can't say the scrape interval of is
                      taken as having this one, for $__rate_interval

Is the replay right?
  --check-replay      replay the rules, and set them beside what really fired,
                      instead of judging: firings alike, only in the replay,
                      only in what really fired, rule by rule. No incidents
                      needed
  --check-series SEL  the series that say what really fired (repeatable; default
                      ALERTS{alertstate="firing"}, and for Grafana's rules
                      GRAFANA_ALERTS{alertstate="firing",
                      grafana_alertstate!="error"}: a query that failed
                      can't be replayed, so its error alerts are left out).
                      Without it, what Grafana's rules really fired is read
                      from Grafana's own alert state history instead, when
                      --grafana or --check-grafana says which Grafana and it
                      keeps one it serves: in annotations, its default, from
                      Grafana 12.4 on, or in Loki; and GRAFANA_ALERTS first,
                      while it holds anything, where Grafana may keep it
                      too. Read from a day before the period; where it can't
                      be read, Grafana's rules aren't checked, and say why
  --check-grafana URL the Grafana that runs the Grafana rules --rules gives,
                      whose alert state history says what they really fired,
                      read with --grafana-token-file
  --check-firings FILE
                      what a cloud's own alarms really fired, as
                      recipes/firings writes it, for the PromQL alarms
                      replayed (CloudWatch, Google Cloud, Azure) and New
                      Relic's conditions, which keep no series: each tied by
                      its alarm_id, or its name

What went wrong (with --compare, if you have them):
  --incidents FILE    incidents written down, in YAML; see below
  --incident ID       with --incidents, show the one incident with this id:
                      the rules that caught it and how soon, what fired
                      once it was over, and the near misses. Without
                      --from, --to and --since, the period is the incident
                      and the longest lead and an hour around it, longer
                      after it for a rule with a long "for". Every
                      incident is still judged. With --compare, each side's
                      catches and how the change moves it. Text, --json, or
                      with --compare --markdown, the report with a section
                      for the incident
  --impact PROMQL     an expression that returns something while users are
                      hurt, such as a 5xx ratio above 1%; its windows become
                      incidents too, so a thin incident log still works. By
                      service, they carry the services hit, for --match.
                      It keeps the record from where the data it reads
                      begins, none for a selector with no data
  --impact NAME=PROMQL
                      one of several signals of user impact, each named
                      (repeatable, 8 at most): a probe failing, the 5xx
                      share. Each signal's windows are its own, never
                      merged with another's, and each keeps the record of
                      the firings it could have seen from where the data it
                      reads begins. A name is a lowercase letter, then
                      letters, digits, - and _; named and unnamed don't go
                      together (docs/design/signals.md)
  --impact-for DUR    how long impact must last in a series (default 5m);
                      NAME=DUR for one signal's
  --impact-match NAME=LABELS
                      the labels, comma-separated, a firing must agree with
                      a signal's windows on, in place of --match; NAME= for
                      none: any firing in time catches them
  --impact-record NAME=no
                      reading the signal over a time doesn't keep its record:
                      it says users weren't hurt in one way, not that nothing
                      was. Its windows still keep the record near them
  --impact-lead NAME=DUR
                      how long before one of the signal's windows starts a
                      firing still catches it, in place of --lead, from 0 to
                      1d: a probe that fails as users are hurt, 5m. Incidents
                      written down keep --lead
  --impact-file FILE  the named signals in a file, and which rules are judged
                      against which (see below), in place of the flags above

Which service depends on which (docs/dependencies.md):
  --depends PROMQL    an expression whose series each name a caller and a
                      callee, such as a service mesh's request rate by
                      source and destination: an alert on a service an
                      incident's service calls then catches it, though their
                      --match labels differ. Read at an hour's step over the
                      period; needs --depends-labels and a --match label
  --depends-labels FROM,TO
                      the labels of its series that name the caller and the
                      callee
  --depends-match LABEL
                      the label of --match whose values the services are
                      (default: the first --match)
  --depends-depth N   how many calls away still count: 1 (default) to 3
  --depends-direction down|both
                      down (default): an alert on a service the incident's
                      service calls catches it; both: an alert on a caller of
                      it does too
  --depends-step DUR  the step it is read at (default 1h; 10m to 1h)
  --depends-count-catches
                      count an incident caught only by dependency as caught
                      for --fail-missed and for spare rules (by default it
                      isn't: whoever can write the series can make the
                      catch; the run says how many it left out)

Where the history is (needed for --rules, --alerts and --impact):
  --prometheus URL    a Prometheus-compatible API: Prometheus, Thanos, Mimir,
                      VictoriaMetrics, or a cloud's managed Prometheus
  --auth CLOUD        send the credentials that cloud's managed Prometheus
                      wants, from those the machine or pod already has:
                        aws     Amazon Managed Service for Prometheus, signed
                                with SigV4 (the workspace's query URL)
                        azure   Azure Monitor managed service for Prometheus
                                (the workspace's query endpoint)
                        google  Google Cloud Managed Service for Prometheus
  --aws-region REGION the region to sign for, when the URL doesn't say
  --google-project ID
                      the same as --prometheus with Google Cloud Managed
                      Service for Prometheus's URL for this project and
                      --auth google
  --prometheus-token-file FILE
                      send this token with each query
  --prometheus-user NAME
                      send that token as NAME's password, with Basic
                      authentication, not as a bearer token; the file is
                      read for each request as without it. NAME has no ":";
                      not with --auth, nor user:password in the URL
  --ca-file FILE      PEM certificates of private CAs, trusted beside the
                      system's for the HTTPS requests lapilli makes
                      (the history, Loki, a ruler, Grafana, webhooks).
                      Certificates alone: a private key is refused. Read
                      once, at start. Not for Postgres, whose connection
                      string has sslrootcert
  --client-cert-file FILE, --client-key-file FILE
                      a PEM certificate and its key, unencrypted, for a
                      server that asks for one (mTLS), sent to one that
                      takes it; both or neither. Read again for each new
                      connection. For the HTTPS requests lapilli makes, not
                      Postgres, whose connection string has sslcert and
                      sslkey
  --header-file URL=NAME=FILE
                      send the header NAME, its value FILE's text, read for
                      each request, on each request to URL's origin (scheme,
                      host and port) and no other, as a gateway before a
                      server may want. URL is the origin of a server a flag
                      names (its path is ignored, and it takes no query).
                      Repeatable. Not Authorization, X-Scope-OrgID or the
                      headers lapilli sets
  --prometheus-tenant ID
                      the tenant of a Mimir or a Cortex with tenants and no
                      gateway to set it, sent as X-Scope-OrgID to
                      --prometheus alone, in place of --ruler-tenant: for a
                      history whose tenant isn't the ruler's
  --datadog URL       replay Datadog's metric monitors among --rules, given as
                      Datadog's monitor API answers them or as Terraform's
                      JSON, against Datadog's metric history: URL is one of
                      Datadog's sites, such as https://api.datadoghq.com or
                      https://api.datadoghq.eu. Also those of --alarms
                      SOURCE=URL, this URL, read with the monitors_read
                      permission. lapilli serve takes it with such an
                      --alarms, and replays the monitors read in its runs.
                      Nothing is written to Datadog
  --datadog-api-key-file FILE, --datadog-app-key-file FILE
                      the API key and the application key (metrics_read,
                      timeseries_query; monitors_read with --alarms)
                      Datadog is asked with
  --datadog-token-file FILE
                      an access token instead of the two keys
  --datadog-max-rate N
                      ask Datadog N requests an hour at most (default: half
                      the rate limit its answers say, 600 where they say none):
                      the run says before it starts how many it makes
  --datadog-step DUR  ask a monitor's metric at 10s, 20s, 30s or 60s,
                      finer than the minute a window under a day is read at
                      (ten minutes at a day or over)
  --loki URL          a Loki's API, which rules written in LogQL are replayed
                      against: --loki-rules, --loki-loaded-rules, and
                      Grafana's rules on Loki read from files. Grafana's
                      read with --grafana are asked through Grafana's data
                      source proxy, as Grafana asks them
  --loki-token-file FILE
                      send this token to --loki
  --loki-user NAME    send that token as NAME's password, with Basic
                      authentication, not as a bearer token
  --loki-tenant ID    the tenant of a Loki with tenants and no gateway to set
                      it, sent as X-Scope-OrgID to --loki
  --newrelic URL      a New Relic account's NerdGraph,
                      https://api.newrelic.com/graphql?account=ID (or
                      api.eu., api.jp.), which its NRQL alert conditions are
                      replayed against: those of --rules files (NerdGraph's
                      answer, or a Terraform plan's JSON) and of --alarms.
                      Only queries are sent. With it, rules in files need no
                      --prometheus. lapilli serve takes it with an --alarms
                      of this URL, and replays those conditions in its runs
  --newrelic-key-file FILE
                      the user key to ask with, one line; give it a user
                      whose role only reads
  --newrelic-requests N
                      at most N requests a minute (default 600)

When:
  --since DUR         the last DUR (default 7d)
  --from TIME, --to TIME
                      an RFC 3339 period instead
  --step DUR          how often rules are evaluated in a replay (default 1m)
  --late DUR          replay as if metrics arrived DUR after their time, as a
                      cloud's own metrics often do: each evaluation reads the
                      history as it stood DUR before it, unless a Prometheus
                      group's query_offset, or a Grafana query's window end,
                      reads earlier still. PATTERN=DUR for only the rules
                      whose name, or the file or cloud they came from,
                      matches (repeatable; the first that matches counts)

Which number, which "for":
  --sweep RULE        replay the alert rule named RULE with other numbers
                      and "for"s over the period, and judge each pair
                      against the incidents: firings, black stones,
                      incidents caught and how soon. Of a rule with one
                      number its condition compares a value with it
                      tries round numbers either side of its own (a
                      Grafana rule's as a cross: its own "for" with each
                      number, and its own number with each "for", unless
                      --sweep-grid; a Grafana condition with several
                      numbers has each moved alone, the others held); else
                      only the "for", and says why. The rule's own number
                      and "for" are also tried with each keep_firing_for,
                      in a table of its own. With
                      14 days or more, the last 7 are kept apart to see
                      whether what looks best holds. It picks nothing; a
                      row is one to try in a pull request, backtested with
                      --compare. Needs --incidents or --impact; with
                      --json, every pair. Not with --compare, --alerts,
                      --firings, --markdown, --csv, --metrics, --expect,
                      --draft-expectations, --push,
                      --slack-webhook-file, --rules-history, --rules
                      FILE@TIME, --check-replay, --check-content or
                      --redact

Judging:
  --lead DUR          a firing up to this long before an incident starts
                      still catches it (default 15m)
  --match LABEL       a label a firing and an incident must agree on when
                      both have it, such as service (repeatable); an
                      incident can list several values. A firing of an
                      alert the incident's tool linked to it (alerts: in
                      the incidents file) catches it whatever they say
  --match-strict      a firing that lacks a --match label the incident has
                      doesn't catch it; by default it does, and the report
                      says how many catches were by such rules
  --linked-only       an incident that lists the alerts its tool linked to
                      it is caught by those alone, not by any other firing
                      at the time; one that lists none is caught as ever
  --record-by day|week
                      judge a firing that caught nothing by the record of
                      its day in --tz (or its week, from Monday), as
                      lapilli serve does, not at the firing's own time: an
                      incident later the same day, or the day its two
                      weeks end, keeps it; with --impact, the signal keeps
                      the record from the first whole day (or week) after
                      its data begins. Without it, each firing is judged
                      at its own time. Goes with --incidents or --impact
  --refire DUR        a firing this soon after the same alert resolved counts
                      as refired (default 1h)
  --long-firing DUR   an alert still firing at the end that has been on this
                      long or longer is listed, judged or not, oldest first
                      (default 3d; 0 for none); not a watchdog's: a rule
                      whose condition reads no series or that is labelled
                      severity="none", or an alert so labelled whose rule
                      wasn't read
  --rule REGEX        only rules whose name matches
  --severity-labels LIST
                      the labels a rule's or a firing's severity is read
                      from, comma-separated, such as severity,priority: the
                      first that has a value, and severity, read last when
                      LIST doesn't have it (default severity). In what is
                      shown, counted and checked, with or without
                      --check-content; with --redact, the values of the
                      labels named stay, as severity's do. Rules copied in are
                      still told apart by severity itself
  --severity-order LIST
                      the severities from the loudest, comma-separated, such
                      as P1,P2,P3, in place of critical, warning, info: a
                      rule is spare only for rules of its severity or louder.
                      One LIST doesn't name compares only with its own.
                      Letter case is ignored
  --noisy-firings N, --noisy-precision P
                      a rule that fired N times or more (default 10) with
                      under P of its firings catching anything (default 20%)
                      is noisy: it fires whatever happens. Its catches are
                      marked, and a longer "for" that would quiet it is
                      suggested when one keeps everything it caught
  --noisy-by caught|useful
                      what a rule is found noisy by (default useful with
                      --responses or --rollouts, else caught, with --deploys
                      alone too):
                      caught, by the share of its firings that caught an
                      incident; useful, by the share of its firings useful or
                      not that were useful, an incident caught or a change
                      made to the alert's target, and not a page nobody
                      answered. useful keeps every useful firing when it
                      suggests a longer "for"
  --work-hours DAYS@HH:MM-HH:MM, --sleep-hours HH:MM-HH:MM
                      when people are at work, and asleep, in --tz (default
                      mon-fri@08:00-18:00 and 22:00-08:00), or none: the
                      firings that caught nothing are counted by when they
                      came, those that woke people first
  --on-call FILE      on-call schedules, read from the iCalendar feeds on-call
                      tools export, and the people in them with their hours:
                      --shifts on-call=NAME then takes turns by the schedule
                      NAME, each by its person's hours (see
                      lapilli.dev/docs/how-it-judges)
  --shifts SHIFTS     hours that take turns instead, for a team on call in
                      shifts, or by turns across time zones: how long each
                      turn is, when the first starts, and each turn's hours,
                      those left out as above, "-" for a turn on them
                      all, like
                      "every=1w from=2026-11-02T09:00; tz=Asia/Seoul;
                      tz=Europe/Berlin sleep=23:00-07:00"

What people did when a rule fired (docs/responses.md):
  --responses FILE    the pages a paging tool sent, and whether a person
                      acknowledged each and who resolved it: a YAML file
                      of responses: {id, alerts, sent, acknowledged,
                      resolved, resolved_by}. recipes/responses writes one.
                      Each firing gets a response, and is useful or not
  --rollouts          also read, from the history at --prometheus, the
                      rollouts, rollbacks and scales kube-state-metrics
                      kept of the workloads the firings are about
                      (namespaces the firings carry, pods they name)
  --deploys FILE      deploys, as lapilli serve reads them: each a change
                      to what its labels name, tied to the firings it
                      concerns
  --rollout-labels NAME=LABEL,...
                      the labels kube-state-metrics' history, and firings,
                      have these under, such as
                      namespace=exported_namespace,pod=exported_pod: NAME is
                      namespace, pod, replicaset, deployment, statefulset or
                      daemonset (goes with --rollouts)
  --rollout-match LABEL
                      a label whose value is the name of the workload a
                      firing is about, such as service (repeatable); a
                      firing names it by a deployment, statefulset or
                      daemonset label, or a pod, without it
  --routine P         a change is routine, chance and not a response, when
                      its target changed so often that one falling in a
                      span as long as the firing is at least this likely
                      anyway (default 0.5, from above 0 to 1)

Who a firing reached (docs/notifications-worked-out.md): the alert manager's
routing worked out over the firings, as Alertmanager's dispatcher would
have: which receivers each reached, in which notifications, which of them
page someone, and what muted it. Worked out from the configuration, not
recorded; it is on when --alertmanager-config is given, or --grafana, whose
notification policies and contact points are read:
  --notifications-worked-out=false
                      leave it out: the report is as it was without it
  --external-labels NAME=VALUE
                      a label Prometheus adds to each alert as it sends it
                      (global.external_labels), which routes often match
                      on, such as cluster=prod (repeatable)
  --alertmanager-config-before FILE
                      with --compare, the configuration as it was before the
                      change, which the before side is worked out with (the
                      one --alertmanager-config names, by default): a change to
                      the routing is then a change in the pages
  --silences FILE     the silences Alertmanager held, as it lists them
                      (GET /api/v2/silences, or amtool silence query -o
                      json), expired ones too: its matchers and times are
                      read, not its comments
  --paging-receivers REGEX
                      every notification to a receiver whose name matches
                      is a page, whatever it sends with (a webhook to a
                      paging tool); by default pagerduty, opsgenie,
                      victorops and pushover pages, and Grafana's oncall,
                      and everything else is a message. Not anchored

Output:
  --json              the whole report, every firing included
  --intervals         give each precision the range it could be in, with 95%
                      confidence, from how many firings were judged:
                      60% (23–88%); in --json, "precision_interval" on
                      each rule. It changes no judgement
  --csv               the report's firings, a row each, as CSV: rule,
                      severity, labels, start, end, stone, the incidents
                      it caught, re-fired. A rule's name or severity that
                      starts with =, +, - or @ is written with ' before
                      it, so a spreadsheet doesn't run it. docs/numbers.md
                      defines each column and number
  --metrics           Prometheus metrics, for node_exporter's textfile
                      collector or Pushgateway
  --redact            give every name an alias, to show the report outside:
                      rules rule-01 on, label values by label (service-01),
                      incidents incident-01 on by when they started, their
                      titles left out, teams, groups and sources; why a rule
                      couldn't be replayed and the expressions a near miss
                      quotes, and time zones, said as [redacted]. Numbers,
                      severities, durations and times, in UTC, stay. The
                      aliases are this output's own, numbered in an order
                      no name decides. stderr isn't redacted
                      The text, --json, --csv, --markdown and --metrics,
                      and what --push and --slack-webhook-file send
  --redact-key-file FILE
                      --redact with aliases that hold across outputs: each a
                      keyed hash (HMAC-SHA256) of the name, with the key in
                      FILE, a random one in hex, 32 digits or more (openssl
                      rand -hex 32), never shown. Without the key a short
                      name can't be found by trying names
  --tz ZONE           show times in this zone, an IANA name such as
                      Asia/Seoul or UTC (default: the machine's own, as TZ
                      or /etc/localtime says); the header names it, with
                      its offset
  --push URL          also put the metrics on this Pushgateway, as job lapilli;
                      or in the group a URL ending /metrics/job/... names
  --slack-webhook-file FILE
                      also post the report to the Slack incoming webhook
                      whose URL is in FILE
  --chat-format FORMAT
                      what that webhook takes: slack (default), teams (a
                      Workflows webhook's Adaptive Card) or google-chat
  --timeout DUR       give up after this long (default 10m)
  --room              say, for the incidents rules caught, how much room the
                      catch had: how long each rule's "for" and how strict
                      each of its numbers could have been and still caught
                      it, and which incidents were caught barely; a step
                      after the replays, bounded by --extras-timeout. With
                      --compare, the catches the change keeps with little
                      room now that they didn't have before, within
                      --timeout
  --fail-little-room  with --compare --room, exit 1 when a row of "Still
                      caught, with little room now" is there: a rule that
                      differs keeps an incident, but a step further would
                      lose it now and wouldn't have before. A row whose room
                      before wasn't worked out fails nothing, nor does room
                      that wasn't looked at (--timeout, the bounds): what
                      isn't known never fails a run, and the report says
                      which weren't
  --extras-timeout DUR
                      let the steps after the replays take this long at most:
                      a longer "for" for the noisy rules, near misses,
                      room in a catch (--room), what fired with no record
                      and whether the rules that never fired read anything,
                      each a replay or questions of the history again, as
                      long again as the replays at times; 0 skips them
                      (default: what --timeout leaves)
  --check-no-data=false
                      skip the question to the history, for each rule that
                      never fired, of whether it read any series at all in
                      the period; the other steps after the replays still
                      run, and the report says nothing of it
  --parallel N        replay up to N rules at once against each history
                      API, --prometheus, --loki and each of Grafana's data
                      sources, and ask a Grafana N requests at once at most
                      for all its data sources (default 8)
  --max-rate N        ask each API the history is read from (--prometheus,
                      --loki, a Grafana's data sources together) N requests
                      a second at most, spaced evenly, from 0.001: 0.5 for a
                      quota of 30 a minute. Without it, an API that answers
                      HTTP 429 is asked fewer at once, and the request asked
                      again after the wait it says (Retry-After), or after
                      waits of up to three minutes in all
  --max-samples N     read the answers to one read of a rule's query to N
                      samples in all at most (default 10000000, some 600 MB
                      at the peak, 64 bytes a sample): past it, the rule
                      isn't replayed, as one whose query failed. A replay
                      reads a day at a time, on days from midnight UTC: a day
                      at a minute holds 1,440 samples a series firing all
                      through it, so the default is some 6,900 such series;
                      a longer --step holds fewer
  --grafana-math-limit BYTES
                      the most memory a step of a Grafana rule's math expression
                      is let, estimated as Grafana estimates it before the
                      step's pairs are made (default 1073741824, 1 GiB, as
                      Grafana 13.1 and later; 0 for none, as 13.0 and before,
                      or a server set so): a step past it is Grafana's Error,
                      and the rule's execErrState says what that does
  --grafana-searches N
                      replay Grafana's rules on Elasticsearch and OpenSearch
                      data sources by searching them through Grafana's query
                      API (POST /api/ds/query, with --grafana-token-file's
                      token, which a Viewer's may), asking at most N
                      evaluations in all in a run, each a search of the data
                      source. Off (0) by default: such a rule is judged from
                      Grafana's alert state history. The rules are taken
                      with the fewest evaluations first, then by name; one
                      left out, or whose search fails or answers past a
                      bound, is judged from that history, with why. It reads
                      what the index holds now. --grafana must be https, or a
                      loopback address. With --compare, --grafana is only
                      searched, and no rule or history is read of it: a
                      changed rule left out on one side is compared on neither
  --grafana-searches-per-rule N
                      with --grafana-searches, leave out a rule that would ask
                      more than N evaluations (default 11520, eight days of a
                      rule evaluated every minute: the default week and a day
                      of look-back), whole, never in part
  --grafana-promql-types TYPES
                      data source types, a plugin's id each, comma-separated
                      and repeatable, whose queries are PromQL, beside those
                      known (prometheus, Amazon's and Azure's Prometheus,
                      VictoriaMetrics): for a fork or a plugin of your own. A
                      Grafana rule on one is replayed against --prometheus,
                      as one on prometheus is
  --grafana-points=false
                      work a Grafana reduce over math or a threshold of one
                      kind's range queries (Prometheus alone, or one Loki
                      alone) out on the replay's steps, as before 0.76, not
                      on Grafana's points, which Grafana reduces: a count or
                      a sum of the replay's steps is a fraction of Grafana's,
                      and a max misses a spike between steps, but the steps
                      ask less: about a tenth of the samples and, for one
                      rule over a week, 9 to 44 requests against 431 to 508
                      on points. On by default; a rule whose points pass
                      the bound on one evaluation's math, or the answers to
                      a batch --max-samples, is worked out on steps and
                      says so. A reduce over
                      Prometheus and Loki together has no steps to be worked
                      out on, and is always on points. Nor is a mean asked of
                      the server (a classic condition's avg, a reduce's mean
                      straight over a Prometheus range query) at Grafana's
                      step, as a count is, which weighs each sample by the
                      seconds it was the newest: with the option it is asked
                      at the scrape interval, as before 0.76, each sample
                      counted once, and the server works out fewer points
                      (the ask's step, the greatest dividing the scrape
                      interval, the group's interval and the window, say 5s,
                      over Grafana's step times fewer). Past Prometheus's
                      query.max-samples (50 million) a mean at Grafana's step
                      is asked as halved ranges, more requests than a backtest
                      plans: for a day of a 5m window at 1s, about 173,000
                      samples a series, so over about 290 series of an avg;
                      this is the way back to fewer. A median is at Grafana's
                      step either way
  --fail-nothing-replayed=false
                      exit 0 when the replay of every rule failed because the
                      history couldn't be read, as lapilli exits 1 then, the
                      report judging nothing; a run in which some rule was
                      replayed exits 0 either way, unless --fail-unreplayed.
                      Rules recorded with --firings aren't replayed and are
                      not counted: a run whose replays all failed exits 1
                      though the recorded firings were judged, the report
                      judging only those. Not with --compare
  --progress=false    don't say on stderr how a run is going: past 15s, every
                      30s, the rules replayed, the requests, those asked
                      again and those answered HTTP 429. A run the history
                      answered HTTP 429 still says so at its end
  --fail-unreplayed   exit 1 when a rule's replay failed because the history
                      couldn't be read: not reached, not let in (HTTP 401,
                      403), turned away to the end (429, 5xx); or when a
                      rule's labels on each of its series are more than
                      --max-samples lets a replay hold, which a rule's
                      writer could do to keep it out unseen. The report is
                      of the others. Not for a query the history refused as
                      written (400, 422), which another run is refused too,
                      nor for a Grafana rule replayed whose query outside
                      its condition failed. A run --timeout cut short exits
                      1 either way. With --compare and --grafana-searches, a
                      rule a cap or a failed search left out counts too

The incidents file:

  incidents:
    - id: INC-12
      title: Checkout errors
      start: 2026-10-30T17:00:00+09:00
      end: 2026-10-30T17:40:00+09:00      # optional; 1h when missing
      labels: {service: [checkout, cart]} # optional, for --match
      alerts:                             # optional: those its tool linked
        - {rule: CheckoutErrors, labels: {service: checkout}}

The impact file:

  signals:
    - {name: errors, expr: "...", for: 5m, match: [service, team]}
    - {name: probe, expr: "probe_success == 0", for: 2m, match: [service]}
    - {name: latency, expr: "...", for: 10m}
    - {name: payments, expr: "...", for: 1m, record: false}
  rules:                          # optional: a rule's first entry decides
    - rules: Slow$|Latency        # rules whose names match, or else
      labels: {kind: latency}     # whose labels have these values,
      signals: [latency]          # judged against these signals' windows alone
    - rules: ^BackendMissing$
      signals: [errors, probe]
      match: [backend]            # and matched on these labels alone
    - rules: ^(MemoryPressure|PodRestarting)$
      signals: [errors]           # causes, which fire before the errors:
      lead: 1h                    # caught from 1h before a window, in place
      require: [service]          # of each signal's lead (lead: on a signal
                                  # too), and only when both carry service
    - rules: ^Watchdog$
      judged: false               # judged by nothing: counted, never white
                                  # nor black (entries all so need no signals)

lapilli only reads history and files. It sends the report nowhere but to
--push and --slack-webhook-file.
```

## `lapilli serve`

What it's for: [Keep judging](serve.md).

```text
lapilli serve keeps judging: every hour it replays the rules over the hours
since it last did, records the firings, the incidents and every version of
the rules in a ledger, and shows the stones in a web UI, a JSON API and
Prometheus metrics. Incidents can be written down in the UI, and judged
against at once.

Usage:
  lapilli serve [flags]

Where the firings come from (pick one), what went wrong, where the history
is, and how to judge: as for lapilli verdict (lapilli verdict -h), except:
  --rules PATH        one file or directory, read again every --watch: each
                      change is recorded as a new version, from when it was
                      seen, and replayed as such
  --on-call FILE      as for lapilli verdict, each feed read again every so
                      often (every: in the file), its turns kept in the
                      ledger past what the feed holds
  --rules-select SEL  as for lapilli verdict, for --rules and --rules-history:
                      what it and the documents that hold no rules leave
                      out of a file isn't kept in the ledger with it
  --rules-history DIR earlier versions of those rules, one directory each,
                      named by when it took effect (2026-10-14T16:40:31Z or
                      20261014T164031Z), so a first start's backfill replays
                      each day with that day's rules; a ledger with versions
                      of its own passes them over. recipes/versions/git.sh
                      writes one from git. Of each version, only its
                      documents of rules are kept in the ledger.
                      Without --rules, it is the rules, followed: its
                      newest version is in effect, read again every
                      --watch, and each version added to it later, as
                      recipes/versions/follow.sh adds them, is recorded
                      from its own time, the hours since replayed again
  --loki-rules PATH   one file or directory of Loki ruler rules, read again
                      every --watch, beside the rest
  --incidents FILE    read again each run; optional, as incidents can be
                      written down in the UI
  --responses FILE    the pages a paging tool sent, and whether a person
                      acknowledged each and who resolved it, read again each
                      run: responses: {id, alerts, sent, acknowledged,
                      resolved, resolved_by}; recipes/responses writes one.
                      A firing is answered, unanswered or changed, and
                      useful by it (docs/responses.md)
  --responses-token-file SOURCE=FILE
                      a token (16 characters at least, not the others', not
                      another source's) that may PUT
                      /api/v1/responses/SOURCE?from=&to= on --jobs-listen:
                      replace what that source says of the pages sent in
                      that period (31 days at most, 16 MiB of JSON); it
                      writes no other source's. Once for each source; the
                      --responses file's pages outrank an API source's;
                      recipes/responses/put.sh
  --depends PROMQL    an expression whose series each name a caller and a
                      callee (a service mesh's request rate by source and
                      destination): an alert on a service an incident's
                      service calls then catches it, though their --match
                      labels differ. Each run reads it for its hours and
                      keeps it in the ledger; the Settings page changes it
                      and tries it on the last four weeks first
                      (docs/dependencies.md)
  --depends-labels FROM,TO
                      the labels of its series that name the caller and the
                      callee (goes with --depends)
  --depends-match LABEL
                      the label of --match whose values the services are
                      (default: the first)
  --depends-depth N   how many calls away still count: 1 (default) to 3
  --depends-direction down|both
                      down (default): an alert on a service the incident's
                      service calls catches it; both: one on a caller too
  --depends-step DUR  the step it is read at (default 1h, 10m at the finest)
  --rollouts          also read, from the history at --prometheus, the
                      rollouts, rollbacks and scales kube-state-metrics
                      shows for the namespaces the firings are in, each run
  --rollout-labels NAME=LABEL,...
                      as lapilli verdict's: kube-state-metrics' labels under
                      other names, such as namespace=exported_namespace
                      (goes with --rollouts)
  --rollout-match LABEL
                      a label whose value is the workload's name, tying a
                      firing to it (repeatable; goes with --rollouts)
  --routine P         a change is routine, chance and not a response, at or
                      above this chance (default 0.5)
  --noisy-by caught|useful
                      what a rule is found noisy by, to start with: the
                      Settings page changes it (default useful once
                      --responses or --rollouts is given, else caught,
                      with --deploys alone too)
  --deploys FILE      when services and namespaces were deployed, read again
                      each run: a list of deploys, each the labels that say
                      what was deployed (service, namespace) and either a
                      history recipes/versions/argocd.sh or flux.sh wrote
                      (REVISION TIME a line, beside the deploys file or
                      below it) or a start and an end. A firing that starts
                      during one, from --deploy-before before its start to
                      --deploy-after after its end, and agrees with it on
                      every label both have, one at least, is marked as
                      during a deploy: judged as ever, and shown apart, so
                      precision can be read with those firings and without
                      (docs/design/noc.md). Read again only when it or a
                      history changed
  --deploy-before DUR, --deploy-after DUR
                      how long before a deploy's start, and after its end, a
                      firing still counts as during it (default 0 and 10m;
                      a day at most each)
  --marked FILE       marked windows, read again each run: spans of a kind a
                      team names (a sale, a launch, a campaign), each a kind,
                      a title, a start and an end, repeating or not, of some
                      labels or a team's. A firing that starts during one
                      and agrees with it is marked with its kind: judged as
                      ever, never excused, and every count read inside the
                      kind and outside (docs/design/marked.md)
  --mark KIND=PROMQL  an expression that returns something while a window of
                      KIND is on, such as shop_sale_active == 1, read each
                      run as --impact is; its windows mark every firing.
                      Repeatable, eight at most
  --mark-match KIND=LABEL,...
                      the labels of each series of KIND's expression its
                      windows keep: they mark the firings that agree with
                      them (none by default)
  --runbook-base URL  an https URL a runbook that is a path in the rules'
                      repository (docs/runbooks/disk.md#full) is a link
                      under, such as
                      https://git.example.com/org/monitoring/blob/main/:
                      the rule's page links to it
  --lead, --match, --refire, --noisy-firings, --noisy-precision
                      the defaults; the UI can change them
  --long-firing DUR   an alert still firing after this long is shown on the
                      rules list, its rule's page, the overview and the
                      weekly digest, judged or not (default 3d; 0 for none);
                      not a watchdog's: a rule whose condition reads no
                      series or that is labelled severity="none", or a rule
                      recorded from a source every alert of which is
  --match-strict      a firing that lacks a --match label the incident has
                      doesn't catch it; changed at a start, every firing is
                      judged again with it
  --linked-only       an incident that lists the alerts its tool linked to
                      it is caught by those alone; the default, as the
                      others are: an admin can change it on the Settings
                      page, and every firing is judged again with it, once
  --record-by-week    judge a firing that caught nothing by the record of
                      its week, as before 0.72, not of its day: a week's
                      firings are judged when an incident was on in it or
                      in the two weeks before it, or the impact signal was
                      read over all of it, so a day's are judged by the
                      week's record. No stone depends on it, so changing it
                      judges nothing again
  --rooms=false       leave out how much room the week's catches had, which
                      the weekly digest works out beside near misses, and
                      keeps for a rule's page, an incident's and the list
                      (docs/serve.md): the history is asked nothing for it,
                      and nothing is shown. On by default; for a history
                      that is paid by the question

The ledger:
  --ledger DIR        where the ledger is kept (default lapilli-ledger)
  --ledger-copies N   keep N copies of the SQLite ledger from before an
                      upgrade of its schema, each in DIR/before-schema-NNN
                      (NNN the schema it was at), the oldest removed once
                      a new one is complete (default 1). A release that
                      knows that schema opens one with --ledger
                      DIR/before-schema-NNN. A copy that can't be made
                      stops the upgrade. 0 upgrades without a copy. Not
                      with --ledger-url-file: back a Postgres database up
  --ledger-url-file FILE
                      keep the ledger in Postgres instead: the file holds
                      its connection string, as pgx reads it
                      (postgres://USER:PASSWORD@HOST:5432/DB?sslmode=verify-full),
                      read at start and said nowhere. Several serves on
                      one Postgres ledger are replicas: one leads, and runs
                      what is run once; each serves (docs/design/replicas.md).
                      "lapilli ledger copy" moves a SQLite ledger there
                      (docs/design/postgres.md)
  --every DUR         run this often (default 1h)
  --settle DUR        and replay the last DUR before the last run's end
                      again, for points that arrived late (default 1h)
  --backfill DUR      on first start, replay this far back (default 28d, at
                      most 3650d)
  --keep DUR          drop firings older than this (default 400d; 0 keeps
                      everything)
  --keep-activity DUR drop the activity log's changes older than this, never
                      sooner than --keep (default 800d, or --keep when
                      longer; 0 keeps them all, as with --keep 0)
  --watch DUR         read the rules this often (default 1m)
  --alarms-every DUR  read each --alarms this often (default 10m), so the
                      clouds' request quotas hold
  --digest DAY@HH:MM  once a week, judge the week before, work out longer
                      "for"s for noisy rules, and shorter ones that would
                      have caught the incidents nothing caught, and post the
                      report to --slack-webhook-file (default mon@09:00, in
                      --tz). Once an admin sets the digest on the Reports
                      page or at /api/v1/reports/digest, that is used
                      instead, and the flags only name where it can go
  --tz ZONE           the zone days and weeks are counted, and times shown,
                      in, an IANA name such as Asia/Seoul (default: the
                      machine's own, as TZ or /etc/localtime says)
  --timeout DUR       give up a run after this long (default 50m)
  --grafana-searches N
                      let a backtest of one of Grafana's rules on
                      Elasticsearch or OpenSearch, asked by a person or
                      their agent (a sweep, a new threshold or "for", the
                      backtest made again when it is approved, an
                      incident's, or a pull request's), search
                      the data source through Grafana's query API, with
                      --grafana-token-file's token: N is the most searches
                      of one backtest. Off (0) by default. The runs never
                      search: the rules stay judged from Grafana's alert
                      state history. A period the caps don't hold is
                      shortened to its last whole days, and said
  --grafana-searches-per-rule N
                      as for lapilli verdict: the most searches of one
                      rule, here in one backtest (default 11520)
  --grafana-searches-time DUR
                      with --grafana-searches, the longest an incident's
                      backtest searches for, from 1s to 60s (default: half
                      of 25s, or of --timeout when shorter), never past
                      --timeout. A sign-in proxy or an ingress in front may
                      give up on a request sooner. One comparison runs at a
                      time, so others wait or are refused meanwhile

Sharing the history with the alerts, so that Lapilli never takes their
quota (docs/design/quota.md). /metrics counts what this process asks of
each history API (lapilli_serve_history_*). Off by default:
  --yield-on-429      when a history API (--prometheus, --loki, Grafana's
                      data source proxy) answers a run's request with HTTP
                      429, ask it nothing more in the run, not even again
                      after a wait. The run stops there, and so does what
                      reads the history after it that round (reviews of
                      changes, the digest and what follows it, backtests
                      again, changes carried out, the replay set beside what
                      really fired), for a later round. The rules it didn't
                      replay are replayed first by a later run, from where
                      they were missed, and the runs go no further than a
                      week past the oldest of them, so none is given up; the
                      run history says why of each. Without it, a 429 is
                      asked again, as --max-rate says
  --yield-for DUR     and ask that API nothing for DUR after the 429, a day
                      at most (default 0: the next run asks again). While
                      --prometheus is left alone, runs wait, held in the run
                      history. What was yielded to is this process's: a new
                      leader asks afresh
  --guard EXPR        a PromQL expression asked of --prometheus before each
                      run and between the days of a catch-up, such as how
                      often the alerts' own evaluations fail
                      (rate(prometheus_rule_evaluation_failures_total[5m]) >
                      0): while it returns anything, or can't be read, the
                      run waits for the next --every, and so does what reads
                      the history after it, held in the run history. One the
                      history refuses as written fails the run, each time
  --catch-up-hours HH:MM-HH:MM
                      catch up only in these hours, in --tz, such as
                      01:00-06:00, at least --every long (twice is better): a
                      run more than a day behind where the ledger's firings
                      are up to (the first start's --backfill, one after
                      being down a day or more; not one replaying again from
                      when a version of the rules took effect) waits for
                      them, held. Runs are recorded in order, so the hourly
                      runs resume once it caught up; a run less behind runs
                      at any hour. Hours a change of clocks skips (02:00-03:00
                      on the night it does) don't come that day
  --catch-up-rate N   while catching up (more than a day behind), ask each
                      history API N requests a second at most, besides
                      --max-rate
  --check-replay=false
                      don't set the replay beside what really fired. It is
                      on with rules to replay: each day the runs won't
                      replay again is set beside ALERTS (or GRAFANA_ALERTS),
                      and a rule whose replay differs says so
  --check-series SEL  the series that say what really fired (repeatable;
                      default ALERTS and GRAFANA_ALERTS, as the rules need).
                      Without it, with --grafana or --check-grafana, what
                      Grafana's rules really fired is read from Grafana's
                      own alert state history instead, where it keeps one it
                      serves: in annotations, its default, from Grafana 12.4
                      on, or in Loki; GRAFANA_ALERTS first, while it holds
                      anything, where Grafana may keep it too. A day it can't
                      be read for, Grafana's rules aren't checked, and the
                      check goes on
  --check-grafana URL the Grafana that runs the Grafana rules --rules or
                      --rules-history gives, whose alert state history says
                      what they really fired, read with --grafana-token-file
  --grafana-promql-types TYPES
                      data source types, a plugin's id each, comma-separated
                      and repeatable, whose queries are PromQL, beside those
                      known: a Grafana rule on one is replayed against
                      --prometheus, as one on prometheus is
  --grafana-history=false
                      don't judge the rules --grafana holds that can't be
                      replayed by Grafana's own alert state history. It is on
                      with --grafana, where it keeps one it serves: each
                      round, what it says they fired up to where the runs got
                      is copied in under the source grafana, which no job may
                      write to, and each such rule is judged by it, under its
                      own name, as a cloud's alarm is by its history
  --check-differs N/RATIO
                      a rule differs when, over a week, it had N firings
                      either way and fewer than RATIO of them were alike
                      (default 5/0.9)
  --check-content=false
                      don't check what the rules say when they fire. It is
                      on with rules to read: each rule's page says what it
                      says and what to fix in it, the rules list marks those
                      with a problem of fact, and /metrics has
                      lapilli_rule_content_problems. With --grafana,
                      Grafana's notification templates, contact points and
                      policies are read once an hour too, with the same
                      token, and checked beside each rule
  --alertmanager-config FILE|URL
                      as for lapilli verdict --check-content: Alertmanager's
                      configuration, read once an hour, and its templates
                      checked beside each rule it is sent; a file that
                      can't be read, or an API that refuses, leaves the
                      check as it was, and the log says why once. With
                      --grafana, where Grafana sends its alerts is asked
                      once an hour: to an external Alertmanager, its rules
                      are checked against this configuration too. With
                      --check-content=false it is read for who a firing
                      reached alone, not for the templates
  --notifications-worked-out=false, --external-labels NAME=VALUE, --silences FILE,
  --paging-receivers REGEX
                      as for lapilli verdict (docs/notifications-worked-out.md),
                      with --alertmanager-config or --grafana, whose notification
                      policies and contact points are read once an hour: each run
                      works out which notifications they send for the firings of
                      the hours it judges, and keeps them for each firing (the
                      pages, which ring a phone; when the first went; what muted
                      it). On by default then; the Notifications page, the rules,
                      the overview's "woken for nothing", the summary, goals, the
                      digest, MCP and /api/v1/report show them, saying they are
                      worked out; where notifications were really recorded
                      (--notifications-listen), those count, and the Notifications page and
                      lapilli_notifications_agreement say how far the two agree.
                      --silences is read again each run; silences the alert
                      manager's event recorder told of count too
  --severities LIST, --scrape-interval DUR
                      as for lapilli verdict --check-content; without
                      --scrape-interval, Prometheus's /api/v1/status/config
                      and /api/v1/targets are asked once a day, for the
                      global interval and each job's, and the jobs the
                      series of a selector that names none come from: the
                      range check counts with them, and a replay asks
                      Grafana's reduces that don't count points at the
                      shortest interval the series they read are scraped
                      at, or, where they aren't served, at Grafana's own
                      resolution (1s)
  --severity-labels LIST, --text-annotations LIST
                      as for lapilli verdict. Pages, the API and the metrics
                      show the severity LIST's labels say; a rule's severity
                      kept in the ledger follows the flag from its next run,
                      and rules copied in are still told apart by severity
                      itself
  --severity-order LIST
                      as for lapilli verdict: which rules are called spare,
                      on the pages, the API and the metrics
  --critical-severities LIST
                      the severities the summary, and a critical.* goal that
                      names none, count as critical, comma-separated, such as
                      critical,P1 (default critical)

The web UI and API:
  --listen ADDR       where to listen (default 127.0.0.1:8080). Without a
                      sign-in (below), keep it inside, or behind a proxy
                      that signs people in. Listening beyond this machine
                      (:8080, a pod's address) with no roles, everyone may
                      only look
  --metrics-listen ADDR
                      also serve /metrics, /healthz and /readyz here, alone,
                      so a NetworkPolicy can let Prometheus reach only them
  --shutdown-delay DUR
                      told to stop (SIGTERM, Ctrl-C), go on answering on
                      every port for this long before they close, /readyz
                      answering 503, so that a Service's endpoints or a load
                      balancer send requests elsewhere first; then the
                      requests under way finish, 10s at most (default 0, at
                      most 10m; the chart gives 5s to more than one
                      replica). The leader's work stops at once either way
  --log-format FORMAT
                      text (the default) or json: the log, which goes to
                      stderr, as lines of text or as one JSON object a line,
                      with time, level, severity (DEBUG, INFO, WARNING or
                      ERROR, as a cloud's log reads it), message and the rest.
                      net/http's own errors are lines of it too. A line
                      written before the log starts (a wrong flag, a failure
                      to start) is plain text, as is a crash's
  --jobs-listen ADDR
                      the port jobs write on, which takes what each job's token
                      allows and nothing else: incidents, from a job that
                      holds the token in --incidents-token-file (PUT or
                      DELETE /api/v1/incidents/ID, POST /api/v1/incidents),
                      and what the tokens below allow. A NetworkPolicy can let that job reach this port alone,
                      and not the one whose headers name people
  --incidents-token-file FILE
                      the file holding that token, 16 characters at least;
                      read for each request, so it can be rotated
  --firings-token-file FILE
                      also take firings recorded elsewhere, such as a
                      cloud's own alarm history, on --jobs-listen,
                      from a job that holds this token: PUT
                      /api/v1/firings/SOURCE?from=&to= with the firings
                      that start in [from, to), one JSON object a line as
                      --firings reads them (recipes/firings/put.sh sends a
                      recipe's), in place of those the ledger has from
                      SOURCE then. With it, --rules (or the like) and
                      --prometheus are optional: without them nothing is
                      replayed, and what is copied in is judged as it comes
  --source-quiet DUR  tell, once, of a source nothing has been copied in from
                      for this long, to --notify-webhook-file and, with
                      --notify-slack, Slack: the job copying it may have
                      stopped (default 26h; give a weekly job's 8d)
  --tasks-token-file FILE
                      also let a job keep tasks in step with a tracker, on
                      --jobs-listen, with this token: GET
                      /api/v1/tasks?linked=false (or true)&status=open,doing
                      &after=ID, and PATCH /api/v1/tasks/ID with a task's
                      link (an https URL, set once) and status, nothing else
                      (recipes/trackers)
  --allowed-hosts LIST
                      host names to answer to, comma-separated, besides an
                      address, localhost, a name without dots or under
                      .svc, .cluster.local or .internal, and --external-url's:
                      the name a proxy passes on, if it is another. Any
                      other name is refused, against DNS rebinding; * for
                      any
  --user-header NAME  the header such a proxy names the person in, such as
                      X-Forwarded-Email; changes are recorded under it. Set it
                      only behind a proxy that sets it and strips it from
                      callers
  --read-only         take no changes through the UI or API
  --config FILE       a YAML file declaring teams, quiet windows (windows),
                      reports and roles (grants), as the UI's forms make
                      them, which the ledger is kept holding: at start, and
                      whenever its content changes, read again every 15s.
                      What it declares the UI shows and doesn't change; GET
                      /config.yaml gives what the ledger holds in its form.
                      A file that can't be used changes nothing, a thing it
                      declares that can't be kept is kept as it was, and the
                      Settings and Run history pages say why
                      (docs/design/serveops.md). Under notify:, routes:
                      who is told what, by kind, team and labels, and a
                      default (docs/design/notifications.md)
  --config-prune      delete what --config no longer declares, once the file
                      is read the same twice in a row, but a team something
                      the UI made names; without it, that is the UI's again.
                      A goal (goals:) the file no longer declares is deleted
                      either way
  --goal-tasks        make a task, of kind decide, for each goal --config
                      declares that a whole week missed, or an occurrence
                      of a goal over a period (each: KIND), 20 a run at
                      most; one open for a goal and team is commented on
                      as weeks (occurrences) are missed again, met, or no
                      longer missed (docs/design/goals.md). Off unless
                      turned on
  --expect FILE       an expectations file, as lapilli verdict --expect
                      takes, that the rules are held to after deploy: after
                      each run, each rule's budgets and catches are checked
                      over the week so far and the twelve whole weeks
                      before, shown on its page, the overview and the
                      digest, and told once a rule, an expectation and a
                      week when broken. Read again every 15s, as --config;
                      a file that can't be read changes nothing. --config's
                      expectations: and a rule's annotation
                      lapilli.dev/budget hold rules too
                      (docs/design/expectations.md)
  --expect-tasks      make a task, of kind tune, for the rule's team, of
                      each expectation broken, once a rule, an expectation
                      and a week, 20 a run at most, none while one is open.
                      Off unless turned on
  --promtool PATH     run the scenarios the expectations hold rules to
                      (scenarios:, promtool's own test files, read in the
                      directory of the file that declares them) with
                      promtool at PATH, against each rule's group as the
                      rules in effect have it, again when either changes:
                      5 a run, 30s each, with no environment and its
                      rule_files the group alone. Only rules in
                      Prometheus's format. Without it, each scenario is not
                      known. Scenarios a pull request's backtest sends
                      (--backtest-listen) are never run
  --promtool-memory SIZE
                      the memory one run of --promtool may take, as 256Mi
                      or 1Gi, 64Mi at least (default 256Mi): on Linux,
                      promtool's RLIMIT_DATA, past which the run stops and
                      the scenario is not known; promtool runs in serve's
                      container, so leave room for it under its memory
                      limit. Not set on macOS, where promtool runs without
                      a cap
  --team-labels LIST  the labels whose values the Teams page suggests as
                      teams, when the rules carry values no team owns by,
                      comma-separated (default team,owner,squad)
  --everyone-admin    with no roles (--editors, --admins), let everyone who
                      reaches the UI and API change anything, as an admin,
                      though it listens beyond this machine. Without roles,
                      and without it, only a server listening on loopback
                      (127.0.0.1, localhost) takes changes; beyond it, every
                      pod or machine that shares its network could
  --viewers LIST      who may look, and with a sign-in of lapilli's own who
                      may come in at all, beside those the other lists name:
                      people, group:NAME, *@DOMAIN (everyone whose name ends
                      in @DOMAIN), or * for everyone signed in. With it,
                      everyone else is refused, 403
  --editors LIST      with this or --admins, only those named may change
                      anything, and the rest may only look: a comma-separated
                      list of people (as --user-header names them) and groups
                      (as --groups-header lists them), *@DOMAIN, or * for
                      everyone signed in (with a sign-in of lapilli's own,
                      only once --viewers names who may come in). Editors write incidents, tasks, comments,
                      quiet windows and notes on rules. user:NAME is a
                      person and group:NAME a group, alone: use them where
                      someone could pick a name that is a group's
  --admins LIST       as --editors, who may also change the settings, the
                      teams, the reports and the weekly digest, and give an
                      editor's role, of every team or of one, on the Roles
                      page or at /api/v1/roles: never an admin's or an
                      approver's, which stay these flags'
  --groups-header NAME
                      the header such a proxy lists the person's groups in,
                      separated by commas, such as X-Forwarded-Groups. With
                      roles, nothing but the proxy should reach lapilli
                      serve, and it should strip both headers from callers

Signing people in, without a proxy of plain headers (one of these, or
--user-header; docs/design/signin.md). Every page and API call then needs
someone signed in, but /healthz, /readyz and /static/, and only those a
role names come in at all: --viewers, --editors, --admins, --approvers,
or a role given in the UI. An identity provider signs in whoever it
knows, which for a public one (Google's for any account, GitLab.com,
GitHub through Dex, a multi-tenant Entra ID app) is anyone:
  --oidc-issuer URL   sign people in with this OpenID Connect provider, its
                      configuration discovered from the URL (https, or http
                      to this machine or a name inside a cluster): the
                      authorization code flow, with PKCE, state and nonce.
                      A browser is sent to sign in, and keeps a session in a
                      signed cookie; an API client or an agent sends an ID
                      token the provider gave this client as a bearer
                      token. Needs --external-url (https, or http to this
                      machine), whose /auth/callback the provider sends
                      people back to
  --oidc-client-id ID the client lapilli is registered as
  --oidc-client-secret-file FILE
                      the file holding the client's secret, read for each
                      sign-in; without it, a public client (PKCE alone)
  --oidc-scopes LIST  the scopes asked for, comma-separated (default
                      email,profile, and openid always); add groups where
                      the provider lists them only when asked
  --oidc-hosted-domains LIST
                      Google Workspace domains people must come from (the
                      hd claim), comma-separated
  --oidc-trusted-clients LIST
                      the provider's other clients whose ID tokens (azp)
                      are taken as this one's, comma-separated; others
                      are refused
  --oidc-bearer=false take no ID token as a bearer token: sessions alone
  --user-claim NAME   the claim that names the person (default email; with
                      --oidc-issuer, email_verified must be true beside it)
  --groups-claim NAME the claim that lists their groups, for --editors,
                      --admins and --approvers (default groups; empty for
                      none)
  --session-max-age DUR
                      how long a session lasts, and the oldest a bearer
                      token is taken at, from its iat, whatever its own exp
                      (default 12h; 5m to 30d)
  --session-key-file FILE
                      a key of 32 characters or more that session cookies
                      are signed with, read at start; without it, one made
                      for the process, so sessions end when it restarts.
                      Whoever holds the key can sign in as anyone; a new
                      one signs everyone out
  --proxy-jwt KIND    take who each request comes from from the JWT a
                      sign-in in front signed, checked against its keys:
                      google-iap (Google Cloud's Identity-Aware Proxy,
                      x-goog-iap-jwt-assertion), aws-alb (an AWS Application
                      Load Balancer's sign-in, x-amzn-oidc-data), or jwks
                      (any other: oauth2-proxy, an Azure App Service's
                      sign-in, an access proxy). A request without it, or
                      with one that doesn't verify, gets 401
  --proxy-jwt-audience AUD
                      google-iap: the backend service's,
                      /projects/NUMBER/global/backendServices/ID; jwks: the
                      aud the JWTs carry
  --proxy-jwt-alb-arn ARN
                      aws-alb: the load balancer whose signature is taken
  --proxy-jwt-issuer URL
                      jwks: the iss the JWTs carry; aws-alb: the identity
                      provider's, to check it too
  --proxy-jwt-jwks URL
                      jwks: where the keys are
  --proxy-jwt-header NAME
                      jwks: the header the JWT is in; Authorization takes it
                      as a bearer token

Telling of what happens (tasks made, assigned, done or overdue; incidents
written down; quiet windows kept; comments):
  --notify-webhook-file FILE
                      the file holding a URL to POST each, as JSON, to; for
                      a tracker, a chat or anything else that takes a
                      webhook. Sent apart from the writes, and tried again,
                      further apart, for about eight hours when it fails
  --notify-webhook-secret-file FILE
                      the file holding a key, 32 bytes at least (a line break
                      at its end isn't of it), to sign each post to
                      --notify-webhook-file with: X-Lapilli-Timestamp, the
                      Unix seconds it is sent at, and X-Lapilli-Signature,
                      sha256= and the HMAC-SHA256 of the timestamp, a dot
                      and the body, in hex. Read for each post, so it can be
                      rotated
  --notify-slack      also post each, as a line, to --slack-webhook-file
  --chat-format [NAME=]FORMAT
                      what the chats take: slack (default), teams or
                      google-chat. FORMAT alone is for every Slack-style
                      destination; NAME=FORMAT for one, over that: slack
                      (--slack-webhook-file), team:TEAM (--team-digest) or a
                      --report-dest name (repeatable). teams is a Workflows
                      webhook's Adaptive Card; google-chat a Google Chat
                      space's webhook. The webhooks that take JSON have none
  --external-url URL  where people reach the UI, such as
                      https://lapilli.example.com; what is told links to it
  --lang en|es|ja|ko  the language of what is posted to Slack (default en)
  --team-digest TEAM=FILE
                      also post each week's digest for one team, its own
                      rules and incidents, to the Slack-style incoming webhook
                      whose URL is in FILE (repeatable). TEAM is a team's name
                      in the ledger. --notify-webhook-file gets the digest as
                      digest.ready, for everyone and for each team
  --report-dest NAME=FILE
                      a destination the reports people schedule in the UI can
                      go to: the Slack-style incoming webhook whose URL is in
                      FILE (repeatable). NAME is lowercase letters, digits and
                      . _ -. Reports can also go to slack (--slack-webhook-
                      file), webhook (--notify-webhook-file, as
                      report.ready) and team:TEAM (each --team-digest)
  --webhook-dest NAME=FILE
                      a destination routes in --config's notify: can send
                      to: the webhook whose URL is in FILE, posted JSON as
                      --notify-webhook-file is (repeatable). NAME is
                      lowercase letters, digits and . _ -, none that
                      --report-dest gives. It takes only what a route
                      sends it; needs --config
  --webhook-dest-secret-file NAME=FILE
                      the file holding a key, 32 bytes at least, to sign
                      each post to --webhook-dest NAME with, as
                      --notify-webhook-secret-file signs the webhook's
                      (repeatable)

Notifications as they were sent, kept beside the firings: how many each rule
sent, how many repeats, how many woke people, how many for nothing:
  --notifications-listen ADDR
                      take notifications here, and nothing else, each source
                      on a path of its own: POST /v1/alertmanager (a webhook
                      with the token as its bearer token),
                      /v1/alertmanager/events (Alertmanager's event
                      recorder, 0.33.0 on: every delivery, PagerDuty's and
                      Slack's too, the same token; ?skip=NAME passes over a
                      receiver that is Lapilli's own webhook), /v1/grafana (a
                      webhook contact point, with the token or an HMAC
                      signature), /v1/sns (Amazon SNS, for Amazon Managed
                      Service for Prometheus), /v1/azure (an action group's
                      webhook, common alert schema, the token as the URL's
                      password), /v1/google (a Cloud Monitoring webhook
                      channel, with basic auth). ?receiver=NAME names the
                      receiver where the notification doesn't
  --notifications-token-file FILE
                      the file holding that token, 16 characters at least;
                      read for each request, so it can be rotated
  --notifications-grafana-secret-file FILE
                      the file holding Grafana's HMAC secret, 16 characters
                      at least. Set Grafana's timestamp header to
                      X-Grafana-Alerting-Timestamp
  --notifications-sns ARNS
                      the SNS topics taken, by ARN, comma-separated. A
                      subscription to one is confirmed by fetching its
                      SubscribeURL, from an SNS host only: the one request
                      the port makes

Changing rules, with a person's approval (off by default: Lapilli reads,
and proposes; docs/design/changes.md):
  --changes           carry out the changes a person approved: each checked
                      again (the rule read again, the backtest run again),
                      then handed to a recipe that opens a pull request where
                      the rule is kept (recipes/changes/), or, for a rule kept
                      only in Grafana, a ruler or a cloud's own alarms,
                      applied through its API with what it replaces kept for
                      undo. Turning a rule off, or deleting it, waits while
                      it fires. Lapilli also
                      proposes, after each week's digest: longer fors for
                      noisy rules, thresholds and fors for near misses,
                      retiring spare rules and those that never fired. Needs
                      a sign-in (--user-header, --oidc-issuer or
                      --proxy-jwt), roles (--editors or --admins: without
                      them, whoever may change anything is an admin) and
                      who approves (--approvers or --admins)
  --approvers LIST    who may approve a change, as --editors lists people
                      and groups (default: the admins). Approving is a form
                      on the proposal's page, in a browser: never the API,
                      MCP or a token. No one approves their own
                      proposal, or one their agent made
  --approvals N       how many people approve each change: 1 (default) or
                      2. An undo of an applied change is the exception: the
                      one approver who asks for it approves it, ticking the
                      box that they read the change, as an approval does.
                      An approver may also approve, with a change, the undo
                      Lapilli makes if it misses an incident
  --changes-recipe-token-file FILE
                      the change recipes' token, on --jobs-listen: GET
                      /api/v1/changes and PATCH /api/v1/changes/ID, what
                      became of a pull request, and nothing else
  --changes-grafana-token-file FILE
                      a Grafana service account's token that may write the
                      alert rules Lapilli may change, for --grafana. An
                      Editor's changes a for or what a rule says; turning a
                      rule off takes an Admin's, as Grafana keeps a pause
                      from an Editor (answering that it took it)
  --changes-in LIST   the namespaces of --ruler Lapilli may change rules in,
                      comma-separated, each a name or a prefix ending in *
                      (team-*); on Azure, rule groups, RG/NAME, or NAME when
                      --ruler names one resource group, in any letter case.
                      Loki's, with --loki-loaded-rules, as loki:NAMESPACE
                      (loki:shop, loki:team-*). And a cloud's alarms,
                      SOURCE:NAME, an --alarms source
                      and an alarm in it: CloudWatch's alarm name, Azure's
                      RG/NAME (in any letter case), Google Cloud's policy's
                      display name, OCI's display name (cloudwatch-prod:
                      checkout-*). Without it nothing in a ruler or a
                      cloud is changed. Name none that a tool keeps
                      (mimirtool rules sync, Terraform, CloudFormation,
                      Config Connector, Alloy's mimir.rules.kubernetes): it
                      would undo the change, or fight it. A ruler's token,
                      and Google Cloud's and OCI's permissions, reach more
                      than these: this is Lapilli's own check
  --changes-managed KEY=VALUE
                      a tag that means another tool keeps an Amazon
                      namespace, an Azure rule group or a cloud's alarm,
                      KEY=* for any value (repeatable), an OCI defined tag
                      as NAMESPACE.KEY=VALUE: one carrying it is for a
                      person to change. CloudFormation's
                      aws:cloudformation:stack-id, and Google Cloud's
                      managed-by-cnrm=true and goog-terraform-provisioned=true,
                      are known without it
  --changes-ruler-token-file FILE
                      a token that may write a Mimir's or a Cortex's rules
                      (rules:write), for --ruler; without it, writes are sent
                      with no token, for a ruler reached only in the cluster
  --changes-ruler-user NAME
                      send that token as NAME's password, with Basic
                      authentication; without it, --ruler-user's, if given
  --changes-loki-token-file FILE
                      a token that may write the rules of --loki's ruler,
                      read with --loki-loaded-rules, sent with --loki-tenant
                      as its reads are; without it, writes are sent with no
                      token, for a Loki reached only in the cluster. A
                      Loki whose ruler reads its rules from local files
                      (ruler.storage.type: local) takes no writes
  --changes-loki-user NAME
                      the same for --changes-loki-token-file's token;
                      without it, --loki-user's, if given
  --changes-aws-role ARN
                      a role the pod's identity assumes to write Amazon's
                      rule groups namespaces, allowed
                      aps:PutRuleGroupsNamespace and
                      aps:DescribeRuleGroupsNamespace on the namespaces
                      named, and CloudWatch's alarms (see the chart's
                      README); without it, the pod's identity writes
  --changes-azure-client-id ID
                      the client ID of a user-assigned identity to write
                      Azure's rule groups and alert rules as, federated
                      with the same service account and given a role that
                      reads and writes those named; without it, the pod's
                      identity writes
  --changes-google-service-account EMAIL
                      a service account the pod's identity impersonates
                      (IAM Credentials' generateAccessToken) to write Google
                      Cloud's alerting policies, given a role that reads,
                      updates, deletes and creates them; without it, the
                      pod's identity writes
  --changes-oci-config FILE
                      an OCI config file, and the API key its key_file
                      names, of a user to write OCI's alarms as, in a group
                      allowed to update them in the compartments named;
                      without it, the pod's identity writes
  --changes-limits D,C
                      at most D deletions a day and C changes an hour
                      (default 5,20); a change past them waits
  --changes-pause-file FILE
                      while this file is there, nothing is carried out or
                      handed out; an admin can also pause changes in the UI
  --proposals-expire DURATION
                      close a proposal no one approved that waited longer
                      since it was made, such as 30d, as expired, so its rule
                      takes another; 0, the default, keeps it waiting

Agents, over MCP at /mcp:
  --mcp-compare editors|admins
                      who an agent must act for to replay a change to the
                      rules it proposes (the compare tool). Off by default:
                      it runs PromQL the agent writes, with lapilli's access
                      to Prometheus, and, for a rule kept in Loki (--loki),
                      LogQL the agent writes, sent to Loki, or through
                      Grafana's data source proxy, with lapilli's token. It
                      needs roles (--editors or --admins). The tools that
                      read are everyone's
  --mcp-propose editors|admins
                      who an agent must act for to propose a change to a
                      rule (the propose tool), kept as an agent's for a
                      person to approve. An agent never approves or applies

Pull request backtests, from CI jobs (off by default; docs/serve-connecting.md, "Pull
request backtests"):
  --backtest-listen ADDR
                      take pull request backtests here, and nothing else:
                      POST /v1/backtests from a CI job, with the rules before
                      and after (recipes/backtest's serve mode), replayed by
                      the replica that leads, one at a time, with this
                      serve's access to the history and judged by its
                      record; GET /v1/backtests/ID, with the key given, says
                      where it is and, once done, gives the comment lapilli
                      verdict --compare --changed-only --markdown writes;
                      DELETE cancels it. Prometheus-format rules only, 50
                      that differ at most, each selector of one metric by its
                      name. It runs PromQL the pull request writes, with this
                      serve's access: give that access what the rules need
                      and no more. Needs --backtest-trust
  --backtest-trust FILE
                      who may ask, read at start: a YAML file of entries
                      under trust:, each a CI's issuer of ID tokens (issuer,
                      audience, the claims each token must hold: the
                      repository's id, as one or a list, and the event, for
                      GitHub Actions, GitLab CI and Forgejo Actions) or a
                      plain token (token_file, 32 characters at least, read
                      for each request), with days (14) and hourly (30). One
                      that can't be used stops serve from starting
  --backtest-share F  of --max-rate, the share the backtests ask the history
                      at, besides the runs' own pace, so that together they
                      never pass it (default 0.25; 0.05 to 0.75). Without
                      --max-rate, a quarter of --parallel at once, one at
                      least
  --backtest-queue N  backtests waiting at most, 3 of an entry and one of a
                      pull request, a newer commit's taking the place of the
                      one waiting (default 20; 1 to 1000)
  --backtest-timeout DUR
                      one backtest's time, from its start (default 15m; 1m
                      to 2h): one that couldn't finish in it at the lane's
                      rate is refused before it is queued, saying what
                      period would fit

Pages: / (overview), /rules, /incidents, /firings, /settings, /runs, /teams,
/windows, /tasks, /proposals, /outcomes. API: /api/v1/report?from=&to=
(&format=csv: the firings a row each, docs/numbers.md; &redact=true: every
name an alias, as lapilli verdict --redact gives),
/api/v1/incidents, /api/v1/rules, /api/v1/runs, /api/v1/settings,
/api/v1/teams, /api/v1/notes, /api/v1/windows, /api/v1/tasks,
/api/v1/comments, /api/v1/proposals, /api/v1/me, /api/v1/outcomes,
/api/v1/summary?from=&to=&team= (each week, for everyone and each team:
critical firings (--critical-severities) and the share that caught
something, re-fires, off hours,
during deploys, incidents and impact windows caught and missed, the median
lead; docs/design/noc.md). MCP: /mcp. Also /metrics, /healthz, /readyz.
```

## `lapilli preflight`

What it's for: [Before it is deployed](serve-running.md#before-it-is-deployed).

```text
lapilli preflight says what lapilli serve will meet before it is deployed,
given serve's own flags: whether it reads the rules and how many it can
replay, whether it reaches the history and signs in to it, what its tokens,
files and ledger hold, and how many requests, how long, how many nights and
how much memory its runs will take. It writes nothing, replays nothing, and
sends no request but the reads it makes, which an allowlist holds it to
(docs/design/preflight.md). What the clouds' credential chains do of their
own is outside it: Google's metadata server (and whether it is there, off
Google Cloud), the Azure CLI (which may write its token cache), OCI's
instance and resource principals and OKE's workload identity (its auth
service's POST among them), and the processes AWS's credential_process and
Google's executable credentials start.

Usage:
  lapilli preflight [serve's flags] [--json] [--fail-unknown] [--offline] [--queries]

Every flag of lapilli serve (lapilli serve -h), read as serve reads it: one
serve refuses, it refuses, and exits 2. Its own:
  --json              the report as JSON: its items' ids and fields stay the
                      same between releases (docs/numbers.md)
  --fail-unknown      exit 1 for an item it can't say, as for a problem
  --offline           ask nothing: the items that need a request are
                      unknown; the flags, the rule files, the other files
                      and the estimates of requests and time are worked out.
                      The files of secrets and --ledger-url-file aren't
                      read. For CI, against what a pull request changes
  --queries           ask each rule's expression once, an instant query at
                      now, of where it is replayed: --prometheus (or
                      --google-project, the clouds' PromQL, and the queries of
                      Grafana's rules), --loki and Grafana's Loki data
                      sources. Off by default: it is the one place a
                      preflight sends an expression a person wrote. Each
                      rule whose query fails is said with why (parse error,
                      unknown function, too many samples, timeout), by where
                      it was asked. It writes nothing, and keeps to
                      --max-rate, --max-samples and --parallel, and to
                      --preflight-timeout
  --preflight-timeout DUR
                      the whole of it (default 2m); --timeout stays serve's,
                      a run's, read for the estimates

Each item is ok, a problem or unknown, with why, and for a problem what to
change. It exits 0 with no problem, 1 with one (or, with --fail-unknown, an
unknown), 2 when the flags are wrong. Run it where serve runs, with serve's
service account and volume, for the items that need its credentials (the
history, Grafana's token, the clouds, the ledger): never in CI with the
production credentials. With --changes, what each write token or identity
may write is asked of an API that says so without writing: Grafana's list
of the token's actions, IAM's policy simulator (the role needs
iam:SimulatePrincipalPolicy on its own ARN, or the item is unknown), Cloud
Resource Manager's testIamPermissions, Azure's permissions, deny
assignments and locks (Microsoft.Authorization's permissions, denyAssignments
and locks read), and OCI's policies (the user needs to inspect groups,
users, compartments and policies in the tenancy; a policy with a condition
is never a grant). With --backtest-listen, --backtest-trust is read as
serve reads it at start, and said as serve would take it, by its entries'
names, CIs and the claims they pin, or as serve would refuse it; each
issuer it names is asked once for its discovery document and its keys, as
a token's first check asks them; and the estimates time the hourly runs at
--max-rate less --backtest-share too, as while a backtest runs, and say how
many requests, and how many days of ten of the rules changed, a backtest
fits in --backtest-timeout. What it prints is redacted as a pull request's
backtest comment is: the URLs given as their flag's name, their hosts and
users, addresses, tenants, a --google-project; a secret by its file's path and
length; what a trust file pins, its audiences, and an issuer of no public
CI's or a jwks_url (said as the file's issuer N), never.
```

## `lapilli ledger`

What it's for: [The ledger in Postgres](serve-running.md#the-ledger-in-postgres).

```text
lapilli ledger copy copies a ledger into another, empty one: a SQLite
ledger into Postgres, to keep it there from then on, or one back. Stop
lapilli serve first: a Postgres ledger serve holds is refused, and what a
SQLite ledger is written after the copy reads it is left out.

Usage:
  lapilli ledger copy --ledger DIR --to-url-file FILE
  lapilli ledger copy --ledger-url-file FILE --to DIR

  --ledger DIR        the SQLite ledger to copy, as lapilli serve --ledger
                      keeps it (DIR/ledger.db)
  --ledger-url-file FILE
                      or the Postgres ledger to copy: the file holds its
                      connection string, as for lapilli serve
  --ledger-copies N   the SQLite ledgers are brought to this lapilli's schema
                      as lapilli serve does, which first keeps N copies of
                      one that needs an upgrade, each in
                      DIR/before-schema-NNN (default 1; 0 for none)
  --to DIR            copy into a SQLite ledger there, made if it isn't
  --to-url-file FILE  or into the Postgres database the file's connection
                      string names, in its schema (search_path)

The ledger copied into must be empty: new, or only opened. Every table is
copied in one transaction, so a copy that fails leaves it empty; ids are
kept. Then both are read back, table by table, and a copy that differs
fails. The ledger copied from is brought to this lapilli's schema first, as
lapilli serve would, and its days and weeks stay counted in its time zone:
serve counts them again if --tz says another.
```

## `lapilli impact`

What it's for: [Incidents nobody wrote down](impact.md#which-of-them-your-history-has).

```text
lapilli impact suggest says which of the stacks in front of services that
docs/impact.md lists have their metrics in the history, and how many
windows of user impact each one's --impact finds over the period: an
--impact to choose from, for a team with no incidents written down. It
chooses none, and writes and sends nothing: it reads
(docs/design/suggest.md).

Usage:
  lapilli impact suggest --prometheus URL [flags]

Where the history is, as lapilli verdict takes it:
  --prometheus URL    a Prometheus-compatible API: Prometheus, Thanos, Mimir,
                      VictoriaMetrics, or a cloud's managed Prometheus
  --auth CLOUD        send the credentials that cloud's managed Prometheus
                      wants (aws, azure or google), from those the machine
                      or pod already has
  --aws-region REGION the region to sign for, when the URL doesn't say
  --google-project ID
                      the same as --prometheus with Google Cloud Managed
                      Service for Prometheus's URL for this project and
                      --auth google
  --prometheus-token-file FILE
                      send this token with each query
  --prometheus-user NAME
                      send that token as NAME's password, with Basic
                      authentication, not as a bearer token
  --ca-file FILE      PEM certificates of private CAs, trusted beside the
                      system's; read once, at start
  --client-cert-file FILE, --client-key-file FILE
                      a PEM certificate and its key, for a history that asks
                      for one (mTLS)
  --header-file URL=NAME=FILE
                      send the header NAME, FILE's text, to URL's origin,
                      which is --prometheus's. Repeatable
  --prometheus-tenant ID
                      the tenant of a Mimir or a Cortex with tenants and no
                      gateway to set it, sent as X-Scope-OrgID
  --max-rate N        ask the API N requests a second at most, from 0.001
  --max-samples N     read the answers to one query to N samples in all at
                      most (default 10000000)

When, as lapilli verdict takes it:
  --since DUR         the last DUR (default 7d)
  --from TIME, --to TIME
                      an RFC 3339 period instead
  --step DUR          the step the windows are found at (default 1m)
  --tz ZONE           show the period in this zone

Output:
  --json              the same, as JSON
  --timeout DUR       give up after this long (default 10m)

For each stack, one request counts its metric's series, as its --impact
reads every request (not only those that failed), at an hour's step, or
coarser over a long period: the most at once. For a stack found, its --impact is read over the period, a day a request, and
its windows found as lapilli verdict --impact finds them, with
--impact-for 5m. The stacks are listed in docs/impact.md's order,
whatever they found. A stack that couldn't be asked is not known, with
why: a query the history refused as written, that stack alone; a history
not reached, not let in or turned away, or the timeout, every stack from
it on, unasked. It exits 0 when every stack was asked, 1 when one wasn't,
and 2 when the flags are wrong.
```

## `lapilli hooks`

What it's for: [Without a CI job](pr-backtests.md#without-a-ci-job).

```text
lapilli hooks is the doorbell of the watch (recipes/watch): it checks a code
host's webhook and tells the watch which repository to look at again, so that
a pull request is backtested within seconds of a push and not at the next
round. It holds the webhook's secret and nothing else: no token, no key,
nothing of serve's. It connects to nothing (run it with no route out), and it
believes nothing of a delivery but the repository's id: what is backtested is
what the host says when the watch looks (docs/design/hooks.md).

Usage:
  lapilli hooks --host HOST --repositories FILE --secret-file FILE [options]

  --host HOST         the watch's host, as serve.backtest.watch.host names
                      it: github, gitlab, gitea (Gitea and Forgejo),
                      bitbucket or azure-devops. One host a doorbell
  --repositories FILE the watch's own file of repositories (64 KiB, 1 to
                      100 entries); it reads their id, repository, project
                      and QUEUES, and the watch checks the rest. SIGHUP reads
                      it again; a file that fails its checks leaves the last
  --secret-file FILE  what proves a delivery, 32 bytes to 4 KiB, one line
                      break at its end taken off, read for each request so
                      that a rotated secret is taken at once. GitHub's,
                      Gitea's and Bitbucket's: the webhook's secret. GitLab's:
                      the signing token (whsec_ and base64) or the older
                      secret token. Azure DevOps': USER:PASSWORD, the
                      subscription's basic authentication
  --authorization-file FILE
                      gitea alone: the webhook's Authorization header, whole,
                      checked before the body is read
  --listen ADDR       deliveries, POST /v1/hooks, and the chat command's
                      POST /v1/chat/TOOL (default :8085)
  --wakes-listen ADDR GET /wakes, which only the watch may reach (default
                      127.0.0.1:8086; the chart gives :8086 behind a
                      NetworkPolicy)
  --metrics-listen ADDR
                      /healthz, /readyz and /metrics here, alone (default
                      none)

The chat command (off unless a tool's secret file is given): a pull request's
link, "backtest LINK", asks the watch to look at its repository again, and a
rule's name, "rule NAME", is answered with a link to serve's page for it. It
answers at once or not at all, to the one who asked, and reads nothing of
serve's or the host's:
  --slack-signing-secret-file FILE
                      a Slack app's slash command: POST /v1/chat/slack
  --mattermost-token-file FILE
                      a Mattermost custom slash command: POST /v1/chat/mattermost
                      (its token is 26 characters: 26 bytes to 4 KiB here, 32
                      to 4 KiB for the other secrets)
  --teams-token-file FILE
                      a Microsoft Teams outgoing webhook's security token, as
                      Teams shows it (base64): POST /v1/chat/teams
  --external-url URL  serve's, as lapilli serve --external-url takes it:
                      https, a host, no path. Needed with a chat tool
  --web-url URL       where a pull request's link points: https://github.com,
                      https://gitlab.com or https://bitbucket.org by host;
                      needed with a chat tool for gitea and azure-devops
                      (https://dev.azure.com/ORG)
  --chat-rate N       answers a second in all, 1 to 50 (default 5); a user
                      is answered once a second
  --log-format FORMAT text (the default) or json: the log, which goes to
                      stderr, as lines of text or as one JSON object a line,
                      with time, level, severity (DEBUG, INFO, WARNING or
                      ERROR), message and the rest. net/http's own errors are
                      lines of it too. A line written before the log starts
                      (a wrong flag, a failure to start) is plain text, as is
                      a crash's

A secret is read from its file, never from a flag or the environment, and is
never in a log, an error or an answer. It logs to stderr, and /metrics counts
lapilli_hooks_deliveries_total{result}, lapilli_hooks_wakes_waiting,
lapilli_hooks_wakes_asked_total, lapilli_hooks_chat_answers_total{tool,answer},
lapilli_hooks_chat_refused_total{tool} and lapilli_hooks_chat_busy_total{tool}. SIGINT and SIGTERM stop it: what
is under way gets 5 seconds.
```

## `lapilli demo`

What it's for: [Getting started](getting-started.md#see-it-first-on-sample-data).

```text
lapilli demo shows lapilli on sample data, with nothing to connect: the
seven made-up alert rules of a small shop replayed over a made-up week of
their history, and judged against its incidents, by lapilli verdict's own
code. The history is made up in this process: it reads no Prometheus,
and sends nothing anywhere (docs/design/demo.md).

Usage:
  lapilli demo [--json] [--tz ZONE]
  lapilli demo --serve [--listen ADDR] [--tz ZONE]
  lapilli demo --write DIR [--tz ZONE]

  --json              the whole report, every firing included, as lapilli
                      verdict --json gives it
  --tz ZONE           show times in this zone, an IANA name such as
                      Asia/Seoul or UTC (default: the machine's own). The
                      sample's week, from Monday 9 November 2026, is laid
                      in this zone: the report is the same in every zone
                      but for the zone it names
  --serve             the same sample in lapilli serve's pages and API, by
                      its own code: its rules, history and incidents in a
                      ledger of a temporary directory, its clock pinned to
                      the end of the sample's week, which its pages show.
                      Read-only, on this machine alone, it says the URL to
                      open, and runs until Ctrl-C (or SIGTERM), which
                      removes the ledger
  --listen ADDR       with --serve, where to listen: a loopback address and
                      a port, 127.0.0.1:PORT or [::1]:PORT, and no other
                      (default 127.0.0.1:0, a free port)
  --write DIR         write the sample's rules and incidents into DIR, as
                      rules.yaml and incidents.yaml, with a README.txt, to
                      see the format of both and to run them with lapilli
                      verdict. DIR is made if it is missing, and none of
                      the three is overwritten: one that exists is refused.
                      It replays nothing and listens on nothing, and does
                      not go with --serve or --json

The same on your own rules, and incidents written down:
  lapilli verdict --rules alert-rules.yaml --prometheus http://prometheus:9090 \
    --incidents incidents.yaml --match service
```

## `lapilli edit-values`

What it's for: [Rules rendered from a template](changing-rules.md#rules-rendered-from-a-template).

```text
lapilli edit-values sets one key of a YAML values file in place, changing
nothing else of the file, as the changes recipes do for rules rendered from
a template (docs/changing-rules.md).

Usage:
  lapilli edit-values [options] FILE KEY VALUE

  FILE   a values file of one YAML document, not a link
  KEY    the key, its keys separated by dots, such as alerts.checkout.for
  VALUE  a duration such as 15m, or a number such as 0.05

  --kind duration|number
              what VALUE must be (default: either)
  --add       add the key when the file doesn't set it

It exits 3, and says why, when the value can't be written by editing the
file: a list or a mapping there, an anchor, a merge, braces, more than one
document, or a key it doesn't set without --add.
```

## `lapilli rendered`

What it's for: [Rules rendered from a template](changing-rules.md#rules-rendered-from-a-template).

```text
lapilli rendered finds where a rendered rule's for or threshold is set in
the values its template reads, or where Kustomize's files may set it, or
which line of a template writes its for, and holds a render with that value
written to the one without. The changes recipes call it
(docs/changing-rules.md); the input is a file they write.

Usage:
  lapilli rendered plan --input FILE    for Helm: which file and key to write
  lapilli rendered places --input FILE  for Kustomize: the files with the
                                        value written in each place that
                                        could set it, to be built and checked
  lapilli rendered probe --input FILE   for a for written in a template: the
                                        template with each line that could set
                                        it given a duration of its own
  lapilli rendered line --input FILE    which line it is, from the render with
                                        those durations
  lapilli rendered check --input FILE   that only that value changed

It prints JSON. It exits 3, and says why, when the change is for a person.
```
