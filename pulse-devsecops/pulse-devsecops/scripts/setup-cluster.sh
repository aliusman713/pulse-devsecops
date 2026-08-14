#!/usr/bin/env bash
# One-shot local cluster bootstrap for demo/dev. Idempotent-ish; safe to re-run.
# Requires: kind (or k3d), kubectl, helm.
set -euo pipefail

CLUSTER_NAME="pulse"

echo "==> Creating kind cluster (skip if it already exists)"
kind get clusters | grep -q "^${CLUSTER_NAME}$" || kind create cluster --name "${CLUSTER_NAME}"

echo "==> Installing Argo Rollouts controller + kubectl plugin CRDs"
kubectl create namespace argo-rollouts --dry-run=client -o yaml | kubectl apply -f -
kubectl apply -n argo-rollouts -f https://github.com/argoproj/argo-rollouts/releases/latest/download/install.yaml

echo "==> Installing ArgoCD"
kubectl create namespace argocd --dry-run=client -o yaml | kubectl apply -f -
kubectl apply -n argocd -f https://raw.githubusercontent.com/argoproj/argo-cd/stable/manifests/install.yaml

echo "==> Installing Kyverno"
helm repo add kyverno https://kyverno.github.io/kyverno/ >/dev/null 2>&1 || true
helm repo update >/dev/null
helm upgrade --install kyverno kyverno/kyverno -n kyverno --create-namespace

echo "==> Installing kube-prometheus-stack (Prometheus + Grafana + Alertmanager)"
helm repo add prometheus-community https://prometheus-community.github.io/helm-charts >/dev/null 2>&1 || true
helm repo update >/dev/null
helm upgrade --install prometheus prometheus-community/kube-prometheus-stack \
  -n observability --create-namespace

echo "==> Applying Kyverno policies"
kubectl apply -f policies/kyverno/

echo "==> Applying ArgoCD Application (this pulls k8s/base from your Git repo)"
kubectl apply -f argocd/application.yaml

echo "==> Applying Prometheus alert rules and Grafana dashboard config"
kubectl apply -f observability/prometheus/rules.yaml

cat <<'MSG'

Done. Next steps:
  1. Get the ArgoCD admin password:
       kubectl -n argocd get secret argocd-initial-admin-secret -o jsonpath="{.data.password}" | base64 -d
  2. Port-forward the UIs:
       kubectl -n argocd port-forward svc/argocd-server 8080:443
       kubectl -n observability port-forward svc/prometheus-grafana 3000:80
  3. Import observability/grafana/dora-dashboard.json into Grafana.
  4. Push a change to apps/order-api and watch ArgoCD + the canary Rollout:
       kubectl argo rollouts get rollout order-api -n pulse --watch
MSG
