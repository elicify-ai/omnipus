#!/usr/bin/env bash
# tree.sh chat-tests|types-lint-guards|types|lint|guards: the joined version plus the new test files, checked
# the way the pull request workflow does it (npm run typecheck, npm run lint, the
# test group src/components/chat/, every script guard). new-files.txt names the files, new-tree.txt the
# git tree they must give, so the files checked are exactly those of that commit.
set -uo pipefail
here=scripts/proof-1772
joined=64c951af3490228e4651816830b077a88d4cfc64
want="$(cat "$here/new-tree.txt")"
keep="$(mktemp -d)"
xargs cp --parents -t "$keep" < "$here/new-files.txt" || { echo "INVALID: a new file is missing"; exit 1; }
git read-tree --reset -u "$joined" && cp -r "$keep/." . && git add -A -- src tests || { echo "INVALID: the version could not be prepared"; exit 1; }
have="$(git write-tree)"
echo "git tree $have (expected $want)"
[ "$have" = "$want" ] || { git diff --cached --stat "$joined"; echo "INVALID: another tree"; exit 1; }
echo "changed against $joined:"
git diff --cached --stat "$joined"
case "$1" in
  types) npm run typecheck ;;
  lint) npm run lint ;;
  chat-tests) node scripts/check-vitest-coverage.mjs && npx vitest run --reporter=verbose src/components/chat/ ;;
  guards) GUARD_TESTS=none bash scripts/guards.sh ;; # as on a pull request that leaves the dispatcher alone
  types-lint-guards) # all three, also after a red one
    bad=0
    npm run typecheck; code=$?; echo "RESULT types exit=$code"; [ "$code" = 0 ] || bad=1
    npm run lint; code=$?; echo "RESULT lint exit=$code"; [ "$code" = 0 ] || bad=1
    GUARD_TESTS=none bash scripts/guards.sh; code=$?; echo "RESULT guards exit=$code"; [ "$code" = 0 ] || bad=1
    exit "$bad"
    ;;
  *) echo "INVALID: unknown check $1"; exit 1 ;;
esac
