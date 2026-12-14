# Backtests and changes on Bitbucket Data Center and Gerrit

Status: accepted (2026-12-14); steps 1 (backtests) and 2 (changes) built. Pull request backtests (`recipes/backtest`) and the
pull requests that approved changes open (`recipes/changes`), on two more
code hosts: Bitbucket Data Center (once Bitbucket Server) and Gerrit.
Each host's own part is here: its comment, its gate, the commits it says,
its token, and how a change is opened on it. How a Jenkins job or another
CI finds the pull request it runs for is [runners.md](runners.md)'s; how
a host's events start a run without a CI is [hooks.md](hooks.md)'s. Under
[GOVERNANCE.md](../../GOVERNANCE.md) a new host is designed first. Its
questions are at the end, each with a proposed answer and what was
decided.

Every statement here about Bitbucket Data Center, Gerrit, Jenkins, Bamboo
or Zuul is from the public documentation listed under *Sources*, read on
2026-12-14. What that documentation doesn't say is marked **not
documented**, and what only a real server or account can settle is marked
**to confirm**. No server of either kind was run for this note.

## Why

The backtest recipes cover GitHub, GitLab, Bitbucket Cloud, Gitea and
Forgejo, and Azure Repos (the host table in `recipes/backtest/README.md`).
Teams that keep their alert rules on a self-managed Bitbucket or on
Gerrit have no recipe: they can run `lapilli verdict --compare` by hand,
but no comment says what a change does to their alerts, no status stops a
merge, and an approved change in `lapilli serve` can't be opened as a
pull request there. Both hosts are self-managed, used where the code
can't leave the company's network, which is where alert rules for that
network are kept.

The two are unlike each other and unlike the hosts the recipes have:

- **Bitbucket Data Center** is close to Bitbucket Cloud in its words
  (pull requests, build statuses, `INPROGRESS`) but has its own REST API,
  its own merge check, and a comment that is edited only with its version.
- **Gerrit** has no pull request and no branch to open one from. A change
  is pushed to `refs/for/BRANCH` and found again by its `Change-Id`; its
  review messages can't be edited; and what stops a submit is a vote on a
  label, held to by a submit requirement.

## What each host is

**Bitbucket Data Center.** Atlassian supports a release for two years.
On 2026-12-14 the supported releases are 9.5 (to 7 January 2027), 9.6 (to
18 January 2027), 10.0 to 10.5 (10.2 LTS to 3 March 2028) and 11.0 (to
8 December 2028); 9.4 LTS ended on 3 December 2026 ([end-of-life
policy](https://confluence.atlassian.com/support/atlassian-support-end-of-life-policy-201851003.html)).
The REST reference pages are drawn in the browser; what this note says of
the API is from Atlassian's own OpenAPI descriptions of 9.4, 9.5, 10.2 and
11.0 (`https://developer.atlassian.com/server/bitbucket/VERSION.swagger.v3.json`),
and every endpoint below is in all four. Atlassian has said Data Center
products end in 2029 and that Bitbucket Data Center goes on under another
licence: that is from search results only, as the announcement's page
couldn't be read; it doesn't change this design.

**Gerrit.** The project supports its last three releases
([support](https://www.gerritcodereview.com/support.html)); the page
lists 3.12 to 3.14, and the image `gerritcodereview/gerrit:latest` is
3.15.0 since 3 December 2026, so the three are 3.13 to 3.15 (**to
confirm** on the support page once it moves). The documentation read is
3.15's (`gerrit-review.googlesource.com/Documentation`).

## Bitbucket Data Center

A new script, `recipes/backtest/bitbucket-dc.sh`, as `bitbucket.sh` is for
Bitbucket Cloud: it sets `recipe`, `PR`, `host_api` and the functions
`lib.sh` asks of a host, then sources `lib.sh`.

```
BITBUCKET_DC_URL         https://bitbucket.example.com, the server's base
BITBUCKET_DC_PROJECT     the project's key, such as TEAM
BITBUCKET_DC_REPO        the repository's slug, such as alerts
BITBUCKET_DC_TOKEN_FILE  a file holding an HTTP access token
BITBUCKET_DC_USER_ID     optional: the account the token comments as,
                         a number (the first comment says it)
BITBUCKET_DC_HEAD        optional: the pull request's head commit, as
                         what started the job says it
PR                       the pull request's id
```

`host_api` is `$BITBUCKET_DC_URL/rest/api/latest`, the servers URL of the
OpenAPI description (`http://{baseurl}/rest`) with the version Atlassian's
own examples use. The project key and slug are checked against
`[A-Za-z0-9._-]` before any URL is made of them; a slug may hold other
characters on a real server (**not documented**), and one that does is
refused rather than escaped.

### What it reads

- `GET .../projects/P/repos/R/pull-requests/ID`: the pull request
  (`RestPullRequest`). Its `state` (`OPEN`, `DECLINED`, `MERGED`),
  `fromRef` and `toRef` (`RestPullRequestRef`: `id`, the ref in full,
  `refs/heads/NAME`; `displayId`, the name; `latestCommit`; `repository`).
  REPO_READ is enough.
- `GET .../projects/P/repos/R/default-branch`: the repository's default
  branch, for the status's name (below). The older `/branches/default` is
  deprecated in the description.
- `GET .../pull-requests/ID/activities?start=N&limit=500`: the pull
  request's activity, paged by `start` and `limit` (default 25; a server
  gives 500 at most unless set otherwise, `page.max.pullrequest.activities`
  in its [configuration
  properties](https://confluence.atlassian.com/bitbucketserver/configuration-properties-776640155.html)), each
  page saying `isLastPage` and `nextPageStart`. General comments are found
  here: `GET .../pull-requests/ID/comments` takes a `path` and lists one
  file's comments. The `type=COMMENT` filter is in 11.0's description and
  not in 9.4's, 9.5's or 10.2's: not used.
- `GET .../pull-requests/ID/comments/CID`: one comment (`RestComment`:
  `id`, `version`, `text`, `author`).

### The comment, one per `KEY`

The report goes in one general comment, found again as on every host: the
hidden first line `[//]: # (lapilli-backtest KEY)` and the account that
wrote it.

- **Found** by the activities: `action` `COMMENTED`, `commentAction`
  `ADDED`, `comment.author.id` the account, and `comment.text` starting
  with the marker line. Of several, the one with the highest `id`. At most
  10 pages are read, 5,000 activities, as `bitbucket.sh` reads 50 pages
  of 100 of Cloud's comments; `start` and `nextPageStart` each a number
  smaller than 10^9 and growing, and `nextPageStart` the only way on
  (never a link). Past them, none is found and a new comment is posted,
  as on Cloud. Whether the activities come newest first is **not
  documented**: the highest `id` is taken whatever the order.
- **Edited** with its version: `GET .../comments/CID` for the comment as
  it is now (its author checked again, the marker again), then `PUT
  .../comments/CID` with `{"text": ..., "version": V}`. The description
  says the version "must match the server's version of the comment or the
  update will fail", with 409, and that "only the author of the comment
  may update the text". On 409 the comment is read once more and put once
  more; a second 409 is a failure (`lib.sh`'s `post` says the comment
  couldn't be posted, and a gate fails as it does on every host).
- **Posted** with `POST .../pull-requests/ID/comments` and `{"text": ...}`
  (201). The description says "If the current user is not a participant
  the user is added as a watcher": the account watches each pull request
  it comments on, and gets the server's mail for it.
- **Who the token is.** The description has no endpoint that says who the
  caller is. As `bitbucket.sh` does with `BITBUCKET_USER_UUID`, `host_me`
  writes `BITBUCKET_DC_USER_ID` when it is set; when it isn't, none is
  looked for, a new comment is posted, and the job's log says the id the
  answer gave (`author.id`): "set BITBUCKET_DC_USER_ID to it".

What the comment shows, from the [Markdown syntax
guide](https://confluence.atlassian.com/display/BitbucketServer/Markdown+syntax+guide):
CommonMark "with a few extensions"; fenced code blocks; a table, by an
example; and "Bitbucket Data Center doesn't support HTML tags and all HTML
tags are escaped". So the `<details>` Lapilli writes would show as text:
the script turns each into a bold line, as `for_bitbucket` in
`bitbucket.sh` does. The guide shows link reference definitions for
images only: whether the marker line is hidden, as CommonMark has it, is
**to confirm** (shown, it is one line of text). No limit on a comment's
length is documented; the configuration properties say 2,048 characters
of a comment in the server's mail, and 200 mentions in a comment
([properties](https://confluence.atlassian.com/bitbucketserver/configuration-properties-776640155.html)).
The report stays within `compose`'s 65,000 bytes. Whether `@name` in a
code span notifies anyone is **not documented**; what comes from the rules
is in code spans already (`lib.sh`, `compose`).

**As built, after review: forks.** The pull request's `fromRef.repository`
and `toRef.repository` are compared with `BITBUCKET_DC_PROJECT` and
`BITBUCKET_DC_REPO`. A fork's gets no status and no gate (a CI that clones
the fork has the author's branch as `origin/BRANCH`); one that goes into
another repository is refused.

### The status, and the merge check

With `STATUS=true`, a build status on the commit:

`POST .../projects/P/repos/R/commits/SHA/builds` (204, REPO_READ), with

- `key`: the status's name, `lapilli/backtest` or `lapilli/backtest/KEY`
  with `(into BRANCH)` added as `lib.sh` names it, `/` turned to `-` as
  `bitbucket.sh` does (`lapilli-backtest`); as built, after review, the
  branch's `/` to `:`, which git refuses in a branch's name, so that
  `release/1.x` and `release-1.x` don't share a key. At most 255 characters; which
  characters a key may hold is **not documented**.
- `state`: `INPROGRESS`, `SUCCESSFUL` or `FAILED`, for `lib.sh`'s pending,
  success and failure. The other states are `CANCELLED` and `UNKNOWN`, the
  same in all four descriptions.
- `parent`: the key again. The [merge check's
  page](https://confluence.atlassian.com/display/BitbucketServer/Checks+for+merging+pull+requests)
  says "The Parent field must be present in the request body" for a
  status to count for the required builds check.
- `url`: required, 450 characters at most. `STATUS_URL` or the job's page
  when a runner says it ([runners.md](runners.md)); else the pull
  request's own page, `BITBUCKET_DC_URL/projects/P/repos/R/pull-requests/ID`.
  That form is the web UI's and **not documented** (the description's
  `links` gives no form): a wrong one is a link that leads nowhere, never
  a status that isn't set.
- `ref`: `fromRef.id`, which the description holds to `^refs\/.*`.
- `name` the status's name; `description` `lib.sh`'s text, 140 characters.

**As built, after review: no boundary.** Posting a build status needs only
REPO_READ, and the key and parent are fixed and public, so anyone who can
read the repository, the pull request's author included, can post
`SUCCESSFUL` over the recipe's `FAILED`, or, on a server where only a
status's creator may write over it, post first so that the recipe's is
refused. The check can't be made to hold against them from a recipe: the
docs say so, and a reviewer must read the comment. What the recipe does do:
a status refused, pending or final, fails the job whatever `FAIL_ON_ERROR`
says (`status_required`, set by `bitbucket-dc.sh` and `gerrit.sh` alone), so
that it isn't only a line in a log.

**What stops a merge** is the *required builds* merge check: a repository
admin lists build parent keys for target branches, and "Any pull request
with a target branch that matches this setting will need to have
successful builds on the latest commit before it can be merged" (the
checks page; "available with a Bitbucket Data Center license"). Its API
(`POST /rest/required-builds/latest/projects/P/repos/R/condition`, REPO_ADMIN)
takes `buildParentKeys`, `refMatcher` (the target branch) and
`exemptRefMatcher` (source branches); 11.0 adds `requiredForPullRequest`
and `requiredForMergeQueue`. A key "must first be stored using the Store a
build status endpoint": the first run's status makes it, and the admin
lists it after. The recipe never sets the check: it is an admin's, and
Lapilli writes nothing but alert rules.

So a job that dies never leaves a pass: the status is `INPROGRESS` once
the commits are found (`status_start`), `FAILED` when the job ends on a
signal (`status_died`), and a job killed outright leaves `INPROGRESS`,
which isn't a successful build. That `INPROGRESS` stops a merge is read
from "need to have successful builds", not said in so many words: **to
confirm**. Statuses are on the latest commit, so a new push needs its own
run: an earlier commit's `SUCCESSFUL` doesn't stand for it.

`(into BRANCH)`: `ci_default` is the default branch's `displayId`, and
`ci_into` the pull request's `toRef.displayId`, so a pull request into
another branch gets its own key, which the admin lists for that branch's
condition, as `lib.sh` names the status on every host.

### The head and the target

- **The head** (`ci_head`) is `BITBUCKET_DC_HEAD` when given, the commit
  what started the job says it built (a runner's, [runners.md](runners.md));
  else `fromRef.latestCommit`, read when the job runs. HEAD must be it,
  as `lib.sh`'s `commits` holds every host to: any other commit is
  refused under a gate or `STATUS`, and the job fails.
- **A pull request that moved on.** Read when the job runs, the latest
  commit may be a push after the one the job checked out. `lib.sh` would
  then set a failure on that newer commit, whose own job may have set its
  success: a status on a commit this job never read. So, when the head
  comes from the API alone, the script compares it with HEAD before
  sourcing `lib.sh`, and where they differ it posts nothing, sets no
  status, and ends the job failed: "the pull request moved on to C since
  this job checked out H: C's own run says it". `BITBUCKET_DC_HEAD`, from
  the event that started the job, has no such race.
- **No merge of the CI's own** (`ci_merge` stays unset). The
  [Bitbucket Branch Source
  guide](https://github.com/jenkinsci/bitbucket-branch-source-plugin/blob/master/docs/USER_GUIDE.adoc)
  doesn't say how a "merge with the target" build is made, nor which of
  its parents is which, and the [Bamboo
  variables](https://confluence.atlassian.com/bamboo/bamboo-variables-289277087.html)
  name a pull request's branches (`bamboo.repository.pr.sourceBranch`,
  `bamboo.repository.pr.targetBranch`) but no merge. A merge made on the
  runner is a commit the host never saw, which `commits` refuses under a
  gate: the job checks out the pull request's own head. Whether Bitbucket
  keeps a merge of its own to fetch (a `refs/pull-requests/ID/merge`) is
  **not documented** in what was read; a later step may take it.
- **The target** is the branch the pull request goes into:
  `TARGET_BRANCH`, if the job gave none, is `toRef.displayId`, with
  `ci_base` set, so the base is where the pull request's head meets that
  branch as fetched from `origin`. The pull request's author controls
  neither. `origin` must be the repository the pull request goes into
  (`toRef.repository`); in a fork's pull request it is a runner's to make
  so ([runners.md](runners.md)).

### The token

An [HTTP access
token](https://confluence.atlassian.com/display/BitbucketServer/HTTP+access+tokens),
sent as `Authorization: Bearer`, from `BITBUCKET_DC_TOKEN_FILE`, given to
curl on its stdin as every recipe's is (`host_auth`, `ask_host`). Tokens
are personal, or of a project or a repository (those two with a Data
Center licence, made by an admin); they can't merge, nor act for another
user.

Least permission is unclear from the documentation alone: the API
description asks REPO_READ of posting a comment and a build status, but the
token page puts "Perform pull request actions" under repository *write*,
read being "Pull and clone repositories". The README will say a
**repository token with repository read**, and write where the server
refuses read (**to confirm** on a real server, the README saying which it
was checked on). Which account a project or repository token comments as
is **not documented**: `BITBUCKET_DC_USER_ID`, from the first comment,
works whichever it is.

### What only a real server can confirm

No Bitbucket Data Center runs in this project's CI (*Tests*). So these
are from the documentation alone, and the README and `docs/limits.md`
will say so:

1. whether a token with repository read may comment and set statuses;
2. which account a repository or project token is, and the `id` its
   comments carry;
3. whether `INPROGRESS`, and no status at all, stop a merge under the
   required builds check;
4. the characters a build status key may hold (spaces and parentheses, in
   `(into BRANCH)`);
5. whether the marker line is hidden, and how the report's tables show;
6. the pull request page's link, and whether the activities come newest
   first.

## Gerrit

A new script, `recipes/backtest/gerrit.sh`.

```
GERRIT_URL         https://review.example.com, the server's base
GERRIT_PROJECT     the project, such as team-a/alerts
GERRIT_USER        the account's user name
GERRIT_TOKEN_FILE  a file holding the account's HTTP token
PR                 the change's number
PATCHSET           the patch set's number
GERRIT_LABEL       optional: the label voted on with STATUS (below)
```

With Gerrit Trigger, `PR` defaults to `GERRIT_CHANGE_NUMBER`, `PATCHSET`
to `GERRIT_PATCHSET_NUMBER`, `GERRIT_PROJECT` is the plugin's
variable of that name, and the plugin sets `GERRIT_BRANCH` (as built, only
checked against the change's branch, below), all documented on the [plugin's
page](https://plugins.jenkins.io/gerrit-trigger/). `GERRIT_PATCHSET_REVISION`
and `GERRIT_CHANGE_ID` are **not on the pages read**: the revision is
asked of Gerrit for the patch set's number instead.

### What it reads

Every call is under `/a/`, which takes HTTP basic authentication and
"bypasses the need for XSRF tokens"; every JSON answer starts with the
line `)]}'`, which is cut before jq reads it
([REST API](https://gerrit-review.googlesource.com/Documentation/rest-api.html)).
A 2xx answer with a body but without that line isn't Gerrit's (a proxy's
sign-in page, a wrong URL) and is a failure, not data.

- `GET /a/changes/PROJECT~NUMBER?o=ALL_REVISIONS&o=DETAILED_LABELS&o=DETAILED_ACCOUNTS`:
  the change (`ChangeInfo`: `_number`, `project`, `branch` without
  `refs/heads/`, `status` `NEW`, `MERGED` or `ABANDONED`;
  `current_revision` and `revisions`, "All patch sets of this change",
  only with `ALL_REVISIONS` or `CURRENT_REVISION`, each `RevisionInfo` with
  its `_number`, `ref` ("The Git reference for the patch set") and
  `commit`; `labels`, each with `all`, the votes on it, and
  `permitted_labels`, the values "the current user can vote on", with
  `DETAILED_LABELS`; `_account_id` on accounts with `DETAILED_ACCOUNTS`).
  `PROJECT~NUMBER` is the form the [changes API](https://gerrit-review.googlesource.com/Documentation/rest-api-changes.html)
  recommends, the project URL-encoded (`team-a%2Falerts`).
- `GET /a/accounts/self`: the account the token is (`_account_id`), for
  `host_me` ([accounts API](https://gerrit-review.googlesource.com/Documentation/rest-api-accounts.html)).
- `GET /a/changes/PROJECT~NUMBER/messages`: the change's messages
  (`ChangeMessageInfo`: `id`, `author`, `real_author`, `date`, `message`,
  `tag`, `_revision_number`). Not paged, held to `host`'s 16 MiB.

### The comment: a message per patch set

A review message can't be edited: the changes API has none, and deleting
one ("Delete Change Message") takes Administrate Server, which a CI's
account must never have. Robot comments are deprecated "in favour of
Checks API and human comments"
([robot comments](https://gerrit-review.googlesource.com/Documentation/config-robot-comments.html)),
and are file comments anyway.

What stands in for editing the one comment is Gerrit's own rule for
tagged messages, in [Set
Review](https://gerrit-review.googlesource.com/Documentation/rest-api-changes.html#set-review):
"Tags with an 'autogenerated:' prefix may be used by CI or other automated
systems to distinguish them from human reviews", and "If another message
was posted on a newer patchset, but with the same tag, then the older
message will be hidden in the UI". So:

- The report is posted with `POST /a/changes/PROJECT~NUMBER/revisions/SHA/review`
  and `{"message": ..., "tag": "autogenerated:lapilli-backtest-KEY"}`, on
  the revision the backtest read. Each `KEY` has its own tag, so one
  key's report doesn't hide another's.
- **A new patch set**, a new message; the last one on an older patch set
  is hidden by Gerrit, so the change shows the newest report of each key,
  as one edited comment does elsewhere.
- **A run again on the same patch set** (a re-trigger) posts again only
  when the report differs from the newest message of that key on that
  patch set, by the account and with the tag: the same report isn't said
  twice. Two messages of one patch set both show: a re-run that found
  something else says so in a second message, which is what happened.
- `lib.sh`'s rule holds: when nothing that decides when a rule fires
  changed and there is no earlier report, none is posted. An earlier one
  on another patch set counts, so a patch set that undid the change says
  so, and the older report is hidden.

In `lib.sh`'s terms: `find_comment` writes the newest message of the
account with the tag and the marker; gerrit.sh's `edit_comment` posts
anew unless that message is on this patch set and says the same. One
small change to `lib.sh` keeps its log honest: a host that sets
`host_edits=no` is said to have "posted a new message" rather than
"updated comment". Whether Gerrit adds a line of its own above the
message it stores ("Patch Set 3:") is **not documented**: the marker is
looked for as a line of the message, not only its first, and the report
is compared from the marker on.

What it shows: messages take Markdown, "the CommonMark spec, except inline
images and direct HTML are not rendered and kept as plaintext"
([review UI](https://gerrit-review.googlesource.com/Documentation/user-review-ui.html)).
The `<details>` are turned to bold lines as for Bitbucket. Tables aren't
CommonMark, and the page doesn't say Gerrit adds them: the report's tables
may show as their pipes, readable but plain (**to confirm** by looking).
`change.commentSizeLimit` is "Maximum allowed size in characters of a
comment" (16 KiB by default) and `change.cumulativeCommentSizeLimit` that
"of all comments and change messages" (3 MiB)
([configuration](https://gerrit-review.googlesource.com/Documentation/config-gerrit.html)).
Whether a review's message is held to the 16 KiB is **not documented**, so
gerrit.sh asks `compose` for 16,000 bytes at most (a second small change
to `lib.sh`, `comment_max`, its default the 65,000 of today). A long
report is cut to whole lines, saying so, as it is for GitHub's 65,536
characters. A change of many patch sets and runs nears the 3 MiB: at
16,000 bytes, about 190 reports; the job's log says Gerrit's refusal if
it comes.

### The gate: a vote on a label, and a submit requirement

What stops a submit in Gerrit is a [submit
requirement](https://gerrit-review.googlesource.com/Documentation/config-submit-requirements.html):
an expression, `submittableIf`, over a change's votes and more, set by a
project's owner. Votes are on [labels](https://gerrit-review.googlesource.com/Documentation/config-labels.html),
which an administrator defines; only Code-Review is made by default, and
Verified only when chosen at `init` or added to `project.config`.

**Not Checks.** Gerrit's Checks API is a JavaScript API for plugins of
the web UI ([checks API](https://gerrit-review.googlesource.com/Documentation/pg-plugin-checks-api.html)):
it shows results, and no submit requirement reads it. The backend checks
plugin carries a deprecation notice
([plugins/checks](https://gerrit.googlesource.com/plugins/checks)). So
the gate is a vote.

With `STATUS=true` and `GERRIT_LABEL=Lapilli-Backtest`, the recipe votes on
that label, on the revision it read, with Set Review's `{"labels":
{"Lapilli-Backtest": N}, "tag": ..., "notify": "NONE"}`, and takes its
vote back with [Delete
Vote](https://gerrit-review.googlesource.com/Documentation/rest-api-changes.html#delete-vote)
on that revision ("Deletes a single vote from a revision"; 404 where there
is none, so it is asked only where `labels.L.all` has the account's vote
other than 0). Where `permitted_labels` doesn't give the account +1 and -1
on the label, the run says so and sets nothing: a gate it can't set isn't
taken for one set.

| lib.sh's state | the vote |
|---|---|
| pending | the account's vote deleted, where it has one on this revision |
| success | +1 |
| failure | -1 |

`STATUS=true` with no `GERRIT_LABEL` is refused before anything runs: a
gate needs the label named.

What a project's owner sets up, and the README will say (the recipe sets
none of it, as Lapilli writes nothing but alert rules):

```
[label "Lapilli-Backtest"]
  function = NoBlock
  value = -1 The backtest failed the change, or couldn't judge it
  value = 0 No backtest of this patch set
  value = +1 Backtested
  defaultValue = 0

[submit-requirement "Lapilli-Backtest"]
  submittableIf = label:Lapilli-Backtest=MAX AND -label:Lapilli-Backtest=MIN
  applicableIf = -branch:refs/meta/config
```

and in `access`, for the CI's group, `label-Lapilli-Backtest = -1..+1` on
the branches the rules are on ([access
control](https://gerrit-review.googlesource.com/Documentation/access-control.html)).
`function = NoBlock`, since "Label functions are deprecated"; the
submit requirement is what blocks. The expression is the documentation's
own example for Verified.

A label of its own, rather than Verified: Verified is the CI's, and
`label:Verified=MAX` is met by any account's +1 on it, another job's
included. One label per `KEY`; two keys on one label would undo each
other's votes, which the recipe can't see from one job.

**No copied votes.** "If a vote is applied on an outdated patch set ...
the vote is copied forward to follow-up patch sets if possible": a label's
`copyCondition` decides which. The label above has none, so a +1 is on the
patch set it was given for and no other. The README will say: no
`copyCondition` that lets a vote onto a patch set with another tree or
parent (the documentation's own example for Verified is
`changekind:NO_CODE_CHANGE`; which change kinds keep the tree and the
parent is **to confirm**). The recipe can read the label's definition
only with read on `refs/meta/config` ([projects
API](https://gerrit-review.googlesource.com/Documentation/rest-api-projects.html),
Get Label), which a CI's account needn't have: it doesn't check.

So a job that dies never leaves a pass: a new patch set has no vote, the
requirement unmet; a run again on a patch set that has the account's +1
deletes it first; a job that ends on a signal votes -1; one killed
outright leaves no vote. A vote on a patch set that is no longer the
current one changes nothing a submit reads, there being no copy. A change
moved to another branch takes
"Only veto votes that are blocking the change from submission" with it
([Move Change](https://gerrit-review.googlesource.com/Documentation/rest-api-changes.html#move-change)):
a -1 goes along, a +1 doesn't. A change that is `MERGED` or `ABANDONED`
gets the report and no vote.

Whether a vote alone also makes a message on the change ("Patch Set 3:
Lapilli-Backtest+1") is **not documented**: the e2e shows it. Each vote
carries the tag, so on a newer patch set the older patch set's are
hidden; on one patch set a run says up to three things (the vote taken
back where there was one, whose `reason` "will go into the change
message", the report, the vote). The report's `notify` is left to Gerrit,
whose default the page gives two ways (`ALL` in `ReviewInput`'s table; by
whether the change is WIP, has started review, and has a tag, in
*Notifications*): **to confirm**.

**With Gerrit Trigger or Zuul**, which vote themselves (the plugin votes
per result over SSH; Zuul's Gerrit reporter votes Verified), the job's
own exit is a gate already: the recipe fails the job by the same rules
on every host. Its own label is for where that runner's vote isn't the
one a submit requirement holds to, or where each `KEY` needs a gate of
its own.

### The head and the target

- **The head** (`ci_head`) is the revision of patch set `PATCHSET`: of the
  change's `revisions`, the one whose `_number` is it. A patch set's
  commit never changes, so the race Bitbucket has isn't here. HEAD must be
  it, as `commits` holds every host to. Without `PATCHSET`, the head is
  `current_revision`, and a HEAD that isn't it ends the job as on
  Bitbucket: no report, no vote, "the change has a newer patch set".
- **Gerrit Trigger** checks out `$GERRIT_REFSPEC` with its own strategy;
  whether that is the patch set or a merge of it is **not documented** on
  the plugin's page. A patch set is taken; anything else is refused under
  a gate.
- **Zuul.** A job's workspace holds the change "and all of the changes
  ahead of it in the pipeline queue" already merged, and `origin` "with
  refs pointing to the previous speculative state", its URL `file:///dev/null`
  ([job content](https://zuul-ci.org/docs/zuul/latest/job-content.html)).
  `zuul.change` and `zuul.patchset` say the change; Zuul's own variables
  are Ansible's, passed to the recipe by the job as `PR` and `PATCHSET`
  ([runners.md](runners.md)). In step 1 a Zuul job checks out the patch
  set's revision (in the workspace, under a merge mode that merges rather
  than cherry-picks) and gives `TARGET=refs/remotes/origin/BRANCH` (the
  previous speculative state, Zuul's, not the change's; `origin` can't be
  fetched from). The base is then where the patch set meets that state:
  the changes ahead that aren't the patch set's own parents are not in
  it. Taking Zuul's speculative merge itself as HEAD, its first parent the
  base, needs to know the merge is Zuul's: `zuul.projects.*.commit` may
  say it (the page read gives it only in summary), and whether Zuul makes
  a merge commit or fast-forwards (its `merge-mode` for Gerrit is
  `merge-resolve`) is **not documented**. A later step.
- **The target** is the change's branch: `TARGET_BRANCH`, if the job gave
  none, is `ChangeInfo.branch`, with `ci_base`, fetched from `origin`, the
  Gerrit project. A patch set whose parent is another open change is
  backtested with that change: the base is where it meets the branch, and
  Gerrit submits the two together.
- `status_context`'s `(into BRANCH)` isn't needed: the vote is on a change,
  which goes into one branch, and the label's `branches` or the
  requirement's `applicableIf` limit it where a project wants.

### The token

[Accounts API](https://gerrit-review.googlesource.com/Documentation/rest-api-accounts.html):
"The use of HTTP passwords is deprecated. It is recommended to use
authentication tokens instead", the HTTP password endpoints being the
token `legacy`. Either is sent the same way, as basic authentication with
`GERRIT_USER`: the header is made in `host_auth` and given to curl on
stdin, as `azure-devops.sh` gives its token; the token is read from
`GERRIT_TOKEN_FILE` and is never in argv. Where the server uses LDAP for
git (`auth.gitBasicAuthPolicy`), the REST API's credentials may differ: the
README says the token is the account's HTTP token. The account is a
service account in the CI's group, with Read on the project and the label
above; whether posting a review message asks more than Read is **not
documented**.

### What a real server confirms

The e2e (*Tests*) runs a real Gerrit, which settles: the `/a/` basic
authentication with a token, the `)]}'` line, the tag hiding older
messages (in the API: what the messages list says of them), a vote alone
making a message or not, a 20,000-byte message refused or not, the
change's `revisions` for a patch set, the messages' `author._account_id`,
and a deleted vote leaving `label:L=MAX` unmet. Not settled by it: how
the report looks in the web UI, and Gerrit Trigger's and Zuul's
checkouts.

## Where it meets runners.md and hooks.md

[runners.md](runners.md) says how a Jenkins pipeline (Bitbucket Branch
Source, Gerrit Trigger), Bamboo or Zuul finds the change: its variables
mapped to `PR`, `PATCHSET`, `BITBUCKET_DC_HEAD`, the job's page as
`STATUS_URL`, and what it checks out. This note takes those as settings
and holds them to the host: the head is the host's own (the patch set's
revision; the pull request's `latestCommit`, or the head the event gave),
and a runner's checkout that isn't it is refused under a gate. Two of
runners.md's facts matter here:

- The Bitbucket Branch Source plugin sends build statuses of its own to
  Bitbucket ("When a new job build starts, the plugin send notifications
  to Bitbucket about the build status"), `INPROGRESS` after the checkout,
  its key **not documented**. A Jenkins job's own status may then be the
  required build, as Zuul's vote may be the gate: the recipe's status is
  for a key of its own.
- No runner here gives an ID token that serve's `knownCIs` reads (below).

[hooks.md](hooks.md) is a run started by a host's event, without a CI.
Nothing here depends on it; a hook would call these same scripts, with
the same settings.

**As built, after review: a moved change.** The target is the change's
`branch` as Gerrit says it, never the event's `GERRIT_BRANCH`; where that is
set and differs (Move Change, then the stored event run again), the job is
refused.

**As built, after review: whose vote.** The vote is read again, with its
`tag` ([ApprovalInfo](https://gerrit-review.googlesource.com/Documentation/rest-api-changes.html#approval-info)),
just before it is changed. One under another tag than `KEY`'s is another
job's on the same label and account: not taken back and not raised, the job
failing; a -1 is cast over its +1 alone, so that two jobs sharing a label
can't erase each other's failure.

**As built, after review: who may start the job.** By default any
registered user's patch set starts a Gerrit Trigger job, and a pipeline
loaded from the change, or its `RENDER` commands, then read the token file
and vote the label +1 on any change of the project. The recipes' README
says, for Gerrit, Bitbucket Data Center and Zuul, to start the job only for
trusted people, take the pipeline from a protected ref, and treat the voting
account's token as the gate's key.

## Through lapilli serve

Neither host's runners give a token serve checks today: Bitbucket Data
Center and Gerrit are not CIs, and Jenkins, Bamboo and Gerrit Trigger give
none documented here. So both use a **plain token**, a `token_file:`
entry in `--backtest-trust` (`internal/serve/backtesttrust.go`), as Gitea
and Azure Pipelines do ([backtests.md](backtests.md), *A plain token*):
no change to serve. Zuul can give a job an OIDC token, a [secret with
`oidc`](https://zuul-ci.org/docs/zuul/latest/config/secret.html), but its
`sub` names the project the secret is defined in, "not where the job
runs", and its other claims "are not stable identifiers and may not be
suitable for use in matching": a `zuul` entry in `knownCIs` waits for a
claim that pins a repository (a question for later, not this note). The
Jenkins OIDC provider is runners.md's.

## Opening changes (recipes/changes)

### Bitbucket Data Center

`recipes/changes/bitbucket-dc.sh`, as `bitbucket.sh` is, fits
`recipes/changes/lib.sh`'s flow (branch `lapilli/LEDGER/proposal-ID`
pushed only where there is none, then `find_pr`, `create_pr`, `pr_state`):

- `find_pr B [anyone]`: `GET .../pull-requests?at=refs/heads/B&direction=OUTGOING&state=OPEN`,
  then of those, one whose `fromRef.id` is `refs/heads/B`, `toRef.id`
  `refs/heads/BASE`, both in this repository (not a fork's), and, unless
  `anyone`, `author.user.id` the account (`BITBUCKET_DC_USER_ID`; without
  it, as `bitbucket.sh` without `GET /user`: taken as the recipe's own only
  where Bitbucket refuses another). A server may keep 1,000 a page
  (`page.max.pullrequests`); one page of 100 is asked, a branch having
  one open pull request into one target.
- `create_pr B J`: `POST .../pull-requests` with `title`, `description`,
  `fromRef` and `toRef` (each `{id, repository: {slug, project: {key}}}`).
  The description lists 409 for "A pull request between the two branches
  already exists", which `lib.sh` meets with `find_pr B anyone`. A limit on
  the description's length is **not documented**: not cut, as
  `bitbucket.sh` doesn't cut Cloud's.
- `pr_state N`: `OPEN` open, `MERGED` merged, `DECLINED` closed.
- The link ends in the id, as `lib.sh` reads it back (`num=${link##*/}`):
  the page form above.
- The token: repository write, since it pushes a branch (through `CLONE`'s
  credentials) and opens a pull request.

### Gerrit

A change can't be opened from a branch: pushing `refs/heads/lapilli/...`
to Gerrit would make a branch, without review. A change is a push to
`refs/for/BRANCH` of a commit with a `Change-Id` footer
([upload](https://gerrit-review.googlesource.com/Documentation/user-upload.html),
[Change-Id](https://gerrit-review.googlesource.com/Documentation/user-changeid.html)):
with the same project, branch and Change-Id as an open change, it is a new
patch set of that change; as a closed one, refused; with none, a new
change.

`recipes/changes/gerrit.sh`, with `GERRIT_URL`, `GERRIT_PROJECT`,
`GERRIT_USER`, `GERRIT_TOKEN_FILE`, and `CLONE` the project over HTTPS
(git's credentials as the CI gives them, never in the URL, as `lib.sh`
refuses). Whether git's URL takes `/a/` as the REST API's does is **not
documented** on the pages read, which say only that git over HTTP is
"standard BasicAuth" with the account's HTTP token: the e2e uses what
works, and the README says it. The flow, beside `lib.sh`'s:

1. **A Change-Id of its own**, the same on every run: `I` and the first
   40 hex digits of `git hash-object --stdin` of
   `lapilli/LEDGER/proposal-ID`. The commit-msg hook hashes a virtual
   commit; the documentation says a Change-Id may be inserted by hand,
   and **doesn't say** Gerrit checks how one was made
   ([commit-msg](https://gerrit-review.googlesource.com/Documentation/cmd-hook-commit-msg.html)):
   **to confirm** in the e2e.

   **As built, after review**: the hash is of the account's token and the
   branch's name (`TOKEN\nBRANCH`, the token on git's stdin). The branch's
   name is on every change of Lapilli's, the ledger in it 6 bytes a search
   can find, so a `Change-Id` made from it alone could be taken by a change
   someone uploads ahead of the run, abandoned or restored under the
   proposal's title. A rotated token gives another `Change-Id`, which matters
   only to a run that pushed and stopped before telling Lapilli.
2. **Looked for before any push**: `GET /a/changes/PROJECT~BRANCH~CHANGEID`,
   a form the changes API takes as a change's id, though it "may result in
   both false-positives and false-negatives" (it recommends
   `PROJECT~NUMBER`, which the recipe doesn't know yet).
   - None: the commit, with the footer, is pushed to `HEAD:refs/for/BASE`.
   - `NEW`, owned by the account, its current revision's tree the one the
     recipe wrote (its `ref` fetched, its tree compared): that change, as a
     run that stopped after the push. With another tree, a person pushed a
     patch set to it: never pushed over; Lapilli is told it failed, as a
     branch holding another change is.
   - Someone else's, in any state: never pushed to and never taken as the
     proposal's; Lapilli is told it failed. (As first written, a `MERGED` or
     `ABANDONED` one was told as opened before its owner was read: the
     review found that a change uploaded ahead and abandoned would then be
     recorded as the proposal's, and dropped as if a person declined it.)
   - `MERGED` or `ABANDONED`, the account's own: never pushed to; Lapilli is
     told it opened, with its link, and the next run reads its state, as for
     any change.
   A push happens only while Lapilli hasn't been told the change opened:
   once told, later runs read its state by number alone (`pr_state`). So a
   lookup that misses can only follow a run that pushed and stopped before
   telling Lapilli; the commit is made the same on every run while `BASE`
   hasn't moved (its `GIT_AUTHOR_DATE` and `GIT_COMMITTER_DATE` those of
   `BASE`'s commit), so that pushing it again is Gerrit's "no new
   changes". What is left: within that window,
   with the lookup missing, a patch set a person pushed to the recipe's
   change could be followed by the recipe's own. Named, small, and not
   something the e2e can show.
3. **Found again** after the push the same way, for its number; the link
   is `GERRIT_URL/c/PROJECT/+/NUMBER`, the web UI's form, **not
   documented** on the pages read (the e2e reads it back).
4. `pr_state N`: `NEW` open, `MERGED` merged, `ABANDONED` closed.

   **As built, after review**: `MERGED` is told as merged only when every
   patch set that changes code is the account's (`uploader`, and `kind`, of
   [RevisionInfo](https://gerrit-review.googlesource.com/Documentation/rest-api-changes.html#revision-info));
   otherwise the proposal failed. Gerrit's default *Add Patch Set* for
   Registered Users lets anyone upload to Lapilli's change (the README says
   to make it exclusive). The current revision's uploader alone would not
   do: a submit type that rebases or cherry-picks adds a patch set under the
   submitter's name, and one rebase after another's patch set would hide it.
   `lib.sh`'s `pr_state` takes status 3 with a reason for this, as
   `push_change` does.

This needs one hook in `recipes/changes/lib.sh`, a small separate change:
where a host script defines `push_change BRANCH`, `lib.sh` adds the
footer that host writes (`change_footer`) to the commit message, and asks
`push_change` for the link in place of the branch push, `find_pr` and
`create_pr`, for a rule's change and for an expectations draft
(`drafts`) alike. Hosts that don't define it are as they are.

What the account needs: Push on `refs/for/refs/heads/BASE` ("Upload To
Code Review", in access control) and Read. Gerrit holds a commit's
committer to "one of the registered email addresses of the uploading
user" unless the account may Forge Committer: `GIT_EMAIL` must be the
account's address, never a grant of Forge Committer, and gerrit.sh refuses
to run without it.

`BASE` is a branch's name, never a ref: `refs/for/refs/meta/config`
proposes a change to the project's configuration, its access rights
included. gerrit.sh refuses a `BASE` that starts with `refs/`, and
`lib.sh`'s check of `BASE` already refuses `%`, so no push option (`%topic=`,
`%private`, `%notify=`) rides in on it. No push option is set.

### Paths a CI runs

`recipes/changes/lib.sh`'s `ci()` and `internal/serve/adds.go`'s `ciPath`
name the files a change is never written to, because a CI runs them. Two
CIs of these hosts read configuration from the repository: Zuul's
`zuul.yaml`, `zuul.d/`, `.zuul.yaml` and `.zuul.d/` ([project
configuration](https://zuul-ci.org/docs/zuul/latest/project-config.html);
for an untrusted project, a change's own configuration is applied
speculatively), and Bamboo's `bamboo-specs/`. Each goes in both lists, in
one small commit of its own.

### The chart

`charts/lapilli/templates/recipes.yaml` maps `serve.changes.pullRequests.host`
to its token's variable: `bitbucket-dc` to `BITBUCKET_DC`, `gerrit` to
`GERRIT`, two entries in `$hosts`. Their other settings (`GERRIT_URL`,
`GERRIT_USER`, ...) go in `serve.changes.pullRequests.env`, as every host's
do. `charts/sync-recipes.sh` copies the new scripts; the `values.yaml`
comment lists the hosts.

## How it maps onto Lapilli

| File | What changes |
|---|---|
| `recipes/backtest/bitbucket-dc.sh` | new: `host_auth`, `host_me`, `find_comment` (activities), `post_comment`, `edit_comment` (version), `post_status` (build status with `parent`), the head check before `lib.sh` |
| `recipes/backtest/gerrit.sh` | new: the same functions on messages and votes, `)]}'` cut, `host_edits=no`, `comment_max=16000` |
| `recipes/backtest/lib.sh` | two small hooks: `comment_max` in `compose` (default 65,000, as now), and `host_edits` in `post`'s wording |
| `recipes/backtest/README.md` | two rows in the host table, a section each, rows in the token scopes |
| `docs/pr-backtests.md` | rows in *Each host's status and token*; the Gerrit label and submit requirement |
| `recipes/changes/bitbucket-dc.sh`, `gerrit.sh` | new |
| `recipes/changes/lib.sh` | the `push_change` hook; Zuul's and Bamboo's paths in `ci()` |
| `internal/serve/adds.go` | Zuul's and Bamboo's paths in `ciPath` |
| `charts/lapilli/templates/recipes.yaml`, `values.yaml`, `files/recipes/` | two hosts, the copies |
| `docs/limits.md` | what was checked against a real server, and what against stand-ins |
| `ROADMAP.md`, `CHANGELOG.md` | the two hosts, under [Unreleased] |

Nothing in `internal/serve` changes for backtests: a plain token is an
entry serve takes already.

## Requests, memory and the hosts' limits

What a run asks of the host, besides git and the backtest itself (whose
cost is the same as on every host: `lapilli verdict --compare
--changed-only`, as [docs/limits.md](../limits.md) gives it):

| | Bitbucket Data Center | Gerrit |
|---|---|---|
| the pull request or change | 1 | 1 |
| the default branch (`STATUS`) | 1 | 0 |
| who the token is | 0 | 1 |
| finding the comment | 1 to 10 pages | 1 |
| the comment as it is now | 1, where one is found | 0 |
| posting or editing | 1 (3 on a 409: read and put once more) | 0 or 1 |
| status or vote, pending | 1 | 0 or 1 (from the change as read) |
| status or vote, at the end | 1 | 1 |
| **a typical run** | **7** | **5** |
| **at most** | **18** | **6** |

Bitbucket Data Center limits each user with a token bucket of 60, refilled
5 a second, on each node, answering 429; admins may exempt users; no
`Retry-After` is documented ([rate
limiting](https://confluence.atlassian.com/display/BitbucketServer/Improving+instance+stability+with+rate+limiting)).
One run never empties the bucket; about eight typical runs started in the
same second with one account would, and about 40 a minute is what it
refills. Both scripts meet a 429 by waiting the `Retry-After` it gives, 2
seconds where it gives none, 30 at most, and asking once more; a second
429 fails that call (a status left pending
stops the merge, as it should). An account per repository, or an exempt
one, is the admin's choice for a busy server; the README says so.

Gerrit documents no limit on REST requests in its core: `httpd.maxThreads`
(25) and `httpd.maxQueued` (200) bound connections, and the UI "will now
automatically retry ... when the HTTP status code is 429" since 3.10
([3.10](https://www.gerritcodereview.com/3.10.html)), what makes a 429
being **not documented** (a plugin's). The same single wait and retry.

Memory and disk: each answer is capped at 16 MiB on disk by `host`, read by
jq one at a time; the change's messages are the largest, about 16 KB a
report. Nothing grows with the history of other pull requests.

## Bounds and security

- Tokens only from files, given to curl on stdin (`host_auth`), never in
  argv, a URL, the log or an error. Every URL `safe_url`: https, or http
  to this machine for tests. curl with `-q`, `--proto '=http,https'`, no
  redirect (`ask_host`).
- Everything read is data: the project, slug, change number, patch set,
  branch names and Change-Ids checked against narrow patterns before they
  are in a URL, a ref or a log; numbers as numbers; branch names as
  `lib.sh` checks them. Text from the host is shown with `shown`, 300
  bytes, never evaluated.
- Paging bounded (10 pages, `start` growing), answers 16 MiB, the comment
  65,000 or 16,000 bytes.
- Gerrit's `)]}'` required of a 2xx answer with a body.
- `BASE` never a ref (`refs/meta/config`); no push option; no Forge
  Committer; never a patch set over a change that isn't the recipe's own
  as it left it.
- A token in a job that runs a pull request's own pipeline file (a
  `Jenkinsfile`, `bamboo-specs`, `.zuul.yaml` of an untrusted project) is
  readable by that pull request's author: the same on every host, said in
  the README's *Safety*. Least permission (repository read where it
  holds; a label of -1..+1 and nothing else) keeps what it can do small: it
  can't merge, nor vote Code-Review.
- No company's names: examples are `example.com`, `team-a`, `alerts`.

## What stays out

- **Setting the merge check, labels, or submit requirements.** An admin's;
  the README gives them.
- **Bitbucket's merge queue** (11.0's `requiredForMergeQueue`, the queue's
  activities): a later step, as GitHub's `merge_group` was.
- **Bitbucket's Code Insights** reports and annotations: not read for this
  note; the comment and the build status do what the other hosts do.
- **Gerrit's Checks** (a UI plugin API) and **robot comments**
  (deprecated).
- **Zuul's speculative merge as HEAD**, and a `zuul` entry in serve's
  `knownCIs`: later.
- **Gerrit over SSH** (`stream-events`, `gerrit review`): the REST API does
  all of it, and SSH would need a key the recipe holds.
- **Gerrit changes by REST** (Create Change with a patch, or a change
  edit): a push, as on every host, keeps git doing the write (question 6).
- **A Jenkins or Bamboo job's settings**: [runners.md](runners.md).

## Tests

**Stand-ins, as the existing tests use** (`cmd/lapilli/backtest_test.go`'s
`commentHost`, `internal/serve/changerecipes_test.go`'s `prHost`): an
`httptest.Server` that answers as the documentation says, records what it
was asked, and refuses what it shouldn't be asked. New hosts in new files,
so the shared tables change by a row:

- `cmd/lapilli/backtest_codehosts_test.go`: a Bitbucket Data Center stand-in
  (pages of activities, comments with versions and a 409 once, build
  statuses with the required fields, 429 once with `Retry-After: 0`) and a
  Gerrit one (`)]}'` on every answer, messages with tags and revision
  numbers, votes per revision, the account). Reusing `newPRRepo` and
  `promStandIn`; each run under `dash` (`RECIPE_SH`), as `run` does, with the
  token file and the `.curlrc` trap of `newRecipeRun`. Cases: posted, then
  edited, then the same; another account's comment or message left alone;
  pending then success or failure; a signal mid-run leaving a failure; a
  HEAD that isn't the head refused, and on Bitbucket the pull request that
  moved on leaving no status on the newer commit; Gerrit's vote deleted
  only where there was one, none on a closed change, a re-run with the same
  report posting nothing, `STATUS` without a label refused, an answer
  without `)]}'` refused; a report cut to 16,000 bytes.
- `internal/serve/changerecipes_test.go`: a `bitbucket-dc` row in
  `recipeHosts` and a kind in `prHost`; Gerrit in its own file, since its
  flow differs: a local bare repository takes the push to `refs/for/main`
  as a ref, and the stand-in's REST reads the Change-Id from it. Cases: the
  same Change-Id on every run; never a second push; a change of another
  owner, open or closed, or with another tree, failed; `BASE=refs/meta/config` refused.
- `internal/serve`'s `ciPath` and `lib.sh`'s `ci()`: the new paths, in the
  tables that test them.
- `cmd/lapilli/chartrecipes_test.go`: the copies the same; the two hosts.

**A real Gerrit in CI: yes, if its account can be made without a person.**
`test/e2e/gerrit.sh`, a job `e2e-gerrit` in `.github/workflows/ci.yml` as
`e2e-backtest` runs Gitea (not required, its own timeout), with
`gerritcodereview/gerrit:3.14.6-3@sha256:67e155f50dc501cdb6e0cb00799f20a8e86dd32b8d05ce85e4a636708df93aa0`
(3.14.6, in the middle of the three supported; the digest is the tag's
index, read from Docker Hub). The image is "an out-of-the-box setup with
H2 and DEVELOPMENT account setup", on ports 8080 and 29418, ready "in a
few minutes" ([image](https://hub.docker.com/r/gerritcodereview/gerrit),
[docker-gerrit](https://gerrit.googlesource.com/docker-gerrit)). The
first account is an administrator (`capability.makeFirstUserAdmin`), and
`DEVELOPMENT_BECOME_ANY_ACCOUNT` signs in without a password. What is
**not documented** is making that account, and its token, from a script:
the web UI's sign-in is the only way the pages read describe. The e2e
tries it through the same HTTP requests the UI makes; if that needs
anything but documented behaviour to hold (a form's fields from Gerrit's
source), it is still in, as the Gitea e2e depends on Gitea's own
`admin user create`, but marked in the script as the part that breaks
first on an upgrade. It then: makes a project and the label and submit
requirement above (in `refs/meta/config`, by the admin, as a project's
owner would), pushes a change of rules, runs `gerrit.sh` with a
Prometheus, and checks the message, the tag hiding an older one on a new
patch set, the vote, and the submit requirement unmet while pending, met
at +1, and unmet again once the vote is deleted. In step 2 it grows
`recipes/changes/gerrit.sh` opening a change and reading it merged. `cmd/lapilli/workflow_test.go` maps the new scripts to the job,
and `go test ./cmd/lapilli -run 'Workflow|Reached'` runs.

**No real Bitbucket Data Center, in CI or out.** The image
(`atlassian/bitbucket`) needs a licence, and nothing on its page says how a
CI would have one. Atlassian's [timebomb
licences](https://developer.atlassian.com/platform/marketplace/timebomb-licenses-for-testing-server-apps/)
include a 10-user Bitbucket Data Center licence that expires in three
hours, for testing apps sold on its Marketplace; their terms for a public
project's CI weren't read, and a licence in a public workflow is a secret
this project would hold for Atlassian. So Bitbucket Data Center is checked
against a stand-in made from the OpenAPI descriptions, and
`docs/limits.md`, the README's section and the CHANGELOG say: "checked
against a stand-in built from Atlassian's API description, not against a
real server", with the list under *What only a real server can confirm*.
The stand-in's paths and fields are listed in its test with the four
descriptions they were checked against by hand, so that the next person
can check them again against a newer one; the descriptions themselves,
Atlassian's, aren't kept in this repository.

## Steps

**Step 1: backtests on both hosts, with the comment and the gate.** In one
pull request, about 2,500 lines with tests and docs:

1. `recipes/backtest/lib.sh`: `comment_max` and `host_edits`, each a few
   lines, a commit of its own, every host as it was. As built, one more, in
   a commit of its own too: `host_first`, a host's reads before the settings
   are taken (the moved-on check, the change's branch and the default branch
   must be known by then), and `host_patient`, the one wait on a 429.
2. `recipes/backtest/bitbucket-dc.sh` (about 230 lines): comment by
   activities and version, build status with `parent`, head from
   `BITBUCKET_DC_HEAD` or the API with the moved-on check, target from
   `toRef`, the 429 wait.
3. `recipes/backtest/gerrit.sh` (about 260 lines): message per patch set
   with the tag, the vote on `GERRIT_LABEL` (deleted where needed, +1,
   -1), head
   from the patch set, target from the change's branch, Gerrit Trigger's
   variables as defaults.
4. Stand-in tests (about 900 lines) in `cmd/lapilli/backtest_codehosts_test.go`,
   the description check, and a row each where tables list the hosts.
5. The README's two sections, the token scopes, `docs/pr-backtests.md`'s
   rows and the Gerrit set-up, `docs/limits.md`, the CHANGELOG under
   [Unreleased], ROADMAP.
6. `test/e2e/gerrit.sh` and the `e2e-gerrit` job (about 300 lines), if the
   account can be made as above; if not, step 2, and step 1's docs say
   Gerrit, too, was checked against a stand-in only.

What step 1 is honest about: Bitbucket Data Center from documentation
alone; Gerrit against a real server for what the e2e reads (or against a
stand-in, if the e2e moves); Gerrit Trigger's and Zuul's checkouts not
seen; how either host shows the report, not seen.

**Step 2: opening changes on both.** `recipes/changes/bitbucket-dc.sh`
(the existing flow, a row in `recipeHosts`); the `push_change` hook in
`recipes/changes/lib.sh`, then `recipes/changes/gerrit.sh` with its own
test file; the chart's two hosts and copies; Zuul's and Bamboo's paths in
`ci()` and `ciPath`, a commit of its own. The Gerrit e2e grows the change
opened and merged. Its edits to `recipes/changes/lib.sh` are small and
separate, since the rendered-rules work edits the same file.

**Later**, each its own: Zuul's speculative merge as HEAD (`ci_merge` from
what Zuul says it checked out, the base its first parent), once a real
Zuul shows it; Bitbucket's merge queue; a merge Bitbucket keeps of a pull
request, if one is documented; a `zuul` CI in serve's `knownCIs`, if Zuul's
tokens come to pin a repository; and what [runners.md](runners.md) and
[hooks.md](hooks.md) build on these scripts.

## Questions for the maintainer

All nine were decided on 2026-12-14, by the maintainer, as proposed: the
note is accepted as written.

1. **Gerrit's gate: a label of Lapilli's own, or Verified?** Proposed: its
   own (`GERRIT_LABEL`, no default), which a project's owner defines with
   a submit requirement; Verified's MAX is met by any CI's +1, and a
   label per `KEY` keeps keys apart. Where a runner's Verified vote is the
   gate already, no label is needed: the job's exit is the gate.
   **Decided on 2026-12-14, by the maintainer: Lapilli's own label, not
   Verified.**
2. **Gerrit's comment: a new message per patch set, and on a re-run only
   when the report differs?** Proposed: yes. Gerrit hides a tagged
   message on an older patch set, which is the closest thing to editing;
   deleting messages takes Administrate Server, never a CI's.
   **Decided on 2026-12-14, by the maintainer: yes: a new message per
   patch set, and on a re-run only when the report differs.**
3. **Ship Bitbucket Data Center checked only against a stand-in?**
   Proposed: yes, saying so in the README, `docs/limits.md` and the
   CHANGELOG, with the six things a real server must confirm, and asking a
   user with a server to run the recipe once and say; a licence in this
   project's CI, no.
   **Decided on 2026-12-14, by the maintainer: yes, checked against a
   stand-in only, saying so.**
4. **A Gerrit e2e whose account is made by the web UI's own requests,
   which the documentation doesn't describe?** Proposed: yes, pinned by
   digest, not a required check, the undocumented part marked in the
   script; a Gerrit that changes it breaks only that job.
   **Decided on 2026-12-14, by the maintainer: yes: pinned by digest,
   not a required check, the undocumented requests marked.**
5. **Bitbucket's least permission: read, or write?** Proposed: the README
   says repository read, as the API's description asks, and write where a
   server refuses read, until someone with a server says which.
   **Decided on 2026-12-14, by the maintainer: repository read, and
   write where a server refuses it, until a server says.**
6. **Gerrit changes: push to `refs/for/BASE`, or the REST API's Create
   Change?** Proposed: the push, with a Change-Id made from the proposal,
   looked for by its triplet before any push. It is how every host's
   change is written (git, with the credentials the CI gives), and Create
   Change's patch takes a diff whose applying isn't documented further.
   **Decided on 2026-12-14, by the maintainer: the push to
   `refs/for/BASE`.**
7. **A pull request that moved on (Bitbucket, the head from the API only):
   end without a status?** Proposed: yes: no report, no status, the job
   failed, as the newer commit's own run reports. `BITBUCKET_DC_HEAD`,
   from what started the job, is the fix where a runner gives it.
   **Decided on 2026-12-14, by the maintainer: yes: no report, no
   status, the job failed.**
8. **Zuul in step 1: only with the patch set checked out and
   `TARGET=refs/remotes/origin/BRANCH`?** Proposed: yes; the speculative
   merge as HEAD later, once a real Zuul shows what it checked out.
   **Decided on 2026-12-14, by the maintainer: yes: only with the patch
   set checked out, in step 1.**
9. **Host names in the chart: `bitbucket-dc` and `gerrit`, variables
   `BITBUCKET_DC_*` and `GERRIT_*`?** Proposed: yes. Gerrit Trigger's own
   variables also start with `GERRIT_`; the recipe's are named apart from
   them (`GERRIT_URL`, `GERRIT_USER`, `GERRIT_TOKEN_FILE`, `GERRIT_LABEL`),
   none of which the plugin's page lists.
   **Decided on 2026-12-14, by the maintainer: yes: `bitbucket-dc` and
   `gerrit`, `BITBUCKET_DC_*` and `GERRIT_*`.**

## Sources

Read on 2026-12-14.

Bitbucket Data Center:

- OpenAPI descriptions, 9.4, 9.5, 10.2, 11.0:
  `https://developer.atlassian.com/server/bitbucket/{9.4,9.5,10.2,11.0}.swagger.v3.json`
  (the reference pages, https://developer.atlassian.com/server/bitbucket/rest/v1100/,
  are drawn from them in the browser)
- https://confluence.atlassian.com/support/atlassian-support-end-of-life-policy-201851003.html
- https://confluence.atlassian.com/display/BitbucketServer/Checks+for+merging+pull+requests
- https://confluence.atlassian.com/display/BitbucketServer/HTTP+access+tokens
- https://confluence.atlassian.com/display/BitbucketServer/Improving+instance+stability+with+rate+limiting
- https://confluence.atlassian.com/display/BitbucketServer/Markdown+syntax+guide
- https://confluence.atlassian.com/bitbucketserver/configuration-properties-776640155.html
- https://developer.atlassian.com/platform/marketplace/timebomb-licenses-for-testing-server-apps/
- https://hub.docker.com/r/atlassian/bitbucket
- https://plugins.jenkins.io/cloudbees-bitbucket-branch-source/,
  https://github.com/jenkinsci/bitbucket-branch-source-plugin/blob/master/docs/USER_GUIDE.adoc
- https://www.jenkins.io/doc/book/pipeline/multibranch/
- https://confluence.atlassian.com/bamboo/bamboo-variables-289277087.html

Gerrit:

- https://www.gerritcodereview.com/support.html, https://www.gerritcodereview.com/3.10.html
- https://gerrit-review.googlesource.com/Documentation/rest-api.html
- https://gerrit-review.googlesource.com/Documentation/rest-api-changes.html
  (Set Review, List Change Messages, Delete Change Message, Delete Vote,
  Get Change, Move Change, Create Change)
- https://gerrit-review.googlesource.com/Documentation/rest-api-accounts.html
- https://gerrit-review.googlesource.com/Documentation/rest-api-projects.html
- https://gerrit-review.googlesource.com/Documentation/config-labels.html
- https://gerrit-review.googlesource.com/Documentation/config-submit-requirements.html
- https://gerrit-review.googlesource.com/Documentation/access-control.html
- https://gerrit-review.googlesource.com/Documentation/config-gerrit.html
- https://gerrit-review.googlesource.com/Documentation/config-robot-comments.html
- https://gerrit-review.googlesource.com/Documentation/pg-plugin-checks-api.html,
  https://gerrit.googlesource.com/plugins/checks
- https://gerrit-review.googlesource.com/Documentation/user-review-ui.html
- https://gerrit-review.googlesource.com/Documentation/user-upload.html
- https://gerrit-review.googlesource.com/Documentation/user-changeid.html
- https://gerrit-review.googlesource.com/Documentation/cmd-hook-commit-msg.html
- https://gerrit-review.googlesource.com/Documentation/user-search.html
- https://hub.docker.com/r/gerritcodereview/gerrit, https://gerrit.googlesource.com/docker-gerrit
- https://plugins.jenkins.io/gerrit-trigger/
- https://zuul-ci.org/docs/zuul/latest/job-content.html
- https://zuul-ci.org/docs/zuul/latest/config/project.html
- https://zuul-ci.org/docs/zuul/latest/config/secret.html
- https://zuul-ci.org/docs/zuul/latest/project-config.html
