#!/usr/bin/env bash
# Install pinned gitleaks (https://github.com/gitleaks/gitleaks/releases/tag/v8.30.1).
# Writes to /usr/local/bin when that directory is writable, otherwise ~/.local/bin.
set -euo pipefail

version=8.30.1
base="https://github.com/gitleaks/gitleaks/releases/download/v${version}"

os=$(uname -s)
machine=$(uname -m)
case "${os}-${machine}" in
  Linux-x86_64)
    asset="gitleaks_${version}_linux_x64.tar.gz"
    sum="551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb"
    ;;
  Linux-aarch64 | Linux-arm64)
    asset="gitleaks_${version}_linux_arm64.tar.gz"
    sum="e4a487ee7ccd7d3a7f7ec08657610aa3606637dab924210b3aee62570fb4b080"
    ;;
  Darwin-x86_64)
    asset="gitleaks_${version}_darwin_x64.tar.gz"
    sum="dfe101a4db2255fc85120ac7f3d25e4342c3c20cf749f2c20a18081af1952709"
    ;;
  Darwin-arm64)
    asset="gitleaks_${version}_darwin_arm64.tar.gz"
    sum="b40ab0ae55c505963e365f271a8d3846efbc170aa17f2607f13df610a9aeb6a5"
    ;;
  *)
    echo "unsupported platform: ${os} ${machine}" >&2
    exit 1
    ;;
esac

if [ -n "${GITLEAKS_PREFIX:-}" ]; then
  prefix="${GITLEAKS_PREFIX}"
elif [ -w /usr/local/bin ]; then
  prefix="/usr/local"
else
  prefix="${HOME}/.local"
fi
mkdir -p "${prefix}/bin"

tmp=$(mktemp -d)
trap 'rm -rf "${tmp}"' EXIT
curl -fsSL -o "${tmp}/${asset}" "${base}/${asset}"
if command -v sha256sum >/dev/null 2>&1; then
  echo "${sum}  ${tmp}/${asset}" | sha256sum -c -
else
  echo "${sum}  ${tmp}/${asset}" | shasum -a 256 -c -
fi
tar -xzf "${tmp}/${asset}" -C "${tmp}" gitleaks
install -m 0755 "${tmp}/gitleaks" "${prefix}/bin/gitleaks"

echo "installed $("${prefix}/bin/gitleaks" version) to ${prefix}/bin/gitleaks"
case ":${PATH}:" in
  *":${prefix}/bin:"*) ;;
  *) echo "add ${prefix}/bin to PATH if gitleaks is not found" ;;
esac
