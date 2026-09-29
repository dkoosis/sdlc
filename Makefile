# sdloop Makefile
#
#   check        — full gate: vet + lint + test + build + pack-drift
#   check-local  — network-independent gate for QA sandboxes: vet + lint + test + build
# Run `make help` for every target.

.DEFAULT_GOAL := check

# Strict recipes on GNU make >= 3.82 (CI). macOS make 3.81 ignores .SHELLFLAGS,
# so no recipe may depend on these flags; a piped recipe sets pipefail itself.
SHELL := /bin/bash
.SHELLFLAGS := -euo pipefail -c

# ── Shared sandbox (go-sandbox) ──
#   make doctor      — validate the toolchain
#   make cross-amd64 — rebuild the prebuilt linux tools under .sandbox/bin/
# Local activation: source .sandbox/activate.sh
include .sandbox/lib/Makefile.doctor.mk

# ONE golangci-lint pin, read from project.conf (CI sources the same file).
# `override` so GOLANGCI_LINT_VER=... on the command line cannot slip a
# different linter past the gate.
override GOLANGCI_LINT_VER := $(shell . ./.sandbox/project.conf >/dev/null 2>&1 && printf '%s' "$$GOLANGCI_LINT_VERSION")
ifeq ($(strip $(GOLANGCI_LINT_VER)),)
$(error GOLANGCI_LINT_VERSION is not readable from .sandbox/project.conf)
endif

include .sandbox/lib/Makefile.cross.mk

.PHONY: help check check-local vet lint test build tidy clean pack-drift

BIN_DIR := bin
BIN     := $(BIN_DIR)/sdlc

# One golangci-lint cache per checkout: worktrees share the module path, and a
# shared cache replays diagnostics with another checkout's filenames.
export GOLANGCI_LINT_CACHE ?= $(CURDIR)/.cache/golangci-lint

help: ## List the make targets
	@grep -hE '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "%-14s %s\n", $$1, $$2}'

check: vet lint test build pack-drift ## Full gate: vet + lint + test + build + pack-drift

check-local: vet lint test build ## Network-independent gate for QA sandboxes

vet: ## go vet
	go vet ./...

# The pin is a gate, not a suggestion: a linter one minor ahead answers with a
# different rule set than CI. Refuse instead of answering with the wrong one.
lint: ## golangci-lint (version pinned in .sandbox/project.conf)
	@have=$$(golangci-lint version 2>/dev/null | sed -n 's/.*has version v\{0,1\}\([0-9][^ ]*\).*/\1/p'); \
	want=$$(printf '%s' '$(GOLANGCI_LINT_VER)' | sed 's/^v//'); \
	if [ "$$have" != "$$want" ]; then \
		echo "golangci-lint: have $${have:-none} ($$(command -v golangci-lint || echo not on PATH)), want $$want (pinned in .sandbox/project.conf)"; \
		echo "  dev machine: go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v$$want"; \
		exit 1; \
	fi
	golangci-lint run ./...

# Includes the size-budget, case-coverage and held-out-source tests
# (internal/sdlc/*_test.go), so every change is measured against assignment §8/§13.
test: ## go test (includes budget + case tests)
	go test $(if $(CI),-count=1,) ./...

build: ## Build bin/sdlc
	@mkdir -p $(BIN_DIR)
	go build -o $(BIN) ./cmd/sdlc

tidy: ## go mod tidy
	go mod tidy

clean: ## Remove build output and this checkout's lint cache
	rm -rf $(BIN_DIR) .cache

pack-drift: ## Fail if the copied lintbrush pack rules drifted from upstream (network-soft)
	@.golangci-rules/check-pack-drift.sh
