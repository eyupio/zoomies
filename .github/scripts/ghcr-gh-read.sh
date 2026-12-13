#!/bin/sh
# Sourced by ghcr-prune.sh and ghcr-prune-tags.sh, which set $work first.
#
# gh_read ARGS...: a read-only `gh` call that survives a flaky network. The
# prune jobs run on the fleet's own runners, and a dial timeout to
# api.github.com or a 502 used to end a job that had been running for minutes,
# so the daily run went red for something that deleted nothing.
#
# Each attempt is held in a file and printed only once it succeeds. A
# paginated listing that fails on page three would otherwise have printed
# pages one and two already, and the retry would print them again.
#
# Never use it for a DELETE: repeating one after a timeout whose request got
# through would turn a success into a failure, and a failed delete is meant to
# stop the run.
# shellcheck disable=SC2154 # $work is the sourcing script's scratch directory
gh_read() {
  _try=1
  while :; do
    if gh "$@" > "$work/gh.out" 2> "$work/gh.err"; then
      cat "$work/gh.out"
      return 0
    fi
    if [ "$_try" -ge "${GH_TRIES:-4}" ]; then
      cat "$work/gh.err" >&2
      return 1
    fi
    echo "gh $*: attempt $_try failed ($(head -c 200 "$work/gh.err" | tr '\n' ' ')), trying again" >&2
    sleep $((_try * ${GH_RETRY_SECONDS:-5}))
    _try=$((_try + 1))
  done
}
