#!/usr/bin/env bash
# BE1 final gates on the committed tree (runs from the worktree copy).
go build -tags goolm,stdjson -o /dev/null ./cmd/omnipus; echo "build_exit=$?"
go vet -tags goolm,stdjson ./pkg/omnpkg/ ./pkg/programs/; echo "vet_exit=$?"
go test -p 1 -tags goolm,stdjson -count=1 -v -run '^TestBaseInterfaceShape$' ./pkg/omnpkg/; echo "shape_exit=$?"
go test -p 1 -tags goolm,stdjson -count=1 -run '^(TestField|TestS1b|TestMapAgentForImport)' ./pkg/omnpkg/; echo "callers_omnpkg_exit=$?"
go test -p 1 -tags goolm,stdjson -count=1 -run 'Package' ./pkg/programs/; echo "callers_programs_exit=$?"
