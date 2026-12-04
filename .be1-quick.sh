mkdir -p pkg/gateway/spa/assets; [ -f pkg/gateway/spa/index.html ] || echo '<!doctype html>' > pkg/gateway/spa/index.html; touch pkg/gateway/spa/assets/.keep
go build -tags goolm,stdjson ./pkg/omnpkg/ ./pkg/gateway/; echo "build_exit=$?"
go test -p 1 -tags goolm,stdjson -count=1 -run '^(TestPackageApplyCommittedAt|TestPackageImportsList)$' ./pkg/gateway/ 2>&1 | tail -3; echo "gateway_exit=${PIPESTATUS[0]}"
