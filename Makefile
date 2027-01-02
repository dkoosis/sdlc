# sdlc Makefile
#
# check   — vet + lint + nilcheck + deadcode + test + dupe + build + budget. Pre-commit; required in CI; no network
#           once nilaway, deadcode and jscpd are cached.
# audit   — check (nilcheck, deadcode and dupe with it) + race + fuzz + vuln (ferret's, plus deadcode); the race run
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

# golangci-lint is not pinned: any newer release must keep make passing.
# The audit tools run at these pins through `go run` or npx, so no one installs them by hand.
NILAWAY_VER := v0.0.0-20260918162853-acb8859b9031
GOVULNCHECK_VER := v1.9.0
DEADCODE_VER := v0.52.0
JSCPD_VER := 5.1.2

# Ceilings: `make budget` fails when the repo grows past one. A ceiling is
# raised only when its bead says why. Two stay because they cost every session:
# always-on is the bytes in every session's context (AGENTS.md, CLAUDE.md),
# and each Go dependency is code no one here reads. Line and word ceilings
# went: each was raised whenever it bound, and a full one made builders cut
# working tests (the sweep of 2026-10-03).
MAX_ALWAYS_ON_BYTES := 2100
MAX_GO_DEPS := 1

# One lint cache per checkout, so worktrees never replay each other's findings.
export GOLANGCI_LINT_CACHE ?= $(CURDIR)/.cache/golangci-lint

# TestConsultContract holds the scenarios' fake consult to dispatch's real consult.sh, and
# skips unless SDLC_CONSULT names it. Here it does wherever dispatch is installed, so make check
# runs it; CI has no dispatch plugin and still skips it (sdlc-sxwz.4).
export SDLC_CONSULT ?= $(wildcard $(HOME)/.claude/plugins/marketplaces/cc-plugins/plugins/dispatch/scripts/consult.sh)

# Build-time version stamp, so `sdlc --version` names the commit it came from.
# The plugin cache is no git checkout; its directory is named for the commit.
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || basename "$(CURDIR)")
# A merge to main is a release, numbered by its PR: r1134-<commit>. The plugin
# cache reads its commit's subject from the marketplace's clone. A build of
# anything else has no number.
HASH := \#
RELEASE := $(if $(findstring dirty,$(VERSION)),,$(shell { git log -1 --format=%s 2>/dev/null || git -C "$(HOME)/.claude/plugins/marketplaces/sdlc" log -1 --format=%s "$(notdir $(CURDIR))" 2>/dev/null; } | sed -n 's/.*($(HASH)\([0-9]*\))$$/r\1-/p'))
LDFLAGS := -X main.version=$(RELEASE)$(VERSION)

.PHONY: help check vet lint test scenarios race fuzz dupe nilcheck deadcode vuln audit build budget clean deploy northstar-readings

help: ## List targets
	@grep -hE '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "%-14s %s\n", $$1, $$2}'

check: vet lint nilcheck deadcode test dupe build budget ## Fast gate: vet + lint + nilcheck + deadcode + test + dupe + build + budget; no network once nilaway, deadcode and jscpd are cached
	@echo "=== check pass ==="

vet: ## go vet
	$(HEAVY) go vet ./...

lint: ## golangci-lint, whatever version is installed
	$(HEAVY) golangci-lint run ./...

# -short skips the scenarios: each runs the real bd about 30 times, and all
# of them take about 21 minutes on one CI runner. CI runs them on each PR (scenarios) and daily (audit).
test: ## go test -short: the unit tests, not the scenarios
	$(HEAVY) go test -short $(if $(CI),-count=1,) ./...

# Every test, the scenarios too, without the race detector: what CI runs on each PR
# that changes code, beside check, so a PR that changes their output fails its own CI.
# SHARD=2/6 runs the second of six shares of them; CI runs the six at once, 3 to 6
# minutes each, where all of them on one of its runners take about 21 (2026-12-21).
scenarios: ## Every test, the scenarios too, no race (21 minutes on one CI runner; SHARD=I/N runs a share); CI runs it on each PR
	@run=$$(bash scripts/shard '$(SHARD)'); \
	$(HEAVY) go test -count=1 -timeout 30m -run "$$run" ./...

# Every test, the scenarios too, under the race detector, uncached. go test's default
# 10m timeout panics when several worktrees run this at once (sdlc-74o): the scenarios
# queue for the machine's test slots.
race: ## Every test, the scenarios too, under the race detector (up to 30 minutes on one CI runner; SHARD=I/N runs a share)
	@echo "=== race: the scenarios take up to 30 minutes on one CI runner (longer beside other runs) and print nothing until done ==="
	@run=$$(bash scripts/shard '$(SHARD)'); \
	$(HEAVY) go test -race -count=1 -timeout 30m -run "$$run" ./...

# Runs each Fuzz function it finds, FUZZTIME apiece.
FUZZTIME ?= 10s
fuzz: ## Fuzz every Fuzz test (FUZZTIME=10s each)
	@set -e; \
	for pkg in $$(go list ./...); do \
		list=$$(go test -list '^Fuzz' $$pkg) || exit $$?; \
		for f in $$(printf '%s\n' "$$list" | sed -n '/^Fuzz/p'); do \
			echo "fuzz $$pkg $$f"; \
			$(HEAVY) go test -run '^$$' -fuzz "^$$f$$" -fuzztime=$(FUZZTIME) $$pkg; \
		done; \
	done

# check runs dupe, so a PR with copied code fails its own CI, not main's daily audit (sdlc-npvd).
# npx fetches jscpd once; after that it runs from npx's cache with no network.
dupe: ## Fail on code copied within production code (jscpd, pinned; tests may repeat setup)
	$(HEAVY) npx --yes jscpd@$(JSCPD_VER) . --silent --exit-code 1 --reporters console --ignore '**/*_test.go,**/.claude/**,**/.bin/**,**/.cache/**,**/.beads/**'

# check runs nilcheck, so a nil finding stops the ship, not main's daily audit (sdlc-gjsu).
# go run fetches nilaway once; after that it is in the module cache and needs no network.
nilcheck: ## Run nilaway (pinned); part of check
	$(HEAVY) go run go.uber.org/nilaway/cmd/nilaway@$(NILAWAY_VER) -include-pkgs=github.com/dkoosis/sdlc ./...

# deadcode runs in check, so a function only a test calls stops the ship, not the nightly audit (#855,
# fixed by #926). It and vuln each fetch a pinned tool, so each needs the network once; deadcode is then cached.
# deadcode lists each function no path from main reaches, and exits 0 either way,
# so the target fails on any output.
deadcode: ## Fail on any function unreachable from main (deadcode, pinned)
	@out=$$($(HEAVY) go run golang.org/x/tools/cmd/deadcode@$(DEADCODE_VER) ./cmd/sdlc) || { echo "deadcode: could not run"; exit 1; }; \
	if [ -n "$$out" ]; then echo "$$out"; echo "deadcode: the functions above are unreachable; cut them"; exit 1; fi

# vuln runs last: govulncheck needs vuln.go.dev, so the other gates report first.
vuln: ## Scan for known vulnerabilities (govulncheck, pinned)
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VER) ./...

audit: check race fuzz vuln ## Exhaustive gate: check (nilcheck, deadcode and dupe with it) + race + fuzz + vuln; CI runs race in its own jobs
	@echo "=== audit pass ==="

build: ## Build .bin/sdlc, which bin/sdlc runs (version-stamped)
	go build -ldflags '$(LDFLAGS)' -o .bin/sdlc ./cmd/sdlc

budget: ## Fail when the repo is past a ceiling (MAX_* above)
	@fail=0; \
	over() { printf '%-15s %6d / %d\n' "$$1" "$$2" "$$3"; if [ "$$2" -gt "$$3" ]; then echo "  over: cut it back, or ask dk to raise the ceiling"; fail=1; fi; }; \
	over always-on "$$(cat AGENTS.md CLAUDE.md | wc -c)" $(MAX_ALWAYS_ON_BYTES); \
	over go-deps "$$(go list -m -f '{{if not (or .Main .Indirect)}}{{.Path}}{{end}}' all | grep -c .)" $(MAX_GO_DEPS); \
	exit $$fail

northstar-readings: ## Print sdlc's North Star readings, one a line of seven tab-separated fields, for sdlc health
	@bin/sdlc --outcomes --readings

deploy: ## Say how sdlc is installed
	@echo "sdlc has no deploy: merge the PR on GitHub, and the next session's banner installs the plugin's copy, the only sdlc"

clean: ## Remove build output and lint cache
	rm -rf .bin .cache
