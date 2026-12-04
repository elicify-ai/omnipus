export PATH=/data/tools/bin:$PATH
bash scripts/gen-contracts.sh; echo "gen_exit=$?"
bash scripts/check-no-handwritten-wire-types.sh; echo "lint_wire_exit=$?"
go build -tags goolm,stdjson ./pkg/gateway/ ./pkg/api/generated/; echo "build_exit=$?"
