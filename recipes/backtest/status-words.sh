# shellcheck shell=sh
# The commit status a backtest sets, in words both lib.sh, which writes it,
# and the pull request watch (recipes/watch), which reads it back, take from
# here: its name, and the descriptions of a run that judged nothing, which
# the watch runs again. No setting is read here. lib.sh holds the same
# lines, between its status-words markers, so that a repository's copy of
# the recipe needs no fourth file: change both (TestStatusWordsInLib).

# The description of a job that ended before it could say how the backtest
# went (status_died in lib.sh): a signal, a failed command.
status_died_text="the job ended before the backtest did: its log says why"
# What the description of a backtest that failed starts with (serve refused
# it or couldn't end it, the history out of reach); without FAIL_ON_ERROR it
# is a success that judged nothing.
status_failed="the backtest failed"
# What a gate that couldn't judge says, after what it would have judged: a
# run that judged nothing of it.
status_unjudged="couldn't be judged"
# What lib.sh's gates say when what they would judge isn't known: a rule
# that differs not replayed, a scenario not run, an incident that can't be
# told caught or missed. Each is near a description's start, which a status
# cuts at 140 characters.
status_unreplayed="couldn't be replayed"
status_unrun="couldn't be run"
status_untold="can't be told caught or missed"
# A verdict whose comment couldn't be posted: nothing on the pull request
# says it.
status_unposted="the comment couldn't be posted"

# status_judged STATE DESCRIPTION: whether a status of this recipe's, its
# state success or failure, says a verdict, rather than that the run judged
# nothing.
status_judged() {
  case $1 in success | failure) ;; *) return 1 ;; esac
  case $2 in
    "$status_died_text" | "$status_failed"* | *"$status_unjudged: the comment says why" | "$status_unposted") return 1 ;;
    *"$status_unreplayed"* | *"$status_unrun"* | *"$status_untold"*) return 1 ;;
  esac
}

# status_name KEY DEFAULT INTO: status_context, the status's name, for the
# job's KEY and, where the CI says the repository's default branch and the
# one the pull request goes into (DEFAULT and INTO) and they differ, that
# branch: lapilli/backtest (into BRANCH). Where a name can't hold it
# (letters, digits and . _ / -, 200 at most), status_unnamed says why, and
# no status is set.
status_name() {
  status_context=lapilli/backtest
  [ "$1" = default ] || status_context=lapilli/backtest/$1
  if [ -z "$2" ] || [ -z "$3" ] || [ "$3" = "$2" ]; then
    return 0
  fi
  status_unheld="the branch the pull request goes into isn't the repository's default, and a status's name can't hold it (letters, digits and . _ / -, 200 at most): no status set, as one of the default's name would stand for the default's pull requests"
  case $3 in
    -* | *[!A-Za-z0-9._/-]*) status_unnamed=$status_unheld ;;
    *)
      if [ "${#3}" -le 200 ]; then
        status_context="$status_context (into $3)"
      else
        status_unnamed=$status_unheld
      fi
      ;;
  esac
}
