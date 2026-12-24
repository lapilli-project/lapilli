# Changing rules that are rendered

Status: built (steps 1 and 2), accepted 2026-12-14; step 3, a `for` written
in a template, decided and built 2026-12-24. The third kind of place a change is written
by [changes.md](changes.md)'s git path: where the rule isn't written as it
is read, but rendered, by Helm (and later Kustomize), from a template and
values. Under [GOVERNANCE.md](../../GOVERNANCE.md) a change to what a
recipe may write is designed first; with one maintainer it may be merged
before its week is out. The maintainer answered its questions on
2026-12-14 ([Decided](#decided)).

## Why

Many teams don't keep alert rules as rule files. Each team's rules are a
`PrometheusRule` in its own namespace, rendered from a chart, with the
thresholds and `for` in the team's values: a shared chart (a "monitoring
mixin" or a company's own) and a values file per team or per environment.
Lapilli reads those rules where they run (the cluster's PrometheusRules,
the Prometheus API, or the rendered output in a pull request's backtest),
and a person can approve a longer `for` in its UI. But the recipe that
opens the pull request finds the file by the hash of the document Lapilli
read, and no file in the repository is that document: it tells Lapilli the
change failed, and a person has to make it by hand. For these teams, the
step changes.md was written for, one click by a person who may make it,
doesn't exist.

## What it does

The changes recipe (`recipes/changes/lib.sh`) gets a second way to find
where a rule is written, used only when the hash finds no file, and only
when it is set up for it:

- `RENDER`, `RENDER_PREPARE`: the command that renders the repository's
  rules, as the backtest recipe has them (`helm template team-a charts/alerts
  -f values/team-a.yaml`), run in the clone at `BASE`.
- `RENDER_VALUES`: the values files, space-separated and in the order the
  command gives them, that a change may be written to. Nothing else is
  written: not a template (but for [step 3](#step-3-a-for-written-in-a-template)),
  not a file `RENDER_VALUES` doesn't name, and not a file outside
  `RULES_PATHS`.

For a proposal whose document no file is, the recipe:

1. **Renders** the clone at `BASE`, and finds the rule in the output by its
   identity as Lapilli keeps it (group, name, labels; the rule's own hash,
   not the document's). Not found, or found twice: it fails as today.
2. **Traces the field** the proposal changes (`for`, or a threshold) to the
   template: Helm writes `# Source: CHART/templates/FILE` above each
   document, and the recipe reads that template's text for the rule's block
   (`- alert: NAME` and the lines indented under it). The field's value
   there is one of:
   - a reference to a value, `{{ .Values.a.b.c }}` (or with `| default X`,
     or `quote`): the path `a.b.c`. Anything else between `{{ }}` (a
     function, a range variable, `include`, `tpl`) is not traced;
   - text written in the template: not traced either (below, *Templates*).
3. **Writes the value** in the last file of `RENDER_VALUES` that sets
   `a.b.c`, by editing the YAML's tree in place, as rule files are edited
   (comments, order and quoting kept; changes.md, *The edit*). A path no
   file sets isn't added: it fails, saying where the value would go.
4. **Renders again**, with the edit, and checks the output against the
   rendered output before it, document by document: the one rule changed,
   in that one field, to what Lapilli wrote, and nothing else in any
   document, any namespace. Anything else (another rule moved too, because
   two rules read the same value; a document added or gone) and the edit is
   thrown away: it fails, naming what else would change.
5. **Opens the pull request** as today, its body saying the values file and
   key it changed and the rendered diff, and tells Lapilli the file and key,
   which the proposal's page shows.

**The value is checked before it is written.** What Lapilli sends is not
trusted (changes.md): the recipe writes only a value of the field's own
kind: a duration (`^[0-9]+(ms|s|m|h|d|w|y)$`, Prometheus's form) for `for`
and `keep_firing_for`, a number for a threshold. A string that a template
could read as a template (`tpl`), a map, a list or a value with `{{` in it
is never written. So a Lapilli someone took over can move a `for` it was
asked to move, in a values file a person named, and nothing that the render
then runs differently.

**Several environments.** When the same values key renders rules in
several places (one chart, `values/prod.yaml` and `values/staging.yaml`
both set nothing and the chart's own `values.yaml` does), the edit to the
file that sets it changes every place that reads it. Step 4 sees it: with
`RENDER` rendering only one environment it can't. So `RENDER` may be given
once per environment, `RENDER_1`, `RENDER_2` and so on with their
`RENDER_VALUES_n`, and step 4 renders every one: an edit that changes a
rule anywhere but where the proposal was made fails, unless
`RENDER_SHARED=true` says a change shared by every environment is meant,
and then the pull request lists each.

## What it doesn't do

- **Templates.** A threshold written as text in a template (`expr: rate(x[5m]) > 0.05`)
  belongs to every team that renders the chart. Changing it is the chart's
  owners' decision, in the chart's own repository and release: the recipe
  fails, and the proposal's page says which template and line, for a
  person to move it into values or change it. A `for` written as text may be
  changed in the template when the recipe is told it may
  ([step 3](#step-3-a-for-written-in-a-template)).
- **Expressions.** A threshold inside `expr` that comes from a value
  (`> {{ .Values.errors.max }}`) is traced like any value; one built by a
  function (`{{ mul .Values.x 100 }}`) is not.
- **Kustomize, Jsonnet, Terraform.** Kustomize's patches are YAML and could
  be traced the same way (a patch file is a values file of its own kind);
  not in the first step. Jsonnet and Terraform's HCL aren't YAML: their
  rules stay "make the change where it is written". Terraform's
  `grafana_rule_group` read from Terraform's JSON is in this group.
- **Rules read back from a cluster with no repository.** A PrometheusRule
  made by hand in a cluster has no render to trace: a change to it is the
  person's, as now.
- **Anything but `for`, `keep_firing_for` and a threshold.** Turning a rule
  off or deleting it is a change of the template's shape (a condition
  around the block, or a list in values the chart may not have): the
  recipe fails for those, with the rendered diff, as now.

## Built, it would be

- `recipes/changes/lib.sh`: steps 1 to 5, in POSIX sh with jq as the
  recipe is; the YAML edit of a values file by `lapilli` itself
  (`lapilli edit-values FILE KEY VALUE`, a small command that edits a
  YAML file's tree in place, by the same code serve edits rule files
  with), so the shell does no YAML. The recipe then needs `lapilli` in its
  image as well as `helm`.
- The changes API (`--changes-recipe-token-file`): each approved proposal carries
  what the recipe needs to find the rule in the render (its group, name and
  labels as kept, and the field and value it changes), most of which it
  carries already; and takes back `{"written": {"file": ..., "key": ...}}`.
- The proposal's page: "written to values/team-a.yaml, at alerts.checkout.for".
- Tests: a chart in testdata with a team's values, the recipe's run end to
  end against a local bare repository (as the changes recipe's tests do),
  the refusals (a shared key, a traced template text, a value of the wrong
  kind, a file not in `RENDER_VALUES`), and fuzzing the template block
  reader.

## How it is put together

**Which proposals.** Those on the git path alone: a rule Lapilli read as a
document (rendered output given to `--rules`, a directory of
PrometheusRules, a rule file), whose document is no file of the repository.
A rule read from a server's API (`--loaded-rules`) has no document and is
for a person, as before.

**What the changes API carries.** A change ready for a pull request that
sets a `for` or a threshold carries `rendered`:

```json
{"group": "checkout", "name": "HighErrors", "before_hash": "9f2c…",
 "after_hash": "41aa…", "field": "for", "value": "15m"}
```

(`field` is `for` or `threshold`; a threshold has `bound` too, which of the
condition's numbers it is.) The recipe finds the rule in its render by
`before_hash`, which covers the rule's group, name, labels, expression and
durations. The undo of such a change carries it too, with the value as it
was and the two hashes the other way round. Every other kind of change, and
a Loki rule, carry none. The recipe says where it wrote with
`{"state": "opened", "link": …, "written": {"file": …, "key": …,
"template": …, "line": …, "added": false, "shared": […]}}`, kept in the
proposal's evidence.

**Which part is in the shell, and which in `lapilli`.** The recipe
(`recipes/changes/lib.sh`) does git, runs `RENDER`, holds the file to the
rules every change is held to (tracked, mode 100644, `*.yml` or `*.yaml`,
under `RULES_PATHS`, never what a CI system runs, and named in
`RENDER_VALUES`), and opens the pull request. Everything that reads YAML is
`lapilli`'s, so the shell reads none:

- `lapilli rendered plan --input FILE`: finds the rule in each render,
  traces its field to the template and the values key, and picks the values
  file.
- `lapilli edit-values --kind duration|number [--add] FILE KEY VALUE`: sets
  one key of one YAML file in place, by the same editing serve does on rule
  files. It refuses a value that isn't of the kind.
- `lapilli rendered check --input FILE`: holds the render with the edit
  against the render without it.

The recipe's image needs `lapilli` and `helm` (or `kubectl` or
`kustomize`). The environments are
`RENDER` with `RENDER_VALUES`, or `RENDER_1`, `RENDER_VALUES_1` and on.
The values files must be under `RULES_PATHS` too: the recipe writes nowhere
else.

A refusal exits 3 with its reason, which the recipe tells Lapilli. A
`RENDER` or `RENDER_PREPARE` that fails tells Lapilli nothing: the run
fails, and the next tries again.

A rule read with `--loaded-rules` has no document and never reaches the
recipe, though the server's API is one of the places a rendered rule is read
from ([Why](#why)); changing that would give such a proposal a path it
hasn't had, and isn't part of this.

**The template block.** Read from the template's text, never worked out:
the lines indented under `- alert: NAME`, the name written there as it is,
once in the file. A field's value is traced when it is one `{{ .Values.a.b }}`
(or `$.Values`), with `| default LITERAL`, `| quote` or `| squote`, and
quotes around it. A key with a hyphen needs `index`, which isn't traced. In
`expr`, each such reference stands where its number would, and the
comparison the proposal changes says which. A template of a subchart
(`CHART/charts/SUB/…`), a chart whose name two charts of the repository
have, or output without Helm's `# Source:` comment isn't traced.

**The check.** Each environment is rendered before and after. Every
document is compared as YAML reads it, a ConfigMap's rule files too:
exactly the `for` or the `expr` of the rule may differ, and the rule must
hash as Lapilli wrote it. So a chart that renders a number another way than
Lapilli wrote it (`1000000` as `1e+06`) is refused rather than left to read
as `amended`. A render that differs from run to run (a generated secret, a
timestamp in a value) is refused too, naming the document, never its
values.

**What is run.** `RENDER` and `RENDER_PREPARE` run in a clone of `BASE` of
their own, with an environment of what Helm and Kustomize need (`PATH`, a
`HOME` of its own, `TMPDIR`, the locale, proxy and CA settings, Helm's
own directories) and what `RENDER_ENV` names, so that
none of the job's tokens or cloud and registry credentials are in it, and
nothing Lapilli sends is in the command or its environment.

## Step 2: Kustomize

`kustomize build` (or `kubectl kustomize`) says nothing of where a line of
its output came from, and a field may be set by a resource, then by one
patch after another: strategic merge patches (which replace a
PrometheusRule's whole `rules` list, as a custom resource has no merge key)
and JSON 6902 patches (`op`, `path`, `value`), each a file or written inside
`kustomization.yaml`. Working out which one wins would be Lapilli's own copy
of Kustomize, which would be wrong in some way. So it isn't worked out: the
places that could set the field are tried, and Kustomize says which one
does.

```sh
RENDER='kubectl kustomize overlays/prod'
RENDER_PATCHES='overlays/prod/alerts-patch.yaml base/rules.yaml'
RULES_PATHS='overlays base'
```

`RENDER_PATCHES` (or `RENDER_PATCHES_1` and on) names the files of the
kustomization a change may be written to, patches and resources alike, as
`RENDER_VALUES` does for a chart. One recipe run is for Helm or for
Kustomize: `RENDER_VALUES` or `RENDER_PATCHES`, never both.

1. `BASE` is built and the rule found in it, as for a chart.
2. In each named file of the environments that have the rule, the places
   that write its field are listed: the `for` (or `expr`) of a mapping with
   `alert: NAME`, in a group of the rule's name where the mapping is in a
   group; and the `value` of a JSON 6902 `add` or `replace` whose `path`
   ends `/rules/N/for` (or `/expr`). A block of YAML in a string (an inline
   patch in `kustomization.yaml`, a ConfigMap's rule file) is read the same
   way. For a threshold, the place must hold the rule's number where the
   proposal changes one. 20 places at most.
3. For each place, the file is written with the new value there alone,
   built in every environment, and held to the build without it, as step 4
   of [What it does](#what-it-does). The file is put back.
4. Exactly one place must pass. It is written and committed; the pull
   request says the file and line, and shows the rule as rendered.

Refused, with why on the proposal's page:

- no named file writes the field, or none of the places that do changes what
  is built (a later patch in a file not named);
- two places each pass, so which to write isn't known;
- the value would change another environment built, without
  `RENDER_SHARED`; as with a chart, an environment not given as `RENDER_n`
  isn't built, so give every one that reads a named file;
- the rule has no `for` anywhere to change: nothing is added, so no key and
  no patch is written that a person didn't write;
- a ConfigMap made by `configMapGenerator`, whose name carries a hash of its
  content: the name changes, and more than the rule differs. Its rule file
  is a file of the repository, which the git path writes without any of
  this when `lapilli serve` reads it;
- anything other than a `for` or a threshold, as with a chart.

## Step 3: a for written in a template

Two kinds of rule have no values key to write. A Grafana provisioning rule
has no `- alert: NAME` line to find. And a `for` may be text in the template
(`for: 5m`), often inside a `range`, where one line makes several rules whose
uid and title `printf` builds. The maintainer decided on 2026-12-24 to allow
editing template text for this, off unless asked for.

```sh
RENDER_TEMPLATES='charts/alerts/templates/grafana.yaml'
RENDER_TEMPLATES_SHARED=true   # only for a line several rules read
RULES_PATHS='values charts/alerts/templates'
```

Only a `for`, and only Helm (`RENDER_TEMPLATES` with `RENDER_PATCHES` is
refused). `RENDER_TEMPLATES` names the templates that may be written. Each
is held to what a values file is: under `RULES_PATHS`, tracked, `*.yml` or
`*.yaml`, no link, not executable, not what a CI system runs. One setting is
enough for every environment. The values way is tried first. Only when
`lapilli rendered plan` refuses is this one tried, and then its reason is the
one told, unless the `for` is traced to a key no values file sets: then what
adds the key (`RENDER_VALUES_ADD=true`) is.

The template is not read to find the line. It is rendered:

1. `lapilli rendered probe` finds the rule in each environment's render and
   its template by Helm's `# Source:`, which must be one of
   `RENDER_TEMPLATES`. In it, every line that is `for:` and one literal
   duration (after `- ` or not, quoted or not, a comment after it or not, no
   `{{`), as long as the rule's `for`, is a candidate: 200 at most. It
   writes the template with each candidate's duration replaced by a duration
   of its own that no rule waits, every other byte as it was.
2. The recipe renders that. `lapilli rendered line` finds the rule at the
   same place, the same document and the same rule of it: its `for` says
   which line it reads. A `for` that is none of the probes' isn't set by a
   literal of that template (a variable, a helper, a value): refused. Every
   environment must name the same line.
3. The recipe writes that line alone, renders again, and `lapilli rendered
   check` holds the render to the one before, as step 4 of
   [What it does](#what-it-does), with one addition. Other rules may read
   the line. With `RENDER_TEMPLATES_SHARED=true` they may change too, when
   nothing but their `for` changes, from the same duration to the same one.
   Without it the change is refused, and the reason says how many rules and
   names up to ten.
4. The pull request and the commit message say the template and line, and
   list every other rule the line sets.

The check knows a Grafana provisioning rule too, named as `lapilli` reads it,
and lets only its `for` differ. So the values way writes a Grafana rule's
`for` as well, where it can be traced. `lapilli serve` gives the recipe a
Grafana rule's `for`. It doesn't give its threshold, which is a step's and
not traced.

What is written is only a duration checked as every value is, in place of a
literal duration, on one line. Nothing Lapilli sends chooses the file: the
render does, and the recipe's list allows it. What `lapilli serve` keeps of
it has no new field: the key is `for`, and the template and line are given.

A template is code that Helm runs, so `RULES_PATHS` then holds templates:
the recipe may write any rule file under it. Keep it to the templates'
directory.

## After the review

A review from an attacker's side changed these before the first release:

- A symbolic link in a chart or kustomization is followed by the renderer,
  to any file the job reads, the push token's among them. A clone that holds
  one, committed or left by `RENDER_PREPARE`, isn't rendered.
- `RENDER` runs without git's settings and credential helpers in its
  environment too; it can still read the job's files, which the docs say.
  The environment is an allow-list: a list of names to take out would miss
  the next tool's credential.
- What a render prints goes to the job's log with CI commands made inert,
  and a refusal names a document by its kind and template, not by values the
  render holds.
- The places tried in one file are capped and aliases refused, and a string
  of rules that differs only as text is refused.

**Rules held as data.** kube-prometheus-stack's `additionalPrometheusRulesMap`
is written by `toYaml`, so no template line names the rule. Where the
template writes no `- alert: NAME` (and, where it is there to read, uses
`toYaml`), the values files are searched for mappings of that name and group
that read as the rule renders; exactly one is written, and the render with
it is held to the same one-field check. `customRules` is read with `dig`,
traced as `.Values` is. A rendered `List` of `PrometheusRule`s is edited in
its one item, so it takes the git path as a single one does.

## Decided

The maintainer, 2026-12-14:

1. **Template text** is never edited in the first step. The proposal's page
   says which template and line, for a person. Revised on 2026-12-24: a
   literal `for` may be written in a template that `RENDER_TEMPLATES` names
   ([step 3](#step-3-a-for-written-in-a-template)). Off by default. A
   threshold written in a template still isn't.
2. **Adding a key** no values file sets: yes, behind
   `RENDER_VALUES_ADD=true`, off by default, written to the last file of
   `RENDER_VALUES`, and the pull request's body says it added a key.
3. **Kustomize** in the same work, as a second step, after Helm works end
   to end, designed here first.

## Later: SLO specs

Not built. Some rules aren't written by anyone: [Sloth](https://sloth.dev)
and [Pyrra](https://github.com/pyrra-dev/pyrra) generate them from an SLO's
spec.

- Sloth takes a spec ([`prometheus/v1`](https://sloth.dev/specs/default/))
  with, for each SLO, an `objective` (a percentage), the error and total
  queries over `{{.window}}`, and `alerting` with a page and a ticket
  alert (their labels, annotations, or `disable`). It generates recording
  rules for each window and multiwindow, multi-burn-rate alerts
  ([example](https://github.com/slok/sloth/blob/main/examples/_gen/getting-started.yml)):
  the burn-rate factors (14.4, 6, 3, 1 over 30 days) and windows come from
  the period's [window catalog](https://sloth.dev/usage/slo-period-windows/),
  which an `AlertWindows` spec replaces as `errorBudgetPercent`,
  `shortWindow` and `longWindow`. Its alerts have no `for`.
- Pyrra takes a `ServiceLevelObjective` with a `target`, a `window` and an
  indicator, and generates recording rules and four burn-rate alerts, and
  an `absent` one. Their factors (14, 7, 2, 1), windows and `for` are
  worked out from the SLO's window
  ([`slo/rules.go`](https://github.com/pyrra-dev/pyrra/blob/main/slo/rules.go),
  `Windows`); `spec.alerting` gives their names, severities and which are
  generated
  ([types](https://github.com/pyrra-dev/pyrra/blob/main/kubernetes/api/v1alpha1/servicelevelobjective_types.go)).

A longer `for` on such a rule is the wrong place for a change. There is no
line of a repository that is that `for`: Sloth's alerts have none, and
Pyrra's follows from the window. A generated rule edited where it runs is
written over at the next reconcile. And the four alerts of one SLO are one
policy about an error budget: a `for` added to one of them changes how fast
a burn is noticed in a way the objective doesn't say.

What a proposal could mean there is a change to the spec: the objective (a
number in one field), the SLO's window, or, in Sloth, a window catalog's
budget percentages and windows. It would take:

- reading that a rule was generated, and from which spec (Sloth's
  `sloth_id` label; Pyrra's `slo` label and the PrometheusRule's owner);
- running the generator the repository pins (`sloth generate`,
  `pyrra generate`), as `RENDER` is run here, and backtesting all of an
  SLO's alerts together as generated before and after, not one rule;
- proposing in the spec's terms, which Lapilli has none of yet (a
  suggestion is a `for` or a number of one rule), and saying what an
  objective change does beside paging: it changes the error budget people
  report on;
- writing the spec file as a values file is written here, one field of one
  YAML document, and checking that regenerating changes that SLO's rules
  alone.
