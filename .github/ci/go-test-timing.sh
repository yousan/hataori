#!/usr/bin/env bash
# Usage: go-test-timing.sh RUN OUT -- COMMAND...
#
# Runs COMMAND, one `go test -json` run, through test_timing.py: the log
# shows it as plain `go test` would, and OUT gets its timing summary (#1655).
# Fails when the tests fail and when the summary fails, each told apart,
# with the tests' own exit status first.
set -u
run=$1 out=$2
shift 2
if [ "${1:-}" != -- ]; then
  echo "usage: go-test-timing.sh RUN OUT -- COMMAND..." >&2
  exit 2
fi
shift
"$@" | python3 "$(dirname "$0")/test_timing.py" --run "$run" --out "$out"
status=("${PIPESTATUS[@]}")
if [ "${status[0]}" -ne 0 ]; then
  echo "go test failed: exit ${status[0]}" >&2
fi
if [ "${status[1]}" -ne 0 ]; then
  echo "test timing summary failed: exit ${status[1]}" >&2
fi
if [ "${status[0]}" -ne 0 ]; then exit "${status[0]}"; fi
exit "${status[1]}"
