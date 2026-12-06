COMMAND: env GOOS=linux GOARCH=amd64 go vet -tags goolm\,stdjson -p 1 ./pkg/gateway/ ./pkg/omnpkg/ ./pkg/agentstore/
