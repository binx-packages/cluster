#!/bin/sh
# Runs the package's tests with coverage: ./test.sh [binx test arguments]
#
# Then three simulated machines, under crashes, a network that is cut and
# wrong clocks: SEEDS different histories (40), three simulated minutes each.
set -eu
cd "$(dirname "$0")"

binx test --coverage --min 100 "$@" *_test.bx

if [ "$#" -eq 0 ]; then
  binx test --seeds "${SEEDS:-40}" --timeout 120 engine_test.bx
  binx test --seeds "${SEEDS:-40}" --timeout 120 simulated/machines_test.bx
  for f in examples/*.bx; do
    binx check "$f"
  done
fi
