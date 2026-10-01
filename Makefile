# sdloop Makefile
#
# check   — vet + lint + test + build. Pre-commit; required in CI; no network.
# install — check, then install sdloop (GOBIN, else GOPATH/bin).
# help    — this text.

.DEFAULT_GOAL := check

SHELL := /bin/bash
.SHELLFLAGS := -euo pipefail -c

# Tool pin. CI reads it from here (awk on `NAME := value`).
GOLANGCI_LINT_VER := v2.12.2

# One lint cache per checkout, so worktrees never replay each other's findings.
export GOLANGCI_LINT_CACHE ?= $(CURDIR)/.cache/golangci-lint

# Build-time version stamp, so `sdloop --version` names the commit it came from.
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION)

.PHONY: help check vet lint test build install clean

help: ## List targets
	@grep -hE '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "%-14s %s\n", $$1, $$2}'

check: vet lint test build ## Fast gate: vet + lint + test + build; no network
	@echo "=== check pass ==="

vet: ## go vet
	go vet ./...

lint: ## golangci-lint, refusing any version but the pin
	@have=$$(golangci-lint version 2>/dev/null | sed -n 's/.*has version v\{0,1\}\([0-9][^ ]*\).*/\1/p'); \
	if [ "v$$have" != "$(GOLANGCI_LINT_VER)" ]; then \
		echo "golangci-lint: have $${have:-none}, want $(GOLANGCI_LINT_VER) (Makefile)"; exit 1; \
	fi
	golangci-lint run ./...

test: ## go test
	go test $(if $(CI),-count=1,) ./...

build: ## Build .bin/sdloop, which bin/sdloop runs (version-stamped)
	go build -ldflags '$(LDFLAGS)' -o .bin/sdloop ./cmd/sdloop

# Sub-make, not a prerequisite: under -j a prerequisite could let the install
# start before check fails.
install: ## Gate, then install sdloop (GOBIN, else GOPATH/bin), version-stamped
	$(MAKE) check
	go install -ldflags '$(LDFLAGS)' ./cmd/sdloop
	@echo "=== installed: $$(command -v sdloop) $$(sdloop --version) ==="

clean: ## Remove build output and lint cache
	rm -rf .bin .cache
