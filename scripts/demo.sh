#!/usr/bin/env bash
# Walk through the REST API with curl: create a customer, two accounts,
# deposit, transfer, resend the same transfer (idempotent replay), and show
# the business-rule rejections.
set -euo pipefail
API=${API:-http://localhost:3030}
RUN=$(date +%s)
J='Content-Type: application/json'

say() { printf '\n\033[1m# %s\033[0m\n' "$*"; }
field() { python3 -c "import sys,json;print(json.load(sys.stdin)['$1'])"; }

say "health (gateway_node = CockroachDB node that served the query)"
curl -s "$API/health"; echo

say "create customer"
CUST=$(curl -s -XPOST "$API/customers" -H "$J" -H "Idempotency-Key: demo-$RUN-cust" \
  -d "{\"full_name\":\"Demo User\",\"email\":\"demo-$RUN@example.com\"}")
echo "$CUST"; CID=$(echo "$CUST" | field id)

say "open two accounts"
A1=$(curl -s -XPOST "$API/accounts" -H "$J" -H "Idempotency-Key: demo-$RUN-a1" -d "{\"customer_id\":\"$CID\"}" | field id)
A2=$(curl -s -XPOST "$API/accounts" -H "$J" -H "Idempotency-Key: demo-$RUN-a2" -d "{\"customer_id\":\"$CID\"}" | field id)
echo "A1=$A1"; echo "A2=$A2"

say "deposit 500 into A1"
curl -s -XPOST "$API/accounts/$A1/deposit" -H "$J" -H "Idempotency-Key: demo-$RUN-dep" -d '{"amount":"500"}'; echo

say "transfer 120.50 A1 -> A2 (201 Created)"
BODY="{\"from_account_id\":\"$A1\",\"to_account_id\":\"$A2\",\"amount\":\"120.50\"}"
curl -s -i -XPOST "$API/transfers" -H "$J" -H "Idempotency-Key: demo-$RUN-t1" -d "$BODY" | grep -E '^HTTP|^\{'

say "resend the SAME transfer (same key): 200 + Idempotent-Replayed, money moves only once"
curl -s -i -XPOST "$API/transfers" -H "$J" -H "Idempotency-Key: demo-$RUN-t1" -d "$BODY" | grep -E '^HTTP|^Idempotent|^\{'

say "same key, different amount: 409"
curl -s -XPOST "$API/transfers" -H "$J" -H "Idempotency-Key: demo-$RUN-t1" \
  -d "{\"from_account_id\":\"$A1\",\"to_account_id\":\"$A2\",\"amount\":\"1\"}"; echo

say "overdraft attempt: 422 insufficient funds"
curl -s -XPOST "$API/transfers" -H "$J" -H "Idempotency-Key: demo-$RUN-t2" \
  -d "{\"from_account_id\":\"$A1\",\"to_account_id\":\"$A2\",\"amount\":\"1000000\"}"; echo

say "balances and ledger"
curl -s "$API/accounts/$A1"; echo
curl -s "$API/accounts/$A2"; echo
curl -s "$API/accounts/$A1/transactions"; echo

say "global consistency check and retry counters"
curl -s "$API/stats"; echo
curl -s "$API/metrics"; echo
