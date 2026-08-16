# Proxy Reseller

A quota-based proxy IP provisioning platform with a hardened API and an embedded admin dashboard.

Built as a single Go binary (public extraction API on `:8080`, admin console bound to `127.0.0.1:8081`), with the Vue SPA embedded via `go:embed`. Redis is the authoritative online quota store; SQLite provides persistence and audit history.

## Features

- **Concurrency-safe quota enforcement** — atomic Redis deduction; no overselling under parallel load (covered by integration tests: 20 concurrent requests × 10 IPs against a 100-quota pool returns exactly 100 and never more).
- **Circuit breaker** — when the upstream balance is estimated below a configurable threshold, the service shuts down extraction automatically instead of failing every customer request; recovery is a deliberate manual action.
- **Reconciliation workflow** — manual real-balance calibration from the upstream console, usage-rate tracking between calibrations, configurable alerting cadence (green / yellow / red), daily scheduled reconciliation.
- **Audit & accountability** — every extraction is logged (IP, port, proxy username, requester key, latency, result code); admins can trace any IP complaint back to the exact customer key and extraction time. 90-day retention.
- **Idempotent requests** — short-lived `req_id` deduplication prevents double-charging on network retries.
- **Rate limiting & quotas per key** — per-key max per-request, request interval, country allowlist.

## Security

- Admin API refuses to bind to anything other than `127.0.0.1`; use an SSH tunnel.
- Upstream credentials are read **only** from environment variables — never stored in the database, never logged, never returned to clients. The program refuses to start without `UPSTREAM_KEY`.
- Proxy passwords are never persisted; extraction logs keep only IP, port and proxy username.
- JWT for admin sessions, minimum 32-char `JWT_SECRET` enforced at startup.
- `.env`, `data.db`, built binaries and `web/dist` are git-ignored.

## Quick start

Requirements: Go 1.22+, Redis 7 (AOF recommended), Node 18+ (to rebuild the UI).

```bash
cp .env.example .env
# fill UPSTREAM_KEY (upstream provider API key), JWT_SECRET (≥32 chars),
# ADMIN_PASSWORD (first run only, ≥12 chars recommended)
go build -o server ./cmd/server
./server
```

Access the admin console through an SSH tunnel:

```bash
ssh -L 8081:127.0.0.1:8081 user@your-server
# open http://127.0.0.1:8081
```

The upstream endpoint is configured via `UPSTREAM_URL` (see `.env.example`). If your provider has no verifiable balance API, calibrate the real balance manually in *Settings → Upstream balance calibration*; the system then conservatively deducts successful extractions and refreshes the estimate every 5 minutes.

## Public API

| Endpoint | Description |
|---|---|
| `GET /api/get?key=sk_xxx&num=1&country=US&format=json` | Extract proxy IPs |
| `GET /api/balance?key=sk_xxx` | Check remaining quota |

Supported output formats: `1`, `2`, `3`, `4`, `json`. Optional `req_id` (30-second idempotency window). `port` and `type` are not exposed to customers.

## Build & test

```bash
cd web && pnpm install && pnpm run build && cd ..
go test ./...
go build -o server ./cmd/server
```

The test suite covers quota consistency, circuit-breaker behaviour, refunds on upstream failure, and reconciliation accounting.

## Deploy

`deploy/` contains sample Nginx (TLS termination), systemd unit and Redis configuration. See `docs/customer-notice.md` for the operator-facing usage terms template.

## License

MIT — see [LICENSE](LICENSE).
