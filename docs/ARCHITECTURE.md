# LiraPanel Architecture

Central Control Plane + Distributed Server Agents (PRD section 3).

```
User Browser
    |
LiraPanel Web Application (React + TypeScript)
    |
API Gateway / Control Plane (Go, REST /api/v1, WebSocket later)
    +-- Authentication        +-- DNS Service
    +-- Organization Service  +-- Database Service
    +-- Server Registry       +-- Email Service
    +-- Website Service       +-- SSL Service
    +-- Backup Service        +-- Monitoring Service
    +-- Billing Integration (optional, modular)
    |
PostgreSQL + Redis + NATS JetStream
    |
Job Scheduler
    +-- lirapanel-agent (server 01)
    +-- lirapanel-agent (server 02)
    +-- lirapanel-agent (server N)
```

## Principles

1. One central dashboard for multiple servers.
2. Lightweight agents; outbound connections; no inbound public SSH needed.
3. **Never arbitrary root commands.** Privileged work goes through typed,
   validated agent capabilities (command allowlist) — enforced in
   `agents/lirapanel-agent/commands.go` today.
4. API-first; long operations return job IDs, never block.
5. Tenant isolation: `organization_id` on every tenant record, RBAC in
   middleware, PostgreSQL Row Level Security as a second layer.
6. Modular monorepo; extract microservices only with real operational need.

## Milestone 1 implementation notes

- API: Go stdlib `net/http` (pattern routing), `log/slog` structured logs,
  Argon2id password hashing (`golang.org/x/crypto`), bearer sessions.
- Store behind an interface (`apps/api/store.go`): in-memory demo store now,
  PostgreSQL implementation in Milestone 2 without API changes.
- Frontend: React 19 + TypeScript + Vite + Tailwind CSS v4, hand-rolled SVG
  charts (light dependency footprint, reliable builds).
- Agent: Go, reads real `/proc` metrics, heartbeat payload fixed, command
  registry allowlist; mTLS transport in Milestone 2.
- Messaging/cache: NATS JetStream + Redis provisioned in compose, wired in
  Milestone 2.
