# Taking a change back when it misses an incident

Status: accepted 2026-12-24, with the questions at the end answered as
recommended. All three steps are built.

## Why

A change to a rule is approved on its backtest: the last twelve weeks. What
comes after can differ. A longer `for` that lost no incident in twelve weeks
can lose the next one. Today a person has to notice that, find the change
and ask to undo it. Lapilli can notice: it has the rule as it was, the rule
as it is, and the incident.

## What it does

An approver may tick a second box when approving a change, off by default:

> Take it back if, within four weeks, it misses an incident the rule as it
> was would have caught.

From when the change is applied, each incident written down or changed is
checked, for four weeks:

1. The rule as it was, kept with the proposal, is replayed over the incident
   beside the rule as it is, over the same history, as a backtest does.
2. The change is taken back when all of these hold: the rule as it was
   catches the incident, the rule as it is doesn't, and no other rule caught
   it.
3. Taking it back is the undo there is today, a proposal of its own, by the
   path the change took. Through an API the rule is written back. By a pull
   request the recipe opens the revert, and a person merges it.

It happens once for a change. The undo's page says which incident, what each
rule did over it, and who approved this when. It is told as any undo is.

When another rule caught the incident, nothing is taken back: the change's
page says so, and a person decides.

## What it doesn't do

- **No change nobody approved.** The box is part of the approval, signed with
  the form as the approval is. Without it nothing is taken back. An agent
  can't tick it. With `--approvals 2`, the first approver's choice is shown
  to the second, who approves it with the change.
- **Only going back.** It writes the rule as it was, never a new value.
- **Only a `for`, a threshold and turning a rule off.** A deletion, a new
  rule and a change of words are undone by a person.
- **Nothing on a guess.** An impact window nobody has decided isn't an
  incident. A replay that fails, is cut short, or has no history over the
  incident decides nothing: it is tried again, and the page says so.
- **Nothing over someone else's change.** When the rule changed since, the
  undo is refused, as today.

The pause, a change freeze and the hourly limit hold it as they hold any
change. It waits, and says so.

## What it needs

- **Incidents written down.** With none, nothing is ever taken back. The box
  says so when no incident began in the last twelve weeks, so that nobody
  relies on it.
- **An undo of a rendered rule.** The recipe was given a rendered rule's `for`
  or threshold but not its undo, so a change written into a chart was undone
  by hand ([rendered-changes.md](rendered-changes.md)). An undo there is the
  same change with its two values and hashes the other way round, and is
  found the same way (step 1).

## Building it

1. The undo of a rendered rule, through the recipe. Useful by itself. As
   built, the value to put back is read from the file as it was, and is put
   back in the file as it is now: what a chart renders changes with any rule
   in it.
2. The check alone: for four weeks after any change, its page says when the
   rule as it was would have caught an incident that it missed, and offers
   the undo. Nothing is written. As built:
   - A change is checked once applied: a `for`, a threshold or a rule turned
     off, with `--changes` on and rules replayed. An incident counts when it
     starts after the change took effect and within four weeks of that, and
     is looked for a week longer, so that one written down late is seen. An
     impact window nobody has decided doesn't count. A rule changed since is
     no longer checked.
   - An incident is checked once the runs are past its end by as long as the
     rules take to fire, and `--settle`. One the rule itself caught is done.
     Otherwise that one rule is replayed over the incident's hours, as it was
     and as it is. When only the rule as it was catches it, the incident is
     missed, or covered when other rules caught it, as the ledger says when
     the page is read.
   - A replay that fails or is cut short decides nothing. It is tried again
     after an hour, then two, then four, up to a day.
   - A round replays three incidents at most and waits for any other
     comparison to end. It keeps what it found in the ledger's `meta`, one
     value for each change, of 100 incidents at most. The schema is as it was.
   - The rule as it was is read from the ledger's versions of the rules, the
     latest 100 before the change. When none of them holds it, the page says
     the change can't be checked.
   - A rule replayed by searching isn't checked yet.
3. The box, and the undo made by it. As built:
   - The box is on the approval form of a `for`, a threshold or a rule turned
     off that Lapilli carries out, with rules replayed; not of a rule replayed
     by searching, which isn't checked. The first approver ticks it or
     doesn't. A second is told which, and approves the change with it.
   - A backtest run again withdraws the approvals, and the box with them.
   - An approver can take the box back from the change's page, until an undo
     is made by it. Nobody can tick it after the approval.
   - Each round, after the check, a change with the box ticked that missed an
     incident, as the ledger says then, gets its undo: made by Lapilli,
     approved by those who approved the box, when they did. A change made by
     hand before it had the approvals it needed gets none. It is carried out
     as any undo is, held by the pause, a freeze, the hourly limit and the
     team's boundaries.
   - The undo keeps the teams the change was approved for. When the rule has
     moved to another team since, it is refused, and a person undoes it.
   - One undo is made by a box. Refused, failed or dropped, it isn't made
     again. While another proposal for the rule is unfinished it waits, and
     the page says so.
   - Whoever may write an incident down can so bring back a rule as it was:
     only a rule that was in effect, once, where an approver ticked the box.
   - What was ticked, by whom and when is kept in the ledger's `meta`, written
     with the approval. The schema is as it was, so this needs no minor
     release, and an earlier Lapilli ignores the box.

Each step is a release's worth, and the second shows how often the third
would act before it can.

## Alternatives

- **Take a change back when the rule fires more than predicted.** It needs no
  incident, but a busy week looks the same as a bad change. The Outcomes page
  says it already. Not a reason to write.
- **Take it back whenever any rule's incident is missed.** An incident neither
  version catches says nothing about the change.
- **Approve changes by a policy, with no person.** Against the first
  principle in GOVERNANCE.md, and not proposed.

## Questions, answered

1. GOVERNANCE.md says Lapilli applies a change only once a person has
   approved it. Is an undo approved in advance, on a condition, within that?
   Yes, and it says so there in a sentence, once step 3 is built.
2. Should the change be kept when another rule caught the incident?
   Yes. Nobody went untold, and the change may be why there is less noise.
   Looked at again before step 3: a noisy rule may catch an incident by luck,
   and still counts. Telling luck from a catch would be a guess, and a guess
   never writes a rule. The page names what caught it, and a person decides.
3. Four weeks, or a number an operator sets? Four weeks, as the Outcomes
   page measures, with no setting until someone needs one.
