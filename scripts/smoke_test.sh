#!/usr/bin/env bash
#
# smoke_test.sh — end-to-end smoke test for the snapshot lease service.
#
# It builds the server, starts it on a temp database, and exercises the full
# lifecycle: healthz, acquire, get, renew, release, and idempotent re-release.
# A trap cleans up the process and all temporary data on exit.

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN="${TMPDIR:-/tmp}/snapshot-lease-server-$$"
DB="${TMPDIR:-/tmp}/snapshot-lease-smoke-$$.db"
PORT="${SMOKE_PORT:-18080}"
LOG="${TMPDIR:-/tmp}/snapshot-lease-smoke-$$.log"

cleanup() {
  if [[ -n "${SERVER_PID:-}" ]] && kill -0 "${SERVER_PID}" 2>/dev/null; then
    kill "${SERVER_PID}" 2>/dev/null || true
    wait "${SERVER_PID}" 2>/dev/null || true
  fi
  rm -f "${BIN}" "${DB}" "${DB}-wal" "${DB}-shm" "${LOG}"
}
trap cleanup EXIT

echo "==> building server"
(cd "${ROOT}" && go build -o "${BIN}" ./cmd/server)

echo "==> starting server on :${PORT}"
DB_PATH="${DB}" LISTEN_ADDR=":${PORT}" "${BIN}" >"${LOG}" 2>&1 &
SERVER_PID=$!

# Wait for health check.
for i in $(seq 1 50); do
  if curl -fsS "http://127.0.0.1:${PORT}/healthz" >/dev/null 2>&1; then
    break
  fi
  if ! kill -0 "${SERVER_PID}" 2>/dev/null; then
    echo "server died; log follows:" >&2
    cat "${LOG}" >&2
    exit 1
  fi
  sleep 0.2
done

echo "==> health check"
curl -fsS "http://127.0.0.1:${PORT}/healthz" >/dev/null
echo "healthz OK"

KEY="smoke-$(date +%s%N)"

echo "==> acquiring lease with idempotency key ${KEY}"
ACQ_JSON="$(curl -fsS -X POST "http://127.0.0.1:${PORT}/v1/leases" \
  -H 'Content-Type: application/json' \
  -d "{\"idempotency_key\":\"${KEY}\",\"source_database_id\":\"source-default\",\"resource_type\":\"readonly_snapshot\",\"ttl_seconds\":3600}")"

LEASE_ID="$(printf '%s' "${ACQ_JSON}" | grep -o '"id":"[^"]*"' | head -1 | cut -d'"' -f4)"
if [[ -z "${LEASE_ID}" ]]; then
  echo "failed to extract lease id from: ${ACQ_JSON}" >&2
  exit 1
fi
echo "lease id: ${LEASE_ID}"

echo "==> getting lease"
curl -fsS "http://127.0.0.1:${PORT}/v1/leases/${LEASE_ID}" >/dev/null
echo "get OK"

echo "==> renewing lease"
curl -fsS -X POST "http://127.0.0.1:${PORT}/v1/leases/${LEASE_ID}/renew" \
  -H 'Content-Type: application/json' -d '{"ttl_seconds":7200}' >/dev/null
echo "renew OK"

echo "==> releasing lease"
curl -fsS -X POST "http://127.0.0.1:${PORT}/v1/leases/${LEASE_ID}/release" >/dev/null
echo "release OK"

echo "==> verifying idempotent re-release"
curl -fsS -X POST "http://127.0.0.1:${PORT}/v1/leases/${LEASE_ID}/release" >/dev/null
echo "re-release OK"

echo "==> listing leases (owner filter)"
curl -fsS "http://127.0.0.1:${PORT}/v1/leases?owner=pipeline" >/dev/null
echo "list OK"

echo "==> creating a source"
curl -fsS -X POST "http://127.0.0.1:${PORT}/v1/sources" \
  -H 'Content-Type: application/json' \
  -d '{"name":"smoke-mysql","host":"127.0.0.1","port":3306,"db_name":"app","engine":"mysql"}' >/dev/null
echo "source create OK"

echo "==> checking metrics"
curl -fsS "http://127.0.0.1:${PORT}/metrics" >/dev/null
echo "metrics OK"

echo "SMOKE TEST PASSED"
