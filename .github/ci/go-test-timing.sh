#!/usr/bin/env bash
# Usage: go-test-timing.sh RUN OUT [--require PACKAGE.TEST]... -- COMMAND...
#
# Runs COMMAND, one `go test -json` run, through test_timing.py: the log
# shows it as plain `go test` would, and OUT gets its timing summary (#1655).
# Each --require names a test that must run and pass, not skip (#1952).
# Fails when the tests fail, when a required test did not pass and when the
# summary fails, each told apart, with the tests' own exit status first.
set -u
usage() {
  echo "usage: go-test-timing.sh RUN OUT [--require PACKAGE.TEST]... -- COMMAND..." >&2
  exit 2
}
[ $# -ge 2 ] || usage
run=$1 out=$2
shift 2
# Bash 3.2 (macOS) treats an empty array as unset under set -u.
required=()
while [ "${1:-}" = --require ] && [ $# -ge 2 ]; do
  required+=(--require "$2")
  shift 2
done
[ "${1:-}" = -- ] || usage
shift
"$@" | python3 "$(dirname "$0")/test_timing.py" --run "$run" --out "$out" ${required[@]+"${required[@]}"}
status=("${PIPESTATUS[@]}")
if [ "${status[0]}" -ne 0 ]; then
  echo "go test failed: exit ${status[0]}" >&2
fi
if [ "${status[1]}" -eq 3 ]; then
  echo "a required test did not pass" >&2
elif [ "${status[1]}" -ne 0 ]; then
  echo "test timing summary failed: exit ${status[1]}" >&2
fi
if [ "${status[0]}" -ne 0 ]; then exit "${status[0]}"; fi
exit "${status[1]}"
