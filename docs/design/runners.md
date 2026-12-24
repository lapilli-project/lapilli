# Pull request backtests on other CI runners: Jenkins first

Status: accepted (2026-12-14), its open questions decided ("Questions for
the maintainer" below); step 1 built ("As built (step 1)" below), steps 2 to
6 still to do. Under [GOVERNANCE.md](../../GOVERNANCE.md) this changes
what the backtest recipes take from a CI they didn't know before, and adds
two kinds of ID token to the ones serve's backtest port takes. So it is
designed first, as a pull request, and reviewed as an attacker would
([CONTRIBUTING.md](../../CONTRIBUTING.md)). It goes with
[backtests.md](backtests.md) (the port and its trust file) and with
[recipes/backtest](../../recipes/backtest). Two sibling notes, proposed at
the same time, meet it, and neither is designed here:

- `docs/design/codehosts.md`: new code hosts, Bitbucket Data Center and
  Gerrit;
- `docs/design/hooks.md`: backtests started outside CI, by webhooks and
  chat commands.

"Where the sibling notes meet this one" says where.

Every claim here about a runner comes from its documentation or its
source, read on 2026-12-14 and listed under "Sources". Three marks are
used:

- **To confirm**: only a real account or a real server can settle it.
- **Unknown**: no page read says it.
- **Source only**: from a plugin's code, which its documentation doesn't
  say.

Nothing was run against a real runner. The OIDC discovery documents of
CircleCI and Buildkite were fetched on 2026-12-14.

## Why

The recipes run where the code host's own CI runs: GitHub Actions, GitLab
CI, Bitbucket Pipelines, Azure Pipelines, and Gitea and Forgejo Actions.
Each host's script takes three things from that CI's variables, and only
inside it:

- the pull request;
- the branch it goes into;
- its head, and the merge the CI made of it.

For example, `gitea.sh` takes them only where `GITEA_ACTIONS` or
`FORGEJO_ACTIONS` is `true`, and `github.sh` only where `GITHUB_ACTIONS` is.

Many teams build on another runner: Jenkins most of all, then CircleCI,
Buildkite, TeamCity, Google Cloud Build, AWS CodeBuild and Tekton. On those
runners a job must give `PR`, `TARGET_BRANCH` and the host's repository
itself today. If it doesn't, `lib.sh` falls back on defaults, and the
defaults are wrong on the most common runner:

- **Jenkins merges the other way round.** In a multibranch pipeline, the
  GitHub and Gitea branch sources build a pull request's merge on the agent
  (`MergeWithGitSCMExtension`, source only). They check out the pull
  request's head, then run `git merge` of the target's commit into it. The
  merge's first parent is the head, and its second parent is the target.
  That is the reverse of GitHub's `refs/pull/N/merge`.
  - `lib.sh`'s default `TARGET` is `HEAD^1`. Where no CI has said anything
    and HEAD is a merge, it takes that first parent as the CI's own merge
    (`commits`, the `merged=1` branch).
  - On Jenkins, that parent is the pull request's head. The base becomes
    the head itself, and the report shows the target's changes since the
    two branches parted as if the pull request made them.
  - A gate (`FAIL_MISSED`, `FAIL_ON_EXPECTATIONS`) passes or fails on that
    wrong comparison.
- **A runner that makes no merge.** Buildkite by default, and TeamCity and
  CodeBuild for GitHub (to confirm), check out the pull request's head.
  - If that head is a merge its author made, `HEAD^1` is whatever commit
    they chose: the same `merged=1` branch takes it.
  - If the head isn't a merge, a gate is refused. That is correct. With no
    gate, though, the report covers only the head's last commit, and
    nothing says so.

Neither problem is the runner's fault. `lib.sh` knows only the CIs it was
written for. This note adds a small layer that reads each runner's own
variables where they can be trusted, and refuses where they can't. It adds
a template per runner, and tests each against the runner's documented
variables. Jenkins is also tested end to end against a real Jenkins.

Through serve, a job on any of these runners today sends a plain token
(`token_file:`). That token is a long-lived secret kept in the runner. Two
of these runners, CircleCI and Buildkite, issue the job an ID token for an
audience the job chooses. The token names the project or pipeline in a
claim the runner sets, and it is checked by keys the runner publishes.
Serve can take those two the way it takes Bitbucket's
([backtests.md](backtests.md), "As built (step 2)"). The other runners'
tokens name only a machine identity, or nothing serve could pin. They stay
on `token_file:` for now ("Through serve" below).

## The rules a runner's defaults are held to

These are `lib.sh`'s rules, from its header and from `commits`. Every
default below is held to them:

1. **A gate never reports on a commit it didn't read.** A gate here is
   `FAIL_ON_ERROR`, `FAIL_ON_EXPECTATIONS`, `FAIL_NO_EXPECTATION`,
   `FAIL_MISSED`, `FAIL_ROOM`, or `STATUS`.
   - Where the CI names the head (`ci_head`), HEAD must be that head, or
     the merge the CI says it made of it (`ci_merge`). Otherwise the run
     is refused.
   - The status goes on the CI's head, on `STATUS_SHA`, or on HEAD when
     HEAD isn't a merge (`status_on_commit`). It never goes on the target
     or the base.
2. **A target the pull request controls is never used.** `HEAD^1` is the
   target only of a merge the CI says it made (`ci_merged`), or of a
   merge where no CI said anything (the hole above). Otherwise:
   - the CI's branch (`ci_branch`) is used;
   - failing that, a gate is refused.

   Also, `target_ref` refuses a branch name that a tag shares.
   `INCIDENTS`, `IMPACT_FILE` and the expectations are read from the
   target, never from the pull request's commit.
3. **Where a value can't be told safely, the job gives it.** Until it
   does, a gate fails rather than guess.
4. **"From the runner" means a variable the runner sets from the host's
   API or webhook.** It never means something read from the repository's
   files or commits.

   On most runners the pipeline file (`Jenkinsfile`,
   `.circleci/config.yml`, `pipeline.yml`, `buildspec.yml`, `.tekton/`)
   belongs to the pull request, and it can set any variable. That is the
   trust the recipes already ask for ("Pull requests from forks" in the
   recipes' README: "a pull request can change the job itself"). No
   default here widens it. Where a runner takes the pipeline file from the
   target instead (Jenkins, for a pull request it doesn't trust), the
   template relies on that, and says so.

## Lapilli's model, as it is

Reading these in the code is what the design rests on:

- **The host scripts** (`recipes/backtest/github.sh`, `gitlab.sh`,
  `bitbucket.sh`, `azure-devops.sh`, `gitea.sh`):
  - Each one requires its repository and token file
    (`: "${GITHUB_REPO:?...}"`), takes its CI's values only inside its CI,
    defines `host_auth`, `host_me`, `find_comment`, `post_comment`,
    `edit_comment` and `post_status`, then sources `lib.sh` and calls
    `main`.
  - `gitlab.sh` and `azure-devops.sh` take `CI_MERGE_REQUEST_IID` and
    `SYSTEM_PULLREQUEST_*` wherever those are set. `bitbucket.sh` takes
    `BITBUCKET_PR_DESTINATION_BRANCH`.
- **The contract** (`lib.sh`'s header): `ci_head`, `ci_merge`, `ci_base`,
  `ci_branch`, `ci_merges`, `ci_default`, `ci_into`, `ci_queue`,
  `ci_merge_only`, `ci_summary`, `ci_wrong`, `ci_tokens`, `ci_masks`,
  `status_commit` and `status_link`. A host script sets these before
  sourcing `lib.sh`.
- **`lib.sh`'s top-level settings check** starts with
  `case ${PR:-} in '' | *[!0-9]* | 0*) ...`.
  - Next come `host_api`, `KEY` and `STATUS`.
  - Then comes the status's name: `lapilli/backtest (into BRANCH)` where
    `ci_default` and `ci_into` say the branch isn't the default one.
  - Then come `STATUS_SHA` and `STATUS_URL`.
  - The new runner layer goes right before this block. It sets only
    what's still empty, so `PR` and the rest are checked as they always
    are.
- **`commits`**: the `own_parent "$TARGET"` branch is where `HEAD^1` is
  taken or refused.
  - With `ci_merges` and no `ci_branch`, a merge HEAD and a gate are
    refused.
  - With `ci_branch`, the target becomes that branch
    (`TARGET_BRANCH=$ci_branch`). It resolves to
    `refs/remotes/origin/BRANCH`, or else is fetched from `origin`.
- **`in_tree`** runs `RENDER` without the variables CIs keep tokens in, an
  `env -u` list. (Since replaced: it is given an allow-list of the job's
  variables and what `RENDER_ENV` names, and the list is what `RENDER_ENV`
  can't give it.)
- **`through_serve`** and the token block take `LAPILLI_ID_TOKEN`,
  `LAPILLI_SERVE_TOKEN_FILE`, or `LAPILLI_SERVE_AUDIENCE`. The last one
  only for `ci_tokens=actions`.
  - `id_token_audience` reads a token's `aud` without verifying it, and
    refuses to send a Bitbucket token that names only its workspace's
    audience.
- **Serve** (`internal/serve/backtesttrust.go`):
  - A `Trust` entry has an issuer, an audience, an optional `jwks_url` and
    `ci`, and `claims` pins.
  - `knownCIs` gives each CI the claim that names the repository by its
    id, the event claim and its allowed events, the claim that names the
    repository by its name, and the other claims an entry must pin.
  - `check` refuses an entry of an issuer Lapilli doesn't know unless it
    pins `sub` and `event_name` or `pipeline_source`.
  - `defaultAudience` refuses a CI's default audience, a cloud's audience,
    and an audience at the issuer's own origin.
  - `claimName` is `^[A-Za-z_][A-Za-z0-9_.:-]{0,127}$`, so a `/` is
    refused.
- **Token checks** (`internal/signin/ci.go`): `CI.VerifyToken` checks the
  token by keys found through `ISSUER/.well-known/openid-configuration`.
  - Those keys must be at the issuer's own origin unless `JWKS` says
    otherwise.
  - The algorithm must be asymmetric. RSA keys must be between
    `MinRSABits` (2048) and `ciRSAMax` (4096).
  - The token must name one audience (`For`), or one beside the CI's own
    (`ForBeside`). It must have been issued (`iat`) within the last hour
    (`ciMaxAge`).
  - `ClaimString` reads a top-level string or integer claim only. A
    boolean or a nested object can't be pinned.
- **Asking for a backtest** (`internal/serve/backtest.go`):
  - `asker.repository` and `asker.repositoryID` read `knownCIs`.
  - `asker.pullRequest` takes a pull request's number from the token only
    for `github` and `forgejo`. A backtest asked with another CI's token
    replaces no earlier one.
- **The tests**:
  - `cmd/lapilli/backtest_test.go` has `backtestHosts`, `recipeRun`, the
    `commentHost` stand-in, and `withoutCI`, which strips the prefixes
    `GITHUB_`, `GITEA_`, `FORGEJO_`, `GITLAB_`, `CI_`, `BITBUCKET_`,
    `SYSTEM_`, `BUILD_` and others. Under `RECIPE_SH=dash` the recipes run
    under `dash`.
  - `cmd/lapilli/backtestserve_recipe_test.go` has `serveStandIn` and
    `actionsIDTokens`.
  - `test/e2e/backtest.sh` runs Gitea `28.3.0-rootless` and Prometheus
    `v3.5.0` in Docker, both pinned by digest. It runs `gitea.sh` in a
    clone and checks the comment.

## Each runner

Each runner gets the same eight headings:

- **The checkout**: which commit it is, and how a job can tell for sure.
- **The pull request**: the variable that names it.
- **The head**: the variable that names the pull request's head commit.
- **The target**: the variable that names the branch it goes into.
- **The repository**: the variable that names it.
- **Forks**: whether a fork's pull request gets the same variables, or
  none.
- **Who sets them**: whether anything the pull request's author controls
  can set them.
- **What `lib.sh` takes**: what it may take as defaults under the rules
  above.

The template and its test come after all the runners.

### Jenkins (multibranch pipelines)

A multibranch pipeline, or an organization folder, finds pull requests
through a branch source plugin: GitHub Branch Source, Gitea, GitLab Branch
Source, or Bitbucket Branch Source.

**The checkout.** Each branch source discovers pull requests with one of
three strategies. GitHub Branch Source's names are:

- "Merging the pull request with the current target branch revision";
- "The current pull request revision";
- "Both the current pull request revision and the pull request merged with
  the current target branch revision".

GitLab Branch Source names its "merge request" strategies the same way.

Merge strategy (GitHub Branch Source and Gitea, source only):

- They fetch `+refs/pull/N/head:refs/remotes/origin/PR-N`. For a merge they
  also fetch `+refs/heads/TARGET:refs/remotes/origin/TARGET`, unless
  another refspec already fetches it.
- They check out the head, set the author and committer to
  `Jenkins <nobody@nowhere>`, and run `git merge` of the target's hash.
- That hash is the one Jenkins read when it scanned:
  - GitHub's comes from the pull request's base (`getBaseHash`);
  - Gitea's is the target branch's hash.
- The comment in `MergeWithGitSCMExtension` says it does "a regular merge,
  allowing it to fast-forward". So the merge commit's first parent is the
  head and its second is the target.
  - Where the target already contains the head, there is no merge at all:
    HEAD becomes the target's commit.
  - Where the head already contains the target, HEAD stays the head.

The other two plugins (source only, or not read):

- GitLab Branch Source's revision is the pair (target hash, head hash). It
  uses `MergeWithGitSCMExtension` too: **to confirm** (`GitLabSCMBuilder`
  wasn't read).
- Bitbucket Branch Source's user guide documents no strategies: **unknown**.

**How a job can tell.** It can't, for sure:

- No variable names the strategy.
- `BRANCH_NAME` is `PR-N`. `PullRequestSCMHead`'s Javadoc names
  `PR-N-merge` and `PR-N-head` too. In the Gitea and GitLab sources the
  suffixes appear only when both strategies are on, so a job with one
  strategy can't tell which it has from the name.
- A merge authored by `Jenkins <nobody@nowhere>` is probably Jenkins', but
  anyone can write that name into a commit.
- `GIT_COMMIT` is "SHA-1 of the commit used in this build" (git plugin).
  For a merge build it is the merge. Nothing names the head.

**It doesn't need to tell, for the base.** Compare against the target
branch from where the two parted (`git merge-base HEAD
origin/CHANGE_TARGET`). That is right under both strategies:

- Under the merge strategy, the base is the target's scanned commit, which
  the merge contains.
- Under the head strategy, it is the commit where the head left the
  target.

Either way the report is "what the pull request changes onto its target".
`HEAD^1` is never right under the merge strategy.

**The pull request.** `CHANGE_ID`, which Jenkins' multibranch
documentation calls "such as a pull request number". It is set by Branch
API's `BranchNameContributor` for any change request head.

**The head.** No variable.

**The target.** `CHANGE_TARGET`, the branch's name.

**The repository.** For GitHub, Gitea and GitLab there is none beside
`GIT_URL`, the clone URL from the git plugin. Bitbucket Branch Source sets
`BITBUCKET_REPOSITORY`, `BITBUCKET_OWNER`, `BITBUCKET_PROJECT_KEY` and
`BITBUCKET_SERVER_URL`.

Other `CHANGE_*` variables: `CHANGE_BRANCH`, `CHANGE_URL`, `CHANGE_TITLE`,
`CHANGE_AUTHOR*`, and `CHANGE_FORK` (set only for a fork's pull request).

**Forks.** A fork's pull request gets the same variables, plus
`CHANGE_FORK`. Whether it is trusted is a branch source setting.

- GitHub Branch Source's trust classes are "Nobody", "Collaborators",
  "From users with Admin or Write permission" (the default,
  `TrustPermission`), and "Everyone".
- Of a pull request it doesn't trust, Jenkins takes the `Jenkinsfile` from
  the base branch ("Loading trusted files from base branch"). It still
  checks out the fork's code.
- GitLab Branch Source works the same way ("Members", "Trusted Members",
  "Everyone", "Nobody"; "Loading trusted files from target branch"). So
  does Gitea (`getTrustedRevision`, source only).
- Jenkins' advisory of 2026-12-09, SECURITY-3876: GitHub Branch Source
  1988.v87ea_66346560 and earlier "treats pull requests from forks owned by
  the same user or organization as the origin repository as trusted".
  - The fix is 1989.v8b_98b_d4859b_7.
  - The system property
    `org.jenkinsci.plugins.github_branch_source.PullRequestSCMHead.trustForkOwner`
    restores the old behaviour. The template's README asks for the fixed
    version: a `Jenkinsfile` can't check it.

**Who sets them.** The branch source sets them from the host's API when it
scans. A trusted pull request's `Jenkinsfile` is the pull request's own,
and can set or shadow any variable (`environment {}`, `withEnv`). Whether
`environment {}` can override `CHANGE_TARGET` is **unknown**.

The OIDC Provider plugin builds its claims from the build's environment
with a "safer version of `Run#getEnvironment` ... which prevents
overrides". That suggests overrides exist. As above, a pipeline file the
pull request holds is already trusted with the job.

**What `lib.sh` takes** (detected by `JENKINS_URL` and `CHANGE_ID` both
set):

- `PR` ← `CHANGE_ID`.
- `ci_merges=1`: Jenkins says nothing of a merge it made, so `HEAD^1` of a
  merge is never taken.
- `ci_branch` and `ci_into` ← `CHANGE_TARGET`. Then the base is the
  merge-base with `origin/CHANGE_TARGET` under either strategy.
- No `ci_head`, and no `status_commit`.
- With `STATUS` and no `STATUS_SHA`, the run is refused at the settings
  check ("Jenkins doesn't say the pull request's head commit: give
  STATUS_SHA, or gate on the build's own status").
  - Today's rule would put the status on HEAD where HEAD isn't a merge.
    Under the merge strategy, a fast-forward makes HEAD the target's
    commit, and the rule would put the status there.
- `CHANGE_FORK` set, with a gate or `STATUS`: refused. The template skips
  forks before this point.

The target branch must be in the clone:

- The merge strategy fetches it.
- The head strategy fetches only the head. Then `lib.sh` fetches
  `refs/heads/CHANGE_TARGET` from `origin`, which needs credentials that a
  Jenkins checkout doesn't leave in the clone (to confirm).
- The template's README says: use the merge strategy, or add the "Specify
  ref specs" trait with `+refs/heads/*:refs/remotes/@{remote}/*`. Whether
  that trait's refspec is added to a pull request's fetch is **to
  confirm**: `GitHubSCMBuilder`'s "unless another refspec already fetches
  it" suggests it is.

### CircleCI

**The checkout.** `CIRCLE_SHA1` is "The SHA1 hash of the last commit of
the current build". Whether `checkout` gives a pull request's head or a
merge is **unknown**. CircleCI builds pushes to branches. A pull request
event exists only for GitHub App pipelines.

**The pull request.**

- `CIRCLE_PULL_REQUEST` is "The URL of the associated pull request. If
  there are multiple associated pull requests, one URL is randomly
  chosen."
- `CIRCLE_PULL_REQUESTS` is a comma-separated list of them.
- `CIRCLE_PR_NUMBER` is "Only available on forked PRs".
- GitHub App and GitHub Enterprise Server pipelines have the pipeline
  values `pipeline.event.github.pull_request.number`, `.base.ref` ("The
  name of the base (or target) branch of the pull request") and
  `.head.sha`. Each is "Only populated for pull request events". They are
  put into the config when it is compiled.

**The head.** `.head.sha` for GitHub App pipelines. `CIRCLE_SHA1`
otherwise.

**The target.** `.base.ref` for GitHub App pipelines. Otherwise no
variable.

**The repository.** `CIRCLE_PROJECT_USERNAME` and
`CIRCLE_PROJECT_REPONAME`.

**Forks.** Forks aren't built unless the project says so, and get no
secrets unless "Pass secrets to builds from forked pull requests" is on.
An OIDC token is made for a forked build only with that setting.

**Who sets them.** The config is the branch's own. Whether `environment:`
can override a built-in variable is **unknown**: the variables page says
only "You cannot use a built-in environment variable to define another
environment variable".

**What `lib.sh` takes** (detected by `CIRCLECI=true`):

- `ci_merges=1`.
- `ci_head` and `status_commit` ← `CIRCLE_SHA1`, if it is a full hash. If
  the checkout isn't that commit, a gate is refused, which fails safe.
- Not the pull request: one of several is chosen at random, and a branch
  with two pull requests into two targets would be judged against
  whichever came up.
- Not the target: there is no variable.

The template puts the GitHub App's pipeline values into `PR` and
`TARGET_BRANCH`, which makes them the job's values. `.head.sha` goes to
`STATUS_SHA` only beside `STATUS`, shown commented out: `lib.sh` refuses
`STATUS_SHA` alone. A
project without a GitHub App trigger gives `PR` and `TARGET_BRANCH`
itself, or gets no backtest. `PR` is required, and with no target a gate
is refused.

### Buildkite

**The checkout.** Buildkite's GitHub page says builds of pull requests run
"against the head commit of the pull request branch"
(`refs/pull/<N>/head`).

- A private-preview option checks out `refs/pull/N/merge` instead. It sets
  `BUILDKITE_PULL_REQUEST_USING_MERGE_REFSPEC=true` and
  `BUILDKITE_PULL_REQUEST_HEAD_COMMIT`.
- So a job can tell which commit it has: the variable says so.

**The pull request.** `BUILDKITE_PULL_REQUEST` is "The number of the pull
request or `false` if not a pull request".

**The head.** `BUILDKITE_COMMIT` is the build's commit, "resolved after
checkout" when it was given as a name such as `HEAD`. Under the merge
refspec, use `BUILDKITE_PULL_REQUEST_HEAD_COMMIT`.

**The target.** `BUILDKITE_PULL_REQUEST_BASE_BRANCH`.

**The repository.** `BUILDKITE_REPO`, the pipeline's clone URL.
`BUILDKITE_PULL_REQUEST_REPO` is the pull request's.
`BUILDKITE_SOURCE` says how the build was started: `webhook`, `api`, `ui`,
`trigger_job` or `schedule`.

**Forks.** Builds of forks need "Build pull requests from third-party
forked repositories", and Buildkite warns that "Fork code can modify
pipeline scripts and access credentials". A fork's pull request gets the
same variables, its `BUILDKITE_PULL_REQUEST_REPO` the fork's URL.

**Who sets them.** For a webhook build, Buildkite sets them from GitHub's
event. The REST API's "create a build" takes `pull_request_id`,
`pull_request_base_branch`, `pull_request_repository` and `env`. So does
the UI's "New Build". Anyone allowed to start builds can say any pull
request is any commit, and that person is trusted with the pipeline. The
environment variables page names no protected variable among these. It
says only that `BUILDKITE_IGNORED_ENV` lists "environment variables that
have been set in your pipeline that are protected".

**What `lib.sh` takes** (detected by `BUILDKITE=true` with
`BUILDKITE_PULL_REQUEST` a number):

- `PR` ← `BUILDKITE_PULL_REQUEST`.
- `ci_merges=1`.
- `ci_branch` and `ci_into` ← `BUILDKITE_PULL_REQUEST_BASE_BRANCH`.
- `ci_head` and `status_commit` ← `BUILDKITE_COMMIT`, when it is a full
  hash and the merge refspec is off.
- Under the merge refspec, no head is taken. Whether `BUILDKITE_COMMIT`
  is then the merge is **unknown**, and a head with no merge would refuse
  every gate.
  - The base is the target branch from where they parted, as on Jenkins.
  - `STATUS` needs `STATUS_SHA`. A job that turns `STATUS` on gives
    `BUILDKITE_PULL_REQUEST_HEAD_COMMIT` there (the template shows it,
    commented out). `status_on_commit` accepts it only as a parent of
    HEAD.

### TeamCity

**The checkout.** The Pull Requests build feature fetches each host's own
pull request ref:

- GitHub: `refs/pull/*/head`, the head;
- GitLab: `refs/merge-requests/*/head`, the head;
- Azure DevOps: `refs/pull/*/merge`, Azure's merge;
- Bitbucket Cloud: the source branches, and forks aren't supported;
- Gitea: not stated.

**The pull request, the target.** These are configuration parameters, not
environment variables: `teamcity.pullRequest.number`,
`teamcity.pullRequest.target.branch`, `teamcity.pullRequest.source.branch`
(set only when the source is the same repository, so a fork leaves it
empty), and `teamcity.pullRequest.title`.

**The head.** `build.vcs.number` is "The latest VCS revision included in
the build" for the configuration's one VCS root.

**The repository.** None read.

**Forks.** The "By authors" filter, for GitHub, limits which pull
requests are built. Settings changes from a pull request (`.teamcity`)
apply under "Untrusted Builds" rules.

**Who sets them.** TeamCity, from the host. A versioned settings change in
the pull request can change the build.

**What `lib.sh` takes** (detected by `TEAMCITY_VERSION`, which "can be
used to determine if the build runs within TeamCity"): `ci_merges=1`
alone. Nothing else is an environment variable.

The Kotlin DSL build passes `%teamcity.pullRequest.number%` and
`%teamcity.pullRequest.target.branch%` as the parameters `env.PR` and
`env.TARGET_BRANCH`, never in the script's text, where TeamCity would
write a branch's name into the shell.
For a job that turns `STATUS` on, the template shows `%build.vcs.number%`
as `STATUS_SHA`, commented out: `lib.sh` refuses `STATUS_SHA` without
`STATUS`. Under Azure DevOps' merge ref, HEAD is a merge and that revision
is the merge. `status_on_commit` would take it, since it is HEAD, but the
host shows a pull request's status on the head, not on that merge, so a
status set there is never seen. The README says to leave `STATUS` off
there.

### Google Cloud Build

**The checkout.** "Cloud Build performs a shallow clone ... only the
single commit". The documented fix is `git fetch --unshallow`. Whether
`COMMIT_SHA` is the head or a merge for a pull request trigger is
**unknown**.

**The pull request, the target, the head, the repository.** These are
substitutions, not environment variables: `_PR_NUMBER`, `_BASE_BRANCH`,
`_HEAD_BRANCH`, `_HEAD_REPO_URL`, `COMMIT_SHA`, `REPO_NAME`,
`REPO_FULL_NAME` and `BRANCH_NAME`. A step sees them only through `env:`
or its arguments.

**Forks.** Comment control (`/gcbrun`) builds an outside contributor's
pull request only once an owner or collaborator comments.

**Who sets them.** The trigger, from the event. `gcloud builds submit
--substitutions` by someone with build rights. Whether a trigger's own
user-defined substitutions can shadow `_PR_NUMBER` is **unknown**.

**What `lib.sh` takes.** Nothing: there is nothing to detect. The
template passes `PR=$_PR_NUMBER` and `TARGET_BRANCH=$_BASE_BRANCH`, runs
`git fetch --unshallow` first, and leaves `STATUS` off until the checkout
is confirmed. Whether the clone's `origin` can fetch the target branch of
a private repository is **to confirm**.

### AWS CodeBuild

**The checkout.** For a pull request webhook, `CODEBUILD_SOURCE_VERSION`
is `pr/N`. `CODEBUILD_RESOLVED_SOURCE_VERSION` "contains the commit ID".
Whether a pull request build checks out the head or a merge is **unknown**:
neither the webhook pages nor the pull request sample say.

**The pull request.** `CODEBUILD_WEBHOOK_TRIGGER` is `pr/N`.

**The target.** `CODEBUILD_WEBHOOK_BASE_REF`, "For a pull request, this
is the branch reference" (`refs/heads/NAME`). `CODEBUILD_WEBHOOK_HEAD_REF`
is the head's ref.

**The repository.** `CODEBUILD_SOURCE_REPO_URL`. AWS says "environment
variables that start with `CODEBUILD_` are for CodeBuild internal use",
except the ones it lists. These are among the listed ones.

**Forks.** A fork's pull request builds with the fork's buildspec and
scripts, the project's role and its secrets, unless the project's pull
request build policy holds it. AWS's
[Pull request comment approval](https://docs.aws.amazon.com/codebuild/latest/userguide/pull-request-build-policy.html)
documents `PullRequestBuildPolicy.requiresCommentApproval` (`DISABLED`,
`FORK_PULL_REQUESTS`, `ALL_PULL_REQUESTS`) and `approverRoles`, and says it
is on by default for newly created projects. The README asks for
`FORK_PULL_REQUESTS` or `ALL_PULL_REQUESTS`, approved by `GITHUB_ADMIN`,
`GITHUB_MAINTAIN` or `GITHUB_WRITE`. An `ACTOR_ACCOUNT_ID` webhook filter is
a regular expression; that one in use be anchored, `^(id1|id2)$`, is this
project's advice, not something AWS's pages say.

**Who sets them.** CodeBuild, from the webhook. The buildspec is the
source's own, unless it is kept in the project; keeping it there doesn't
keep a fork out, since it runs the checkout's `ci/backtest/` scripts.

**What `lib.sh` takes** (detected by `CODEBUILD_BUILD_ID` with
`CODEBUILD_WEBHOOK_TRIGGER` of the form `pr/N`):

- `PR` ← `N`.
- `ci_merges=1`.
- `ci_branch` and `ci_into` ← `CODEBUILD_WEBHOOK_BASE_REF` without
  `refs/heads/`. A ref that isn't `refs/heads/...` gives none.
- No head: the resolved version is the checkout itself, so it can't be
  checked against anything.

The status follows `lib.sh`'s rule: HEAD where it isn't a merge, and
`STATUS_SHA` otherwise.

### Tekton

Tekton has no pull request of its own. Something outside the Task decides
what to run with which parameters: Pipelines-as-Code (PaC), or Triggers.

**The checkout.** It is whatever the PipelineRun's clone Task fetched.
PaC's `{{ revision }}` is the "full SHA of the commit", the head of the
event.

**The pull request, the target, the head, the repository.** PaC fills in
`{{ pull_request_number }}`, `{{ target_branch }}`, `{{ source_branch }}`,
`{{ revision }}`, `{{ repo_url }}`, `{{ source_url }}`, `{{ sender }}` and
`{{ event_type }}`. With Triggers, a TriggerBinding takes
`$(body.pull_request.number)` and the like from the webhook. GitHub's
interceptor checks the webhook's secret only when `secretRef` is given.

**Forks.** PaC runs a pull request whose author its access rules allow
(owner, collaborator, member, `OWNERS`), or once someone allowed comments
`/ok-to-test`.

**Who sets them.** PaC takes the PipelineRun from the event's repository,
which is the pull request's `.tekton/`, unless the Repository resource
asks for default-branch provenance. With Triggers, values come from the
webhook's body, so an unchecked webhook lets anyone set them.

**What `lib.sh` takes.** Nothing. The Task takes `pr` and
`target-branch` as parameters and gives them as `PR` and `TARGET_BRANCH`.
A `head` parameter (`{{ revision }}`) becomes `STATUS_SHA` only where the
Task's `status` parameter turns `STATUS` on.

### The runners side by side

| Runner | Detected by | `PR` | Target (`ci_branch`) | Head (`ci_head`) | HEAD^1 of a merge |
|---|---|---|---|---|---|
| Jenkins | `JENKINS_URL` + `CHANGE_ID` | `CHANGE_ID` | `CHANGE_TARGET` | none (`STATUS` needs `STATUS_SHA`) | never (`ci_merges`) |
| Buildkite | `BUILDKITE=true` + `BUILDKITE_PULL_REQUEST` | `BUILDKITE_PULL_REQUEST` | `..._BASE_BRANCH` | `BUILDKITE_COMMIT` (not under the merge refspec) | never |
| CircleCI | `CIRCLECI=true` | the job's | the job's | `CIRCLE_SHA1` | never |
| CodeBuild | `CODEBUILD_BUILD_ID` + `pr/N` | `N` | `..._WEBHOOK_BASE_REF` | none | never |
| TeamCity | `TEAMCITY_VERSION` | the job's | the job's | none | never |
| Cloud Build | (nothing) | the job's | the job's | none | as today |
| Tekton | (nothing) | the job's | the job's | none | as today |

"As today" means `lib.sh`'s generic path. Cloud Build's and Tekton's
templates always give `TARGET_BRANCH`, so the hole isn't reached.

## The runner layer in `lib.sh`

One new function, `runner_defaults`. `lib.sh` calls it once, on a new line
right before the settings check (`case ${PR:-} in`). No existing function
changes. It does nothing where any of `ci_head`, `ci_merge`, `ci_base`,
`ci_branch`, `ci_merges` or `ci_queue` is already set: a host script set
those inside its own CI, and that CI's word stands. It finds at most one
runner, by the variables in the table, in this order: Jenkins, Buildkite,
CircleCI, CodeBuild, TeamCity. It then:

- **Fills only what is empty.**
  - `PR`, if the runner names it.
  - The contract's `ci_merges`, `ci_branch`, `ci_into`, `ci_head` and
    `status_commit`.
  - It never sets `TARGET`, `TARGET_BRANCH` or `ci_base`. The target
    comes through `ci_branch`, so a job's own `TARGET` stays the job's,
    as `commits` already treats it.
- **Checks what it takes.**
  - A number for `PR`, as the settings check does.
  - A full hash, in lowercase hex, for a head (`full_hash`).
  - A branch name of letters, digits and `. _ / -`, 255 at most, for a
    target. Anything else leaves the value empty, and says so.
  - It never evaluates a value: no `eval`, and every value is quoted.
- **Refuses** with a gate or `STATUS`:
  - `CHANGE_FORK` on Jenkins;
  - `BUILDKITE_PULL_REQUEST_REPO` other than `BUILDKITE_REPO` on
    Buildkite, or either unreadable. The two write one repository
    differently: Buildkite's environment-variables page, read on
    2026-12-14, shows `git://github.com/acme-inc/my-project.git` for the
    pull request's and `git@github.com:acme-inc/my-project.git` for the
    pipeline's. So they are compared as host and path, with the scheme,
    user, ssh port, trailing `/` and `.git` dropped and the host alone
    lowercased: a path that differs only in case is refused. A refusal
    names the two as compared, never as given, so a password in a URL
    doesn't reach the log;
  - a forked CircleCI build (`CIRCLE_PR_NUMBER` set).

  A fork's pull request is never backtested with the job's credentials.
  The README has said so since the first recipe, and here the runner says
  which is a fork. Without a gate it says so and goes on, as `lib.sh` does
  for other warnings: the template skips forks before this.
- **Refuses `STATUS` without `STATUS_SHA`** on Jenkins, which names no
  head.
- **Says what it took**, on one line in the job's log: "Jenkins: pull
  request 7 into main, compared from where they parted".

Two edits to existing lists, both small:

- `in_tree`'s `env -u` gains the runners' token variables:
  `CIRCLE_OIDC_TOKEN`, `CIRCLE_OIDC_TOKEN_V2` and `CIRCLE_OIDC_TOKEN_V3`
  (whose default audience is the organization's, which others trust), and
  `BUILDKITE_AGENT_ACCESS_TOKEN` (with which anything in the job can ask
  the agent for an ID token for any audience). `RENDER` runs without them.
  (Built with more, and as defence in depth only: see "As built".)
- `cmd/lapilli/backtest_test.go`'s `withoutCI` gains `JENKINS_`,
  `CHANGE_`, `BRANCH_NAME`, `CIRCLE`, `BUILDKITE`, `CODEBUILD_` and
  `TEAMCITY_VERSION`. Then the tests don't find the runner they run in.

The defaults change what a Jenkins job does today if it gives no target.
Such a job compares a merge against its own head under the merge
strategy. With the layer, it compares against `CHANGE_TARGET`. That is a
fix, and the CHANGELOG says so under Fixed (open question 1).

## Templates

One directory per runner, `recipes/backtest/ci/RUNNER/`, each with the
file the runner reads and a short README:

| Runner | File | Host script | Token from |
|---|---|---|---|
| Jenkins | `jenkins/Jenkinsfile` | any (the example: `gitea.sh`, then `github.sh`) | a file credential: `withCredentials([file(credentialsId: ..., variable: 'GITEA_TOKEN_FILE')])` |
| CircleCI | `circleci/config.yml` (goes at `.circleci/config.yml`) | `github.sh` | a context's variable written to a file made with `command -p mktemp` under `umask 077`, then `unset` |
| Buildkite | `buildkite/pipeline.yml` | `github.sh` | the agent's secrets, into a file (`buildkite-agent secret get`; its page wasn't read: **to confirm**) |
| TeamCity | `teamcity/settings.kts` (a Kotlin DSL `script` step) | `github.sh` | a password parameter given as an environment variable, written to a file in the step |
| Cloud Build | `cloudbuild/cloudbuild.yaml` | `github.sh` | Secret Manager through `availableSecrets` and `secretEnv`, into a file (that page wasn't read: **to confirm**) |
| CodeBuild | `codebuild/buildspec.yml` | `github.sh` | `env: secrets-manager:` into a file (that page wasn't read: **to confirm**) |
| Tekton | `tekton/task.yaml` | `github.sh` | a Secret mounted as a volume: a file, never an environment variable |

Every template:

- **Runs the three recipe files** (`lib.sh`, `safe-path.sh` and the host's
  script) from `ci/backtest/` in the repository, at the tag of the release
  it installs, as the README's "In each CI" says. It runs them by
  `/bin/sh`'s path.
- **Skips forks first**, by the runner's own mark:
  - Jenkins: `when { allOf { changeRequest(); expression { !env.CHANGE_FORK } } }`;
  - Buildkite: the step's condition, `build.pull_request.id != null &&
    build.pull_request.repository.fork != true`, Buildkite's own flag (its
    conditionals page, read on 2026-12-14). Not the two URLs compared as
    text, which differ for one repository: that would skip every pull
    request and leave the step green;
  - CircleCI: `CIRCLE_PR_NUMBER` empty.

  The README says what really keeps forks out: the runner's own setting,
  since a pull request can change its pipeline file.
- **Gives the host's repository** as a fixed value (`GITHUB_REPO:
  example/monitoring`), never parsed from a clone URL.
  - The pipeline file belongs to one repository.
  - A URL's owner and name are parsed differently on each host: GitLab's
    subgroups, a server's path.
- **Gives `TARGET_BRANCH`** wherever the runner names it.
- **Doesn't set `STATUS`.** The gate is the job's own result, which the
  runner reports on the head as its own status (GitHub Branch Source's
  notifications, Buildkite's and CircleCI's GitHub checks). What these
  name their statuses is **to confirm** per runner.

  `lapilli/backtest (into BRANCH)` exists because a status can't say
  which target it was judged against. A runner's own status name says no
  target either. That is the runner's limit, not Lapilli's, and the
  README says so.
- **Writes credentials in single-quoted shell (Jenkins).** A Groovy
  string with `${}` would put the secret in the command line Jenkins logs.
  Jenkins' own documentation warns about this.

The Jenkins template, shortened:

```groovy
// Backtests the alert rules a pull request changes, in a multibranch
// pipeline (GitHub, Gitea, GitLab or Bitbucket branch source):
// recipes/backtest/ci/jenkins/README.md.
pipeline {
  agent any
  environment {
    LAPILLI_VERSION = 'v0.76.2'
    PATHS = 'alerts'
    INCIDENTS = 'incidents.yaml'
    GITEA_API = 'https://git.example.com/api/v1'
    GITEA_REPO = 'example/monitoring'
  }
  stages {
    stage('Backtest the alert rules') {
      when { allOf { changeRequest(); expression { !env.CHANGE_FORK } } }
      steps {
        withCredentials([file(credentialsId: 'backtest-token', variable: 'GITEA_TOKEN_FILE')]) {
          sh '/bin/sh ci/backtest/gitea.sh --prometheus "$PROMETHEUS_URL" --since 14d'
        }
      }
    }
  }
}
```

`lib.sh` takes `PR` and the target from `CHANGE_ID` and `CHANGE_TARGET`.
The template's README says which branch source settings it expects:

- the merge strategy, or the refspec trait;
- trust "From users with Admin or Write permission" or narrower;
- GitHub Branch Source 1989.v8b_98b_d4859b_7 or later.

## Through serve without a long-lived secret

What each runner's ID token is, read on 2026-12-14:

| Runner | Issuer | Discovery and keys | Audience | Names the project by | Pull request in it | Lifetime |
|---|---|---|---|---|---|---|
| CircleCI | `https://oidc.circleci.com/org/ORG_ID` (one per organization) | `ISSUER/.well-known/openid-configuration` (fetched); keys `ISSUER/.well-known/jwks-pub.json`, same origin; RS256 | `circleci run oidc get --claims '{"aud":"..."}'` ("Only the `aud` claim is customizable"); `CIRCLE_OIDC_TOKEN`'s default is the organization ID | `oidc.circleci.com/project-id`, `oidc.circleci.com/org-id` (UUIDs) | no | `exp` one hour after it is issued |
| Buildkite | `https://agent.buildkite.com`, the same for every organization | `.../.well-known/openid-configuration` (fetched); keys `.../.well-known/jwks`, same origin; RS256 | `buildkite-agent oidc request-token --audience ...` | `organization_id`, `pipeline_id` (and slugs); `build_source` | no (`build_branch`, `build_commit`) | 5 minutes by default (`--lifetime`) |
| Jenkins (OIDC Provider plugin) | `ROOT_URL/oidc`, or a folder's `ROOT_URL/oidc/job/FOLDER` (source only) | `ISSUER/.well-known/openid-configuration`, keys `ISSUER/jwks`, served anonymously; RS256, 2048 bits, one key per credential, `kid` its id | fixed per credential, not per request | `sub` = `${JOB_URL}`, a pull request's own job by default; claim templates from the build's environment | only through a template (`${CHANGE_ID}`) | 3600 s by default |
| Google Cloud Build | `https://accounts.google.com` | keys `https://www.googleapis.com/oauth2/v3/certs`, another origin (`jwks_url:`) | the metadata server's `identity?audience=` | the service account alone (`sub`, `email`) | no | an hour |
| AWS CodeBuild | `https://ID.tokens.sts.global.api.aws` (outbound identity federation) | `ISSUER/.well-known/openid-configuration`, keys `ISSUER/.well-known/jwks.json`; ES384 or RS256 | `sts:GetWebIdentityToken`, 1 to 10 audiences | the role (`sub`, its ARN); the account in a namespaced claim | no | 60 to 3600 s, 300 by default |
| Tekton (Kubernetes) | the cluster's (GKE: `https://container.googleapis.com/v1/projects/P/locations/L/clusters/C`; EKS: `https://oidc.eks.REGION.amazonaws.com/id/ID`) | `ISSUER/.well-known/openid-configuration`; keys at its `jwks_uri` (`/openid/v1/jwks` on a cluster's own API server); anonymous access granted by the cluster's admin | a projected volume's `audience` | `sub` = `system:serviceaccount:NS:NAME`; nested `kubernetes.io` | no | `expirationSeconds`, 600 at least, renewed by the kubelet |
| TeamCity | JetBrains' own plugin: its post wasn't readable (**unknown**). A community plugin serves the root URL's discovery and `/.well-known/jwks.json` | | fixed per build feature | `sub` = `project:ID:build_type:ID` | no | |

**Clean for step 1: CircleCI and Buildkite.** Each names the project in a
claim the runner sets, has a pinned issuer whose keys are at its own
origin, lets the job choose the audience, and is the issuer's own:

- **`ci: buildkite`.**
  - `knownCIs["buildkite"]`: the repository id claim is `pipeline_id`,
    with `organization_id` in `also`. The issuer is shared by every
    organization, so without `organization_id` another organization's
    pipeline could match. The repository name claim is `pipeline_slug`.
  - The event claim is `build_source`, with events `webhook`, `ui` and
    `api`. Never `schedule`, which no person asks for, and never
    `trigger_job`, a build any pipeline of the organization can start
    (open question 7).
  - `ciOf("https://agent.buildkite.com")` returns `buildkite`.
  - A pipeline is pinned, not a repository: a pipeline's repository can
    be changed by whoever may edit the pipeline. The README says so.
- **`ci: circleci`.**
  - `knownCIs["circleci"]`: the repository id claim is
    `oidc.circleci.com/project-id`, with `oidc.circleci.com/org-id` in
    `also`. There is no event claim.
  - The issuer must match
    `^https://oidc\.circleci\.com/org/[0-9a-f-]{36}$`, and `ciOf` returns
    `circleci` for it.
  - `claimName` gains `/`, so a claim name can be written as the token
    writes it (open question 5).
  - Kind-specific checks in `who`:
    - A token whose `oidc.circleci.com/ssh-rerun` is JSON `true` is
      refused: someone opened a shell in the job. `ClaimString` can't
      read a boolean, so this is a check of its own.
    - An entry whose audience is a bare UUID is refused by
      `defaultAudience`, since a UUID is the shape of an organization's
      default audience.
  - The repository name, for the Run history, is the project ID. V3
    tokens drop `vcs-origin`.
- **The trust entries.** Each is written as Bitbucket's is (the UUIDs
  below are made up):

  ```yaml
  - name: monitoring-buildkite
    issuer: https://agent.buildkite.com
    ci: buildkite
    audience: https://lapilli-ci.example.com
    claims:
      organization_id: 00000000-0000-4000-8000-000000000001
      pipeline_id: 00000000-0000-4000-8000-000000000002
      build_source: webhook
  - name: monitoring-circleci
    issuer: https://oidc.circleci.com/org/00000000-0000-4000-8000-000000000003
    ci: circleci
    audience: https://lapilli-ci.example.com
    claims:
      oidc.circleci.com/org-id: 00000000-0000-4000-8000-000000000003
      oidc.circleci.com/project-id: 00000000-0000-4000-8000-000000000004
  ```

  `signin.CI` checks each token's signature, issuer, single audience
  (`For`), `exp`, `nbf` and `iat` within the hour, as for the CIs taken
  today. `who` then holds the claims to the pins, and the backtest gets
  the entry's `days` and `hourly`, as a GitHub job's does.
- **`lib.sh`.**
  - A new function, beside `id_token_audience`'s Bitbucket case, refuses
    to send a `LAPILLI_ID_TOKEN` whose only audience is a bare UUID.
    That is CircleCI's default, which other services trust.
  - The templates ask for the token themselves:
    - `LAPILLI_ID_TOKEN=$(buildkite-agent oidc request-token --audience
      "$LAPILLI_SERVE")`, which the agent redacts from the log from
      3.104.0;
    - `LAPILLI_ID_TOKEN=$(circleci run oidc get --claims ...)`.

    `LAPILLI_SERVE_AUDIENCE` stays for `ci_tokens=actions` alone.
- **What keeps forks out.** Neither runner's token says "fork":
  - a fork's build runs in the same project or pipeline, with the same
    claims;
  - CircleCI gives a fork's build a token only with "Pass secrets to
    builds from forked pull requests";
  - Buildkite builds forks only with "Build pull requests from
    third-party forked repositories".

  Keep both off, as the README says of GitHub's "Send write tokens to
  workflows from pull requests" ([backtests.md](backtests.md),
  "Forks").
- **No pull request in the token.** `asker.pullRequest` stays
  GitHub's and Forgejo's: a newer commit's backtest from these runners
  doesn't replace a waiting one. It waits behind it, three per entry at
  most, as GitLab's do.

**Not clean yet:**

- **Jenkins.** `sub` is each pull request's own job URL, so no pin holds
  across pull requests, and no default claim names the repository.
  - A folder's issuer (`.../oidc/job/FOLDER`) with a credential kept in
    that folder does say "a job in this folder". A claim template could
    add `${CHANGE_TARGET}` from the override-safe environment.
  - Both are source only. The audience is per credential. The issuer
    must be served anonymously to serve.
  - Jenkins' advisory SECURITY-3574 (2025-05-14) was this plugin's
    "Insufficient validation of claims".
  - A later step, after a real Jenkins shows a folder credential's token.
- **Google Cloud Build, AWS CodeBuild, Tekton on Kubernetes.** These name
  an identity (a service account, a role, a Kubernetes service account),
  not a repository or a build. Anything that can act as that identity
  gets a token for any audience:
  - for Google, another build, another service, or whoever may
    impersonate it;
  - for AWS, whatever may take the role;
  - for Kubernetes, whoever may create a pod with the service account in
    its namespace, or request its token.

  None says an event. `check` refuses them today unless `sub` and
  `event_name` or `pipeline_source` are pinned. A `ci:` kind for
  identity tokens, with `sub` pinned exactly and the identity kept for
  the backtest alone, could take all three together (open question 4).
  That is a later step. Taking one cloud's and not the others' is what
  the project doesn't do. Kubernetes' token is the cleanest of the
  three: the service account is local to a namespace, and the kubelet
  renews the token, so `iat` stays under `ciMaxAge` with
  `expirationSeconds: 600`.
- **TeamCity.** JetBrains' own OIDC post (2026-09) couldn't be read. The
  community plugin's audience is per build feature, and its `sub` names
  the build configuration. It stays on `token_file:` until JetBrains'
  documentation is read.

## Cost: requests and memory

The backtest itself is unchanged on every runner:

- `lapilli verdict --compare` asks the history what it asks today, at
  the job's rate.
- Through serve, the lane's queue and share apply
  ([backtests.md](backtests.md), "Queueing and limits" and "What it
  costs"): 160 requests for ten rules over 7 days at a 1-minute step.

What a runner adds:

- **The host's API, per run.** The same calls as in the host's own CI:
  - `GET /user` once;
  - the comments, 100 a page, 50 pages at most (`github.sh`'s
    `find_comment`), usually one;
  - one `POST` or `PATCH`.

  That is about 3 requests, and 2 more for a status where the job sets
  one. GitHub's documented limits:
  - 5,000 requests an hour for a personal token or a GitHub App
    installation (`GITHUB_TOKEN` doesn't exist outside Actions);
  - "no more than 80 content-generating requests per minute and no more
    than 500 content-generating requests per hour".

  At 100 pushes an hour to pull requests that touch rules, that is about
  300 requests and 100 content-generating ones: under both limits. The
  hourly secondary limit is the one a busy monorepo meets first, at 500
  runs an hour, and the job then fails to comment, as on Actions today.
- **The runner's own API.**
  - Buildkite and CircleCI: one ID token request per job. No limit is
    documented for either. Buildkite's REST API limit, "200 requests per
    minute for each organization", is for the REST API, which the
    recipes don't call.
  - Jenkins, TeamCity, Cloud Build, CodeBuild and Tekton: none.
- **Serve.** One more issuer per runner taken. Discovery and keys are
  asked as `signin.CI` asks any issuer: once, again when a token names a
  key it hasn't seen, and no more than once a minute after a failure
  (`ciDiscoverRetry`).
- **Memory.** The layer is a few shell variables. `lapilli verdict`'s
  memory is as today. The Jenkins end-to-end test adds a JVM, capped with
  `-Xmx768m`, to the Gitea and Prometheus that `test/e2e/backtest.sh`
  already runs. That is under 2 GiB on a hosted runner.

## Bounds and security

- **Values from the runner are untrusted text.**
  - `PR` must be digits with no leading zero.
  - A head is a full hash in lowercase hex.
  - A branch is letters, digits and `. _ / -`, 255 at most.
  - A Jenkins `CHANGE_TARGET` that names a tag is refused by
    `target_ref`, as now.
  - Nothing is evaluated. Every value is quoted in `sh`, and run under
    `sh` and `dash`.
- **Tokens only from files**, never in an argument, a log or an error.
  - The host's token is a file, made by the runner (Jenkins' file
    credential, a Kubernetes Secret volume) or by the template with
    `command -p mktemp` under `umask 077`.
  - An ID token is in `LAPILLI_ID_TOKEN`, an environment variable as
    today. `lib.sh` moves it into a variable of its own and unsets it
    before running anything.
  - `circleci run oidc get` prints the token to stdout, and CircleCI says
    tokens "can be printed with no masking". So the template captures it
    in a variable, never echoes it, and never uses `set -x`.
- **https only**, or loopback for tests. That holds for the host's API,
  serve's URL, and an issuer (`issuerURL`).
- **Forks.** The template skips them, `runner_defaults` refuses them with
  a gate, and the README names the runner's own setting that keeps their
  builds from the job's secrets. A runner that runs a fork's pipeline
  file (Buildkite with fork builds on) can skip all of these, which is
  why the setting is what matters.
- **What a pull request's author controls.** Two things:
  - The pipeline file, on every runner but Jenkins' untrusted pull
    requests and Tekton with default-branch provenance. It is trusted
    with the job, as today.
  - The branch the pull request goes into, as on every host. A status
    doesn't name it (the runner's own status names no target), so a
    required status could be met by the same head opened again into
    another branch. The README says so, and it is one reason the
    templates leave `STATUS` to the job.
- **An ID token for serve can be minted by anything in the job.** On
  Buildkite that includes `RENDER`, through the agent's token, unless
  `in_tree` hides `BUILDKITE_AGENT_ACCESS_TOKEN` (it will). Such a token
  only asks serve for what the job asks it anyway.
- **An attacker's look**, to do in step 1's review:
  - a branch source that leaves `CHANGE_TARGET` empty for a pull request;
  - a Jenkins merge that fast-forwards;
  - Buildkite's merge refspec with a conflict;
  - a forged `Jenkins <nobody@nowhere>` merge in a pull request;
  - a CircleCI token from an SSH rerun;
  - a Buildkite token from another organization's pipeline with the same
    slug.

## What stays out

- **The runner's own API.** The recipes don't ask Jenkins, CircleCI or
  Buildkite which pull request a build is for. A runner's variables say
  it, or the job does.
- **A pull request's head on Jenkins.** It would come from a plugin that
  says it (the Pipeline GitHub plugin's `pullRequest`), or from the
  host's API, by number. The job gives `STATUS_SHA` instead.
- **CircleCI without a GitHub App.** No variable names the one pull
  request or its target, so there are no defaults.
- **A release asset holding the recipes.** That would let a template run
  `lib.sh` that a pull request can't change, where the pipeline file
  comes from the target (Jenkins' untrusted pull requests, Tekton's
  provenance). It would be a `recipes-vX.Y.Z.tar.gz` in `SHA256SUMS` and
  the Sigstore bundle. That is a release change: later (open question 6).
- **Identity-only tokens and Jenkins' OIDC.** Later (above).
- **GitHub check runs**, as for every host
  ([pr-backtests.md](../pr-backtests.md)).

## Where the sibling notes meet this one

- **`docs/design/codehosts.md`** designs the host side: new host scripts
  for Bitbucket Data Center and Gerrit, with their API, comments and
  statuses. This note designs the runner side. The two meet where Jenkins
  is both:
  - Bitbucket Data Center's usual runner is Jenkins with Bitbucket Branch
    Source, which sets `CHANGE_*` like any branch source.
    `runner_defaults` gives that host script `PR` and the target with no
    code of its own.
  - Gerrit's Jenkins plugins set variables of their own (a change number
    and patch set, not `CHANGE_*`). Those belong to that note's host
    script, not to this layer.
  - That note should say which of its host's runners set `CHANGE_*`, and
    this layer stays the only place that reads them.
- **`docs/design/hooks.md`** starts backtests from a webhook or a chat
  command, in serve, with no CI runner. It doesn't use `lib.sh` or a
  runner's variables. It meets this note in serve's lane: its backtests
  and the runners' share the queue, the share of the rate, and the hourly
  limits ([backtests.md](backtests.md), "Queueing and limits"). A
  runner's ID token proves a job's pipeline, while a hook proves the
  host's webhook signature or a chat user. Each is a trust of its own,
  and neither stands in for the other.

## Tests

- **The layer, against documented variables, with stand-ins.** These go
  in `cmd/lapilli/backtest_test.go`, run under `sh` and `RECIPE_SH=dash`,
  with `commentHost` standing in for the host. For each runner a test
  sets the variables its documentation names. A Jenkins test sets, for
  example, `JENKINS_URL`, `CHANGE_ID`, `CHANGE_TARGET`, `BRANCH_NAME`
  and `GIT_COMMIT`.
  - **The reversed merge.** A merge whose first parent is the head and
    whose second is `main`, with a rule changed on `main` after the head
    left it. The comment must not list that rule. Without the layer it
    does: that is the test of the fix.
  - **A fast-forward.** HEAD is the target's commit. With `STATUS` and
    no `STATUS_SHA`, the run is refused.
  - **The head strategy.** A head with one parent, and the target fetched
    from `origin`.
  - **Forks**: `CHANGE_FORK` with a gate is refused. So is a Buildkite
    pull request repository that differs from the pipeline's, and a
    CircleCI `CIRCLE_PR_NUMBER`. The forms of one Buildkite repository
    (`git@`, `ssh://` with a port, `git://`, `https://`, `https://` with a
    user and a token) read as one; a fork's other owner, a path in other
    case and an unreadable value are refused.
  - **Bad values**: a `CHANGE_ID` of `07`, a `CHANGE_TARGET` with a
    space, a `CHANGE_TARGET` that names a tag, a `BUILDKITE_COMMIT` of
    `HEAD`, a `CODEBUILD_WEBHOOK_BASE_REF` of `refs/tags/x`.
  - **Buildkite's merge refspec**: no head is taken, and `STATUS` without
    `STATUS_SHA` is refused.
  - **A host's own CI wins**: inside GitHub Actions with `JENKINS_URL`
    also set, the layer does nothing.
  - **`withoutCI`** strips the runners' variables.
- **The templates.**
  - The YAML ones (CircleCI, Buildkite, Cloud Build, CodeBuild, Tekton)
    are parsed. Their shell is pulled out and run with that runner's
    documented variables, a stand-in for its CLI on `PATH`
    (`buildkite-agent`, `circleci`, each writing a made-up token), and
    `commentHost`.
  - The `Jenkinsfile` and `settings.kts` are checked by content: the fork
    guard, the single-quoted `sh`, the file credential, and no `STATUS`.
  - The Jenkins one also runs for real, below.
- **Serve.** In `internal/serve`:
  - `check` for `ci: buildkite` and `ci: circleci`: a missing
    `organization_id` or `oidc.circleci.com/org-id`, a `build_source`
    of `schedule`, an issuer that isn't CircleCI's form, a bare-UUID
    audience, and a claim name with `/`.
  - `who` with tokens signed by a test issuer: an SSH rerun refused, and
    another organization's pipeline refused.
  - `internal/preflight` lists the new issuers.
  - In `cmd/lapilli/backtestserve_recipe_test.go`: the two templates'
    ID token reaching `serveStandIn`, and `lib.sh` refusing a bare-UUID
    audience before sending.
- **Jenkins end to end** (`test/e2e/backtest-jenkins.sh`, a new job
  `e2e-backtest-jenkins` in `.github/workflows/ci.yml`, and a
  `test/e2e/reached.sh` entry; then
  `go test ./cmd/lapilli -run 'Workflow|Reached'`).
  - It reuses `backtest.sh`'s Gitea and Prometheus, pinned by digest.
    Their setup moves into a sourced file the two scripts share.
  - It adds `jenkins/jenkins` LTS, pinned by digest. Plugins are pinned
    by version in a `plugins.txt` installed with `jenkins-plugin-cli`:
    Gitea, `workflow-multibranch`, `configuration-as-code`, `job-dsl`,
    `plain-credentials`, `git`. Whether `jenkins-plugin-cli` checks a
    pinned sum, beyond the update center's, is **to confirm**.
  - It is configured by JCasC (`CASC_JENKINS_CONFIG`) with
    `-Djenkins.install.runSetupWizard=false`, which "leaves Jenkins
    unsecured". That is acceptable on loopback in a throwaway job.
  - The Gitea server and the token are a file credential.
  - The multibranch job comes from Job DSL. Whether the Gitea plugin's
    source can be written in Job DSL or JCasC is **to confirm**: its
    README configures it in the UI. The fallback is `config.xml` posted
    to the job's URL.
  - It starts a scan with `POST /job/NAME/build` ("It would trigger a
    scan"), as an API token, which is exempt from the CSRF crumb.
  - It reads `.../job/PR-1/lastBuild/api/json` for `result`, and reads
    `consoleText`. Neither path is on the remote access page. It asks for
    a bounded number of times, never by elapsed time.
  - It checks the comment on Gitea as `backtest.sh` does:
    - the merge strategy compared with `main`;
    - a rule changed on `main` since, not shown;
    - a pull request from a fork skipped;
    - a second push editing the same comment.
  - Like `e2e-backtest`, it isn't a required check, since it pulls images
    and plugins. Its limit is 20 minutes.
  - The plugin download, about a dozen files from the update center, is
    the network it needs beyond images.

## Steps

**Step 1**: one pull request, about 2,500 lines with tests (estimates):

1. `runner_defaults` in `lib.sh` (about 120 lines), and the two list
   edits (`in_tree`, `withoutCI`).
2. Seven templates under `recipes/backtest/ci/` (about 400 lines), each
   with a short README.
3. In `recipes/backtest/README.md`, a section "On other CI runners": one
   part per runner with what it takes, what the job gives, forks, and the
   settings to keep (about 350 lines). Jenkins first, and the longest.
4. Tests of the layer and the templates in `cmd/lapilli` (about 800
   lines).
5. The Jenkins end-to-end test and its CI job (about 350 lines).
6. In serve: `ci: buildkite` and `ci: circleci`, `claimName` taking `/`,
   CircleCI's SSH rerun and audience checks, `ciOf`, preflight, and
   their tests (about 450 lines). In `lib.sh`, the bare-UUID audience
   check.
7. Docs: `docs/pr-backtests.md` and backtests.md's "By CI" tables name
   the two runners. `docs/limits.md` says the runners are tested against
   their documentation with stand-ins, and Jenkins against a real one.
   CHANGELOG under [Unreleased], with the Jenkins default under Fixed.

**What step 1 leaves to confirm**, all on real accounts:

- CircleCI's and Cloud Build's, CodeBuild's and TeamCity's checkout,
  whether head or merge;
- the status each runner sets itself;
- CircleCI's and Buildkite's claims as a real token writes them;
- Jenkins' head strategy with the refspec trait.

**Later steps:**

- **Step 2.** Identity tokens as one kind: Kubernetes, Google, AWS (open
  question 4).
- **Step 3.** Jenkins' OIDC Provider, by a folder's issuer and a claim
  template, once a real Jenkins shows the token.
- **Step 4.** TeamCity's OIDC, once JetBrains documents it readably.
- **Step 5.** The recipes as a release asset (open question 6).
- **Step 6.** Each runner's checkout confirmed on a real account, and a
  head taken where it is confirmed. Each changes only a default, with a
  test.

## As built (step 1)

As designed above, but for these:

- **With no target and no gate, `HEAD^1` is still compared**, whatever
  `ci_merges` says: `commits`, unchanged, refuses that parent only with a
  gate or `STATUS`. It takes a runner that names no branch (a Jenkins with
  `CHANGE_TARGET` empty or not a branch's name, a CircleCI or TeamCity job
  that gives none): the layer says in the log to give `TARGET_BRANCH`.
- **The end-to-end test** creates the multibranch job from a `config.xml`
  posted to `/createItem`, not from Job DSL, so it installs no `job-dsl`;
  and it posts with a CSRF crumb and its session's cookie, not an API
  token. It reads each build by its number. It was not run while it was
  written (no Docker there): CI's run is its first.
- **A Jenkins `CHANGE_TARGET` that names a tag** isn't what `target_ref`
  refuses: a runner's target is looked for as a branch
  (`refs/remotes/origin/NAME`), so a tag of that name is never taken, and a
  name that is only a tag fails as a branch that isn't in the clone.
- **Buildkite's merge refspec with a gate or `STATUS`** is taken only where
  HEAD's second parent, or HEAD, is `BUILDKITE_PULL_REQUEST_HEAD_COMMIT`;
  where that isn't a full hash, it is refused. Buildkite's GitHub page says
  the variable is set for builds of GitHub's test merge commits (the
  feature was in private preview when read).
- **An entry of Buildkite's or CircleCI's issuer with no `ci:` that 0.76.1
  accepted** and that isn't whole as theirs doesn't stop serve: a patch
  release asks no operator to act, and such an entry could take no real
  token (it pins an event claim their tokens don't hold). It takes none;
  serve warns at start and in the log of each refusal, and `lapilli
  preflight` says it on `backtest.trust`, which stays `ok`. The port's 401
  says nothing, as for every refusal.
- **A `ci: buildkite` entry takes Buildkite's issuer alone**,
  `https://agent.buildkite.com`, as a `ci: circleci` entry takes CircleCI's:
  the pins of another issuer's tokens would mean what that issuer says.
- **A status that names the target on runners** stays a later step
  (question 3): nothing of it was built.
- **`in_tree`'s `env -u`** also takes out Buildkite's job API socket and
  token (which give the job's whole environment) and S3 keys, TeamCity's
  build properties file, and, on CodeBuild alone, the `AWS_CONTAINER_*`
  variables that lead to the project's role. Elsewhere `RENDER_ENV` may
  name them: a job's `RENDER` may use the job's own role. None of this is a
  boundary: what runs as the same user can read an ancestor's
  `/proc/PID/environ`, so "`RENDER` runs without them" means only that they
  aren't in its own environment. What protects the job's credentials is
  keeping a fork out and giving the job no more than it needs.
- **`oidc.circleci.com/ssh-rerun`** must be present and `false`; a token
  without it is refused too. CircleCI's OpenID Connect page lists it, a
  boolean, on all its tokens, and names no case without it. Its page on
  custom claims says only that `aud` alone can be customised, not which
  claims a `circleci run oidc get` token carries: **to confirm** on a real
  job, where a token without it is refused.
- **Buildkite's default audience**, `https://buildkite.com/ORGANIZATION_SLUG`
  (its OIDC page), is refused in a trust file, as each CI's default is.
- **A bare-UUID audience** is refused by `ReadTrust` for CircleCI's issuer
  alone, so that another CI's entry whose audience is a UUID reads as
  before. For the same reason `lib.sh` holds back a `LAPILLI_ID_TOKEN` of
  such an audience on CircleCI alone (`CIRCLECI=true`), not on every CI as
  the design above has it: elsewhere a UUID may be the audience the trust
  file names.
- **`lapilli preflight`** says Buildkite's issuer as it is, and CircleCI's,
  which names the organization, as the trust file's issuer by number.

## Questions for the maintainer

All eight decided on 2026-12-14, by the maintainer, as proposed.

1. **Find runners by their own variables, or only when the job names
   one?** Proposed: find them, as each host script finds its own CI. A
   Jenkins job that gives no target today compares the merge against its
   own head; the layer fixes it without asking. That is a change for
   those jobs, from a wrong report to a right one, said under Fixed. A
   job's own `TARGET` or `TARGET_BRANCH` still wins. **Decided: find them, and the Jenkins default is
   listed under Fixed.**
2. **Which Jenkins strategy should the template recommend?** Proposed:
   the merge strategy. Its checkout fetches the target, and its report is
   what merging does. The gate is Jenkins' own build status, and
   `STATUS` is left to a job that can give `STATUS_SHA`. **Decided: the merge strategy, gating on Jenkins'
   own build status.**
3. **Should a status on a runner name the target?** On a runner,
   `lib.sh` knows the target (`ci_into`) but not the repository's default
   branch (`ci_default`), so `lapilli/backtest (into BRANCH)` is never
   used. Proposed: not in step 1. The templates don't set `STATUS`. A
   `DEFAULT_BRANCH` setting can come later if someone asks. **Decided: not in step 1.**
4. **Identity tokens (Kubernetes, Google, AWS): one kind later, or
   never?** Proposed: one kind in step 2, Kubernetes first, since every
   cluster has it, with Google's and AWS's in the same change so no cloud
   gets what the others don't.
   - Each pins `sub` exactly, with no lists.
   - The README says the identity must be the backtest job's alone.
   - `check` refuses one whose `sub` is a Kubernetes namespace's default
     service account.
   - **Decided: one kind in a later step, all three clouds together.**
5. **`/` in a claim's name: for every entry, or for `ci: circleci`
   alone?** Proposed: every entry. A claim's name is a JSON key compared
   exactly, and `/` can't change how it is read. **Decided: every entry.**
6. **The recipes as a release asset?** Proposed: yes, in a later step.
   A `recipes` archive goes in `SHA256SUMS` and the Sigstore bundle, so
   that a template whose pipeline file the pull request can't change
   runs recipes the pull request can't change either. Step 1 keeps
   `ci/backtest/` copies, as every CI does today. **Decided: a release asset in a later step.**
7. **Buildkite's events.** Proposed: `webhook`, `ui` and `api`, since
   each is a person's or the host's request. Never `schedule`, which no
   one asked for, and never `trigger_job`, which any pipeline of the
   organization can start. **Decided: `webhook`, `ui` and `api` alone.**
8. **Gitea's Jenkins plugin in the end-to-end test, not GitHub's?**
   Proposed: yes. The real server is already in CI. In source, GitHub
   Branch Source merges with the same extension; only the base hash
   differs (`getBaseHash` against the target branch's hash). Unit tests
   cover GitHub Branch Source by its variables. **Decided: Gitea's.**

## Fidelity

The backtest is `lapilli verdict --compare` on two commits, as on every
host, and its fidelity is that command's ([fidelity.md](fidelity.md)).
What this note changes is which two commits. The risks, largest first:

1. **Jenkins' merge, read the wrong way round.** Without the layer, every
   Jenkins job that gives no target compares a merge with its own head.
   With the layer, the comparison is right under either strategy. The
   layer depends on `JENKINS_URL` and `CHANGE_ID` being set. A Jenkins
   job that isn't a multibranch pipeline (a freestyle job, or a webhook
   plugin of its own) has neither, and stays on the generic path. The
   README says to give `TARGET_BRANCH` there.
2. **Checkouts the documentation doesn't settle**: CircleCI, Cloud Build,
   CodeBuild, and Buildkite's merge refspec. The defaults fail safe:
   - a head that isn't HEAD refuses a gate;
   - a merge HEAD needs `STATUS_SHA`.

   Until each is confirmed, a job there may be refused where a real merge
   would have been fine.
3. **The scan's base.** Jenkins merges the target as it was at the scan.
   `lib.sh` compares from where HEAD and the target's current tip parted,
   which is that commit. A target that moved since doesn't show in the
   report, as with GitHub's merge ref until GitHub makes it again.
4. **No pull request in two tokens.** A Buildkite or CircleCI pull
   request's newer backtest doesn't replace its older one in serve's
   queue. It waits behind it, three per entry, as GitLab's do.

## Sources

Jenkins:

- <https://www.jenkins.io/doc/book/pipeline/multibranch/> (`CHANGE_ID`
  "such as a pull request number"; organization folders)
- <https://www.jenkins.io/doc/book/pipeline/syntax/> (`when { changeRequest() }`)
- <https://www.jenkins.io/doc/book/pipeline/getting-started/#global-variable-reference>
- <https://raw.githubusercontent.com/jenkinsci/branch-api-plugin/master/src/main/java/jenkins/branch/BranchNameContributor.java>
  (`CHANGE_*`, `CHANGE_FORK`)
- <https://plugins.jenkins.io/git/#plugin-content-environment-variables>
  (`GIT_COMMIT`, `GIT_BRANCH`, `GIT_URL`)
- <https://raw.githubusercontent.com/jenkinsci/git-plugin/master/src/main/java/jenkins/plugins/git/MergeWithGitSCMExtension.java>
  (checkout of the head, `git merge` of the base, fast-forward allowed,
  `Jenkins <nobody@nowhere>`)
- <https://raw.githubusercontent.com/jenkinsci/git-client-plugin/master/src/main/java/org/jenkinsci/plugins/gitclient/CliGitAPIImpl.java>
  and
  <https://raw.githubusercontent.com/jenkinsci/git-client-plugin/master/src/main/java/org/jenkinsci/plugins/gitclient/MergeCommand.java>
  (`git merge REV`, no `--no-ff` by default)
- <https://plugins.jenkins.io/github-branch-source/>,
  <https://raw.githubusercontent.com/jenkinsci/github-branch-source-plugin/master/src/main/java/org/jenkinsci/plugins/github_branch_source/GitHubSCMBuilder.java>,
  <https://raw.githubusercontent.com/jenkinsci/github-branch-source-plugin/master/src/main/java/org/jenkinsci/plugins/github_branch_source/GitHubSCMSource.java>,
  <https://raw.githubusercontent.com/jenkinsci/github-branch-source-plugin/master/src/main/java/org/jenkinsci/plugins/github_branch_source/ForkPullRequestDiscoveryTrait.java>,
  <https://raw.githubusercontent.com/jenkinsci/github-branch-source-plugin/master/src/main/java/org/jenkinsci/plugins/github_branch_source/OriginPullRequestDiscoveryTrait.java>,
  <https://raw.githubusercontent.com/jenkinsci/github-branch-source-plugin/master/src/main/java/org/jenkinsci/plugins/github_branch_source/PullRequestSCMHead.java>,
  <https://raw.githubusercontent.com/jenkinsci/github-branch-source-plugin/master/src/main/resources/org/jenkinsci/plugins/github_branch_source/Messages.properties>
  (refspecs, strategies, trust classes and the default, `PR-N` names)
- <https://www.jenkins.io/security/advisory/2026-12-09/#SECURITY-3876>
- <https://plugins.jenkins.io/gitea/>,
  <https://raw.githubusercontent.com/jenkinsci/gitea-plugin/master/README.md>,
  <https://raw.githubusercontent.com/jenkinsci/gitea-plugin/master/src/main/java/org/jenkinsci/plugin/gitea/GiteaSCMBuilder.java>,
  <https://raw.githubusercontent.com/jenkinsci/gitea-plugin/master/src/main/java/org/jenkinsci/plugin/gitea/GiteaSCMSource.java>
- <https://plugins.jenkins.io/gitlab-branch-source/>,
  <https://raw.githubusercontent.com/jenkinsci/gitlab-branch-source-plugin/master/docs/README.md>,
  <https://raw.githubusercontent.com/jenkinsci/gitlab-branch-source-plugin/master/src/main/java/io/jenkins/plugins/gitlabbranchsource/GitLabSCMSource.java>
- <https://plugins.jenkins.io/cloudbees-bitbucket-branch-source/>,
  <https://raw.githubusercontent.com/jenkinsci/bitbucket-branch-source-plugin/master/docs/USER_GUIDE.adoc>
- <https://plugins.jenkins.io/oidc-provider/>,
  <https://github.com/jenkinsci/oidc-provider-plugin/tree/master/src/main/java/io/jenkins/plugins/oidc_provider>
  (`IdTokenCredentials`, `Issuer`, `RootIssuer`, `FolderIssuer`, `Keys`,
  `config/IdTokenConfiguration`),
  <https://javadoc.jenkins.io/plugin/oidc-provider/io/jenkins/plugins/oidc_provider/config/IdTokenConfiguration.html>
- <https://hub.docker.com/r/jenkins/jenkins>,
  <https://raw.githubusercontent.com/jenkinsci/docker/master/README.md>,
  <https://plugins.jenkins.io/configuration-as-code/>,
  <https://plugins.jenkins.io/job-dsl/>,
  <https://www.jenkins.io/doc/book/using/remote-access-api/>,
  <https://www.jenkins.io/doc/book/managing/system-properties/>

CircleCI:

- <https://circleci.com/docs/reference/variables/>
- <https://circleci.com/docs/reference/pipeline-values/>,
  <https://circleci.com/docs/guides/orchestrate/pipeline-variables/>
- <https://circleci.com/docs/guides/integration/oss/>,
  <https://circleci.com/docs/guides/integration/pull-request-build-settings/>
- <https://circleci.com/docs/guides/permissions-authentication/openid-connect-tokens/>,
  <https://circleci.com/docs/guides/permissions-authentication/oidc-tokens-with-custom-claims/>
- <https://oidc.circleci.com/.well-known/openid-configuration> and an
  organization's `https://oidc.circleci.com/org/ORG_ID/.well-known/openid-configuration`
  (fetched 2026-12-14: `claims_supported`, RS256, `jwks-pub.json` at the
  same origin)

Buildkite:

- <https://buildkite.com/docs/pipelines/configure/environment-variables>
- <https://buildkite.com/docs/pipelines/source-control/github>
- <https://buildkite.com/docs/apis/rest-api/builds#create-a-build>,
  <https://buildkite.com/docs/apis/rest-api/limits>
- <https://buildkite.com/docs/agent/v3/cli-oidc>,
  <https://buildkite.com/docs/agent/v3/cli/reference/oidc>,
  <https://buildkite.com/docs/pipelines/security/oidc>
- <https://agent.buildkite.com/.well-known/openid-configuration>
  (fetched 2026-12-14)

TeamCity:

- <https://www.jetbrains.com/help/teamcity/pull-requests.html>
- <https://www.jetbrains.com/help/teamcity/predefined-build-parameters.html>
- <https://www.jetbrains.com/help/teamcity/kotlin-dsl.html>
- <https://blog.jetbrains.com/teamcity/2026/09/authenticating-teamcity-builds-with-oidc/>
  (not readable on 2026-12-14),
  <https://github.com/OctopusDeploy/teamcity-oidc-plugin>

Google Cloud Build:

- <https://cloud.google.com/build/docs/configuring-builds/substitute-variable-values>
- <https://cloud.google.com/build/docs/automating-builds/github/build-repos-from-github>
- <https://cloud.google.com/build/docs/automating-builds/create-manage-triggers>
- <https://cloud.google.com/build/docs/securing-builds/configure-user-specified-service-accounts>
- <https://cloud.google.com/docs/authentication/get-id-token>,
  <https://cloud.google.com/compute/docs/instances/verifying-instance-identity>

AWS CodeBuild:

- <https://docs.aws.amazon.com/codebuild/latest/userguide/build-env-ref-env-vars.html>
- <https://docs.aws.amazon.com/codebuild/latest/userguide/github-webhook.html>,
  <https://docs.aws.amazon.com/codebuild/latest/userguide/sample-github-pull-request.html>,
  <https://docs.aws.amazon.com/codebuild/latest/userguide/sample-source-version.html>
- <https://docs.aws.amazon.com/IAM/latest/UserGuide/id_roles_providers_outbound_getting_started.html>,
  <https://docs.aws.amazon.com/IAM/latest/UserGuide/id_roles_providers_outbound_token_claims.html>,
  <https://docs.aws.amazon.com/STS/latest/APIReference/API_GetWebIdentityToken.html>

Tekton and Kubernetes:

- <https://pipelinesascode.com/docs/guide/authoringprs/>,
  <https://pipelinesascode.com/docs/guide/running/>,
  <https://pipelinesascode.com/docs/advanced/policy-authorization/>
- <https://tekton.dev/docs/pipelines/tasks/#specifying-volumes>,
  <https://tekton.dev/docs/pipelines/podtemplates/>,
  <https://tekton.dev/docs/triggers/triggerbindings/>,
  <https://tekton.dev/docs/triggers/interceptors/>
- <https://kubernetes.io/docs/concepts/storage/projected-volumes/#serviceaccounttoken>,
  <https://kubernetes.io/docs/tasks/configure-pod-container/configure-service-account/#service-account-issuer-discovery>,
  <https://kubernetes.io/docs/reference/access-authn-authz/service-accounts-admin/>
- <https://cloud.google.com/kubernetes-engine/docs/concepts/workload-identity>,
  <https://docs.aws.amazon.com/eks/latest/userguide/enable-iam-roles-for-service-accounts.html>

GitHub's limits:

- <https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api>
