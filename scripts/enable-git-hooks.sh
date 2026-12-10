#!/usr/bin/env bash
# Point this clone at .githooks so the gitleaks pre-commit hook runs.
set -euo pipefail

cd "$(dirname "$0")/.."

if ! git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  # The dev image runs as root over a bind-mounted checkout owned by the host user.
  if [ "$(id -u)" -eq 0 ] && [ -e /workspace/.git ]; then
    if ! git config --global --get-all safe.directory 2>/dev/null | grep -qx /workspace; then
      git config --global --add safe.directory /workspace
    fi
  fi
fi

if ! git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  echo "not a git checkout; skipping git hooks" >&2
  exit 0
fi

git config core.hooksPath .githooks
echo "==> Git hooks path set to .githooks (gitleaks pre-commit)"
