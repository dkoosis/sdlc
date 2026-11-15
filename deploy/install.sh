#!/bin/bash
# install.sh loads sdlc's weekly launchd job on this Mac:
#   com.dk.sdlc-health  Sundays at 22:00, sdlc health reviews each repo whose main changed
# It fills the plist and (re)loads it with launchctl. Run it again after the plist changes.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
label=com.dk.sdlc-health
plist="$HOME/Library/LaunchAgents/$label.plist"
mkdir -p "$HOME/.local/state/sdlc/health" "$HOME/Library/LaunchAgents"
sed "s|@HOME@|$HOME|g" "$here/$label.plist" >"$plist"
plutil -lint -s "$plist"
launchctl bootout "gui/$(id -u)/$label" 2>/dev/null || true
launchctl bootstrap "gui/$(id -u)" "$plist"
echo "✓ $label loaded: Sundays at 22:00; log ~/.local/state/sdlc/health/launchd.log"
