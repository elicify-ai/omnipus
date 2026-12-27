#!/usr/bin/env bash
# final.sh chat-tests|types-lint-guards|pages|panel|code-block|without-repair|other-screens|tree: the final version, checked the way
# the pull request workflow does it (the test group src/components/chat/, npm run
# typecheck, npm run lint, every script guard). final.patch leads from the joined
# version to the final commit; final-version.txt holds that commit and the git
# tree it must give, so the files checked are exactly those of that commit.
# "pages" runs the browser tests that need no gateway (the code block test only if the version has it), "panel" the side
# panel tests against the app built from the final version; every test runs once,
# without a second try. "without-repair" runs the code block test with the
# repair taken out and is expected to be red. "tree" only prepares the version and compares the tree.
# LIST=1 only lists the browser tests.
set -uo pipefail
here=scripts/proof-1772
joined=64c951af3490228e4651816830b077a88d4cfc64
read -r commit want < "$here/final-version.txt"
keep="$(mktemp -d)"
cp -r "$here/." "$keep/" || { echo "INVALID: the patch is missing"; exit 1; }
git read-tree --reset -u "$joined" && { [ ! -s "$keep/final.patch" ] || git apply --index "$keep/final.patch"; } ||
  { echo "INVALID: the version could not be prepared"; exit 1; }
have="$(git write-tree)"
echo "final commit $commit"
echo "git tree $have (expected $want)"
[ "$have" = "$want" ] || { echo "INVALID: another tree"; exit 1; }
git diff --quiet || { echo "INVALID: files on disk differ from the tree"; exit 1; }
echo "changed against $joined:"
git diff --cached --stat "$joined"
back() { mkdir -p "$here" && cp -r "$keep/." "$here/"; } # the proof's own files, for the browser tests only

case "$1" in
  tree) ;;
  chat-tests) node scripts/check-vitest-coverage.mjs && npx vitest run --reporter=verbose src/components/chat/ ;;
  types-lint-guards) # all three, also after a red one
    bad=0
    npm run typecheck; code=$?; echo "RESULT types exit=$code"; [ "$code" = 0 ] || bad=1
    npm run lint; code=$?; echo "RESULT lint exit=$code"; [ "$code" = 0 ] || bad=1
    for part in tokens:check lint:design-system-locks test:design-system:locks test:design-system:application-styles; do
      npm run "$part"; code=$?; echo "RESULT $part exit=$code"; [ "$code" = 0 ] || bad=1
    done
    # as on a pull request that leaves the dispatcher alone
    GUARD_TESTS=none bash scripts/guards.sh; code=$?; echo "RESULT guards exit=$code"; [ "$code" = 0 ] || bad=1
    exit "$bad"
    ;;
  pages)
    back
    specs=(tests/e2e/chat-{crash-measure-loop,crash-roundtrip,hidden-measurement}.spec.ts)
    if [ -f tests/e2e/chat-code-block-keeps-place.spec.ts ]; then specs+=(tests/e2e/chat-code-block-keeps-place.spec.ts)
    else echo "this version has no code block test"; fi
    sha256sum "${specs[@]}" || { echo "INVALID: a test file is missing"; exit 1; }
    npx playwright test "${specs[@]}" --config "$here/final.config.ts" ${LIST:+--list}
    ;;
  code-block) # with the repair, the counterpart of without-repair
    back
    sha256sum src/components/chat/markdown-shared.tsx tests/e2e/chat-code-block-keeps-place.spec.ts
    npx playwright test tests/e2e/chat-code-block-keeps-place.spec.ts --config "$here/final.config.ts" ${LIST:+--list}
    ;;
  other-screens) # the unit tests of the other screens that show the same code block
    shift
    others=(src/components/library/preview/ src/components/library/LibraryPreviewPane.test.tsx
      src/components/library/knowledge/KnowledgeNoteView.test.tsx src/components/library/knowledge/KnowledgeReader.test.tsx
      src/components/workspaces/mail/ src/components/rooms/)
    if [ $# -gt 0 ]; then # only the named files, with the repair taken out, to compare a red one
      others=("$@")
      git checkout -q "$joined" -- src/components/chat/markdown-shared.tsx || { echo "INVALID: the repair could not be taken out"; exit 1; }
    fi
    sha256sum src/components/chat/markdown-shared.tsx
    if [ -n "${LIST:-}" ]; then npx vitest list --filesOnly "${others[@]}"; else npx vitest run --reporter=verbose "${others[@]}"; fi
    ;;
  without-repair) # expected red, and it stays red: only the code block repair is taken out
    back
    git checkout -q "$joined" -- src/components/chat/markdown-shared.tsx || { echo "INVALID: the repair could not be taken out"; exit 1; }
    echo "taken out:"; git diff --stat "$have" -- . ":!$here"
    sha256sum src/components/chat/markdown-shared.tsx tests/e2e/chat-code-block-keeps-place.spec.ts
    ! git diff --quiet "$have" -- src/components/chat/markdown-shared.tsx || { echo "INVALID: there was no repair to take out"; exit 1; }
    npx playwright test tests/e2e/chat-code-block-keeps-place.spec.ts --config "$here/final.config.ts" ${LIST:+--list}
    ;;
  scroll-rest) # the scroll tests, with the repair or (second word: without) with it taken out
    back
    if [ "${2:-}" = without ]; then git checkout -q "$joined" -- src/components/chat/markdown-shared.tsx || { echo "INVALID: the repair could not be taken out"; exit 1; }; fi
    sha256sum src/components/chat/markdown-shared.tsx tests/e2e/chat-scroll-settle.spec.ts tests/e2e/chat-message-order.late-pages.spec.ts
    npx playwright test tests/e2e/chat-scroll-settle.spec.ts tests/e2e/chat-message-order.late-pages.spec.ts --config "$here/final.config.ts" ${LIST:+--list}
    ;;
  old-list) # crash|rest|hand-back [without]: the list as the release has it, to see that the crash tests turn red; without: the repair taken out as well
    back
    release=ceb4f819d5b961b3c9934ebf98058176f604c490
    old=(src/components/chat/{ChatMessageList.tsx,HistoryBoundary.tsx,useHistoryViewport.ts} src/lib/chat-history-sizing.ts src/components/panel-shell/SidePanelShell.tsx)
    [ "${3:-}" != without ] || old+=(src/components/chat/markdown-shared.tsx)
    git checkout -q "$release" -- "${old[@]}" || { echo "INVALID: the files of the release could not be put in"; exit 1; }
    echo "from the release:"; git diff --stat "$have" -- . ":!$here"
    [ "$(git diff --name-only "$have" -- . ":!$here" | wc -l)" = "${#old[@]}" ] || { echo "INVALID: not exactly these files changed"; exit 1; }
    sha256sum "${old[@]}"
    case "$2" in
      crash) specs=(tests/e2e/chat-crash-{measure-loop,roundtrip}.spec.ts); only=. ;;
      rest) specs=(tests/e2e/chat-scroll-settle.spec.ts); only='maximum-update-depth|comes to rest' ;;
      hand-back)
        sha256sum tests/e2e/chat-helper-hand-back.spec.ts
        rm -f /tmp/omnipus-ci
        npx vite build > "$keep/build.log" 2>&1 && rm -rf pkg/gateway/spa && cp -r dist/spa pkg/gateway/spa && [ -n "$(ls -A pkg/gateway/spa/assets)" ] &&
          CGO_ENABLED=0 go build -tags goolm,stdjson -o /tmp/omnipus-ci ./cmd/omnipus || { tail -n 40 "$keep/build.log"; echo "INVALID: the app was not built"; exit 1; }
        sha256sum /tmp/omnipus-ci
        bash "$here/hand-back.sh" --repeat-each=3
        exit $?
        ;;
      *) echo "INVALID: unknown tests ${2:-}"; exit 1 ;;
    esac
    sha256sum "${specs[@]}"
    npx playwright test "${specs[@]}" --config "$here/final.config.ts" --grep "$only" --repeat-each=2 ${LIST:+--list}
    ;;
  crash-state) # A|B|C crash|rest|hand-back: the same crash tests, three times each, on three versions of the product
    # A: the final version. B: the final version with the list files of the release.
    # C: the release itself, plus only the test files named below.
    release=fb6df30c379e51c83e3e3db60dc4d38dfde3e1da
    git cat-file -e "$release^{commit}" 2>/dev/null || git fetch -q --depth=1 origin "$release" || { echo "INVALID: the release is not available"; exit 1; }
    tests=(tests/e2e/chat-crash-{measure-loop,roundtrip}.spec.ts tests/e2e/chat-scroll-settle.spec.ts tests/e2e/chat-helper-hand-back.spec.ts
      tests/e2e/fixtures/chat-crash-roundtrip-harness tests/e2e/fixtures/chat-scroll-settle-harness tests/e2e/fixtures/helper-hand-back-transcript.{ts,jsonl})
    case "$2" in
      A) ;;
      B)
        old=(src/components/chat/{ChatMessageList.tsx,HistoryBoundary.tsx,useHistoryViewport.ts} src/lib/chat-history-sizing.ts)
        git checkout -q "$release" -- "${old[@]}" || { echo "INVALID: the files of the release could not be put in"; exit 1; }
        [ "$(git diff --cached --name-only "$have" | wc -l)" = "${#old[@]}" ] || { echo "INVALID: not exactly these files changed"; exit 1; }
        ;;
      C)
        git read-tree --reset -u "$release" && git checkout -q "$have" -- "${tests[@]}" || { echo "INVALID: the release could not be prepared"; exit 1; }
        [ -z "$(git diff --cached --name-only "$release" -- . ':!tests/e2e')" ] || { echo "INVALID: a product file differs from the release"; exit 1; }
        ;;
      *) echo "INVALID: unknown version ${2:-}"; exit 1 ;;
    esac
    echo "version $2, different from the final version:"; git diff --cached --stat=160 "$have" -- src pkg cmd
    echo "version $2, different from the release:"; git diff --cached --stat=160 "$release"
    git diff --quiet "$have" -- "${tests[@]}" || { echo "INVALID: a test file differs"; exit 1; }
    back
    sha256sum src/components/chat/{ChatMessageList.tsx,HistoryBoundary.tsx,useHistoryViewport.ts,markdown-shared.tsx} src/lib/chat-history-sizing.ts src/store/chat/history.ts
    git ls-files -- "${tests[@]}" | xargs sha256sum
    case "$3" in
      crash) specs=("${tests[@]:0:2}"); only=. ;;
      rest) specs=("${tests[2]}"); only='maximum-update-depth|comes to rest' ;;
      hand-back)
        rm -f /tmp/omnipus-ci
        npx vite build > "$keep/build.log" 2>&1 && rm -rf pkg/gateway/spa && cp -r dist/spa pkg/gateway/spa && [ -n "$(ls -A pkg/gateway/spa/assets)" ] &&
          CGO_ENABLED=0 go build -tags goolm,stdjson -o /tmp/omnipus-ci ./cmd/omnipus || { tail -n 40 "$keep/build.log"; echo "INVALID: the app was not built"; exit 1; }
        sha256sum /tmp/omnipus-ci
        bash "$here/hand-back.sh" --repeat-each=3
        exit $?
        ;;
      *) echo "INVALID: unknown tests ${3:-}"; exit 1 ;;
    esac
    npx playwright test "${specs[@]}" --config "$here/final.config.ts" --grep "$only" --repeat-each=3 ${LIST:+--list}
    ;;
  release-units) # unit tests of the parts the newer release changes
    npx vitest run --reporter=verbose src/components/library/search/ src/components/screens/ src/components/settings/ src/components/skills/ src/components/ui/
    ;;
  release-screens) # browser tests of the parts the newer release changes; each starts its own private app
    # library-search-filters.spec.ts is left out: it needs a provider key to start its app, and no key is used here.
    # The app carries the commit that git names while it is built, so the final commit itself (same files, compared by tree above) is put in place first.
    made="$(git hash-object -t commit -w "$keep/final-commit.txt")" && [ "$made" = "$commit" ] || { echo "INVALID: the final commit was not made: ${made:-none}"; exit 1; }
    echo "$commit" >> "$(git rev-parse --git-path shallow)" # its parents are not on this machine
    git update-ref --no-deref HEAD "$commit" && [ "$(git rev-parse HEAD)" = "$commit" ] && git diff --cached --quiet HEAD || { echo "INVALID: git does not stand at the final commit"; exit 1; }
    rm -rf pkg/gateway/spa build /tmp/omnipus-ci
    npx vite build && cp -r dist/spa pkg/gateway/spa && [ -n "$(ls -A pkg/gateway/spa/assets)" ] || { echo "INVALID: the web part was not built"; exit 1; }
    GOOS=linux GOARCH=amd64 make -o spa-embed build && cp build/omnipus-linux-amd64 /tmp/omnipus-ci && /tmp/omnipus-ci version || { echo "INVALID: the app was not built"; exit 1; }
    go version -m /tmp/omnipus-ci | grep 'vcs\.'
    go version -m /tmp/omnipus-ci | grep -q "vcs.revision=$commit" || { echo "INVALID: the app does not carry the final commit"; exit 1; }
    back
    OMNIPUS_EXPECT_BUILD_SHA="$commit" npx playwright test screen-alignment-2340.spec.ts screen-repair-boundaries-2340.spec.ts skills-tools.spec.ts --config "$here/final.config.ts" ${LIST:+--list}
    ;;
  design) # the design system checks that need all three browsers, and the cheap ones beside them
    npx playwright install --with-deps chromium firefox webkit || { echo "INVALID: the browsers were not installed"; exit 1; }
    bad=0
    for part in test:design-system:application-styles test:design-system:unit test:design-system:components; do
      npm run "$part"; code=$?; echo "RESULT $part exit=$code"; [ "$code" = 0 ] || bad=1
    done
    exit "$bad"
    ;;
  app) # the app for a hands-on check, built with the Makefile of the repository
    rm -rf pkg/gateway/spa build
    npx vite build && cp -r dist/spa pkg/gateway/spa && [ -n "$(ls -A pkg/gateway/spa/assets)" ] || { echo "INVALID: the web part was not built"; exit 1; }
    GOOS=linux GOARCH=amd64 make -o spa-embed build "VERSION=${commit:0:10}" "GIT_COMMIT=${commit:0:8}" || { echo "INVALID: the app was not built"; exit 1; }
    (cd build && sha256sum omnipus-linux-amd64 | tee omnipus-linux-amd64.sha256) && ls -l build && build/omnipus-linux-amd64 version
    go version -m build/omnipus-linux-amd64 | grep -E 'CGO_ENABLED|GOARCH|GOOS|-tags'
    ;;
  fault) # no-growth|wrong-pin: the same test with a planted fault, which it must find: expected red
    back
    case "$2" in
      no-growth) spec=tests/e2e/chat-crash-measure-loop.spec.ts; only='sparse late-resize guard' ;;
      wrong-pin) spec=tests/e2e/chat-scroll-settle.spec.ts; only='last code block at the last row' ;;
      *) echo "INVALID: unknown fault ${2:-}"; exit 1 ;;
    esac
    git apply -v "$here/fault-$2.patch" || { echo "INVALID: the fault could not be planted"; exit 1; }
    git diff "$have" -- . ":!$here"
    npx playwright test "$spec" --config "$here/final.config.ts" --grep "$only" ${LIST:+--list}
    ;;
  streaming | stream-after) # stream-after 1|4|trace: the work during and after the answer, normal, slowed down four times, or recorded
    # a measurement, no test: D is the final version, A the same with the earlier repair (the code in a variable), B with the repair taken out
    back
    build() {
      sha256sum src/components/chat/markdown-shared.tsx
      HARNESS_SCROLL_SETTLE_OUT="$keep/page-$1" HARNESS_BUILD_ID="$1" npx vite build --config tests/e2e/fixtures/chat-scroll-settle-harness/vite.config.ts --logLevel error ${plain:-} && [ -s "$keep/page-$1/index.html" ]
    }
    [ "${2:-}" != trace ] || plain="--minify false" # so that the functions keep their names
    build D || { echo "INVALID: page D was not built"; exit 1; }
    cp "$here/repair-variable.txt" src/components/chat/markdown-shared.tsx
    ! git diff --quiet "$have" -- src/components/chat/markdown-shared.tsx || { echo "INVALID: the earlier repair is the final one"; exit 1; }
    build A || { echo "INVALID: page A was not built"; exit 1; }
    git checkout -q "$joined" -- src/components/chat/markdown-shared.tsx || { echo "INVALID: the repair could not be taken out"; exit 1; }
    ! git diff --quiet "$have" -- src/components/chat/markdown-shared.tsx || { echo "INVALID: there was no repair to take out"; exit 1; }
    build B || { echo "INVALID: page B was not built"; exit 1; }
    nproc; uptime
    if [ "$1" = stream-after ]; then
      case "$2" in
        1 | 4) SLOW=$2 node "$here/stream-after.mjs" ABDDBAABDDBA "A=$keep/page-A" "B=$keep/page-B" "D=$keep/page-D" ;;
        separators) HOLD=1 node "$here/separators.mjs" "D=$keep/page-D" "A=$keep/page-A"; exit $? ;;
        trace) code=0
          node "$here/separators.mjs" "A=$keep/page-A" "D=$keep/page-D" "B=$keep/page-B" || code=1
          TRACE=1 node "$here/stream-after.mjs" ABDDBA "A=$keep/page-A" "B=$keep/page-B" "D=$keep/page-D" || code=1
          exit "$code" ;;
        *) echo "INVALID: unknown measurement ${2:-}"; exit 1 ;;
      esac
      exit $?
    fi
    code=0
    for slow in 1 4; do
      echo "processor slowed down $slow times"
      SLOW=$slow node "$here/stream-measure.mjs" 500 ABDDBAABDDBA "A=$keep/page-A" "B=$keep/page-B" "D=$keep/page-D" || code=1
    done
    uptime
    exit "$code"
    ;;
  panel)
    back
    sha256sum tests/e2e/chat-panel-keeps-place.spec.ts
    if [ -z "${LIST:-}" ]; then # run.sh built the app before the final version was in place
      rm -f /tmp/omnipus-ci
      npx vite build && rm -rf pkg/gateway/spa && cp -r dist/spa pkg/gateway/spa && [ -n "$(ls -A pkg/gateway/spa/assets)" ] &&
        CGO_ENABLED=0 go build -tags goolm,stdjson -o /tmp/omnipus-ci ./cmd/omnipus &&
        python3 -I deploy/ci-worker/chat-history-ci.py fixtures && chmod +x build/tools/chat-history-seed ||
        { echo "INVALID: the app was not built"; exit 1; }
      sha256sum /tmp/omnipus-ci
    fi
    npx playwright test tests/e2e/chat-panel-keeps-place.spec.ts --config tests/e2e/chat-panel-keeps-place.local.config.ts ${LIST:+--list}
    ;;
  *) echo "INVALID: unknown check $1"; exit 1 ;;
esac
