#!/usr/bin/env bash
# Run the load tester inside the compose network (no local Go toolchain needed).
# All arguments are passed through, e.g.:
#   scripts/loadtest.sh -accounts 1000 -workers 48 -duration 60s
set -euo pipefail
cd "$(dirname "$0")/.."

exec docker compose run --rm --no-deps -T --entrypoint loadtest api \
  -api http://roachbank-api:3030 \
  -nodes cockroach1:26257,cockroach2:26257,cockroach3:26257,cockroach4:26257 \
  "$@"
