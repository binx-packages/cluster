#!/bin/sh
# Runs the package's tests with coverage: ./test.sh [binx test arguments]
#
# Then SEEDS (40) different histories of servers that crash, are cut off,
# come and go: once inside one test, once as whole programs on simulated
# machines whose clocks are wrong too.
set -eu
cd "$(dirname "$0")"

binx test --timeout 120 --coverage --min 100 "$@" tests/*_test.bx

if [ "$#" -eq 0 ]; then
  binx test --seeds "${SEEDS:-40}" --timeout 120 tests/engine_test.bx
  binx test --seeds "${SEEDS:-40}" --timeout 120 tests/simulated/machines_test.bx
  for f in examples/*.bx; do
    binx check "$f"
  done
fi
