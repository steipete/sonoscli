.PHONY: fmt lint vet test race coverage build build-darwin ci docs-site

fmt:
	golangci-lint fmt

# run skips files for other platforms, so check their formatting separately.
lint:
	golangci-lint fmt --diff
	golangci-lint run

# lint already vets this platform; the stream daemon has separate Windows code.
vet:
	GOOS=windows go vet ./...

test:
	go test ./...

race:
	go test -race ./...

# $(call cover,<packages>,<minimum percent>)
cover = go test $(1) -coverprofile=coverage.out -covermode=atomic && \
	go tool cover -func=coverage.out | awk -v min=$(2) 'END { got = $$3 + 0; print "coverage $(1): " got "% (minimum " min "%)"; exit got < min + 0 }'

coverage:
	$(call cover,./internal/streamproxy,85)
	$(call cover,./...,80)

build:
	mkdir -p bin
	go build -o bin/sonos ./cmd/sonos

build-darwin:
	mkdir -p bin
	tmp="$$(mktemp -d)"; \
	trap 'rm -rf "$$tmp"' EXIT; \
	GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build -o "$$tmp/sonos-darwin-amd64" ./cmd/sonos; \
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -o "$$tmp/sonos-darwin-arm64" ./cmd/sonos; \
	lipo -create -output bin/sonos-darwin-universal "$$tmp/sonos-darwin-amd64" "$$tmp/sonos-darwin-arm64"

ci: lint vet coverage race

docs-site:
	node scripts/build-docs-site.mjs
