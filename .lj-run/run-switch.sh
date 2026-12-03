#!/usr/bin/env bash
# BE2 #1094 format-3 switch, writeBundle over BundleElement, BASE-02 ref rules.
# RED: the re-pointed landed tests on the pre-switch reader.go/export.go (the
# new internal tests need the new code to compile, so they are left out of
# RED). Then the implementation back, vet, GREEN, the omnpkg package tests,
# the gateway rows, lint, mutation proofs. Any non-RED failing step fails the
# job. Also gates export_check.go and exports_dir.go. Logs in .lj-run/ev14/. Run after merging BE1 7e29a8af7/9dc4427b9 and the
# ruling-32 seam switch (extract.go) plus the pkgcmd newer-package re-point. Also the caps of founder Q3 A / CA ruling 36 and
# the CA's peak-memory measurement (copied in, run, removed; never committed).
set -u
cd "$(dirname "$0")/.."
out=.lj-run/ev14
mkdir -p "$out"
failed=""
step() {
  local name=$1; shift
  "$@" > "$out/$name.log" 2>&1
  local code=$?
  echo "exit=$code" >> "$out/$name.log"
  echo "$name exit=$code"
  [ "$name" != red ] && [ "$code" -ne 0 ] && failed="$failed $name"
  return 0
}
redcheck() {
  local missing=""
  # The re-pointed too-new rows (now format 4) pass before and after the
  # switch: they are re-points, not RED. RED is the writer version and the
  # reader accepting a valid format 3 bundle.
  for t in "TestB2WriterFormatAndOrder" "TestBE2ReaderAcceptsFormat3"; do
    if grep -q -- "--- FAIL: $t " "$out/red.log"; then echo "RED $t"; else echo "NOT RED $t"; missing=1; fi
  done
  [ -z "$missing" ]
}
spastub() {
  mkdir -p pkg/gateway/spa/assets && [ -f pkg/gateway/spa/index.html ] || echo '<!doctype html>' > pkg/gateway/spa/index.html
  touch pkg/gateway/spa/assets/.keep
}
export CGO_ENABLED=0
O=pkg/omnpkg
step spa-stub spastub
# RED on the pre-switch code.
step red-setup bash -c "cp .lj-run/base3/export.go .lj-run/base3/reader.go $O/ && rm -f $O/manifest_refs.go $O/be2_format3_internal_test.go $O/export_check.go $O/exports_dir.go $O/large_export_check_internal_test.go"
step red go test -p 1 -tags goolm,stdjson -count=1 -v -run '^(TestB2ManifestVersionRules|TestB2WriterFormatAndOrder|TestManifest_VersionRules|TestInspect_ManifestOnly|TestBE2ReaderAcceptsFormat3)$' ./$O/
step red-check redcheck
IMPL="export.go reader.go manifest_refs.go be2_format3_internal_test.go export_check.go exports_dir.go large_export_check_internal_test.go"
step restore bash -c "for f in $IMPL; do cp .lj-run/impl3/\$f $O/ || exit 1; done && for f in $IMPL; do cmp $O/\$f .lj-run/impl3/\$f || exit 1; done && test -z \"\$(gofmt -l $O/)\""
step vet-linux go vet -tags goolm,stdjson ./$O/
if ! tail -1 "$out/vet-linux.log" | grep -q '^exit=0$'; then echo "STOPPED EARLY (no compile), FAILED STEPS:$failed"; exit 1; fi
step vet-windows env GOOS=windows go vet -tags goolm,stdjson ./$O/
step vet-darwin env GOOS=darwin go vet -tags goolm,stdjson ./$O/
step vet-gateway go vet -tags goolm,stdjson ./pkg/gateway/
step green go test -p 1 -tags goolm,stdjson -count=1 -v -run '^(TestBE2|TestB2|TestManifest_VersionRules$|TestInspect_ManifestOnly$|TestLJ|TestArchive_SizeCaps$|TestBase|TestFieldMapping_Export$|TestS1bExternalExport_StripsRuntimeAndListsSecretNames$)' ./$O/
step green-package go test -p 1 -tags goolm,stdjson -count=1 ./$O/
step green-gateway go test -p 1 -tags goolm,stdjson -count=1 -v -run '^(TestPackagesB2BuiltBundleIsFormat2AndImports|TestPackagesB2GoldenV2Apply)$' ./pkg/gateway/
step green-pkgcmd go test -p 1 -tags goolm,stdjson -count=1 -v ./pkg/app/internal/pkgcmd/
step vet-pkgcmd go vet -tags goolm,stdjson ./pkg/app/internal/pkgcmd/
step green-gateway-d17 go test -p 1 -tags goolm,stdjson -count=1 -v -run '^TestPackagesImport_Route$/^D1-7' ./pkg/gateway/
step green-gateway-export go test -p 1 -tags goolm,stdjson -count=1 -v -run '^TestPackagesExport_Route$/^FR-002_FR-010_FR-015' ./pkg/gateway/
step lint golangci-lint run --build-tags goolm,stdjson --max-issues-per-linter=0 --max-same-issues=0 ./$O/
step lint-windows env GOOS=windows golangci-lint run --build-tags goolm,stdjson --max-issues-per-linter=0 --max-same-issues=0 ./$O/
step mutations python3 .lj-run/mutate-switch.py
step measure bash -c "cp .lj-run/measure/zz_lj_measure_internal_test.go.txt $O/zz_lj_measure_internal_test.go && go test -p 1 -tags goolm,stdjson -count=1 -v -timeout 40m -run '^TestLJMeasure' ./$O/; code=\$?; rm -f $O/zz_lj_measure_internal_test.go; exit \$code"
step measure-removed test ! -e $O/zz_lj_measure_internal_test.go
if [ -n "$failed" ]; then echo "FAILED STEPS:$failed"; exit 1; fi
echo "ALL NON-RED STEPS PASSED"
