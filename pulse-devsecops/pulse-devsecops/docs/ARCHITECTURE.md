# Architecture

## Components

| Component | Role |
|---|---|
| `order-api` | Accepts orders over HTTP, writes to Postgres, exposes Prometheus metrics used by the canary AnalysisTemplate |
| `worker` | Polls Postgres for pending orders and processes them; independently scalable |
| `dora-exporter` | Turns CI deploy webhooks and rollback webhooks into the four DORA metrics for Grafana |
| Postgres | Single source of truth for order state |
| GitHub Actions | CI: build → Trivy scan gate → SBOM → cosign sign → bump manifest → commit |
| ArgoCD | CD: watches `k8s/base`, auto-syncs, self-heals drift |
| Argo Rollouts | Canary delivery for `order-api` with automated analysis-driven rollback |
| Kyverno | Admission-time policy enforcement (no `:latest`, resource limits required, non-root, signed images only) |
| Prometheus + Grafana + Alertmanager | Metrics, DORA dashboard, rollback alerting |

## Request flow

```
client -> order-api -> Postgres <- worker (polls + processes)
                |
                v
          Prometheus (pulse_order_errors_total, pulse_orders_received_total)
                |
                v
     Argo Rollouts AnalysisTemplate (canary gate)
```

## Deploy flow (GitOps)

```
git push (apps/**) -> GitHub Actions
   -> docker build
   -> Trivy scan (HIGH/CRITICAL = fail build)
   -> docker push to GHCR
   -> Syft SBOM -> uploaded as build artifact
   -> cosign sign (keyless, GitHub OIDC — no private key stored anywhere)
   -> yq bumps image tag in k8s/base + k8s/rollouts
   -> git commit + push (the actual GitOps trigger)
   -> ArgoCD detects drift, auto-syncs
   -> Argo Rollouts runs the canary steps against the new order-api image
   -> Kyverno verifies the image signature at admission time before any pod starts
```

## Why the manifest-bump commit, not `kubectl apply` from CI

This is the core GitOps principle the checklist is testing for: CI never
touches the cluster directly. CI's only privilege is to push a change to
Git; ArgoCD is the only thing with cluster credentials. That separation is
what "auto-sync CI/CD, visible deploy history" (checklist item 1) is
actually asking you to demonstrate — the deploy history is Git history,
not a CI log.

## Secrets

The committed `pulse-db-secret` in `k8s/base/postgres.yaml` is a
**local-dev placeholder only** — it is plaintext in Git, which is not
acceptable for a real environment. For a genuinely production-ready setup,
replace it with one of:

- **External Secrets Operator** syncing from AWS Secrets Manager / GCP
  Secret Manager / Vault, or
- **Sealed Secrets** (Bitnami) so only an encrypted blob is committed.

Either swap is a drop-in replacement for the `Secret` resource — nothing
else in the manifests needs to change since everything reads via
`envFrom.secretRef`.

## Rollback mechanics (change failure rate & MTTR)

1. A bad `order-api` image is deployed via canary at 10% traffic.
2. The `order-api-error-rate` AnalysisTemplate queries Prometheus every
   30s; if the error ratio exceeds 5% for 2 consecutive windows, Argo
   Rollouts aborts and shifts 100% of traffic back to the last stable
   ReplicaSet automatically — no human involved.
3. The `CanaryRolledBack` Prometheus alert fires and (once you wire
   Alertmanager's webhook receiver to it) calls `dora-exporter`'s
   `/rollback-event` endpoint with `{"phase":"start"}` then `{"phase":"complete"}`,
   which is what populates the MTTR panel on the dashboard.

## Demoing a failure on purpose

Set `ERROR_RATE_PERCENT=30` as an env var on the `order-api` container
(or `worker`) before triggering a deploy. This forces ~30% of requests to
fail, which is enough to trip the AnalysisTemplate and trigger an
automatic rollback — the cleanest way to demo checklist items 2 and 3
live during judging.
