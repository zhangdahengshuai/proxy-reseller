# Codex for OSS — Application Draft

> Paste-ready draft for the official form at https://openai.com/form/codex-for-oss/
> Replace `zhangdahengshuai` placeholders before submitting (already filled in this copy).

## Project

- **Name:** proxy-reseller
- **Repo:** https://github.com/zhangdahengshuai/proxy-reseller
- **License:** MIT
- **Language/Stack:** Go (single binary, `go:embed` Vue SPA), Redis 7, SQLite
- **Role:** Sole author and maintainer (full-time operator of the product)

## What the project does (project summary field)

Proxy Reseller is an open-source, quota-based proxy IP provisioning platform for small operators and SaaS teams. It exposes a hardened extraction API (`/api/get`, `/api/balance`) in front of an upstream proxy-IP provider, and enforces per-customer quotas with Redis-atomic deduction so a shared pool can never be oversold — even under 20+ concurrent requesters.

Beyond the API it ships an embedded admin console (bound to loopback only) covering the operational reality that most one-person providers live with:

- a **circuit breaker** that shuts down extraction when the estimated upstream balance drops below a threshold, instead of failing every customer request while the operator sleeps;
- a **reconciliation workflow** with manual real-balance calibration and configurable alerting cadence;
- **audit tracing** that maps any IP complaint back to the exact customer key and extraction time;
- **idempotent requests** (`req_id`) so network retries are never double-charged.

The test suite treats concurrency as the core invariant: 20 parallel requesters × 10 IPs against a 100-quota pool must return exactly 100. The upstream credential is read strictly from the environment — never stored, logged, or returned to clients — and the service refuses to start without it.

## Why this project matters

Quota-management is the least glamorous and most safety-critical part of running a proxy-IP service: overselling a pool burns real money, silently failing extraction loses customers, and without per-IP audit trails operators have no way to settle disputes. Existing tooling in this niche is closed-source or ad-hoc shell scripts. Proxy Reseller packages the production patterns (atomic quotas, circuit breaking, reconciliation, audit) as a small, auditable, self-hostable binary.

## How I would use Codex / ChatGPT Pro

- **Code review of every PR** — I am the only maintainer; a second set of eyes on quota-deduction and refund code paths matters, since the cost of a bug is real money for users.
- **Test coverage** — growing the property-based/concurrency test suite (race detection, chaos on Redis failures).
- **Docs and onboarding** — API reference polish, deployment guide, and a GitHub Actions CI pipeline for `go vet`, `go test -race` and UI builds.
- **Roadmap** — multi-provider upstream adapters, per-key usage dashboards, billing/webhook hooks.

## Maintenance commitment

The project is actively operated by me in production. Planned cadence: issue triage within 48h, patch releases as needed, feature releases monthly. I will keep README, tests and CI green as the project grows.
