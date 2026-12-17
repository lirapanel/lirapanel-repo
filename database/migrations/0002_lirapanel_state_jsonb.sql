-- SPDX-License-Identifier: AGPL-3.0-only
-- LiraPanel 0002_lirapanel_state_jsonb.sql — PostgreSQL JSONB state
-- store v1 (v0.9.0, opt-in via installer --with-postgres).
--
-- The API applies the equivalent of this migration itself on first
-- start when DATABASE_URL is set; this file is the reference/manual
-- copy for operators and reviewers. Running it by hand is safe
-- (idempotent) but not required.
--
-- Design: a single-row JSONB mirror of the panel state document
-- (the same document the JSON file store keeps in state.json),
-- with a revision counter for optimistic concurrency. This is NOT
-- the normalized PRD schema in 0001_init.sql — that remains roadmap
-- material and is not applied by store v1. See docs/POSTGRES-STORE.md
-- for honest limits (whole-document writes, single-writer assumption).
--
-- NOTE: authored for v0.9.0; not yet run against a live PostgreSQL
-- in the build environment. Validate on a staging/test database.

CREATE TABLE IF NOT EXISTS lirapanel_schema_migrations (
    version    TEXT PRIMARY KEY,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS lirapanel_state (
    id             SMALLINT PRIMARY KEY CHECK (id = 1),
    schema_version INTEGER  NOT NULL DEFAULT 1,
    state          JSONB    NOT NULL DEFAULT '{}'::jsonb,
    revision       BIGINT   NOT NULL DEFAULT 0,
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Seed the single state row if absent; never overwrite existing state.
INSERT INTO lirapanel_state (id, schema_version, state, revision)
VALUES (1, 1, '{}'::jsonb, 0)
ON CONFLICT (id) DO NOTHING;

INSERT INTO lirapanel_schema_migrations (version)
VALUES ('0002_lirapanel_state_jsonb')
ON CONFLICT (version) DO NOTHING;
