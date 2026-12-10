#!/usr/bin/env bash
# Run gitleaks from PATH or, when the dev container is up, inside replacearr-dev.
set -euo pipefail

if command -v gitleaks >/dev/null 2>&1; then
  exec gitleaks "$@"
fi
if [ -x "${HOME}/.local/bin/gitleaks" ]; then
  exec "${HOME}/.local/bin/gitleaks" "$@"
fi

if command -v docker >/dev/null 2>&1; then
  running=$(docker inspect -f '{{.State.Running}}' replacearr-dev 2>/dev/null || true)
  if [ "${running}" = "true" ] && docker exec replacearr-dev gitleaks version >/dev/null 2>&1; then
    exec docker exec -w /workspace replacearr-dev gitleaks "$@"
  fi
fi

echo "gitleaks is not available." >&2
echo "Install it with scripts/install-gitleaks.sh, or rebuild the dev container (make start), which includes it." >&2
exit 127
