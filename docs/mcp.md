# Ask it from an agent

`lapilli serve` speaks [MCP](https://modelcontextprotocol.io) at `/mcp`
(Streamable HTTP), so an agent can ask it what the pages show, and check a
change to the rules before anyone makes it. The agent can be Claude Code,
Cursor, VS Code, or one of your own:

```sh
kubectl -n monitoring port-forward svc/lapilli 8080
claude mcp add --transport http lapilli http://localhost:8080/mcp
```

`compare` is off until `--mcp-compare editors` (or `admins`) turns it on,
with roles set.

Six tools read what the pages show, each answer as JSON with a schema:

- `overview`
- `rules`: a rule's `suggestion` is a longer `for` from the last weekly digest, and its `keep_suggestion` a `keep_firing_for` from it ([design/keepfiringfor.md](design/keepfiringfor.md)); `weeks` is 1, 4 or 12 calendar weeks, the last the week in progress (`period` says from which day). `black` is the firings that caught nothing, judged; `unjudged` are those counted, not judged, in neither `black` nor `white` (so with `overview`'s weeks, `firings` = `white` + `black` + `unjudged`). `never_fired` is the rules that never fired in twelve weeks; `didnt_fire_in_period`, those that didn't fire in the weeks asked for; `still_firing`, the alerts on for `--long-firing` or longer at the last run, judged or not, of the rules listed or not, a hundred at most (`still_firing_total` how many), a rule listed having its own on it ([design/longfirings.md](design/longfirings.md))
- `rule`: a rule's definition and history, and what it is held to (`expectations`: budgets, catches and scenarios, [design/expectations.md](design/expectations.md)), and `rooms`: for each incident it caught that was looked at, how far its `for` (`by_for`) and its numbers (`by_number`) could have gone and still caught it, as the rules stood, with `little` when a change Lapilli itself would try would lose it ([Room in a catch](how-it-judges.md#room-in-a-catch)); in seconds (`for_seconds`, `longest_seconds`); left out with `--rooms=false`, or when none was looked at; `white_own_metric` and `own_metric`, when catches over the weeks shown were judged only by an impact signal that reads a metric the rule reads too ([numbers.md](numbers.md#judged-by-a-signal-on-a-metric-the-rule-reads-too)), left out at 0 and not given by `rules`
- `incidents`: with `caught_barely` on an incident that was caught, when how much room the catch had was worked out (true when each rule that caught it, the noisy ones apart, had little room; left out when it wasn't looked at)
- `firings`: with their labels
- `outcomes`

The seventh, `compare`, is the one an agent can't do by itself. The agent
writes the changed rules as a Prometheus rule file. Lapilli replays them,
as they are and as proposed, against the metrics' history over the days
before (up to 14), and judges both against the ledger's incidents. A
comparison takes 20 rules at most and answers within 25 seconds; each is one of the tries an hour the agent has,
counted apart from the person's it acts for, as `incident`'s are. It
answers with how often each rule would have fired, and which incidents it
would have caught, sooner or later or not at all. The agent proposes and
Lapilli measures. Once the change is merged, `outcomes` says whether it
did what `compare` said. When changes have been measured, `compare` also
answers with `track_record`: how many were measured (`measured`), how many
came out as predicted (`as_predicted`) and how many fired more
(`fired_more`) or fewer (`fired_fewer`) than predicted. Counts only, of all
the rules: they say how far a backtest here has held, not whether this one
will.

With `incident` (an incident's id as serve has it written down), `compare` answers for that incident alone: the period is its hours, every rule is replayed on both sides (the rules left alone too, unlike a pull request's backtest through serve, which counts them as serve's record has them), and the answer is `incident_change` (`change` is `caught_both`, `lost`, `gained`, `missed_both` or `not_known`, `sooner_ns` how much sooner the first catch comes, negative for later, and each side's catches), or `incident_unchanged` when nothing that decides when a rule fires differs. It goes with none of `room`, `sweep`, `by_week` and `days`.

With `by_week: true`, `compare` also answers with `by_week`, the
comparison cut by week as `lapilli verdict --compare --by-week` cuts it
([compare.md](compare.md#week-by-week)): each week's firings, those that
caught something and nothing, and incidents lost or gained, before and
after, of the rules that differ. The weeks are counted back from the end
of the period, so give `days: 14` for two whole weeks; what is left at its
start is a `short` week. `week_tally` adds the whole weeks up, as the
summary's `weeks` does, with `left_out`, the rules that differ that
couldn't be replayed on a side and so are in no week's count. Without it,
the answer has neither.

With `room: true`, `compare` also says which catches the change keeps with
little room now ([compare.md](compare.md#still-caught-with-little-room-now)):
`rooms`, each the incident, the rule, its room `before` (not given for a rule
added) and `after`, how far its `for` and its numbers could go and still catch
the incident, and `others`, the other rules that aren't noisy and catch it
after the change; `room_tally` (`looked`, `little_now`, `little_before`,
`cut`, `over`) and `rooms_cut`. No label of a series a rule read, and none of what the history answered: how far a `for` or a number could go, what a value reached and how long a stretch held are 0, as in a pull request's backtest, and what is left is what the rule says and whether the one step tried still caught the incident. It asks the history
again, within the time `compare` has. Without it, the answer has none.

With `sweep: true`, `compare` also sweeps the numbers around each rule the
change tunes ([compare.md](compare.md#the-numbers-around-a-change)): a rule that
moves its number, its `for` or both and nothing else of its condition, or its
`keep_firing_for` alone (tried with each `keep_firing_for`), three at
most, tried as `sweep` tries a rule, with the rule before (`before: true`) and
the change (`now: true`) among the rows; `sweep_grid: true` tries every pair of
a Grafana rule. The answer has `sweeps`, each as
`sweep` gives it, `sweep_tally` (`swept`, `better`, `more` and `cut`) and
`sweeps_cut`. It asks the history again, within the time `compare` has left
after the room, half of it; with under 3 seconds of that, none is swept, said as
cut. Without it, the answer has none.

`--mcp-compare` also gives `test_expectation`: it checks what a rule is
held to (an expectations text, such as a pull request's, or serve's own),
or a rewrite of the rule, against the rule replayed over the twelve weeks
to now, and says, per item, met, broken or not known, as it is and
rewritten ([design/expectations.md](design/expectations.md), step 3). A
scenario's promtool test file, given in `tests` by its path, is run by
serve's `--promtool`, once it is read as promtool would expand it and is
within bounds, and within `--promtool-memory` on Linux (a rewrite's
annotation template can ask promtool for more memory than a test file
says: past it, the scenario is not known), one promtool at a time across
serve: one waiting for serve's own scenarios longer than the check's time
is not known, saying so. Given a rewrite that meets
every expectation, losing no incident the rule catches, the rule as it is
and rewritten each replayed to the end, it answers with `post`: Markdown,
marked as an agent's rewrite backtested by Lapilli, saying whose
expectations it meets (serve's own for the rule, or the ones the agent
gave, which aren't necessarily what the rule is held to), with the
numbers before and after, which the agent or a person may post on the
pull request. Lapilli posts nothing; without `post`, the items and the note say
why. One check runs at a time, with `compare`'s, and each is one of the tries
an hour as `incident` is.

`--mcp-compare` also gives `incident`: it backtests one incident written
down (`id`, as `incidents` gives it) with the rules in effect now, as the
"Backtest it with the rules in effect now" button on its page does, over
the incident's own hours, as `lapilli verdict --incident` does. It answers
with `view`: the rules that would catch it and how long after it started
(a negative delay is before), those that would fire only once it was over,
those that nearly would (a shorter `for`, a nearer number), `rooms`, how far
each rule that would catch it could change its `for` (`by_for`) and its numbers
(`by_number`) and still catch it, with `little` when a change Lapilli itself
would try would lose it, and `caught_barely` when every rule that isn't noisy
has little room ([Room in a catch](how-it-judges.md#room-in-a-catch)), and `not_known`
when nothing replayed caught it while a rule couldn't be replayed
(`not_replayed` names them); `caught_then` is the first rule that caught it
as the rules stood then, from the ledger. With `rule` and `expr`, `for` or
both, the answer is `change` instead: every rule replayed as it is and as
changed, and whether the change catches the incident both ways (and how
much sooner or later), loses it, gains it, or isn't known; a change to
nothing that decides when a rule fires answers `unchanged`, with nothing
replayed. A Grafana rule isn't changed here, and an incident that isn't
judged against (an impact window not yet confirmed among them), started
before the runs began, is too recent or lasted over 14 days is refused.
When the rule that caught it then couldn't be replayed, the rules now can
be said to catch it sooner, never as soon, later or not at all: compare
`caught_then` with `not_replayed`. One comparison runs at a time, with
`compare`'s, within 25 seconds, and each is one of the tries an hour the
person the agent acts for has, as proposals are, an agent's counted apart.

`--mcp-compare` gives `sweep` as well: `{"rule"}` names one rule in effect, and
Lapilli replays it as `lapilli verdict --sweep` does, with round numbers around
its own and `for`s from none to an hour, over the twelve weeks to now less
`--settle` (or since the runs began), judged against the ledger's incidents and
what people said of its firings. It answers with the report `--json` gives, every
pair: the number and `for_ns`, and over the days chosen on (`chosen`) the
firings, black stones, those with no record, the incidents about the rule, how
many it caught and the median delay; with a period of 14 days or more, the last
7 days kept apart (`checked`) and whether the pair holds, is the same or is worse
there than the rule as it is (`checked_vs_now`). `now` marks the rule as it is.
`keep_firing_for` lists the rule with its own number and `for` and each
`keep_firing_for` (`keep_firing_for_ns`: its own, 5m to 1h), shortest first,
judged the same way and not on the front; `keep_firing_for_why_not` says why
there are none (the rule's source has none to set) or that time ran out.
A rule whose number isn't swept (`number_swept` false, `why_not` says why) has
its `for` swept alone. A Grafana rule's pairs are each a replay of its own
(`replays`), so they are a cross (`grid` is `cross`, `grid_replays` what every
pair would take) unless `grid: true` asks for every pair; one with several
numbers has each moved alone (`numbers`, and `moves` on each row). With fewer than 5 incidents about the rule, what the
pairs catch is too few to go by. It picks nothing: an agent proposes a pair
with `propose`, for a person to approve. One comparison runs at a time, with
`compare`'s, a sweep is one of the tries an hour as `incident` is, and a
sweep that runs past `--timeout`, or 90 seconds, is refused. A Grafana
rule's sweep takes 50 replays at most, and out of time answers the rows judged
so far; `left_out` counts the pairs not tried either way.

Nothing an agent asks for changes anything: `compare`, `incident`, `sweep` and
`test_expectation` replay and keep nothing, and each is a try. So is `propose_expectation`, which replays too. Tries are counted, and so is the time they hold the comparison: an agent whose backtests have held it for 15 minutes in the last hour, counted apart from the person it acts for and from every other agent, waits until they have not. A request refused for what it is given, or because another comparison is running, is not a try. With `--mcp-propose editors`
(or `admins`), `propose` keeps a change to one rule, or to what it says, or a new rule (kind `add`, where `places` says one may go, telling only whom the rules there tell, one of their contact points where every Grafana rule there names one (`places`' `must_tell`), its labels plain text, held to the expectations given: no one approves it while one is broken), as a proposal ([Changing rules](changing-rules.md)),
marked as an agent's, for someone other than the person it acts for to
approve in the UI, and `backtest_again` backtests a stale proposal again,
as an editor does from its page. No tool approves or applies one. With it
too, `propose_expectation` keeps a draft of what one rule is held to,
checked as `test_expectation` checks it, for someone other than the person
the agent acts for to accept or drop on the rule's Expectations tab; it
counts toward that person's 20 proposals an hour.

- **Access.** Agents come through the same sign-in as the pages (with
  `--oidc-issuer`, an ID token as a bearer token), and
  everyone gets the tools that read. An agent with no person behind it
  signs in with a service account's token, which an admin makes on the Roles
  page: `claude mcp add --transport http lapilli https://lapilli.example.com/mcp
  --header "Authorization: Bearer lapilli_sa_..."`. It has the account's
  role (a viewer's, or an editor's of every team or of one, so `--mcp-compare`
  and `--mcp-propose` name it as an editor); what it proposes is kept under
  `sa:NAME`, counts against the account's own 20 proposals an hour, and can't
  be approved by the person who made its token; it never approves
  ([serve-running.md](serve-running.md#service-accounts)). `compare` runs PromQL the agent wrote
  with Lapilli's access to Prometheus, and, for a rule kept in Loki, LogQL
  the agent wrote, sent to the Loki (or through Grafana's data source
  proxy) with Lapilli's token, so only those `--mcp-compare` names get it,
  and one comparison runs at a time.
- **Browsers.** Requests from web pages are refused: a browser sends an
  `Origin`, an agent doesn't. The one exception is a request from
  `--external-url`.
- **Text people wrote.** Incident titles, notes and labels reach the agent
  as people wrote them, and the server tells it to treat them as data.
