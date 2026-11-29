#!/bin/bash
# install.sh loads sdlc's one launchd job on this Mac, com.dk.sdlc-health:
# every 15 min bin/sdlc-health runs the loop check and starts whichever is
# due of the weekly run (after Sunday 22:00) and the nightly tournament step
# (after 02:00 each night but Monday's). It boots out and removes the three
# jobs it replaced, fills the plist and (re)loads it with launchctl. Run it
# again after the plist changes.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
mkdir -p "$HOME/.local/state/sdlc/health" "$HOME/Library/LaunchAgents"
for old in com.dk.sdlc-health-loops com.dk.sdlc-tournaments com.dk.sdlc-health; do
	launchctl bootout "gui/$(id -u)/$old" 2>/dev/null || true
	rm -f "$HOME/Library/LaunchAgents/$old.plist"
done
label=com.dk.sdlc-health
plist="$HOME/Library/LaunchAgents/$label.plist"
sed "s|@HOME@|$HOME|g" "$here/$label.plist" >"$plist"
plutil -lint -s "$plist"
launchctl bootstrap "gui/$(id -u)" "$plist"
echo "✓ $label loaded; log ~/.local/state/sdlc/health/$label.log, its runs' weekly.log and nightly.log"
