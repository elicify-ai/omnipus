mkdir -p pkg/gateway/spa/assets; [ -f pkg/gateway/spa/index.html ] || echo '<!doctype html>' > pkg/gateway/spa/index.html; touch pkg/gateway/spa/assets/.keep
gofmt -l pkg/omnpkg/ pkg/gateway/; echo "gofmt_exit=$?"
go build -tags goolm,stdjson ./pkg/omnpkg/ ./pkg/gateway/; echo "build_exit=$?"
for os in linux windows darwin; do GOOS=$os go vet -tags goolm,stdjson ./pkg/omnpkg/ ./pkg/gateway/; echo "vet_${os}_exit=$?"; done
golangci-lint run --build-tags goolm,stdjson ./pkg/omnpkg/ ./pkg/gateway/; echo "lint_exit=$?"
go test -p 1 -tags goolm,stdjson -count=1 -v -run '^TestPackageApplyCommittedAt$' ./pkg/gateway/ 2>&1 | grep -E "^\s*--- |^(FAIL|ok|PASS)|_test.go:" | tail -20; echo "committed_at_exit=${PIPESTATUS[0]}"
go test -p 1 -tags goolm,stdjson -count=1 -run '^(TestPackageImportsList|TestPackagesApply_.*|TestPackages_CrashSeamsThenRecovery|TestPackages_ApplyAuditMatchesSpec|TestPackagesB2.*)$' ./pkg/gateway/ 2>&1 | grep -E "^\s*--- FAIL|^(FAIL|ok)|_test.go:" | tail -30; echo "apply_tests_exit=${PIPESTATUS[0]}"
go test -p 1 -tags goolm,stdjson -count=1 -run '^(TestListUndoableImports|TestBase.*)$' ./pkg/omnpkg/ 2>&1 | tail -3; echo "omnpkg_exit=${PIPESTATUS[0]}"
