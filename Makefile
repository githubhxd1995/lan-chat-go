.PHONY: build test smoke
build:
	CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags="-s -w" -o bin/lan-chat ./cmd/server

test:
	go vet -buildvcs=false ./...
	go test -buildvcs=false -race ./...
	node --check web/static/app.js

smoke:
	go test -buildvcs=false -c -o bin/lan-bridge ./cmd/server
	node tests/ui.cjs
