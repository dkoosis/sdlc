#!/usr/bin/env bash
# Start Claude Code for this repo with a clean config: no user rules,
# no hooks, no plugins, no CLAUDE.md from ~/.claude.
export CLAUDE_CONFIG_DIR="$HOME/.claude-sdloop"
unset ANTHROPIC_MODEL
cd "$(dirname "$0")" && exec claude "$@"
