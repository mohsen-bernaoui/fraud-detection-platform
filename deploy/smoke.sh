#!/bin/sh
# One payment end to end through the gateway: scored by the engine, then delivered to the
# review service through the broker. Usage: sh deploy/smoke.sh [base-url]
set -eu
base="${1:-http://127.0.0.1:8400}"

token=""
for _ in $(seq 1 30); do
  token=$(curl -s -m 5 "$base/api/auth/login" -H 'Content-Type: application/json' \
    -d '{"username":"analyst","password":"demo1234"}' | sed -n 's/.*"token":"\([^"]*\)".*/\1/p') || true
  [ -n "$token" ] && break
  sleep 4
done
[ -n "$token" ] || { echo "could not sign in"; exit 1; }

# Right after a start the gateway can answer before the service does. The same key makes a
# retry safe.
key="smoke-$(date +%s)"
answer=""
for _ in $(seq 1 30); do
  answer=$(curl -s -m 10 "$base/api/payments" -H 'Content-Type: application/json' \
    -H 'X-API-Key: demo-merchant-key' -H "Idempotency-Key: $key" \
    -d '{"card_token":"tok_smoke_1","card_last4":"4242","device_id":"dev_smoke_1","merchant_category":"groceries","country":"TN","amount_cents":1500}') || true
  case "$answer" in *payment_id*) break ;; esac
  sleep 2
done
echo "$answer"
case "$answer" in *engine_unavailable*) echo "the engine did not score it"; exit 1 ;; esac
id=$(echo "$answer" | sed -n 's/.*"payment_id":"\([^"]*\)".*/\1/p')
[ -n "$id" ] || { echo "the payment was not accepted"; exit 1; }

for _ in $(seq 1 30); do
  status=$(curl -s -m 5 -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $token" "$base/api/cases/$id") || true
  [ "$status" = 200 ] && { echo "it reached the review service"; exit 0; }
  sleep 2
done
echo "it never reached the review service (last status $status)"
exit 1
