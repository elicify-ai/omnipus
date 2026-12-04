set -u
rc=0
go test -p 1 -tags goolm,stdjson -count=1 -run 'TestBaseInterfaceShape|TestPackageHostCredentialInUseNotBuilt|TestBaseInterfaceExamples|TestElementExecutables' ./pkg/omnpkg ./pkg/gateway || rc=1
for os in linux windows darwin; do echo "vet $os"; GOOS=$os go vet -tags goolm,stdjson ./pkg/omnpkg ./pkg/gateway || rc=1; done
golangci-lint run --build-tags goolm,stdjson ./pkg/omnpkg ./pkg/gateway || rc=1
echo gates_rc=$rc
exit $rc
