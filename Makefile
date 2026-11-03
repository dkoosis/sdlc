# sdlc Makefile
#
# check   — vet + lint + test + build + budget. Pre-commit; required in CI; no network.
# audit   — every test, the scenarios too. CI runs it daily on main.
# deploy  — says how sdlc is installed; there is no install step here.
# help    — this text.

.DEFAULT_GOAL := check

SHELL := /bin/bash
.SHELLFLAGS := -euo pipefail -c

# On macOS, taskpolicy clamps the heavy steps to utility QoS so make check yields
# the CPU to the keyboard and mouse; elsewhere it is empty. Children inherit it.
LOWPRI := $(shell command -v taskpolicy >/dev/null 2>&1 && echo taskpolicy -c utility)

# Tool pins. CI reads them from here (awk on `NAME := value`).
GOLANGCI_LINT_VER := v2.14.0

# Ceilings: `make budget` fails when the repo grows past one. Only dk raises
# one (the Makefile is a dk path). Two stay because they cost every session:
# always-on is the bytes in every session's context (AGENTS.md, CLAUDE.md),
# and each Go dependency is code no one here reads. Line and word ceilings
# went: each was raised whenever it bound, and a full one made builders cut
# working tests (the sweep of 2026-10-03).
MAX_ALWAYS_ON_BYTES := 2015
MAX_GO_DEPS := 1

# One lint cache per checkout, so worktrees never replay each other's findings.
export GOLANGCI_LINT_CACHE ?= $(CURDIR)/.cache/golangci-lint

# Build-time version stamp, so `sdlc --version` names the commit it came from.
# The plugin cache is no git checkout; its directory is named for the commit.
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || basename "$(CURDIR)")
LDFLAGS := -X main.version=$(VERSION)

.PHONY: help check vet lint test audit build budget clean deploy

help: ## List targets
	@grep -hE '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "%-14s %s\n", $$1, $$2}'

check: vet lint test build budget ## Fast gate: vet + lint + test + build + budget; no network
	@echo "=== check pass ==="

vet: ## go vet
	$(LOWPRI) go vet ./...

lint: ## golangci-lint, refusing any version but the pin
	@have=$$(golangci-lint version 2>/dev/null | sed -n 's/.*has version v\{0,1\}\([0-9][^ ]*\).*/\1/p'); \
	if [ "v$$have" != "$(GOLANGCI_LINT_VER)" ]; then \
		echo "golangci-lint: have $${have:-none}, want $(GOLANGCI_LINT_VER) (Makefile)"; exit 1; \
	fi
	$(LOWPRI) golangci-lint run ./...

# -short skips the scenarios: each runs the real bd about 30 times, and all
# of them take about 4 minutes. audit runs them.
test: ## go test -short: the unit tests, not the scenarios
	$(LOWPRI) go test -short $(if $(CI),-count=1,) ./...

# go test's default 10m timeout panics when several worktrees run audit at once
# (sdlc-74o): the scenarios queue for the machine's test slots.
audit: ## Every test, the scenarios too, uncached (about 4 minutes)
	@echo "=== audit: the scenarios take about 4 minutes (longer beside other runs) and print nothing until done ==="
	$(LOWPRI) go test -count=1 -timeout 30m ./...

build: ## Build .bin/sdlc, which bin/sdlc runs (version-stamped)
	go build -ldflags '$(LDFLAGS)' -o .bin/sdlc ./cmd/sdlc

budget: ## Fail when the repo is past a ceiling (MAX_* above)
	@fail=0; \
	over() { printf '%-15s %6d / %d\n' "$$1" "$$2" "$$3"; if [ "$$2" -gt "$$3" ]; then echo "  over: cut it back, or ask dk to raise the ceiling"; fail=1; fi; }; \
	over always-on "$$(cat AGENTS.md CLAUDE.md | wc -c)" $(MAX_ALWAYS_ON_BYTES); \
	over go-deps "$$(go list -m -f '{{if not (or .Main .Indirect)}}{{.Path}}{{end}}' all | grep -c .)" $(MAX_GO_DEPS); \
	exit $$fail

deploy: ## Say how sdlc is installed
	@echo "sdlc has no deploy: merge the PR on GitHub, and the next session's banner installs the plugin's copy, the only sdlc"

clean: ## Remove build output and lint cache
	rm -rf .bin .cache
