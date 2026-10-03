# sdlc Makefile
#
# check   — vet + lint + test + build + budget + dupe. Pre-commit; required in CI; no network.
# install — check, then install sdlc (GOBIN, else GOPATH/bin).
# help    — this text.

.DEFAULT_GOAL := check

SHELL := /bin/bash
.SHELLFLAGS := -euo pipefail -c

# Tool pins. CI reads them from here (awk on `NAME := value`).
GOLANGCI_LINT_VER := v2.12.2
JSCPD_VER := 5.1.2

# Ceilings: `make budget` fails when the repo grows past one. Only dk raises
# one (the Makefile is a dk path, cmd/sdlc/github.go); lower one when the
# repo shrinks. Always-on (the bytes in every session's context: AGENTS.md,
# CLAUDE.md, the rules) and Go deps sit at the count of 2026-10-02, so any
# growth is dk's; the rest have about 10% room over it, so ordinary work
# fits and dk is asked when the room runs out, not at each function.
MAX_ALWAYS_ON_BYTES := 2015
MAX_GO_DEPS := 1
MAX_MD_WORDS := 20700
MAX_GO_LINES := 2300
MAX_TEST_LINES := 1047
MAX_FILES := 80

# One lint cache per checkout, so worktrees never replay each other's findings.
export GOLANGCI_LINT_CACHE ?= $(CURDIR)/.cache/golangci-lint

# Build-time version stamp, so `sdlc --version` names the commit it came from.
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X main.version=$(VERSION)

.PHONY: help check vet lint test build budget dupe install clean

help: ## List targets
	@grep -hE '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "%-14s %s\n", $$1, $$2}'

check: vet lint test build budget dupe ## Fast gate: vet + lint + test + build + budget + dupe; no network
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

build: ## Build .bin/sdlc, which bin/sdlc runs (version-stamped)
	go build -ldflags '$(LDFLAGS)' -o .bin/sdlc ./cmd/sdlc

budget: ## Fail when the repo is past a ceiling (MAX_* above)
	@fail=0; files() { git ls-files -co --exclude-standard -- "$$@" ':!.beads'; }; \
	over() { printf '%-15s %6d / %d\n' "$$1" "$$2" "$$3"; if [ "$$2" -gt "$$3" ]; then echo "  over: cut it back, or ask dk to raise the ceiling"; fail=1; fi; }; \
	over always-on "$$(cat AGENTS.md CLAUDE.md cmd/sdlc/rules.md | wc -c)" $(MAX_ALWAYS_ON_BYTES); \
	over md-words "$$(files '*.md' | xargs cat | wc -w)" $(MAX_MD_WORDS); \
	over go-lines "$$(files '*.go' ':!*_test.go' | xargs cat | wc -l)" $(MAX_GO_LINES); \
	over test-lines "$$(files '*_test.go' | xargs cat | wc -l)" $(MAX_TEST_LINES); \
	over files "$$(files | wc -l)" $(MAX_FILES); \
	over go-deps "$$(go list -m -f '{{if not (or .Main .Indirect)}}{{.Path}}{{end}}' all | grep -c .)" $(MAX_GO_DEPS); \
	exit $$fail

# dupl finds Go clones (make lint); jscpd miscounts Go, so it reads the rest.
dupe: ## Fail on a clone in markdown, yaml or json
	jscpd --format markdown,yaml,json --ignore '**/.beads/**,**/.claude/**' --min-lines 3 --min-tokens 30 --exit-code --reporters ai --no-colors .

# Sub-make, not a prerequisite: under -j a prerequisite could let the install
# start before check fails.
install: ## Gate, then install sdlc (GOBIN, else GOPATH/bin), version-stamped
	$(MAKE) check
	go install -ldflags '$(LDFLAGS)' ./cmd/sdlc
	@echo "=== installed: $$(command -v sdlc) $$(sdlc --version) ==="

clean: ## Remove build output and lint cache
	rm -rf .bin .cache
