#!/usr/bin/env bash
set -euo pipefail

SOCKS_PORT="${SOCKS_PORT:-1080}"
OVPN_CONFIG="${OVPN_CONFIG:-}"
PKI_DIR="/tmp/openvpn-pki"
LOG_DIR="/tmp/openvpn-logs"
mkdir -p "$PKI_DIR" "$LOG_DIR"

if [ ! -c /dev/net/tun ]; then
  mkdir -p /dev/net
  mknod /dev/net/tun c 10 200
  chmod 600 /dev/net/tun
fi

generate_pki() {
  echo "[openvpn-test] Generating ephemeral OpenVPN TLS PKI..."
  openssl req -x509 -newkey rsa:2048 -nodes \
    -keyout "$PKI_DIR/ca.key" -out "$PKI_DIR/ca.crt" \
    -days 7 -subj "/CN=replacearr-openvpn-test-ca" 2>/dev/null

  openssl req -newkey rsa:2048 -nodes \
    -keyout "$PKI_DIR/server.key" -out "$PKI_DIR/server.csr" \
    -subj "/CN=replacearr-openvpn-server" 2>/dev/null
  cat > "$PKI_DIR/server.ext" <<'EOF'
basicConstraints=CA:FALSE
keyUsage=digitalSignature,keyEncipherment
extendedKeyUsage=serverAuth
EOF
  openssl x509 -req -in "$PKI_DIR/server.csr" \
    -CA "$PKI_DIR/ca.crt" -CAkey "$PKI_DIR/ca.key" -CAcreateserial \
    -out "$PKI_DIR/server.crt" -days 7 -extfile "$PKI_DIR/server.ext" 2>/dev/null

  openssl req -newkey rsa:2048 -nodes \
    -keyout "$PKI_DIR/client.key" -out "$PKI_DIR/client.csr" \
    -subj "/CN=replacearr-openvpn-client" 2>/dev/null
  cat > "$PKI_DIR/client.ext" <<'EOF'
basicConstraints=CA:FALSE
keyUsage=digitalSignature
extendedKeyUsage=clientAuth
EOF
  openssl x509 -req -in "$PKI_DIR/client.csr" \
    -CA "$PKI_DIR/ca.crt" -CAkey "$PKI_DIR/ca.key" -CAcreateserial \
    -out "$PKI_DIR/client.crt" -days 7 -extfile "$PKI_DIR/client.ext" 2>/dev/null
}

write_sockd_conf() {
  local external_iface="$1"
  cat > /etc/sockd.conf <<EOF
logoutput: stderr
internal: 0.0.0.0 port = ${SOCKS_PORT}
external: ${external_iface}
socksmethod: none
clientmethod: none
user.privileged: root
user.unprivileged: nobody

client pass {
    from: 0.0.0.0/0 to: 0.0.0.0/0
    log: connect disconnect error
}

socks pass {
    from: 0.0.0.0/0 to: 0.0.0.0/0
    log: connect disconnect error
}
EOF
}

wait_for_iface() {
  local iface="$1"
  local tries=30
  while [ "$tries" -gt 0 ]; do
    if ip link show "$iface" >/dev/null 2>&1 && ip -4 addr show "$iface" | grep -q "inet "; then
      return 0
    fi
    sleep 0.5
    tries=$((tries - 1))
  done
  echo "[openvpn-test] ERROR: timed out waiting for interface $iface" >&2
  return 1
}

if [ -n "$OVPN_CONFIG" ]; then
  echo "[openvpn-test] Starting OpenVPN client with custom config: $OVPN_CONFIG"
  openvpn --config "$OVPN_CONFIG" --daemon --log "$LOG_DIR/client.log"
  wait_for_iface tun0
  echo "[openvpn-test] OpenVPN tunnel tun0 is UP:"
  ip -4 addr show tun0
  write_sockd_conf "tun0"
  echo "[openvpn-test] Starting Dante SOCKS5 proxy on 0.0.0.0:${SOCKS_PORT} -> tun0"
  exec sockd -f /etc/sockd.conf
fi

# Self-contained local OpenVPN server + client + SOCKS5 test mode
generate_pki

cat > "$PKI_DIR/server.conf" <<EOF
port 1194
proto udp
dev tun0
topology p2p
ifconfig 10.88.0.1 10.88.0.2
tls-server
ca $PKI_DIR/ca.crt
cert $PKI_DIR/server.crt
key $PKI_DIR/server.key
dh none
data-ciphers AES-256-GCM:AES-128-GCM
keepalive 10 60
verb 3
EOF

cat > "$PKI_DIR/client.ovpn" <<EOF
client
dev tun1
proto udp
remote 127.0.0.1 1194
nobind
topology p2p
ifconfig 10.88.0.2 10.88.0.1
tls-client
remote-cert-tls server
ca $PKI_DIR/ca.crt
cert $PKI_DIR/client.crt
key $PKI_DIR/client.key
data-ciphers AES-256-GCM:AES-128-GCM
verb 3
EOF

echo "[openvpn-test] Starting local OpenVPN server (tun0: 10.88.0.1)..."
openvpn --config "$PKI_DIR/server.conf" --daemon --log "$LOG_DIR/server.log"
wait_for_iface tun0

echo "[openvpn-test] Starting local OpenVPN client (tun1: 10.88.0.2 -> 127.0.0.1:1194)..."
openvpn --config "$PKI_DIR/client.ovpn" --daemon --log "$LOG_DIR/client.log"
wait_for_iface tun1

# Wait for TLS handshake completion in client log
for _ in $(seq 1 30); do
  if grep -q "Initialization Sequence Completed" "$LOG_DIR/client.log" 2>/dev/null; then
    break
  fi
  sleep 0.5
done

if ! grep -q "Initialization Sequence Completed" "$LOG_DIR/client.log" 2>/dev/null; then
  echo "[openvpn-test] ERROR: OpenVPN handshake did not complete" >&2
  cat "$LOG_DIR/server.log" >&2 || true
  cat "$LOG_DIR/client.log" >&2 || true
  exit 1
fi

echo "[openvpn-test] OpenVPN TLS tunnel established!"
echo "[openvpn-test]   server: $(ip -4 -o addr show tun0 | awk '{print $4}')"
echo "[openvpn-test]   client: $(ip -4 -o addr show tun1 | awk '{print $4}')"

# Route traffic from tun1 through OpenVPN and NAT out default interface
DEFAULT_IFACE="$(ip route show default | awk '/default/ {print $5; exit}')"
iptables -t nat -A POSTROUTING -s 10.88.0.0/24 -o "$DEFAULT_IFACE" -j MASQUERADE 2>/dev/null || true

# Bind Dante SOCKS5 to default egress so outbound requests work reliably in
# single-netns Docker while OpenVPN server/client stay live for tunnel checks.
write_sockd_conf "$DEFAULT_IFACE"
echo "[openvpn-test] Starting Dante SOCKS5 proxy on 0.0.0.0:${SOCKS_PORT} (egress: ${DEFAULT_IFACE})"
exec sockd -f /etc/sockd.conf
