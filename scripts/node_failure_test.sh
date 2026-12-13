#!/usr/bin/env bash
# Stress test: take a CockroachDB node down while the app is under load and
# show that the app keeps serving requests, then bring the node back.
#
#   scripts/node_failure_test.sh [node] [kill|stop]
#
#   kill (default)  SIGKILL the container: a hard crash, no draining.
#   stop            SIGTERM: CockroachDB drains gracefully before exiting.
#
# Env: DURATION (default 90s), DOWN_AT (20s), UP_AT (55s), ACCOUNTS, WORKERS.
set -euo pipefail
cd "$(dirname "$0")/.."

NODE=${1:-cockroach2}
MODE=${2:-kill}
DURATION=${DURATION:-90}
DOWN_AT=${DOWN_AT:-20}
UP_AT=${UP_AT:-55}
ACCOUNTS=${ACCOUNTS:-500}
WORKERS=${WORKERS:-32}
LOG=${LOG:-node_failure_$(date +%Y%m%d_%H%M%S).log}

ts() { date +%H:%M:%S; }

echo "[$(ts)] cluster before the test:"
scripts/cluster_status.sh

echo "[$(ts)] starting load: $WORKERS workers, $ACCOUNTS accounts, ${DURATION}s (output: $LOG)"
scripts/loadtest.sh -accounts "$ACCOUNTS" -workers "$WORKERS" -duration "${DURATION}s" >"$LOG" 2>&1 &
LOAD_PID=$!

# Wait until the transfer phase has started.
until grep -q "Phase 2" "$LOG" 2>/dev/null; do sleep 1; done
PHASE2=$(date +%s)

sleep "$DOWN_AT"
echo "[$(ts)] >>> taking $NODE down ($MODE) at t=$(( $(date +%s) - PHASE2 ))s"
if [ "$MODE" = stop ]; then docker stop "$NODE" >/dev/null; else docker kill "$NODE" >/dev/null; fi

sleep $(( UP_AT - DOWN_AT ))
echo "[$(ts)] cluster while $NODE is down:"
scripts/cluster_status.sh || true
echo "[$(ts)] >>> restarting $NODE at t=$(( $(date +%s) - PHASE2 ))s"
docker start "$NODE" >/dev/null

wait "$LOAD_PID" && STATUS=0 || STATUS=$?
echo
cat "$LOG"
echo
echo "[$(ts)] cluster after the test:"
scripts/cluster_status.sh || true
exit "$STATUS"
