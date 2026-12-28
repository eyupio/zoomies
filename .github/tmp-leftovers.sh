#!/usr/bin/env bash
# Temporary: see .github/workflows/tmp-leftovers-test.yml.
set -euo pipefail

say() { echo "$(date -u +%T) $*"; }
# until_ok <seconds> <what> <command...>
until_ok() {
  local n=$1 what=$2; shift 2
  for ((i = 0; i < n; i++)); do if "$@"; then return 0; fi; sleep 1; done
  say "gave up after ${n}s waiting for $what"; return 1
}

fetch() {
  gh api "repos/$REPO/contents/.github/tmp-leftovers-$RUN_ID.enc?ref=$BRANCH" --jq .content 2>/dev/null | base64 -d > "$RUNNER_TEMP/enc" && test -s "$RUNNER_TEMP/enc"
}
say "waiting for the join details"
for _ in $(seq 120); do if fetch; then break; fi; sleep 5; done
details=$(openssl pkeyutl -decrypt -inkey "$RUNNER_TEMP/key.pem" -pkeyopt rsa_padding_mode:oaep -in "$RUNNER_TEMP/enc")
url=${details%% *} token=${details##* } host=${url#https://}
echo "::add-mask::$url"; echo "::add-mask::$host"; echo "::add-mask::$token"

sudo zoomies agent join "$url" --token "$token" --name tmp-leftovers-test --capacity 1 \
  --backend process --labels zoomies-tmp=leftovers --non-interactive --yes > "$RUNNER_TEMP/join.log" 2>&1 \
  || { sed "s#$host#(controller)#g; s#$token#(token)#g" "$RUNNER_TEMP/join.log"; exit 1; }
sudo systemctl is-active zoomies-agent
say "joined"

leftover() { pid=$(pgrep -xf 'sleep 98765' | head -1); [ -n "$pid" ]; }
# The one in the leftover's process group: this machine is itself a GitHub
# runner, with a listener of its own that outlives the test.
listener() { lpid=$(pgrep -g "$(ps -o pgid= -p "$pid" | tr -d ' ')" -f 'bin/Runner.Listener' | head -1); [ -n "$lpid" ]; }
gone() { ! sudo kill -0 "$1" 2>/dev/null; }
until_ok 900 "the job to start its leftover" leftover
listener
ps -eo pid,pgid,user,args | grep -E "Runner.Listener|sleep 98765" | grep -v grep | cut -c1-160
where=$(sudo readlink "/proc/$pid/cwd") dir=$(sudo readlink "/proc/$lpid/cwd")
say "the job runs under runner process $lpid, and left process $pid behind in group $(ps -o pgid= -p "$pid" | tr -d ' ')"

sudo systemctl stop zoomies-agent
say "agent stopped"
if gone "$pid" || gone "$lpid"; then say "INVALID: stopping the agent stopped the job"; exit 1; fi
sudo touch "$where/go"
until_ok 180 "the runner to finish and exit" gone "$lpid"
say "the runner finished its job and exited, with no agent running"
sleep 5
if gone "$pid"; then say "INVALID: the leftover ended by itself, so there is nothing to test"; exit 1; fi
say "the leftover is still running, as expected"

sudo systemctl start zoomies-agent
say "agent started again"
result=PASS
until_ok 180 "the leftover to be stopped" gone "$pid" || result=FAIL
until_ok 60 "the runner's folder to be removed" sudo test ! -e "$dir" || result=FAIL
sudo journalctl -u zoomies-agent --no-pager -o cat | grep -iE 'runner|leftover|adopt' | sed "s#$host#(controller)#g" | tail -25 || true
say "RESULT: $result (leftover $(gone "$pid" && echo stopped || echo STILL RUNNING))"
[ "$result" = PASS ]
