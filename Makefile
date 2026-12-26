VERSION ?= dev
GOFLAGS := -trimpath -ldflags="-s -w -X main.version=$(VERSION)"
TARGETS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64

.PHONY: build run test lint check dist

build:
	go build $(GOFLAGS) -o bin/lazydb ./cmd/lazydb

run: build
	./bin/lazydb $(ARGS)

test:
	go test ./...

lint:
	go vet ./...
	@test -z "$$(gofmt -l cmd internal)" || { gofmt -l cmd internal; exit 1; }

check: lint build
	go test -race ./...
	./bin/lazydb --help --json > /dev/null

dist:
	@set -e; for target in $(TARGETS); do \
		os=$${target%/*}; arch=$${target#*/}; ext=""; \
		if [ "$$os" = windows ]; then ext=".exe"; fi; \
		echo "Building $$target"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build $(GOFLAGS) \
			-o "bin/$$os-$$arch/lazydb$$ext" ./cmd/lazydb; \
	done
