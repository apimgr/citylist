# Resolve project identity from IDEA.md before the remote or directory.
PROJECT_NAME := $(shell sed -n 's/^project_name:[[:space:]]*//p' IDEA.md 2>/dev/null | head -n1 | tr -d '[:space:]')
PROJECT_ORG := $(shell sed -n 's/^project_org:[[:space:]]*//p' IDEA.md 2>/dev/null | head -n1 | tr -d '[:space:]')
INTERNAL_NAME := $(shell sed -n 's/^internal_name:[[:space:]]*//p' IDEA.md 2>/dev/null | head -n1 | tr -d '[:space:]')
REMOTE_URL := $(shell git remote get-url origin 2>/dev/null)
ifeq ($(PROJECT_NAME),)
PROJECT_NAME := $(shell if [ -n "$(REMOTE_URL)" ]; then basename "$(REMOTE_URL)" .git; else basename "$(CURDIR)"; fi)
endif
ifeq ($(PROJECT_ORG),)
PROJECT_ORG := $(shell if [ -n "$(REMOTE_URL)" ]; then basename "$$(dirname "$(REMOTE_URL)")" .git; else basename "$$(dirname "$(CURDIR)")"; fi)
endif
ifeq ($(INTERNAL_NAME),)
INTERNAL_NAME := $(PROJECT_NAME)
endif

VERSION ?= $(shell v=; [ -r release.txt ] && v=$$(tr -d '[:space:]' < release.txt); if [ -n "$$v" ]; then echo "$$v"; else git rev-parse --short=7 HEAD 2>/dev/null || echo devel; fi)
BUILD_EPOCH := $(shell date -u +%s)
BUILD_DATE := $(shell date -u -d @$(BUILD_EPOCH) +"%Y-%m-%dT%H:%M:%SZ")
COMMIT_ID := $(shell git rev-parse --short=7 HEAD 2>/dev/null || echo N/A)
OFFICIAL_SITE := $(shell if [ -f site.txt ]; then cat site.txt; else printf '%s' "$${OFFICIAL_SITE:-}"; fi)

DEBUG_LDFLAGS := -X main.ProjectName=$(PROJECT_NAME) -X main.internalName=$(INTERNAL_NAME) -X main.Version=$(VERSION) -X main.CommitID=$(COMMIT_ID) -X main.BuildEpoch=$(BUILD_EPOCH) -X main.OfficialSite=$(OFFICIAL_SITE)
RELEASE_LDFLAGS := -s -w -X main.ProjectName=$(PROJECT_NAME) -X main.internalName=$(INTERNAL_NAME) -X main.Version=$(VERSION) -X main.CommitID=$(COMMIT_ID) -X main.BuildEpoch=$(BUILD_EPOCH) -X main.OfficialSite=$(OFFICIAL_SITE)
DEBUG_GCFLAGS := all=-N -l

TMP_ROOT := $(if $(TMPDIR),$(TMPDIR),$(HOME)/.local/tmp)
PROJECT_TMP_DIR := $(TMP_ROOT)/$(PROJECT_ORG)/$(INTERNAL_NAME)
BINDIR := $(PROJECT_TMP_DIR)/go/bin
RELDIR := $(PROJECT_TMP_DIR)/go/release
PLATFORMS ?= linux/amd64,linux/arm64,darwin/amd64,darwin/arm64,windows/amd64,windows/arm64,freebsd/amd64,freebsd/arm64
REGISTRY ?= ghcr.io/$(PROJECT_ORG)/$(PROJECT_NAME)
GO_CACHE ?= $(PROJECT_TMP_DIR)/go/mod
GO_BUILD ?= $(PROJECT_TMP_DIR)/go/build
DOCKER_MEM ?= 8g
DOCKER_CPUS ?= 2
DOCKER_CPU_SHARES ?= 256
DOCKER_TIMEOUT ?= 3600
GO_DOCKER_RUN := timeout -k 30 $(DOCKER_TIMEOUT) docker run --rm --no-healthcheck --name $(PROJECT_NAME)-$$(head -c6 /dev/urandom | od -An -tx1 | tr -d ' \n' | cut -c1-8) --memory=$(DOCKER_MEM) --cpus=$(DOCKER_CPUS) --cpu-shares=$(DOCKER_CPU_SHARES) -v "$(PWD):/app" -v "$(GO_CACHE):/usr/local/share/go/pkg/mod" -v "$(GO_BUILD):/usr/local/share/go/cache" -w /app -e GOMODCACHE=/usr/local/share/go/pkg/mod -e GOCACHE=/usr/local/share/go/cache -e CGO_ENABLED=0 -e GOFLAGS=-buildvcs=false
GO_DOCKER := $(GO_DOCKER_RUN) -v "$(abspath $(BINDIR)):/build" -v "$(abspath $(RELDIR)):/release" casjaysdev/go:latest

.DEFAULT_GOAL := help
.PHONY: build test release docker clean help api-check api-snapshot

api-check:
	@mkdir -p "$(GO_CACHE)" "$(GO_BUILD)" "$(PROJECT_TMP_DIR)/runs"
	@$(GO_DOCKER_RUN) -v "$(PROJECT_TMP_DIR):/project-tmp" casjaysdev/go:latest sh -ec ' \
		go mod download; \
		RUN_DIR=$$(mktemp -d "/project-tmp/runs/$(INTERNAL_NAME)-api-XXXXXX"); \
		trap '\''rm -r "$$RUN_DIR"'\'' EXIT; \
		mkdir -p "$$RUN_DIR/generated-api"; \
		PROJECT_TMP_DIR=/project-tmp go run ./src/apigen "$$RUN_DIR/generated-api"; \
		cmp src/swagger/openapi.json "$$RUN_DIR/generated-api/openapi.json"; \
		cmp src/graphql/schema.graphql "$$RUN_DIR/generated-api/schema.graphql"'

api-snapshot:
	@mkdir -p "$(GO_CACHE)" "$(GO_BUILD)" "$(PROJECT_TMP_DIR)/runs"
	@$(GO_DOCKER_RUN) -v "$(PROJECT_TMP_DIR):/project-tmp" casjaysdev/go:latest sh -ec ' \
		go mod download; \
		RUN_DIR=$$(mktemp -d "/project-tmp/runs/$(INTERNAL_NAME)-api-XXXXXX"); \
		trap '\''rm -r "$$RUN_DIR"'\'' EXIT; \
		mkdir -p "$$RUN_DIR/generated-api"; \
		PROJECT_TMP_DIR=/project-tmp go run ./src/apigen "$$RUN_DIR/generated-api"; \
		cp "$$RUN_DIR/generated-api/openapi.json" src/swagger/openapi.json; \
		cp "$$RUN_DIR/generated-api/schema.graphql" src/graphql/schema.graphql'

build: api-check clean
	@mkdir -p "$(BINDIR)" "$(RELDIR)" "$(GO_CACHE)" "$(GO_BUILD)"
	@$(GO_DOCKER) sh -ec 'go mod tidy; go mod download; \
		GOOS=$$(go env GOOS) GOARCH=$$(go env GOARCH) go build -buildvcs=false -gcflags "$(DEBUG_GCFLAGS)" -ldflags "$(DEBUG_LDFLAGS)" -o "/build/$(PROJECT_NAME)" ./src; \
		GOOS=$$(go env GOOS) GOARCH=$$(go env GOARCH) go build -buildvcs=false -gcflags "$(DEBUG_GCFLAGS)" -ldflags "$(DEBUG_LDFLAGS)" -o "/build/$(PROJECT_NAME)-cli" ./src/client; \
		for platform in $$(printf "%s" "$(PLATFORMS)" | tr "," " "); do \
			OS=$${platform%/*}; ARCH=$${platform#*/}; EXT=""; \
			if [ "$$OS" = windows ]; then EXT=.exe; fi; \
			echo "Building debug binaries for $$OS/$$ARCH"; \
			GOOS=$$OS GOARCH=$$ARCH go build -buildvcs=false -gcflags "$(DEBUG_GCFLAGS)" -ldflags "$(DEBUG_LDFLAGS)" -o "/build/$(PROJECT_NAME)-$$OS-$$ARCH$$EXT" ./src; \
			GOOS=$$OS GOARCH=$$ARCH go build -buildvcs=false -gcflags "$(DEBUG_GCFLAGS)" -ldflags "$(DEBUG_LDFLAGS)" -o "/build/$(PROJECT_NAME)-cli-$$OS-$$ARCH$$EXT" ./src/client; \
			case "$$OS" in linux|darwin|windows) GOOS=$$OS GOARCH=$$ARCH go build -buildvcs=false -gcflags "$(DEBUG_GCFLAGS)" -tags gui -ldflags "$(DEBUG_LDFLAGS)" -o "/build/$(PROJECT_NAME)-cli-gui-$$OS-$$ARCH$$EXT" ./src/client ;; esac; \
		done'

test: api-check
	@mkdir -p "$(GO_CACHE)" "$(GO_BUILD)" "$(PROJECT_TMP_DIR)/runs"
	@$(GO_DOCKER_RUN) -v "$(PROJECT_TMP_DIR)/runs:/runs" casjaysdev/go:latest sh -ec ' \
		COVDIR=$$(mktemp -d "/runs/$(INTERNAL_NAME)-XXXXXX"); \
		trap '\''rm -rf "$$COVDIR"'\'' EXIT; \
		go mod download; \
		go vet ./...; \
		staticcheck ./...; \
		GOMEMLIMIT=4GiB govulncheck ./...; \
		if ls tests/*.sh >/dev/null 2>&1; then shellcheck tests/*.sh; shfmt -d -i 2 -ci tests/*.sh; fi; \
		mkdir -p "$$COVDIR/data"; \
		TMPDIR="$$COVDIR" go test -v -cover ./... -args -test.gocoverdir="$$COVDIR/data"; \
		go tool covdata textfmt -i="$$COVDIR/data" -o="$$COVDIR/coverage.out"; \
		COVERAGE=$$(go tool cover -func="$$COVDIR/coverage.out" | awk '\''/^total:/ {gsub(/%/, "", $$3); print $$3}'\''); \
		echo "Coverage: $$COVERAGE%"; \
		awk -v coverage="$$COVERAGE" '\''BEGIN {if (coverage < 60) {printf "ERROR: coverage %.1f%% is below the 60%% minimum\\n", coverage; exit 1}}'\''; \
		echo "Tests complete - coverage: $$COVERAGE% (>= 60% required)"'
	@./tests/run_tests.sh

release: api-check clean
	@mkdir -p "$(RELDIR)" "$(GO_CACHE)" "$(GO_BUILD)"
	@$(GO_DOCKER_RUN) -v "$(abspath $(RELDIR)):/release" casjaysdev/go:latest sh -ec 'go mod tidy; go mod download; \
		for platform in $$(printf "%s" "$(PLATFORMS)" | tr "," " "); do \
			OS=$${platform%/*}; ARCH=$${platform#*/}; EXT=""; \
			if [ "$$OS" = windows ]; then EXT=.exe; fi; \
			GOOS=$$OS GOARCH=$$ARCH go build -buildvcs=false -trimpath -ldflags "$(RELEASE_LDFLAGS)" -o "/release/$(PROJECT_NAME)-$$OS-$$ARCH$$EXT" ./src; \
			GOOS=$$OS GOARCH=$$ARCH go build -buildvcs=false -trimpath -ldflags "$(RELEASE_LDFLAGS)" -o "/release/$(PROJECT_NAME)-cli-$$OS-$$ARCH$$EXT" ./src/client; \
			case "$$OS" in linux|darwin|windows) GOOS=$$OS GOARCH=$$ARCH go build -buildvcs=false -trimpath -tags gui -ldflags "$(RELEASE_LDFLAGS)" -o "/release/$(PROJECT_NAME)-cli-gui-$$OS-$$ARCH$$EXT" ./src/client ;; esac; \
		done'
	@printf '%s\n' "$(VERSION)" > "$(RELDIR)/version.txt"
	@tar --exclude='.git' --exclude='.github' --exclude='.gitea' --exclude='.forgejo' --exclude='binaries' --exclude='releases' --exclude='*.tar.gz' -czf "$(RELDIR)/$(PROJECT_NAME)-$(VERSION)-source.tar.gz" .
	@cd "$(RELDIR)" && find . -maxdepth 1 -type f ! -name sha256.txt ! -name sha512.txt -printf '%f\0' | sort -z | xargs -0 sha256sum > sha256.txt && find . -maxdepth 1 -type f ! -name sha256.txt ! -name sha512.txt -printf '%f\0' | sort -z | xargs -0 sha512sum > sha512.txt

docker:
	@docker buildx version >/dev/null 2>&1 || { echo "docker buildx required" >&2; exit 1; }
	@docker buildx create --name multiarch-builder --use 2>/dev/null || docker buildx use multiarch-builder
	@docker buildx build -f docker/Dockerfile --platform "$$(docker version --format '{{.Server.Os}}/{{.Server.Arch}}')" --load \
		--build-arg VERSION="$(VERSION)" --build-arg BUILD_DATE="$(BUILD_DATE)" --build-arg BUILD_EPOCH="$(BUILD_EPOCH)" \
		--build-arg COMMIT_ID="$(COMMIT_ID)" --build-arg OFFICIAL_SITE="$(OFFICIAL_SITE)" \
		-t "$(REGISTRY):$(VERSION)" -t "$(REGISTRY):latest" .
	@tests/check-image.sh "$(REGISTRY):$(VERSION)"

clean:
	@for builddir in "$(BINDIR)" "$(RELDIR)"; do if [ -d "$$builddir" ]; then rm -r -- "$$builddir"; fi; done

help:
	@printf '%s\n' 'Targets:' '  build       Debug binaries for all platforms under $(BINDIR)' '  test        Static analysis, vulnerability scan, unit tests and basic binary checks' '  release     Production binaries, source archive and checksums under $(RELDIR)' '  api-check   Generate API candidates in project temp and compare committed snapshots' '  api-snapshot Generate API candidates in project temp and promote snapshots' '  docker      Build the host-platform image locally without pushing' '  clean       Remove generated binaries and releases under $(PROJECT_TMP_DIR)/go/' '  help        List targets (default)'
