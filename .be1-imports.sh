mkdir -p pkg/gateway/spa/assets; [ -f pkg/gateway/spa/index.html ] || echo '<!doctype html>' > pkg/gateway/spa/index.html; touch pkg/gateway/spa/assets/.keep
gofmt -l pkg/omnpkg/ pkg/gateway/; echo "gofmt_exit=$?"
go build -tags goolm,stdjson ./pkg/omnpkg/ ./pkg/gateway/; echo "build_exit=$?"
for os in linux windows darwin; do GOOS=$os go vet -tags goolm,stdjson ./pkg/omnpkg/ ./pkg/gateway/; echo "vet_${os}_exit=$?"; done
golangci-lint run --build-tags goolm,stdjson ./pkg/omnpkg/ ./pkg/gateway/; echo "lint_exit=$?"
go test -p 1 -tags goolm,stdjson -count=1 -v -run '^TestListUndoableImports$' ./pkg/omnpkg/ 2>&1 | grep -E "^\s*--- |^(FAIL|ok|PASS)|_test.go:" | tail -25; echo "omnpkg_list_exit=${PIPESTATUS[0]}"
go test -p 1 -tags goolm,stdjson -count=1 -run '^(TestBase.*|TestB2.*|TestManifest_.*)$' ./pkg/omnpkg/ 2>&1 | tail -5; echo "omnpkg_base_exit=${PIPESTATUS[0]}"
go test -p 1 -tags goolm,stdjson -count=1 -v -run '^(TestPackageImportsList|TestStagingCancelHandler_ReadyBusyAndGone)$' ./pkg/gateway/ 2>&1 | grep -E "^\s*--- |^(FAIL|ok|PASS)|_test.go:" | tail -25; echo "gateway_list_exit=${PIPESTATUS[0]}"
