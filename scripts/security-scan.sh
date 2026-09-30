#!/usr/bin/env bash
#
# mnemd security baseline — the secret scan and dependency-vuln scan that sit
# beyond the fast `make check` gate. Invoked by `make security`, a peer of
# `make audit`. Trimmed from canapay's scripts/security-scan.sh:
# the Go-toolchain checks it also ran (race, govulncheck, gosec, staticcheck)
# are already audit's, and mnemd is not a money path.
#
# Contract:
#   - Runs every tool, then fails the whole run (exit 1) if ANY installed tool
#     reported a finding. It does not stop at the first finding — the operator
#     sees the full picture in one pass.
#   - A tool that isn't installed degrades with an install hint instead of
#     hard-failing, so this runs on a fresh machine. A skipped tool is NOT a
#     pass; the summary prints the skip count.
#   - One line per tool, run or skipped, so the output reads as a checklist.
#
# Allowlist for fixtures that trip gitleaks lives in .gitleaks.toml (one
# comment per allowed path saying why); there is none today.
#
set -euo pipefail

fail=0
ran=0
skipped=0

# run_optional <label> <install-hint> <cmd...>
# A missing binary degrades with a clear message; a present binary that reports
# a finding fails the run.
run_optional() {
	local label=$1 hint=$2
	shift 2
	echo "=== ${label} ==="
	if ! command -v "$1" >/dev/null 2>&1; then
		echo "security: ${label} — skipped, not installed (install: ${hint})"
		skipped=$((skipped + 1))
		return 0
	fi
	ran=$((ran + 1))
	if "$@"; then
		echo "security: ${label} — ran, no findings"
	else
		echo "security: ${label} — ran, FAIL: reported a finding"
		fail=1
	fi
}

# Secret scan over the working tree and git history (redacted output). Two
# passes because they see different things: `dir` catches an uncommitted
# scratch file holding a key before it is ever committed; `git` catches one
# that already landed in history, where deleting the file does not remove it.
run_optional "gitleaks (tree)" "brew install gitleaks" \
	gitleaks dir --redact --verbose --no-banner --exit-code 1 .
run_optional "gitleaks (history)" "brew install gitleaks" \
	gitleaks git --redact --verbose --no-banner --exit-code 1 .

# Dependency vuln scan against the OSV database, anchored to the lockfile.
run_optional "osv-scanner" "brew install osv-scanner" \
	osv-scanner scan --lockfile=go.mod .

echo "=== security summary: ran ${ran}, skipped ${skipped} ==="
if [ "${fail}" -ne 0 ]; then
	echo "security: FINDINGS PRESENT — see output above"
	exit 1
fi
if [ "${skipped}" -ne 0 ]; then
	echo "security: no findings from the ${ran} tool(s) run, but ${skipped} skipped (not installed) — not a full pass"
else
	echo "security: clean — all tools ran with no findings"
fi
