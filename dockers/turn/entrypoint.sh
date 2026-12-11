#!/bin/sh
# Передаёт только доверенную серверную конфигурацию; значения secrets не выводятся.
set -eu
: "${TURN_SHARED_SECRET:?TURN_SHARED_SECRET required}"
: "${TURN_PUBLIC_IP:?TURN_PUBLIC_IP required}"
: "${TURN_REALM:?TURN_REALM required}"
# Coturn продолжает работу без TLS при недоступном ключе, хотя API объявляет TURNS.
for required in /etc/coturn/turnserver.conf /run/certs/fullchain.pem /run/certs/privkey.pem; do
  if [ ! -f "$required" ] || [ ! -r "$required" ] || [ ! -s "$required" ]; then
    printf 'Coturn requires a readable, non-empty file: %s\n' "$required" >&2
    exit 1
  fi
done
set --
if [ "${TURN_BIND_PUBLIC:-false}" = true ]; then
  set -- --listening-ip="$TURN_PUBLIC_IP" --relay-ip="$TURN_PUBLIC_IP"
fi
exec turnserver -c /etc/coturn/turnserver.conf \
  --static-auth-secret="$TURN_SHARED_SECRET" \
  --external-ip="$TURN_PUBLIC_IP" --realm="$TURN_REALM" \
  --min-port="${TURN_MIN_PORT:-49160}" --max-port="${TURN_MAX_PORT:-49259}" "$@"
