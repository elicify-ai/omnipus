export PATH=/data/tools/bin:$PATH
bash scripts/gen-contracts.sh; echo "gen_exit=$?"
bash scripts/check-no-handwritten-wire-types.sh; echo "lint_wire_exit=$?"
go test -p 1 -tags goolm,stdjson -count=1 -run '^TestBaseInterfaceShape$' ./pkg/omnpkg/; echo "shape_exit=$?"
go build -tags goolm,stdjson ./pkg/gateway/ ./pkg/api/generated/; echo "build_exit=$?"
