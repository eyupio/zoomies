#!/bin/sh
# go test that skips what a change cannot have broken: Go replays a package's
# last pass when its code, its dependencies, its flags and the files and
# variables its tests read are all as they were. For pull requests; main runs
# every test (`-count=1`).
#
#   .github/scripts/go-test-changed.sh <go test flags, as -flag=value> <packages>
#
# Two things stand between a fresh checkout and that cache:
#
#   * Go knows a file a test read by its size and time, and a checkout makes
#     every time new. So each tracked file is given a time worked out from its
#     content: the same content has the same time, and an edit has another.
#   * Go cannot see what a program a test starts goes on to read, so a changed
#     script would leave the old pass standing. A package whose tests import
#     os/exec, or that keeps scripts in testdata, is therefore always run.
#
# It rewrites the times of the checkout's files, so it is for CI's checkout and
# not for a working copy.
set -eu

[ "${CI:-}" = true ] || { echo "go-test-changed.sh rewrites file times, so it runs in CI only (CI=true)" >&2; exit 2; }

flags=
while case "${1:-}" in -*) true ;; *) false ;; esac; do
	# One flag a line, so a flag may hold spaces (-gcflags does).
	flags="$flags$1
"
	shift
done
[ $# -gt 0 ] || { echo "usage: go-test-changed.sh <go test flags, as -flag=value> <packages>" >&2; exit 2; }

python3 - <<'PY'
import hashlib, os, subprocess

names = subprocess.run(["git", "ls-files", "-z"], check=True, capture_output=True).stdout.split(b"\0")
dirs = {b"."}
for name in filter(None, names):
    parent = os.path.dirname(name)
    while parent:
        dirs.add(parent)
        parent = os.path.dirname(parent)
    if os.path.islink(name) or not os.path.isfile(name):
        continue
    with open(name, "rb") as f:
        # Sixty bits of the hash as nanoseconds: always before 2007, because Go
        # caches nothing that read a file changed in the last two seconds.
        when = int(hashlib.sha256(f.read()).hexdigest()[:15], 16)
    os.utime(name, ns=(when, when))
# A directory's own time says nothing its entries do not.
for name in dirs:
    os.utime(name, ns=(0, 0))
PY

# Listed before it is sorted, so that a package go list cannot load fails here
# rather than being left out.
listed=$(go list -f '{{.ImportPath}} {{.Dir}} {{.TestImports}} {{.XTestImports}}' "$@")
always=$(printf '%s\n' "$listed" | while read -r pkg dir imports; do
	case " $(printf '%s' "$imports" | tr '[]' '  ') " in
	*" os/exec "*) echo "$pkg" ;;
	*) if [ -d "$dir/testdata" ] && [ -n "$(find "$dir/testdata" -type f \( -name '*.sh' -o -perm -u+x \) | head -n 1)" ]; then echo "$pkg"; fi ;;
	esac
done)
cached=$(printf '%s\n' "$listed" | cut -d' ' -f1 | grep -vxF "${always:-none}" || true)

# Split on newlines alone, for the flags; package paths hold none.
IFS='
'
status=0
# shellcheck disable=SC2086 # the lists are split into words on purpose
if [ -n "$cached" ]; then go test $flags $cached || status=$?; fi
# shellcheck disable=SC2086
if [ -n "$always" ]; then go test $flags -count=1 $always || status=$?; fi
exit "$status"
