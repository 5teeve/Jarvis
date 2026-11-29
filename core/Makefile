GO ?= go
export CGO_ENABLED = 0

.PHONY: build test run ui

build:
	$(GO) build -trimpath -ldflags="-s -w" -o bin/jarvis ./cmd/jarvis

test:
	$(GO) test ./...

run: build
	./bin/jarvis --print-token

ui:
	cd ../ui && npm install && npm run build
