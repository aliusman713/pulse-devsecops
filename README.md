# Pulse — a DevSecOps reference platform for the TWS Phase 3 Hackathon

Pulse is a small order-processing system (`order-api` + `worker` + Postgres)
built specifically to exercise every item on the hackathon's DORA + SOTA
checklist for real, not just check a box:

| # | Checklist item | How Pulse implements it |
|---|---|---|
| 1 | Deployment frequency & lead time | GitOps: CI bumps image tags in Git, ArgoCD auto-syncs; `dora-exporter` timestamps every deploy |
| 2 | Change failure rate & MTTR | Argo Rollouts automated rollback on failed canary analysis; Alertmanager → `dora-exporter` timestamps the rollback |
| 3 | Progressive delivery | Argo Rollouts canary (10% → 50% → 100%) gated by a Prometheus AnalysisTemplate |
| 4 | Policy as code | Kyverno (no `:latest`, resource limits required, non-root) + Trivy scan gate in CI |
| 5 | Supply chain security | cosign keyless signing in CI + Kyverno `verifyImages` at admission + Syft SBOM artifact |
| 6 | DORA metrics dashboard | Grafana dashboard fed by `dora-exporter` + Prometheus |

See [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) for the full data flow
and design rationale.

## Repo layout

```
pulse-devsecops/
├── apps/
│   ├── order-api/       # Go HTTP service, writes orders to Postgres
│   ├── worker/          # Go background processor
│   └── dora-exporter/   # turns deploy/rollback webhooks into DORA metrics
├── k8s/
│   ├── base/            # namespace, Postgres, worker, services, kustomization
│   └── rollouts/        # Argo Rollouts canary spec + AnalysisTemplate
├── argocd/
│   └── application.yaml # ArgoCD Application (points at k8s/base)
├── policies/kyverno/    # policy-as-code: no-latest, resource limits, non-root, signature verification
├── observability/
│   ├── prometheus/      # PrometheusRule alerts (rollback, high error rate)
│   └── grafana/         # DORA dashboard JSON
├── .github/workflows/
│   └── ci.yaml          # build → Trivy → push → SBOM → cosign sign → GitOps commit
├── scripts/setup-cluster.sh
└── docs/ARCHITECTURE.md
```

## Prerequisites

- Docker
- `kind` or `k3d` (or a real EKS/GKE/AKS cluster + `kubectl` context)
- `kubectl`, `helm`
- A GitHub repo (fork/push this) with GHCR (`ghcr.io`) enabled
- `cosign` CLI locally if you want to verify signatures manually

## Step-by-step setup

### 1. Push this repo to your own GitHub

```bash
git init
git add .
git commit -m "init: pulse devsecops hackathon project"
git remote add origin https://github.com/<you>/pulse-devsecops.git
git push -u origin main
```

Replace `yourusername` in every manifest and workflow (`argocd/application.yaml`,
`k8s/base/worker-deployment.yaml`, `k8s/rollouts/order-api-rollout.yaml`,
`k8s/base/dora-exporter.yaml`, `.github/workflows/ci.yaml`) with your
actual GitHub username/org:

```bash
grep -rl "yourusername" . | xargs sed -i 's/yourusername/<you>/g'
```

### 2. Bootstrap the cluster

```bash
chmod +x scripts/setup-cluster.sh
./scripts/setup-cluster.sh
```

This installs Argo Rollouts, ArgoCD, Kyverno, and kube-prometheus-stack,
applies the Kyverno policies, and registers the ArgoCD Application.

### 3. Generate a cosign key pair (or use keyless — CI already uses keyless/OIDC)

The CI workflow signs keylessly via GitHub OIDC, so no key management is
required for CI itself. For the Kyverno `verifyImages` policy to check
keyless signatures instead of a static public key, swap
`policies/kyverno/verify-image-signature.yaml` to a keyless `attestors`
block (Kyverno docs: sigstore keyless verification) once you've confirmed
signing works — the static-key version in this repo is the simpler
starting point.

### 4. First push — watch the pipeline

Make a trivial change to `apps/order-api/main.go` (e.g. edit a log string)
and push to `main`. Watch:

```bash
# CI
gh run watch   # or check the Actions tab

# GitOps sync
kubectl get application pulse -n argocd -w

# Canary rollout
kubectl argo rollouts get rollout order-api -n pulse --watch
```

### 5. Import the Grafana dashboard

```bash
kubectl -n observability port-forward svc/prometheus-grafana 3000:80
```

Log in (default `admin` / get password via
`kubectl -n observability get secret prometheus-grafana -o jsonpath="{.data.admin-password}" | base64 -d`),
then **Dashboards → Import** and upload `observability/grafana/dora-dashboard.json`.

### 6. Demo an automated rollback (the checklist's favorite ask)

```bash
kubectl set env deployment/... # or edit the Rollout directly
kubectl -n pulse set env rollout/order-api ERROR_RATE_PERCENT=30
```

Trigger a new rollout (bump the image tag again, even to the same SHA with
a `kubectl argo rollouts restart`). Watch the canary get 10% traffic, the
AnalysisTemplate detect the elevated error rate from
`pulse_order_errors_total`, and Argo Rollouts abort back to stable —
entirely automatically. This single demo covers checklist items 2 and 3
in about 90 seconds.

### 7. Verify signature enforcement

```bash
kubectl run test-unsigned --image=nginx:latest -n pulse
# expect: rejected by Kyverno (no signature + uses :latest — two policies at once)
```

## Local dev without Kubernetes (fast iteration loop)

```bash
docker compose up   # add a docker-compose.yaml if you want this — not included by default,
                     # since the hackathon checklist scores the k8s/GitOps path, not compose
```

If you want a `docker-compose.yaml` for quick local testing before pushing
to the cluster, ask and it can be added — it's deliberately left out here
so the repo doesn't imply compose is the deploy target.

## What's a placeholder vs. what's real

Being upfront about this matters for judging:

- **Real and working as written**: app code, Dockerfiles, Kyverno
  policies, Rollout/AnalysisTemplate spec, CI pipeline logic, Prometheus
  alert rules, dora-exporter.
- **You must fill in**: `yourusername` throughout, the cosign public key
  in `verify-image-signature.yaml` (or switch to keyless), a real
  `DEPLOY_EVENTS_WEBHOOK_URL` secret pointing at your deployed
  `dora-exporter` service, and swapping the committed Postgres `Secret`
  for External Secrets Operator or Sealed Secrets before calling this
  genuinely production-ready (flagged clearly in `docs/ARCHITECTURE.md`).
