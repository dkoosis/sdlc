.DEFAULT_GOAL := check

SHELL := /bin/bash
.SHELLFLAGS := -euo pipefail -c

# Shared go-sandbox targets: `make doctor`, `make cross-amd64`.
include .sandbox/lib/Makefile.doctor.mk

# The one golangci-lint pin lives in .sandbox/project.conf (CI reads it too).
override GOLANGCI_LINT_VER := $(shell . ./.sandbox/project.conf && printf '%s' "$$GOLANGCI_LINT_VERSION")

include .sandbox/lib/Makefile.cross.mk

# One lint cache per checkout, so worktrees never replay each other's findings.
export GOLANGCI_LINT_CACHE ?= $(CURDIR)/.cache/golangci-lint

.PHONY: help check audit vet lint test race vuln build clean

help: ## List targets
	@grep -hE '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "%-14s %s\n", $$1, $$2}'

check: vet lint test build ## The gate; needs no network, so it runs in QA sandboxes

audit: check race vuln ## Exhaustive: check + race + govulncheck (nightly in CI, or on demand)
	@echo "=== audit pass ==="

vet: ## go vet
	go vet ./...

lint: ## golangci-lint, refusing any version but the pin
	@have=$$(golangci-lint version 2>/dev/null | sed -n 's/.*has version v\{0,1\}\([0-9][^ ]*\).*/\1/p'); \
	if [ "v$$have" != "$(GOLANGCI_LINT_VER)" ]; then \
		echo "golangci-lint: have $${have:-none}, want $(GOLANGCI_LINT_VER) (.sandbox/project.conf)"; exit 1; \
	fi
	golangci-lint run ./...

test: ## go test
	go test $(if $(CI),-count=1,) ./...

race: ## Tests under the race detector, fresh run
	go test -race -count=1 ./...

vuln: ## Known vulnerabilities in dependencies (needs the network)
	govulncheck ./...

build: ## Build bin/sdlc
	go build -o bin/sdlc ./cmd/sdlc

clean: ## Remove build output and lint cache
	rm -rf bin .cache

