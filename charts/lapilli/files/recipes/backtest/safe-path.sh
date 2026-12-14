# Sourced first by every host's recipe (github.sh, gitlab.sh, bitbucket.sh,
# azure-devops.sh, gitea.sh), by the backtest action's steps and by
# incidents-from.sh, with shell builtins only: PATH is rebuilt without an
# empty or a relative entry, and without a directory of the checkout, so that
# a program of the pull request's, put on a PATH by an earlier step or an
# earlier line of the job, isn't what runs git, curl, jq or mktemp with the
# job's token in reach. With no directory left, /usr/bin:/bin.
#
# The checkout is, first, the CI's own variable for it: GITHUB_WORKSPACE,
# CI_PROJECT_DIR, BITBUCKET_CLONE_DIR, BUILD_SOURCESDIRECTORY and
# BUILD_REPOSITORY_LOCALPATH. Only when the current directory is under none of
# them (a recipe run by hand, or in a clone of its own) it is also the nearest
# directory above it with a .git in it, going on past a .git that is a file (a
# submodule's, a linked worktree's) to one that is a directory. Git doesn't
# let a commit hold a .git, so what a pull request adds isn't one; an outer
# repository that isn't the checkout (a HOME that is a repository) is not
# taken for it, as it would drop the job's own tools. A directory is the
# checkout's, or under it, when it, or a directory above it, is the same
# directory as a root (-ef: the same device and inode, whatever its spelling,
# a link or a letter case, a firmlink, a bind mount), tested for the entry as
# written and for where it leads. A program that is reached by a link kept
# outside the checkout is what this doesn't see. The directory that stays is
# put on PATH as it resolves (cd -P).
lapilli_under() { # DIR: is DIR, or a directory above it, one of lapilli_roots
  lapilli_q=$1
  while :; do
    for lapilli_r in $lapilli_roots; do
      [ "${lapilli_q:-/}" -ef "$lapilli_r" ] && return 0
    done
    [ -n "$lapilli_q" ] || return 1
    lapilli_q=${lapilli_q%/*}
  done
}
# The roots, ":" between them, which a PATH's entries can't hold either.
lapilli_roots=
for lapilli_v in GITHUB_WORKSPACE CI_PROJECT_DIR BITBUCKET_CLONE_DIR BUILD_SOURCESDIRECTORY BUILD_REPOSITORY_LOCALPATH; do
  eval "lapilli_x=\${$lapilli_v:-}"
  [ -n "$lapilli_x" ] || continue
  lapilli_r=$(CDPATH= cd -P -- "$lapilli_x" 2>/dev/null && pwd -P) || continue
  lapilli_roots=${lapilli_roots:+$lapilli_roots:}$lapilli_r
done
lapilli_oldifs=$IFS
IFS=:
set -f
lapilli_p=$(CDPATH= cd -P -- . 2>/dev/null && pwd -P) || lapilli_p=
if ! lapilli_under "$lapilli_p"; then
  while [ -n "$lapilli_p" ]; do
    if [ -e "$lapilli_p/.git" ]; then
      lapilli_roots=${lapilli_roots:+$lapilli_roots:}$lapilli_p
      [ ! -d "$lapilli_p/.git" ] || break
    fi
    lapilli_p=${lapilli_p%/*}
  done
fi
lapilli_safe=
for lapilli_d in $PATH; do
  case $lapilli_d in /*) ;; *) continue ;; esac
  lapilli_p=$(CDPATH= cd -P -- "$lapilli_d" 2>/dev/null && pwd -P) || continue
  if lapilli_under "$lapilli_p" || lapilli_under "${lapilli_d%/}"; then continue; fi
  lapilli_safe=${lapilli_safe:+$lapilli_safe:}$lapilli_p
done
set +f
IFS=$lapilli_oldifs
PATH=${lapilli_safe:-/usr/bin:/bin}
export PATH
unset -f lapilli_under
unset lapilli_roots lapilli_v lapilli_x lapilli_q lapilli_r lapilli_safe lapilli_oldifs lapilli_d lapilli_p
