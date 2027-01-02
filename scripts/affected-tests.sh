#!/usr/bin/env bash
# Finds the tests that your change affects and runs them in one job.
#
#   scripts/affected-tests.sh -print   only show what would run
#   scripts/affected-tests.sh          run it
#   scripts/affected-tests.sh -h       rules, exit codes and what it cannot see
#
# The work is done by scripts/affectedtests (Go). This file only builds and
# starts it, because "go run" turns every exit code other than 0 into 1.
set -u

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)" || exit 2
bin="$(mktemp -d "${TMPDIR:-/tmp}/affected-tests-bin.XXXXXX")" || exit 2
trap 'rm -rf -- "$bin"' EXIT

if ! (cd "$here/.." && CGO_ENABLED=0 go build -o "$bin/affected-tests" ./scripts/affectedtests); then
  echo "affected-tests: STOP: the tool itself could not be built" >&2
  exit 2
fi
"$bin/affected-tests" "$@"
