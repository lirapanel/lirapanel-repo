# Contributing to LiraPanel

Thanks for helping build the open-source hosting & infrastructure platform.

## Ground rules
- Product name is **LiraPanel** everywhere (editions, agent, repo, docs).
- Community edition is AGPL-3.0; by contributing you agree your work is
  licensed under AGPL-3.0-only. Add `SPDX-License-Identifier: AGPL-3.0-only`
  headers to new source files.
- Never add arbitrary-shell execution paths. Privileged operations go
  through typed, validated agent commands only.
- Tenant isolation is non-negotiable: every tenant record carries
  `organization_id` and every handler checks access.
- No fake claims: unfinished modules say which milestone they land in.

## Development
```bash
cd apps/api && go test ./... && go vet ./...
cd agents/lirapanel-agent && go test ./...
cd apps/web && npm install && npm run build
```
Or `make test`, `make build` from the repo root.

## Pull requests
Protected `main`, required review, CI must pass (Go vet+test, web build,
installer syntax). Keep module boundaries clear; avoid new microservices
without operational need.
