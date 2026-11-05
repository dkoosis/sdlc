# sdlc Makefile
#
# check   — vet + lint + test + build + budget. Pre-commit; required in CI; no network.
# audit   — check + race + fuzz + dupe + nilcheck + vuln, as ferret's does; the race run
#           takes the scenarios too. CI runs it daily on main.
#
# The gate is ferret's (bead sdlc-bocv): .golangci.yml and .golangci-rules/ are copies,
# adapted only where they named ferret's paths. Its pack-drift and selfcheck targets are
# ferret's own and do not apply here.
# deploy  — says how sdlc is installed; there is no install step here.
# help    — this text.

.DEFAULT_GOAL := check

SHELL := /bin/bash
.SHELLFLAGS := -euo pipefail -c

# HEAVY takes one machine-wide lock so parallel sessions never run heavy steps at once (the Mac froze).
HEAVY := bash scripts/heavy-locked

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

.PHONY: help check vet lint test race fuzz dupe nilcheck vuln audit build budget clean deploy

help: ## List targets
	@grep -hE '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "%-14s %s\n", $$1, $$2}'

check: vet lint test build budget ## Fast gate: vet + lint + test + build + budget; no network
	@echo "=== check pass ==="

vet: ## go vet
	$(HEAVY) go vet ./...

lint: ## golangci-lint, refusing any version but the pin
	@have=$$(golangci-lint version 2>/dev/null | sed -n 's/.*has version v\{0,1\}\([0-9][^ ]*\).*/\1/p'); \
	if [ "v$$have" != "$(GOLANGCI_LINT_VER)" ]; then \
		echo "golangci-lint: have $${have:-none}, want $(GOLANGCI_LINT_VER) (Makefile)"; exit 1; \
	fi
	$(HEAVY) golangci-lint run ./...

# -short skips the scenarios: each runs the real bd about 30 times, and all
# of them take about 4 minutes. audit runs them.
test: ## go test -short: the unit tests, not the scenarios
	$(HEAVY) go test -short $(if $(CI),-count=1,) ./...

# Every test, the scenarios too, under the race detector, uncached. go test's default
# 10m timeout panics when several worktrees run this at once (sdlc-74o): the scenarios
# queue for the machine's test slots.
race: ## Every test, the scenarios too, under the race detector (about 4 minutes)
	@echo "=== race: the scenarios take about 4 minutes (longer beside other runs) and print nothing until done ==="
	$(HEAVY) go test -race -count=1 -timeout 30m ./...

# Runs each Fuzz function it finds, FUZZTIME apiece.
FUZZTIME ?= 10s
fuzz: ## Fuzz every Fuzz test (FUZZTIME=10s each)
	@for pkg in $$(go list ./...); do \
		for f in $$(go test -list '^Fuzz' $$pkg | grep '^Fuzz' || true); do \
			echo "fuzz $$pkg $$f"; \
			$(HEAVY) go test -run '^$$' -fuzz "^$$f$$" -fuzztime=$(FUZZTIME) $$pkg; \
		done; \
	done

# jscpd, nilaway and govulncheck are optional tools: skip, never fail, when absent, so a
# missing one cannot abort audit before the rest report. CI installs all three.
dupe: ## Check for code duplication (jscpd; skips if not installed)
	@if ! command -v jscpd >/dev/null 2>&1; then \
		echo "dupe: jscpd not installed, skipping (npm i -g jscpd)"; \
	else \
		$(HEAVY) jscpd . --silent --reporters console --ignore '**/.claude/**,**/.bin/**,**/.cache/**,**/.beads/**'; \
	fi

nilcheck: ## Run nilaway (skips if not installed)
	@if ! command -v nilaway >/dev/null 2>&1; then \
		echo "nilcheck: nilaway not installed, skipping (go install go.uber.org/nilaway/cmd/nilaway@latest)"; \
	else \
		$(HEAVY) nilaway -include-pkgs=github.com/dkoosis/sdlc ./...; \
	fi

# vuln runs last: govulncheck needs vuln.go.dev, so the offline gates report first.
vuln: ## Scan for known vulnerabilities (govulncheck; skips if not installed)
	@if ! command -v govulncheck >/dev/null 2>&1; then \
		echo "vuln: govulncheck not installed, skipping (go install golang.org/x/vuln/cmd/govulncheck@latest)"; \
	else \
		govulncheck ./...; \
	fi

audit: check race fuzz dupe nilcheck vuln ## Exhaustive gate: check + race + fuzz + dupe + nilcheck + vuln
	@echo "=== audit pass ==="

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
