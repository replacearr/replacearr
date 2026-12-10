#!/usr/bin/env bash
set -euo pipefail

CONTAINER_NAME="${OPENVPN_TEST_CONTAINER:-replacearr-openvpn-test}"
IMAGE_NAME="${OPENVPN_TEST_IMAGE:-replacearr-openvpn-test}"
SOCKS_PORT="${SOCKS_PORT:-1080}"
COMPOSE_NETWORK="${OPENVPN_TEST_NETWORK:-replacearr_default}"
REPLACEARR_CONTAINER="${REPLACEARR_CONTAINER:-replacearr-dev}"
REPLACEARR_URL="${REPLACEARR_URL:-http://127.0.0.1:8989}"
ADMIN_USER="${REPLACEARR_ADMIN_USER:-admin}"
ADMIN_PASS="${REPLACEARR_ADMIN_PASS:-replacearr}"

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

cmd_up() {
  echo "==> Building standalone OpenVPN test container (${IMAGE_NAME})..."
  docker build -q -t "$IMAGE_NAME" "$ROOT_DIR/docker/openvpn-test" >/dev/null

  docker rm -f "$CONTAINER_NAME" >/dev/null 2>&1 || true

  local net_args=()
  if docker network inspect "$COMPOSE_NETWORK" >/dev/null 2>&1; then
    net_args=(--network "$COMPOSE_NETWORK")
    echo "==> Attaching ${CONTAINER_NAME} to Docker network ${COMPOSE_NETWORK}"
  else
    echo "==> Docker network ${COMPOSE_NETWORK} not found; starting standalone on default bridge"
  fi

  local ovpn_args=()
  if [ -n "${OVPN_CONFIG:-}" ]; then
    ovpn_args=(-e "OVPN_CONFIG=/vpn/$(basename "$OVPN_CONFIG")" -v "$(realpath "$OVPN_CONFIG"):/vpn/$(basename "$OVPN_CONFIG"):ro")
  fi

  docker run -d \
    --name "$CONTAINER_NAME" \
    "${net_args[@]}" \
    --cap-add=NET_ADMIN \
    --device=/dev/net/tun:/dev/net/tun \
    -e "SOCKS_PORT=${SOCKS_PORT}" \
    "${ovpn_args[@]}" \
    -p "127.0.0.1:${SOCKS_PORT}:${SOCKS_PORT}" \
    "$IMAGE_NAME" >/dev/null

  echo "==> Waiting for OpenVPN tunnel and Dante SOCKS5 on 127.0.0.1:${SOCKS_PORT}..."
  for _ in $(seq 1 30); do
    if curl -fsS --max-time 2 --socks5-hostname "127.0.0.1:${SOCKS_PORT}" http://1.1.1.1/cdn-cgi/trace >/dev/null 2>&1; then
      echo "==> Standalone OpenVPN container is ready!"
      echo "    Container:   ${CONTAINER_NAME}"
      echo "    Host SOCKS5: socks5://127.0.0.1:${SOCKS_PORT}"
      echo "    Docker DNS:  ${CONTAINER_NAME}:${SOCKS_PORT} (use as SOCKS Listen Address in Replacearr)"
      return 0
    fi
    sleep 1
  done

  echo "ERROR: OpenVPN test container failed to become ready" >&2
  docker logs "$CONTAINER_NAME" >&2 || true
  return 1
}

cmd_down() {
  echo "==> Stopping standalone OpenVPN test container (${CONTAINER_NAME})..."
  docker rm -f "$CONTAINER_NAME" >/dev/null 2>&1 || true
  echo "==> Stopped."
}

cmd_test() {
  if ! docker ps --format '{{.Names}}' | grep -qx "$CONTAINER_NAME"; then
    cmd_up
  fi

  echo "==> [1/4] Verifying OpenVPN tunnel interfaces inside ${CONTAINER_NAME}..."
  docker exec "$CONTAINER_NAME" ip -4 -o addr show tun0
  if [ -z "${OVPN_CONFIG:-}" ]; then
    docker exec "$CONTAINER_NAME" ip -4 -o addr show tun1
    docker exec "$CONTAINER_NAME" grep -q "Initialization Sequence Completed" /tmp/openvpn-logs/client.log
  fi
  echo "    OK: OpenVPN TLS tunnel is UP."

  echo "==> [2/4] Verifying host SOCKS5 connectivity (127.0.0.1:${SOCKS_PORT})..."
  local ip_out
  ip_out="$(curl -fsS --max-time 8 --socks5-hostname "127.0.0.1:${SOCKS_PORT}" https://api.ipify.org)"
  echo "    OK: SOCKS5 egress IP = ${ip_out}"

  if docker ps --format '{{.Names}}' | grep -qx "$REPLACEARR_CONTAINER"; then
    echo "==> [3/4] Verifying ${REPLACEARR_CONTAINER} -> ${CONTAINER_NAME}:${SOCKS_PORT} SOCKS5..."
    local dev_ip_out
    dev_ip_out="$(docker exec "$REPLACEARR_CONTAINER" curl -fsS --max-time 8 --socks5-hostname "${CONTAINER_NAME}:${SOCKS_PORT}" https://api.ipify.org)"
    echo "    OK: ${REPLACEARR_CONTAINER} reached SOCKS5 (egress IP = ${dev_ip_out})"

    echo "==> [4/4] Verifying Replacearr openvpn-proxy plugin via API..."
    local token
    token="$(curl -fsS -X POST "${REPLACEARR_URL}/api/v1/auth/login" \
      -H "Content-Type: application/json" \
      -d "{\"username\":\"${ADMIN_USER}\",\"password\":\"${ADMIN_PASS}\"}" \
      | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')"

    if [ -z "$token" ]; then
      echo "    WARN: Could not authenticate to ${REPLACEARR_URL} as ${ADMIN_USER}; skipping API plugin check."
      return 0
    fi

    local plugins_json
    plugins_json="$(curl -fsS -H "Authorization: Bearer ${token}" "${REPLACEARR_URL}/api/v1/plugins")"
    if echo "$plugins_json" | grep -q '"id":"openvpn-proxy"'; then
      echo "    OK: openvpn-proxy plugin is discovered in Replacearr."
      curl -fsS -X PUT "${REPLACEARR_URL}/api/v1/plugins/openvpn-proxy" \
        -H "Authorization: Bearer ${token}" \
        -H "Content-Type: application/json" \
        -d "{\"enabled\":true,\"settings\":{\"configPath\":\"\",\"socksListen\":\"${CONTAINER_NAME}:${SOCKS_PORT}\",\"openvpnBinary\":\"openvpn\"}}" >/dev/null
      echo "    OK: Configured & enabled openvpn-proxy -> ${CONTAINER_NAME}:${SOCKS_PORT}"

      # Find first indexer ID and run test to exercise ActiveProxyURL() -> SOCKS5
      local first_idx_id
      first_idx_id="$(curl -fsS -H "Authorization: Bearer ${token}" "${REPLACEARR_URL}/api/v1/indexers" \
        | sed -n 's/.*"id":\([0-9][0-9]*\).*/\1/p' | head -n 1)"
      if [ -n "$first_idx_id" ]; then
        local probe_out
        probe_out="$(curl -fsS -X POST -H "Authorization: Bearer ${token}" -H "Content-Type: application/json" -d "{\"id\":${first_idx_id}}" "${REPLACEARR_URL}/api/v1/indexers/test")"
        echo "    Indexer #${first_idx_id} probe: ${probe_out}"
      fi

      local dev_container_ip
      dev_container_ip="$(docker inspect "$REPLACEARR_CONTAINER" --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}')"
      if docker logs --tail 40 "$CONTAINER_NAME" 2>&1 | grep -q "tcp/connect \[: ${dev_container_ip}\."; then
        echo "    OK: Confirmed Dante SOCKS5 forwarded outbound TCP from ${REPLACEARR_CONTAINER} (${dev_container_ip})!"
      else
        echo "    WARN: Did not see tcp/connect from ${dev_container_ip} in last 40 lines of ${CONTAINER_NAME} logs."
      fi
    else
      echo "    INFO: openvpn-proxy plugin is not installed in Replacearr yet. Install it from Plugins -> Marketplace or GitHub (replacearr/plugin-openvpn-proxy)."
    fi
  else
    echo "==> [3/4] ${REPLACEARR_CONTAINER} is not running; skipping Replacearr integration check (run 'make start' first)."
  fi
}

case "${1:-up}" in
  up|start)
    cmd_up
    ;;
  down|stop)
    cmd_down
    ;;
  test)
    cmd_test
    ;;
  logs)
    docker logs -f "$CONTAINER_NAME"
    ;;
  *)
    echo "Usage: $0 {up|down|test|logs}" >&2
    exit 1
    ;;
esac
