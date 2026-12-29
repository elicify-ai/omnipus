set -u
mkdir -p pkg/gateway/spa && touch pkg/gateway/spa/index.html
export GOTMPDIR=$(mktemp -d "${RUNNER_TEMP:-/tmp}/final.XXXXXX") OMNIPUS_BROWSER_E2E=1
chrome=$(command -v chromium-browser || command -v google-chrome); "$chrome" --version; sha256sum pkg/tools/browser/passkey_prompt_test.go
if [ "$1" = static ]; then
  go vet -p 1 -tags goolm,stdjson,s1seams ./pkg/tools/browser/; echo "END vet exit=$?"
  go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0 run --build-tags=goolm,stdjson,s1seams ./pkg/tools/browser/; echo "END lint exit=$?"
else
  CGO_ENABLED=1 go test -race -p 1 -tags goolm,stdjson,s1seams -v -count=3 -timeout=25m -exec 'env -u GOTMPDIR' -run '^TestBrowserPasskeyPrompt' ./pkg/tools/browser/; echo "END race exit=$?"
fi
