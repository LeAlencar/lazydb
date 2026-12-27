VERSION ?= dev
PREFIX ?= $(HOME)/.local
BINDIR ?= $(PREFIX)/bin

BINARY := lazydb$(shell go env GOEXE)
LDFLAGS := -s -w -X main.version=$(VERSION)
BUILD_FLAGS = -trimpath -ldflags="$(LDFLAGS)"
TARGETS := linux-amd64 linux-arm64 darwin-amd64 darwin-arm64 windows-amd64 windows-arm64
archive = lazydb_$(VERSION)_$(subst -,_,$(1)).$(if $(filter windows-%,$(1)),zip,tar.gz)
ARCHIVES := $(foreach target,$(TARGETS),$(call archive,$(target)))

.PHONY: build run install test lint check ci verify-dist dist $(TARGETS)

build:
	go build $(BUILD_FLAGS) -o bin/$(BINARY) ./cmd/lazydb

run: build
	./bin/$(BINARY) $(ARGS)

install: build
	install -d "$(DESTDIR)$(BINDIR)"
	install -m 0755 "bin/$(BINARY)" "$(DESTDIR)$(BINDIR)/$(BINARY)"

test:
	go test ./...

lint:
	go vet ./...
	@test -z "$$(gofmt -l cmd internal)" || { gofmt -l cmd internal; exit 1; }

check: lint build
	go test -race ./...
	./bin/$(BINARY) --help --json > /dev/null
	./bin/$(BINARY) --demo query 'SELECT 1' --json > /dev/null

ci:
	bash scripts/ci-local.sh
	$(MAKE) -j2 verify-dist VERSION="$(VERSION)"

verify-dist: dist
	bash scripts/check-release.sh dist "$(VERSION)"

# Each architecture has independent inputs and outputs, so make -j can build
# several at once. Hash exactly this version's archives after all six succeed.
dist: $(TARGETS)
	@cd dist && { if command -v sha256sum >/dev/null; then \
		sha256sum $(ARCHIVES); else shasum -a 256 $(ARCHIVES); fi; } > sha256sums.txt

# Only the standalone archives opt into the update command. A module version
# alone cannot distinguish these from go install or a package manager build.
$(TARGETS): LDFLAGS += -X github.com/lealencar/lazydb/internal/update.standalone=lazydb-standalone/$(VERSION)/$@/
$(TARGETS): README.md LICENSE config.example.json
	@mkdir -p dist "bin/$@"
	CGO_ENABLED=0 GOOS=$(word 1,$(subst -, ,$@)) GOARCH=$(word 2,$(subst -, ,$@)) \
		go build $(BUILD_FLAGS) -o bin/$@/lazydb$(if $(filter windows-%,$@),.exe) ./cmd/lazydb
	@if [ "$(filter windows-%,$@)" ]; then \
		zip -qj - bin/$@/lazydb.exe LICENSE README.md config.example.json > "dist/$(call archive,$@)"; \
	else \
		tar -czf "dist/$(call archive,$@)" LICENSE README.md config.example.json -C bin/$@ lazydb; \
	fi
