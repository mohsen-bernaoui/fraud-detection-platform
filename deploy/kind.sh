#!/bin/sh
# Builds the images, loads them into a local kind cluster and deploys the platform.
# Needs docker, kind, kubectl and openssl. Usage: sh deploy/kind.sh [cluster-name]
set -eu
cd "$(dirname "$0")/.."
cluster="${1:-fraud-desk}"
ns=fraud-detection

kind get clusters | grep -qx "$cluster" || kind create cluster --name "$cluster"
context="kind-$cluster"

docker build -q -t fraud-desk/risk-engine:local -f risk-engine/Dockerfile .
for service in payments cases simulator; do
  docker build -q -t "fraud-desk/$service:local" --build-arg "SERVICE=$service" services
done
docker build -q -t fraud-desk/web:local web
kind load docker-image --name "$cluster" fraud-desk/risk-engine:local fraud-desk/payments:local \
  fraud-desk/cases:local fraud-desk/simulator:local fraud-desk/web:local

kubectl --context "$context" apply -f deploy/k8s/namespace.yaml
# Made once and then kept: the broker stores its password on first start.
kubectl --context "$context" -n $ns get secret fraud-desk >/dev/null 2>&1 ||
  kubectl --context "$context" -n $ns create secret generic fraud-desk \
    --from-literal=JWT_SECRET="$(openssl rand -hex 32)" \
    --from-literal=BROKER_PASSWORD="$(openssl rand -hex 16)" \
    --from-literal=MERCHANT_API_KEY=demo-merchant-key \
    --from-literal=DEMO_PASSWORD=demo1234
kubectl --context "$context" apply -k deploy

for workload in statefulset/db statefulset/broker deployment/risk-engine deployment/payments \
  deployment/cases deployment/simulator deployment/web deployment/gateway; do
  kubectl --context "$context" -n $ns rollout status "$workload" --timeout=900s || {
    echo "== $workload did not become ready"
    kubectl --context "$context" -n $ns get pods -o wide || true
    kubectl --context "$context" -n $ns describe pods -l "app=${workload#*/}" || true
    kubectl --context "$context" -n $ns logs "$workload" --tail=60 || true
    kubectl --context "$context" -n $ns logs "$workload" --previous --tail=60 || true
    exit 1
  }
done

echo
echo "Ready. Run: kubectl --context $context -n $ns port-forward svc/gateway 8400:8080"
echo "Then open http://localhost:8400"
