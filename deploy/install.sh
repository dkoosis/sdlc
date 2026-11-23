#!/bin/bash
# install.sh loads sdlc's launchd jobs on this Mac:
#   com.dk.sdlc-health        Sundays at 22:00, sdlc health reviews each repo whose main changed
#   com.dk.sdlc-health-loops  every 15 min, sdlc health --loops stops the loops agents left waiting
#   com.dk.sdlc-tournaments   02:00 each night but Monday's, sdlc health --tournaments <repo> runs the repo's tournament step
# It fills each plist and (re)loads it with launchctl. Run it again after a plist changes.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
mkdir -p "$HOME/.local/state/sdlc/health" "$HOME/Library/LaunchAgents"
for label in com.dk.sdlc-health com.dk.sdlc-health-loops com.dk.sdlc-tournaments; do
	plist="$HOME/Library/LaunchAgents/$label.plist"
	sed "s|@HOME@|$HOME|g" "$here/$label.plist" >"$plist"
	plutil -lint -s "$plist"
	launchctl bootout "gui/$(id -u)/$label" 2>/dev/null || true
	launchctl bootstrap "gui/$(id -u)" "$plist"
	echo "✓ $label loaded; log ~/.local/state/sdlc/health/launchd.log"
done
