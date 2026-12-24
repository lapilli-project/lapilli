# Changes as pull requests

With `lapilli serve --changes`, a change to a rule that a person approved in
Lapilli's UI is checked again (the rule read again, the backtest run again),
then handed to one of these scripts, which opens a pull request where the
rule is kept. The repository's own review and protections then apply, and
whatever applies the rest of the repository applies the change. Lapilli
holds no repository credentials: the script runs where they already are, a
CI job or a CronJob.

| Script | Host | Needs |
|---|---|---|
| `github.sh` | GitHub, GitHub Enterprise | `GITHUB_REPO`, `GITHUB_TOKEN_FILE`; `GITHUB_API`, `GITHUB_LOGIN` |
| `gitlab.sh` | GitLab | `GITLAB_PROJECT`, `GITLAB_TOKEN_FILE`; `GITLAB_API` |
| `bitbucket.sh` | Bitbucket Cloud | `BITBUCKET_REPO`, `BITBUCKET_TOKEN_FILE`; `BITBUCKET_API` |
| `gitea.sh` | Gitea, Forgejo | `GITEA_API`, `GITEA_REPO`, `GITEA_TOKEN_FILE` |
| `azure-devops.sh` | Azure Repos | `AZURE_DEVOPS_ORG_URL`, `AZURE_DEVOPS_PROJECT`, `AZURE_DEVOPS_REPO`, `AZURE_DEVOPS_TOKEN_FILE` |
| `bitbucket-dc.sh` | Bitbucket Data Center | `BITBUCKET_DC_URL`, `BITBUCKET_DC_PROJECT`, `BITBUCKET_DC_REPO`, `BITBUCKET_DC_TOKEN_FILE`; `BITBUCKET_DC_USER_ID` ([below](#bitbucket-data-center-and-gerrit)) |
| `gerrit.sh` | Gerrit | `GERRIT_URL`, `GERRIT_PROJECT`, `GERRIT_USER`, `GERRIT_TOKEN_FILE`, `GIT_EMAIL` ([below](#bitbucket-data-center-and-gerrit)) |

Each also needs:

- `LAPILLI_URL`, where `--jobs-listen` is, and `LAPILLI_TOKEN_FILE`, a
  file holding the token in `--changes-recipe-token-file`. That token can read the
  changes approved for a pull request and say what became of them, and
  nothing else: it can't approve, apply, or touch anything else in Lapilli.
- `CLONE`, the repository, as `git clone` takes it. `git` pushes with the
  credentials it already has (a CI job's, a credential helper); a URL with
  credentials in it is refused, as `ps` would show them.
- `RULES_PATHS`, where in the repository the rules are: directories or
  files, space-separated (`alerts`, `rules/shop.yaml`). A change is written
  only to a rule file under one of them (below), and `RULES_PATHS` can't
  name what a CI system runs. What Lapilli sends isn't trusted to name the
  file, or to be rules: a Lapilli someone took over could otherwise push a
  workflow, a script or a build's configuration, which a push runs with
  the repository's secrets before anyone reviews it.
- `BASE`, the branch pull requests go into (default `main`); `GIT_NAME` and
  `GIT_EMAIL` for the commits (default `Lapilli`, `lapilli@localhost`).
- `MAX_CHANGES`, the most branches a run pushes (default 10): the changes
  past it wait for the next run, which the run says.
- A new rule (lapilli serve's proposals of kind `add`,
  docs/design/expectations.md step 5) comes as any change does: the rule
  file it goes in, found by the hash of the document Lapilli read, with
  the rule added to a group of it, or a new group after the last. The same
  guards hold it: only a rule file under `RULES_PATHS`, never what a CI
  system runs, only its rules changed. A new file is never written: a rule
  is added only to a file Lapilli read.
- `EXPECT`, optional: the expectations file in the repository that
  lapilli serve's `--expect` is made from (`alerts/expectations.yaml`; `EXPECT_FILE`, its name
  before 0.77.0, is read as `EXPECT` until the next major release). A
  draft of what a rule is held to that a person accepted in Lapilli
  (docs/design/expectations.md, step 3) gets a pull request to that file
  alone (`lapilli/LEDGER/expectations-ID`), with the file as Lapilli wrote
  it, the draft taken in: only while the file in the repository is the one
  lapilli serve read (by its sha256, one newline more or less at its end
  aside, as a chart's ConfigMap gives it, and nothing else), only when it
  is a tracked, non executable `*.yml` or `*.yaml` that no CI system runs,
  and only when it
  and what Lapilli wrote are each an expectations file, one document whose
  only key is `expectations`. Otherwise Lapilli is told it failed, and
  why, and nothing is pushed. Without `EXPECT`, those accepted wait,
  and the run says how many.

They need `sh`, `git`, `curl` and `jq`, and run every few minutes:

```sh
LAPILLI_URL=http://lapilli:8082 LAPILLI_TOKEN_FILE=/run/secrets/changes \
CLONE=https://github.com/example/monitoring.git RULES_PATHS=alerts \
GITHUB_REPO=example/monitoring GITHUB_TOKEN_FILE=/run/secrets/github \
  ./github.sh
```

In the chart, `serve.changes.pullRequests` runs the script as a CronJob, with
the scripts mounted from the chart's own copy. It needs an image with `sh`,
`git`, `curl` and `jq`
([an example Dockerfile](../../docs/serve-connecting.md#copying-incidents-and-opening-pull-requests-from-the-chart)),
`serve.changes.enabled` and `serve.changes.recipeTokenSecret` (the token the job reads
with), and the host's token in a Secret. `git` pushes with a git-credentials
file in a Secret, which the chart gives it as its credential helper; the
`CLONE` URL holds none.

```yaml
serve:
  networkPolicy: {enabled: true}   # lets the job reach the jobs port, no one else
  changes:
    enabled: true
    tokenSecret: {name: lapilli-changes, key: token}
    pullRequests:
      enabled: true
      host: github                 # github, gitlab, bitbucket, bitbucket-dc, gitea, azure-devops or gerrit
      image: registry.example.com/tools/recipes:1.0@sha256:...
      tokenSecret: {name: github-pr-token, key: token}
      gitCredentialsSecret: {name: github-git, key: credentials}  # https://USER:TOKEN@github.com
      env:
        CLONE: https://github.com/example/monitoring.git
        RULES_PATHS: alerts
        GITHUB_REPO: example/monitoring
```

Each run clones the repository again into a temporary directory and keeps
nothing for the next.

What each run does:

1. Asks Lapilli for its changes. Those ready get a pull request; those with
   one open are looked at, and Lapilli is told when one was merged or
   closed. A merge isn't the change applied: it is applied when Lapilli
   reads the rules with it, as a new version, and the Outcomes page measures
   it from then.
2. Finds the file the change was made against: the tracked file under
   `RULES_PATHS` whose sha256 is the hash of the document Lapilli read.
   Links are passed over. It must be a file of alert rules, and the change
   Lapilli wrote may change only its rules, or nothing is written and
   Lapilli is told why:
   - a regular file, mode 100644 (never one that runs), named `*.yml`,
     `*.yaml`, `*.json` or `*.rules`;
   - not what a CI system or a tool a push sets off runs (`.github/`,
     `.gitlab-ci.yml`, `azure-pipelines.yml`, `Jenkinsfile`,
     `cloudbuild.yaml`, `buildspec.yml`, `.tekton/`, `zuul.yaml`, `zuul.d/`,
     `.zuul.yaml`, `bamboo-specs/`, `Makefile` and the like), in any letter
     case, wherever it is;
   - one document of it at least alert rules, by the keys at its top: a
     Prometheus rule file (`groups`, a list, and a ruler's `namespace`), a
     Grafana alerting provisioning file, a `PrometheusRule` (or Google
     Cloud's `Rules`), or a `ConfigMap`; its other documents (a
     `ServiceMonitor`, a `Deployment`) may be anything;
   - each of its documents read here as YAML reads it: a document indented
     as a whole, a key at the top quoted, in braces, merged, anchored,
     tagged or twice, a value at the top quoted or in brackets over more
     than one line, a directive, a marker followed by more than a comment,
     a tab leading a line, a line break other than LF and CRLF: refused;
   - the change, document by document, as many as there were, each as it
     was, or, alert rules in both, the same but for its rules: a rule
     file's `groups`, a `PrometheusRule`'s `spec`, or a `ConfigMap`'s
     entries, each changed one written as a literal block (`|`) and a
     file of alert rules alone, before and after. What a document is (its
     kind, `apiVersion`, name and namespace), its other keys and what they
     hold (a Grafana file's contact points and policies), and a
     `ConfigMap`'s other entries never change. A byte order mark at the
     start is passed over.
3. Writes the change Lapilli wrote into it, commits it on a branch of
   Lapilli's own, `lapilli/LEDGER/proposal-ID`, LEDGER the ledger's name
   (`lapilli/proposal-ID` from a Lapilli before 0.28.1, which gives none),
   and opens a pull request with the evidence as its description, or finds
   the one it opened already: from the repository itself, never a fork,
   into `BASE`, opened by the account the token is. A branch is pushed
   only where there is none, never over one, which a pull request people
   reviewed, approved or set to merge may be from: one holding this very
   change is a run's that stopped, and its pull request is found or
   opened; one holding another change is left as it is, and Lapilli is
   told the change failed, and why. A `lapilli/proposal-ID` a recipe before
   0.28.1 pushed is taken when it holds this change.
   A pull request from a fork with the same branch name, into another
   branch, or opened by someone else is never taken as Lapilli's. When the
   host can't say who the token is, none is: the run opens its own. When
   the host refuses to open it, as one is open from the branch already (a
   run stopped after opening it, say), the one open from Lapilli's branch
   in the repository itself, into `BASE`, is taken, whoever opened it: a
   fork can't push to that branch.
4. Tells Lapilli its link, which the proposal keeps; a task the proposal
   was made into shows it on its page, through the proposal.

A document no file in the clone is, such as rules rendered from a Helm chart
or Kustomize, or read back from a cluster, gets no edit without `RENDER`:
Lapilli is told the change failed, and why, and the proposal's page keeps the
diff and a pull request's description for a person to make it where the rules
are written. The same goes for a rule file mounted from a ConfigMap whose
manifest is what is in git: the file Lapilli read isn't a file in the
repository.

## Bitbucket Data Center and Gerrit

`bitbucket-dc.sh` pushes a branch of Lapilli's own and opens a pull request,
as the others do. **It is checked against a stand-in built from Atlassian's
API description, not against a real server.** The API has no way to ask who
a token is: give `BITBUCKET_DC_USER_ID`, the account's number, or an open
pull request is taken as the recipe's own only once Bitbucket refuses
another. Its token pushes a branch (through git's credentials) and opens a
pull request: repository write. Which account a project or repository token
opens them as, and whether less than write would do, isn't settled by the
documentation.

`gerrit.sh` opens a change for review, never a branch: the commit is pushed
to `refs/for/BASE` with a `Change-Id` made from the account's token and the
branch's name (`lapilli/LEDGER/proposal-ID`), the same on every run. The
branch's name is on every change of Lapilli's, so without the token no one
can make a `Change-Id` ahead of a run. Make the token an HTTP password
Gerrit generated: a `Change-Id` is public, and a weak password an admin set,
or an LDAP one, could be guessed from it. Rotating the token changes the
`Change-Id`: a run that pushed and stopped before telling Lapilli opens a
new change after the rotation rather than finding the old one, and the old
one, Lapilli's own with the approved content, stays open and untracked:
abandon it by hand. (A change Lapilli already recorded is followed by its
number.)

- It looks for the change before pushing. One is taken only when the account
  owns it, open, merged or abandoned; one owned by another account is a
  failure. An open one must hold this very change: one holding another (a
  patch set someone pushed) is never pushed to, and Lapilli is told it
  failed. One merged or abandoned is never pushed to.
- `GIT_EMAIL` must be an email address registered to the account, or Gerrit
  refuses the commit: never grant Forge Committer instead. `BASE` is a
  branch's name, never a ref: `refs/for/refs/meta/config` would propose a
  change to the project's access rights, and is refused. No push option is
  set.
- `CLONE` is the project over git, such as
  `https://review.example.com/a/team-a/alerts`, with the account's HTTP
  token as git's password, as the CI gives git its credentials.
- **Who else may add a patch set.** By default Gerrit lets any registered
  user upload one to any change, Lapilli's included. Make *Add Patch Set*
  on `refs/for/refs/heads/BASE` exclusive, granted to the account and to
  whoever may amend its changes (a change's owner may always). A change
  merged with a patch set of code another account uploaded is told to
  Lapilli as failed, not merged: patch sets that change no code, as a submit
  that rebases or cherry-picks adds, aren't counted.
- The account needs Read, and Push on `refs/for/refs/heads/BASE`.
- Submit it as any change of the project: a submit requirement on a label
  of the backtest's ([recipes/backtest](../backtest/README.md#gerrit))
  holds it too.

## Rules rendered from a chart or by Kustomize

With `RENDER`, a `for` or a threshold of a rendered rule is written where it
is set: for a Helm chart, into the values file its template reads, or the
rule's own mapping there when the chart writes it with `toYaml`; for
Kustomize, into the patch or resource file the build takes it from. A `for`
written as text in a chart's template is written there only when
`RENDER_TEMPLATES` names the template
([Rules rendered from a template](../../docs/changing-rules.md#rules-rendered-from-a-template),
[the design](../../docs/design/rendered-changes.md)):

| Variable | |
| --- | --- |
| `RENDER` | the command that writes the rendered manifests, run by `sh` in a clone of `BASE`, such as `helm template rules charts/alerts -f values/team-a.yaml` |
| `RENDER_PREPARE` | a command run once before, such as `helm dependency build charts/alerts` |
| `RENDER_ENV` | names of more environment variables the two commands are given, space-separated; a name the recipe's or the CI's tokens are kept in is refused |
| `RENDER_VALUES` | the values files `RENDER` reads, in its order, space-separated, each under `RULES_PATHS` |
| `RENDER_PATCHES` | instead of `RENDER_VALUES`, for Kustomize: the patch and resource files a change may be written to, each under `RULES_PATHS` |
| `RENDER_1`, `RENDER_VALUES_1` or `RENDER_PATCHES_1`, … | one of each for every environment, instead |
| `RENDER_VALUES_ADD` | `true` to add a key no values file sets (default `false`) |
| `RENDER_SHARED` | `true` to write a value that changes other environments too (default `false`) |
| `RENDER_TEMPLATES` | for Helm: templates a `for` written as text may be changed in, space-separated, each a `*.yml` or `*.yaml` under `RULES_PATHS` (default none) |
| `RENDER_TEMPLATES_SHARED` | `true` to write a template line that sets other rules' `for` too; the pull request lists them (default `false`) |

The image needs `lapilli`, and `helm` or `kubectl` (or `kustomize`), beside
`sh`, `git`, `curl` and `jq`. A
failing `RENDER` tells Lapilli nothing: the run fails, and the next tries
again.

`RENDER` and `RENDER_PREPARE` are your commands on your repository's
`BASE`. **They run as the job does and can read every file it can, the
tokens' and git's credentials among them**. Their environment holds only
`PATH`, a `HOME` of its own, `TMPDIR`, the locale (`LANG`, `LC_ALL`,
`LC_CTYPE`, `TZ`), proxy and CA settings (`HTTPS_PROXY`, `SSL_CERT_FILE` and
the like), Helm's own directories (`HELM_CONFIG_HOME`, `HELM_CACHE_HOME`,
`HELM_DATA_HOME`, `HELM_PLUGINS`, `HELM_REPOSITORY_CACHE`, or the `helm`
directory in `XDG_CONFIG_HOME`, `XDG_CACHE_HOME` and `XDG_DATA_HOME`: what
`helm repo add` and `helm registry login` kept there, which a command that
runs code can read), `REPO`, git settings that read no file
of the job's, and what `RENDER_ENV` names: name there anything else a render
needs, such as `DOCKER_CONFIG`, `AWS_PROFILE` or a password the command
passes itself. `HELM_REGISTRY_CONFIG` and `HELM_REPOSITORY_CONFIG` are among
those: a job may point one at a file holding every login it has, such as
Docker's, so name it only to share that file on purpose. Use commands a repository's content
can't make run a program or read outside it
([What `RENDER` may be](../../docs/changing-rules.md#rules-rendered-from-a-template)),
and keep the job's egress to the hosts it needs. A repository holding a
symbolic link isn't rendered. What Lapilli sends is never in them: it names a rule, by hashes
of it, and a value that must read as a duration or a number. The file
written is one you named in `RENDER_VALUES`, `RENDER_PATCHES` or
`RENDER_TEMPLATES`, and the pull request is opened only when what renders
with it differs in that one field of that one rule, or, with
`RENDER_TEMPLATES_SHARED`, in the `for` of the rules the pull request lists.

## Safety

- Tokens are read from files and given to `curl` on stdin, never on a
  command line. An http or https `CLONE` with a user in it is refused, a
  token alone as the user (`https://TOKEN@host/...`) too.
- What Lapilli or the host answers is shown as JSON, so no escape sequence
  reaches a terminal or a CI log.
- Nothing a host or Lapilli gives is followed: a pull request is asked
  about by its number, checked to be one, at the API given; `curl` follows
  no redirects and speaks only HTTP and HTTPS.
- Ids, hashes and branch names are checked before they reach a command or a
  request; the file written is the one found in the clone by its hash, never
  a path Lapilli gives.
- Only a pull request the recipe opened is taken as a change's: from the
  repository itself, into `BASE`, by the token's own account (`GET /user`;
  Azure DevOps' `connectionData`), or, once the host refuses another from
  the branch, the one open from it there. On GitHub, a GitHub App's token
  can't ask: set `GITHUB_LOGIN` to the account it opens pull requests as,
  `NAME[bot]`.
- When the host fails, Lapilli is told nothing, and the next run tries
  again.

Give the host's token what opening pull requests needs, and no more: a
fine-grained token with pull requests (write) and contents (write) on the
one repository on GitHub; a project access token with the Developer role on
GitLab; a repository access token with pull requests (write) on Bitbucket;
an HTTP access token with repository write on Data Center; on Gerrit a
service account with Read and Push on `refs/for/refs/heads/BASE`;
`write:repository` and `read:user` on Gitea; Code (read and write) on Azure
DevOps. Protect
the base branch, so a pull request can't be merged without a review.
