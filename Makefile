# sdloop Makefile — the fleet verbs, same shape as every dkoosis Go repo
# (mnemd is the reference).
#
# check    — vet + lint + test + build. Pre-commit; required in CI; no network.
# audit    — check, plus race + fuzz + dupe + nilcheck + vuln. Nightly in CI, and before asking for review.
# security — secret scan + dependency vulns (gitleaks, osv-scanner). Peer of audit; the audit workflow runs it after audit.
# deploy   — check, then install sdlc (GOBIN, else GOPATH/bin).
# help     — this text.

.DEFAULT_GOAL := check

SHELL := /bin/bash
.SHELLFLAGS := -euo pipefail -c

# doctor ← Makefile.doctor.mk; cross / cross-amd64 / cross-arm64 ← Makefile.cross.mk
include .sandbox/lib/Makefile.doctor.mk

# The one golangci-lint pin lives in .sandbox/project.conf (CI reads it too).
override GOLANGCI_LINT_VER := $(shell . ./.sandbox/project.conf && printf '%s' "$$GOLANGCI_LINT_VERSION")

include .sandbox/lib/Makefile.cross.mk

# One lint cache per checkout, so worktrees never replay each other's findings.
export GOLANGCI_LINT_CACHE ?= $(CURDIR)/.cache/golangci-lint

# Build-time version stamp, so `sdlc --version` names the commit it came from.
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION)

# FUZZ_TIME is the per-target fuzz budget. Override: make fuzz FUZZ_TIME=5s
FUZZ_TIME ?= 20s

.PHONY: help check audit security deploy vet lint test build selfcheck race fuzz dupe nilcheck vuln install clean

help: ## List targets
	@grep -hE '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "%-14s %s\n", $$1, $$2}'

# selfcheck is not in check yet: conform enforces the old sdlc's repo shape,
# which sdloop departs from on purpose (AGENTS.md); dk decides what applies.
check: vet lint test build ## Fast gate: vet + lint + test + build; no network
	@echo "=== check pass ==="

audit: check race fuzz dupe nilcheck vuln ## Exhaustive: check + race + fuzz + dupe + nilcheck + vuln
	@echo "=== audit pass ==="

security: ## Secret scan + dependency vulns (scripts/security-scan.sh); a missing tool skips with a hint
	bash scripts/security-scan.sh

# Sub-make calls, not prerequisites: prerequisites may run concurrently under
# -j, letting install start before check fails.
deploy: ## Gate, then install sdlc; reports where it landed
	$(MAKE) check
	$(MAKE) install
	@echo "=== deployed: $$(command -v sdlc) $$(sdlc --version) ==="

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

build: ## Build bin/sdlc (version-stamped)
	go build -ldflags '$(LDFLAGS)' -o bin/sdlc ./cmd/sdlc

# conform-to-sdlc is pinned as a go.mod tool dependency (go.sum-verified);
# bumping the pin is a deliberate PR.
selfcheck: ## Run conform-to-sdlc (fleet SDLC checker) against this repo
	go tool conform-to-sdlc

race: ## Tests under the race detector, fresh run
	go test -race -count=1 -cover ./...

# Every Fuzz* function in the repo runs for FUZZ_TIME; a new fuzz test joins
# the audit by existing, with nothing to register here.
fuzz: ## Run every Fuzz* test for FUZZ_TIME each
	@found=0; for pkg in $$(go list ./...); do \
		for f in $$(go test -list '^Fuzz' $$pkg | grep '^Fuzz' || true); do \
			found=1; echo "=== fuzz: $$pkg $$f ==="; \
			go test -run '^$$' -fuzz="^$$f\$$" -fuzztime=$(FUZZ_TIME) $$pkg; \
		done; \
	done; \
	[ "$$found" = 1 ] || { echo "fuzz: no Fuzz* tests found" >&2; exit 1; }; \
	echo "=== fuzz pass ==="

# Two detectors, because one of them cannot read Go: dupl grades the .go files
# and is required; jscpd grades the rest and is an OPTIONAL_TOOL (.sandbox/
# project.conf): it skips, never fails, when absent. Threshold: .golangci.dupl.yml.
dupe: ## Code duplication (dupl on Go; jscpd on the rest, skips if absent)
	@echo "dupe: Go — golangci-lint dupl, threshold 30 (.golangci.dupl.yml)"
	golangci-lint run --config .golangci.dupl.yml ./...
	@if ! command -v jscpd >/dev/null 2>&1; then \
		echo "dupe: everything else — jscpd not installed, skipping (install: npm i -g jscpd)"; \
	else \
		TMP_JSCPD=$$(mktemp -d); jscpd . --output $$TMP_JSCPD; rm -rf $$TMP_JSCPD; \
	fi

# nilaway is required: a check that cannot run fails, never skips. The sandbox
# ships it as a prebuilt; the pin is NILAWAY_VER in .sandbox/lib/Makefile.cross.mk.
nilcheck: ## Run nilaway
	@if ! command -v nilaway >/dev/null 2>&1; then \
		echo "nilcheck: nilaway not installed — the check cannot run (go install go.uber.org/nilaway/cmd/nilaway@$(NILAWAY_VER))" >&2; \
		exit 1; \
	fi
	nilaway -include-pkgs=github.com/dkoosis/sdloop ./...

vuln: ## Known vulnerabilities in dependencies (needs the network)
	govulncheck ./...

install: ## Install sdlc (GOBIN, else GOPATH/bin), version-stamped
	go install -ldflags '$(LDFLAGS)' ./cmd/sdlc

clean: ## Remove build output, lint cache and sandbox build artifacts
	rm -rf bin .cache .sandbox/bin/linux-amd64 .sandbox/bin/linux-arm64 .sandbox/cache
