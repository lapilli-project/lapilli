# Tasks kept in step with a tracker

A task in Lapilli (tune a rule, write one, retire one, decide about an
incident) says who does what by when; the work itself is tracked where the
team tracks the rest. These scripts keep the two in step, one for each of
GitHub, GitLab, Jira (Cloud, and Data Center or Server), Linear, Azure
Boards, Shortcut and YouTrack, alike. Run one every few minutes. Each run:

1. makes an issue for each open task without one (`open` or `doing`), with
   the task's title, text, rule or incident, team, assignee, due date and a
   link back to its page in Lapilli (with `--external-url`), and puts the
   issue's URL back on the task, as its link;
2. reads the issue of each task that has one, and moves the task as the
   issue was moved:
   - an issue closed since the task's status was set closes the task:
     `done`, or `dropped` when the issue was closed as not to be done
     (GitHub's "not planned", Jira's "Won't Do" and the like, Linear's
     canceled, YouTrack's "Won't fix", "Duplicate" or "Obsolete"; GitLab
     closes one way, so `done`);
   - a task the job closed because its issue was is opened again when the
     issue is;
   - with `CLOSE_ISSUES=true`, an issue whose task someone closed in
     Lapilli is closed too, unless the issue changed after the task was
     closed: then someone is still at it, and it is left open.

   Who set a task's status, and when, is what Lapilli says
   (`status_by`, `status_at`), not who last edited the task: reassigning
   a task the job closed doesn't make its close a person's. Once the
   change that set it is pruned, Lapilli gives neither, and the task is
   taken as closed by someone other than the job: it isn't reopened with
   its issue.

Anything else is left as it is: a task reopened in Lapilli doesn't reopen
its issue, and a task whose link is another tracker's isn't read. Only an
issue the script's own account made for that task is followed or closed:
one an editor linked by hand to someone else's issue, or to the job's issue
for another task, is left alone (and the run says so). So is a task whose
issue was deleted in the tracker: the run says so each time, and doesn't
fail for it; clear the task's link in Lapilli to have a new issue made.

They need `sh`, `curl` and `jq`. Lapilli's side is the port
`--jobs-listen` opens, with `--tasks-token-file`, a token of its own:

```sh
lapilli serve ... --jobs-listen :8082 --tasks-token-file tasks-token
GITHUB_REPO=example/alerts GITHUB_TOKEN_FILE=gh-token \
  LAPILLI_TOKEN_FILE=tasks-token recipes/trackers/github.sh http://lapilli:8082
```

| Script      | Settings                                                                          | The tracker's token may          |
|-------------|-----------------------------------------------------------------------------------|----------------------------------|
| `github.sh` | `GITHUB_REPO`, `GITHUB_TOKEN_FILE`; `GITHUB_API`, `GITHUB_WEB` for Enterprise; `GITHUB_LOGIN` | read and write the repo's issues |
| `gitlab.sh` | `GITLAB_PROJECT` (its path), `GITLAB_TOKEN_FILE`; `GITLAB_URL` when self-managed   | `api`                            |
| `jira.sh`   | `JIRA_URL`, `JIRA_EMAIL`, `JIRA_TOKEN_FILE`, `JIRA_PROJECT`; `JIRA_ISSUE_TYPE` (Task) | browse, create, transition       |
| `linear.sh` | `LINEAR_TEAM` (its id), `LINEAR_TOKEN_FILE`                                        | read and write the team's issues |
| `azure-boards.sh` | `AZURE_DEVOPS_ORG`, `AZURE_DEVOPS_PROJECT`, `AZURE_DEVOPS_TOKEN_FILE`; `AZURE_DEVOPS_URL` for Azure DevOps Server; `AZURE_BOARDS_TYPE` (Task), `AZURE_BOARDS_DONE` (Done), `AZURE_BOARDS_REMOVED` (Removed) | a personal access token with Work Items (read and write) |
| `shortcut.sh` | `SHORTCUT_TOKEN_FILE`, `SHORTCUT_STATE` (the workflow state stories are made in, by id); `SHORTCUT_DONE_STATE` | an API token: read and write the workspace's stories |
| `youtrack.sh` | `YOUTRACK_URL`, `YOUTRACK_TOKEN_FILE`, `YOUTRACK_PROJECT` (its ID, as `OPS-12` starts); `YOUTRACK_STATE_FIELD` (State), `YOUTRACK_DONE` (Fixed), `YOUTRACK_DROPPED` (Won't fix) | a permanent token of a user who may read the project, and create, update and comment on its issues |
| `jira-dc.sh` | `JIRA_URL`, `JIRA_TOKEN_FILE`, `JIRA_PROJECT`; `JIRA_ISSUE_TYPE` (Task) | a personal access token (Jira 8.14 or later): browse, create, transition |

A GitHub App's installation token, and Actions' `GITHUB_TOKEN`, can't ask
`GET /user` who they are: set `GITHUB_LOGIN` to the account the token
writes issues as, `NAME[bot]` (Actions: `github-actions[bot]`); its issues
are then searched for as `author:app/NAME`. A personal access token,
classic or fine-grained, needs none. GitLab's, Jira's and Linear's tokens
say who they are (GitLab's project and group access tokens as their bot
users), so need nothing more; so do YouTrack's and Jira Data Center's.

Azure Boards keeps a work item's description as HTML, so its marker is the
tag `lapilli-task-ID`, as Jira's is a label, and a team's tag is
`lapilli-team-NAME`; its states are read by name (`Removed` is dropped,
`Done` and `Closed` done), as its processes name them, and
`AZURE_BOARDS_DONE` and `AZURE_BOARDS_REMOVED` say which a closed item
goes to (the Basic process has no `Removed`: set it to `Done`). A Shortcut
story in a done state is done, one archived dropped; a dropped task's story
is archived. A story is taken for the job's by the member who asked for it
(`requested_by_id`), its label and its last line; a member of the
workspace can change who asked for a story, so in Shortcut, unlike the
others, someone who can edit a story can make it look like the job's.

A YouTrack issue ends with the marker line, as GitHub's does, and is taken
for the job's by its reporter (the token's user, which YouTrack doesn't let
be changed) and its project; it is found again by search (`project: {OPS}
reporter: me "lapilli-task-ID"`). One resolved (YouTrack's `resolved`, the
time it was) closes its task: `dropped` when its state is
`YOUTRACK_DROPPED` or says so (Won't fix, Duplicate, Obsolete, Incomplete,
Can't reproduce), `done` otherwise. `CLOSE_ISSUES` sets the state field
(`YOUTRACK_STATE_FIELD`) to `YOUTRACK_DONE` or `YOUTRACK_DROPPED`, as an
issue's custom field is set (`POST /api/issues/ID`); a field a
state-machine workflow keeps moves by its transitions alone and refuses
that, so close those issues in YouTrack. The project's database id, which
an issue is made in, is looked up among the projects the token reads
(`GET /api/admin/projects`, a thousand at most). A comment whose visibility
is limited to some groups or users isn't copied.

Jira Data Center (and Server) is as Jira Cloud, by REST API v2, with a
personal access token as a Bearer token (Jira 8.14 and later), users by
their key, and text in wiki markup rather than Atlassian Document Format:
the task's text and its names go in a `{noformat}` block, so a PromQL
selector's braces aren't taken for a macro and `[~name]` mentions no one,
and a comment posted from Lapilli is quoted in one, before its marker,
with who wrote it in the block too where `COMMENT_NAMES` names them, so a
name the sign-in proxy gives mentions no one either; a `{noformat}` in
either is broken by a zero-width space,
so it can't end the block. A project whose fields use the plain text
renderer shows the `{noformat}` lines as they are. A Jira Data Center that
doesn't give `statuscategorychangedate` is read by `resolutiondate`, as
Cloud's can be (below). Its account's key is `JIRAUSER` and a number for
an account made since Jira 8.4, or its user name before; one with a
character other than letters, digits and `. _ : -` isn't taken.

And for each: `LAPILLI_URL` (or the first argument), `LAPILLI_TOKEN_FILE`,
`CLOSE_ISSUES` (`false`), `COMMENTS` (`false`, below), `MAX_COMMENTS` (200), `MAX_ISSUES` made in a run (50; the rest wait for
the next), `MAX_PAGES` of 200 tasks (20) and `SYNC_DAYS`, how long after
its last change a task done or dropped is still checked against its issue
(30, at most 3650). Lapilli leaves the others out of what it gives
(`updated_after`), so tasks closed long ago, however many, aren't paged
through; `MAX_PAGES` bounds the open tasks and those closed lately, each,
and `MAX_BYTES` what each of those listings reads (268435456, 256 MiB).

Each token goes where its address points, and `curl` is given that
address's scheme alone. The tracker's API (`GITHUB_API`, `GITLAB_URL`,
`JIRA_URL`, `LINEAR_API`, `AZURE_DEVOPS_URL`, `SHORTCUT_API`, `YOUTRACK_URL`, where given)
is `https://`, on whatever port and path, or this machine's over `http://`
for tests (`127.0.0.1`, `[::1]` or `localhost`); or, with `PLAIN_HTTP=true`
(default `false`), `http://` to any host, for a self-managed GitLab, Jira,
YouTrack or Azure DevOps Server reached over plain http inside a cluster, its token read
by whatever is on the way; `LAPILLI_URL` is `http://`
or `https://`, as serve's port is reached inside its cluster, where plain
http should stay. One with a user or token before `@` is refused, and
neither an address nor a token is said. A token file holds the token
alone, on one line, with what an editor leaves after it (spaces, a
carriage return) dropped: GitHub's, GitLab's, Shortcut's and Jira Data
Center's of the characters a Bearer token is written in (letters, digits and
`- . _ ~ + / =`); Lapilli's, Jira Cloud's, Azure DevOps', Linear's and
YouTrack's (`perm:` and what follows) of any but a tab or another control
character. An answer, Lapilli's or the tracker's, is 16 MiB
at most, whatever `curl`'s version: the scripts cut what `curl` writes, as
before 8.4 `--max-filesize` holds to that bound only an answer that says its
length. Past it, the task is skipped, or the run stops, as with any answer
that fails.

A request, Lapilli's or the tracker's, is asked again three times at most,
by the script, not by `curl --retry`: after a second, then twice as long
each time, or as long as the answer's `Retry-After` says, a minute at most.
A read (Linear's queries and Azure Boards' search among them, which go as
POSTs), or a write a second try leaves as the first did (a state, a link),
is asked again where the connection was refused, the answer didn't come
within 30 seconds, or it said 408, 429, 500, 502, 503 or 504. A write that
makes something (an issue, a comment, a transition) is asked again only
where it can't have been taken: the connection refused, or a 408 or 429.
Any other answer may come after the tracker took it (a proxy says 502 or
503 then), so the task is skipped for the run, and the next run finds the
issue or the comment by its marker rather than making it twice.

What an issue is made with is in the script's `.jq`: the title, the labels
(`lapilli`, the task's kind, its team, where the tracker takes labels by
name, Jira's as `lapilli-team-NAME`; Linear takes them by id, so add
`labelIds` there, and YouTrack's tags are made and shared beforehand and
given by id, so add `tags` there), the issue type. They are made to fit: a Jira summary is
one line, a GitHub label 50 characters at most.
Change it there. The text ends with `Kept in step with Lapilli:
lapilli-task-ID` (Jira: the label `lapilli-task-ID`): that is how an issue
made by a run that couldn't put its link back is found again, rather than
made twice, so leave it in, and the label `lapilli` too where the tracker
takes labels by name. An issue is found again only among those the
tracker's token's own account made (and labelled `lapilli`): anyone may
write `lapilli-task-ID` in an issue of their own, and it isn't taken for
the task's. And only by that line: the issue's last line starting `Kept in
step with Lapilli:` must be the task's, exactly. The task's own text comes
before it, so a marker written in a task (by an editor, or in an agent's
proposal) isn't taken for another task's; lines people add below it in the
tracker are passed over. In Jira the issue's one label starting
`lapilli-task-` must be the task's, and a team's label is
`lapilli-team-NAME`, so a team's name is never a marker. GitHub's search
can take a minute to find a new issue; a run that failed between making one
and linking it is put right by a later run.

## Comments, both ways

With `COMMENTS=true`, each run also keeps the comments of each linked task
in step with its issue's, every tracker alike. **It publishes what people
write on tasks in Lapilli to whoever can read the issue**: on a public
repository, to everyone. Turn it on only where that is meant.

- a comment people wrote on the task in Lapilli is posted to the issue
  once: "Written in Lapilli:", the comment quoted line by line (so no line
  of it starts a quick action or a heading), and a last line `Kept in step
  with Lapilli: lapilli-comment-ID`. Who wrote it is said only with
  `COMMENT_NAMES=true`: the sign-in proxy's name for a person is often
  their email. Lapilli keeps the tracker's id for each comment posted, and
  a comment it knows was posted is never posted again; one posted by a
  run that failed before Lapilli could note it is found again by its last
  line. With more comments on the issue than a run reads (1,000; Linear
  500), nothing is posted to it;
- a comment on the issue that the token's account didn't write, that
  isn't the tracker's own (GitLab's system notes, Azure Boards' deleted
  comments, Shortcut's), and that everyone who reads the issue may read
  (not Jira's restricted to a role or group, nor GitLab's internal notes,
  nor YouTrack's limited to some groups or users),
  is copied to the task once, as the tracker's: who wrote it as the
  tracker names them, when, and its text. It shows on the task's page as
  written "in the tracker", and no one can change it there. One with no
  text (an image alone) says so; one longer than Lapilli keeps (10,000
  characters) is cut, and says the rest is in the issue. What doesn't
  show as written is kept as what does: each character of the text that
  turns it around, or is a control character, as U+FFFD, and a name that
  doesn't show as "someone". So every comment is kept under the tracker's
  id for it, and none is sent again, ahead of those after it. A task
  keeps 1,000 comments from its issue; once it does, the job sends no
  more for it.

A comment edited after it was carried is carried again, either way, by
when each was last changed. A comment people wrote here, changed after the
tracker last changed the job's post of it, has the post changed to what
would be posted now, unless the post holds that already, as the tracker
gives back what it was sent (in Jira Data Center's block, GitLab's lines
starting with `/` escaped, Azure Boards' text read as HTML): a save in
Lapilli that changed nothing edits nothing in the tracker. A comment from
the tracker changed there after Lapilli copied it is taken again, as the
tracker's, with the tracker's time for the change, and Lapilli keeps only
an edit later than the one it has, so each is taken once. The times are
the tracker's and Lapilli's, two clocks, as with `CLOSE_ISSUES`: an edit
here within their difference after the post may be missed. Only the job's
own post is changed; one someone changed in the tracker since isn't
changed back until the comment is edited again here. An edit the tracker
refuses (a 4xx) is said and passed over, as it is each run, and holds up
neither the task's other edits nor the tracker's. A comment deleted
isn't followed, either way ([trackers.md](../../docs/design/trackers.md),
"Edits followed"). `MAX_COMMENTS` bounds how many go each way for a task
in a run, posts, copies and edits each; the rest go the next. A comment changes when an issue last changed, not when
its state did: a task follows its issue's state by the time the tracker
says the state changed (GitHub's and GitLab's `closed_at`, Jira's
`statuscategorychangedate`, Linear's `completedAt` and `canceledAt`, Azure
Boards' `StateChangeDate`, Shortcut's `completed_at`, YouTrack's
`resolved`, and for a story
archived, when its history says it was), so a comment on a closed issue,
the job's own among them, doesn't close a task reopened in Lapilli. A Jira
that doesn't give `statuscategorychangedate` is read by `resolutiondate`;
an issue closed there without a resolution has neither, and follows its
last change, a comment's too. A Shortcut story whose history doesn't say
when it was archived doesn't drop its task. Jira takes a comment as text nodes, so nothing in it
becomes a link or a macro; GitLab gets a line starting `/` escaped, as
the issue's text is. A copied comment isn't told to the notice webhook or
Slack: the tracker told people.

## What the token can do

The tasks token reads tasks, a page at a time
(`GET /api/v1/tasks?linked=false|true&status=open,doing,done,dropped&updated_after=TIME&after=ID&limit=N`,
each with `status_by` and `status_at`, who set its status and when), and
sets a task's `link` and `status` (`PATCH /api/v1/tasks/{id}`), reads its
comments (`GET /api/v1/tasks/{id}/comments`) and adds one from the tracker
(`POST /api/v1/tasks/{id}/comments` with `text`, `author`, `ref`, the
tracker's id for it, kept once a task, and `at`; 1,000 a task at most; the
answer says whether it was `kept`, and `as_sent`), notes that one people
wrote was posted (`PATCH /api/v1/tasks/{id}/comments/{comment}` with
`posted`, a ref no other comment on the task has), takes the edit of one
copied in from the tracker (the same, with `text` and `edited`, when the
tracker says it changed: kept only when later than the one kept, and the
answer says whether it `changed`), and
nothing else: it can't make, delete or retitle a task, read anything but
tasks, or reach the UI. A link is an `https` URL of 2,048 characters at most
with no user name in it, set once: a job doesn't move a task from one issue
to another, and the same link again changes nothing. What it does is noted
in the changes as `tasks-token`, isn't counted as anyone's use of Lapilli,
and isn't told to the notice webhook: the tracker has told people, and
whoever holds the token can't fill the outbox. It can't hold
the same value as the incidents, firings or notifications token; Lapilli
refuses to start, and refuses each request, when it does. It has its own
rate (5 a second, bursts of 100) and its own turn.

## What the scripts trust

- Tokens are read from files and given to `curl` on stdin, never on a
  command line.
- Settings are checked before anything is asked: the repository, project
  or team is an id of the shape the tracker gives, numbers are numbers.
- What Lapilli answers is checked before it reaches a request: a task's id
  is a number, a page moves on, and no more than `MAX_PAGES` and
  `MAX_BYTES` are read.
- An issue is the task's only when the token's own account made it, with
  the task's marker as the script writes it (and in Linear, in the team):
  one someone else wrote, one whose text merely names the marker, or one
  linked by hand, is neither taken, followed nor closed. The account is
  asked of the tracker once a run (GitHub's and GitLab's `/user`, Jira's
  `/myself`, Linear's `viewer`, YouTrack's `/users/me`), or given
  (`GITHUB_LOGIN`).
- A URL from the tracker is followed only as the issue's own: the
  reference (a number, a key) is taken out of a link that starts with the
  tracker's own address and checked, and the request is built from the
  settings and that reference. A link that isn't one of the tracker's
  issues is never written to Lapilli, and stops the run.
- When the tracker or Lapilli fails for one task (an issue the tracker
  won't make, can't give or won't close; a write Lapilli refuses), the run
  says so, writes nothing for that task, and goes on with the rest; it
  then exits non-zero. An issue the tracker says isn't there (GitHub's 410
  for one deleted, a 404, Linear's "Entity not found") is deleted only when
  the tracker still gives the repository, project or team: then it is said
  and its task left alone, and the run doesn't fail for it; a token that
  lost its access fails the run. One task the tracker refuses doesn't hold up every
  other. When it can't go on at all (the tracker can't say who its token
  is or can't be searched, a link that isn't the tracker's, an answer from
  Lapilli not to be trusted), it stops there.

Each is tested against a stand-in for the tracker's documented API and
Lapilli's own port: `go test ./internal/serve -run TestTrackerRecipe`.
None is yet checked against a real account. YouTrack's and Jira Data
Center's follow:

- YouTrack's REST API: issues, an issue, its comments, `users/me`, the
  projects, and the search's attributes:
  https://www.jetbrains.com/help/youtrack/devportal/resource-api-issues.html,
  https://www.jetbrains.com/help/youtrack/devportal/operations-api-issues.html,
  https://www.jetbrains.com/help/youtrack/devportal/resource-api-issues-issueID-comments.html,
  https://www.jetbrains.com/help/youtrack/devportal/operations-api-issues-issueID-comments.html,
  https://www.jetbrains.com/help/youtrack/devportal/resource-api-users-me.html,
  https://www.jetbrains.com/help/youtrack/devportal/resource-api-admin-projects.html,
  https://www.jetbrains.com/help/youtrack/devportal/api-howto-create-issue-with-fields.html,
  https://www.jetbrains.com/help/youtrack/devportal/api-entity-StateMachineIssueCustomField.html,
  https://www.jetbrains.com/help/youtrack/cloud/search-and-command-attributes.html;
  its permanent token, as a Bearer token:
  https://www.jetbrains.com/help/youtrack/devportal/authentication-with-permanent-token.html
- Jira Data Center's REST API v2 (9.12): `myself`, `search`, `issue`, its
  comments and transitions, `project`:
  https://docs.atlassian.com/software/jira/docs/api/REST/9.12.0/; its
  personal access tokens:
  https://confluence.atlassian.com/enterprise/using-personal-access-tokens-1026032365.html;
  its rate limits, which answer 429 with `Retry-After`:
  https://confluence.atlassian.com/adminjiraserver/improving-instance-stability-with-rate-limiting-983794911.html

## In the chart

```yaml
serve:
  trackers:
    tokenSecret: {name: lapilli-tasks, key: token}
    tracker: github
    trackerTokenSecret: {name: github-issues-token, key: token}
    env: {GITHUB_REPO: example/alerts}
    image: YOUR-IMAGE-WITH-SH-CURL-AND-JQ@sha256:...
```

runs the script as a CronJob every five minutes (`schedule`), with the
NetworkPolicy letting it reach the jobs port alone. `tokenSecret`
alone, without `tracker`, opens the port for a job of your own, named in
`serve.jobsAPI.from`.

## Another tracker

Write `t_me`, `t_find`, `t_create`, `t_ref`, `t_state` and `t_close` (and
`t_comments` and `t_comment`, for comments; a comment's `edited` time and
`t_edit`, for its edits, each followed only where the recipe has it, and
`t_shown` where the tracker gives a comment back otherwise than it was
sent) as
`lib.sh` says, set `name`, and call `sync_tasks`; `lib.sh` has `fetch` for
requests, `gone` for an answer that says an issue isn't there, and the jq
`kept` for the marker line. Please send it here.
