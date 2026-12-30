#!/usr/bin/env bash
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_OS:-} == Linux && ${RUNNER_ENVIRONMENT:-} == github-hosted ]] || exit 78
sha256sum --strict --quiet -c .proof-newtab/inputs.sha256
printf 'RELEASE c982d971e744510fe154cae03cdd21a68bf5128c\n'; sha256sum .proof-newtab/inputs.sha256
node --version
file=pkg/tools/browser/captureext/encoder_pending_navigation_test.go
[[ ! -e $file ]] || exit 78
cp .proof-newtab/encoder_pending_navigation_test.go.txt "$file"
export CGO_ENABLED=0 GOTOOLCHAIN=go1.27.5
go test -p 1 -tags goolm,stdjson,s1seams -count=1 -timeout 30m -v -run '^(TestEncoderPendingNavigationWaitsForCommitBeforeCapture|TestEncoderPendingNavigationSwitchCapturesOnlyNewTarget|TestEncoderPendingNavigationShutdownCancelsWithoutCapture|TestEncoderPendingNavigationReplayDoesNotDuplicateCapture|TestEncoderCommittedPageStartsCaptureWithoutWaitingForLoad|TestEncoderNormalBlankTabStartsCaptureWithoutDelay|TestEncoderUnrelatedTabPendingNavigationDoesNotBlockTarget)$' ./pkg/tools/browser/captureext
