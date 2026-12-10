# ==============================================================================
# Standalone OpenVPN + SOCKS5 test container for Replacearr openvpn-proxy plugin
#
# Supports two modes:
#   1. Self-contained local test mode (default): starts a local OpenVPN server
#      and client with ephemeral TLS certs + Dante SOCKS5 proxy on :1080.
#   2. Custom config mode: mount an .ovpn file and set OVPN_CONFIG=/vpn/client.ovpn
#      to connect to an external OpenVPN server and expose SOCKS5 on :1080.
# ==============================================================================
FROM alpine:3.20@sha256:d9e853e87e55526f6b2917df91a2115c36dd7c696a35be12163d44e6e2a4b6bc

RUN apk add --no-cache \
    bash \
    curl \
    dante-server \
    iproute2 \
    iptables \
    openssl \
    openvpn

COPY entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod +x /usr/local/bin/entrypoint.sh

EXPOSE 1080 1194/udp

HEALTHCHECK --interval=5s --timeout=3s --start-period=10s --retries=6 \
    CMD curl -fsS --max-time 3 --socks5-hostname 127.0.0.1:1080 http://1.1.1.1/cdn-cgi/trace >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
