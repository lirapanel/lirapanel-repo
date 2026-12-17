// SPDX-License-Identifier: AGPL-3.0-only
package main

// v0.9.0 PostgreSQL state store (opt-in via DATABASE_URL).
//
// The panel keeps its in-memory store and Store interface exactly as
// before; only persistence changes. Instead of the JSON state file, the
// whole state snapshot (the same stateFile JSON document) is upserted
// into one JSONB row, and new audit entries are also inserted into an
// append-only audit table:
//
//	lirapanel_state(id int PK CHECK id=1, state jsonb, updated_at)
//	lirapanel_audit(id bigserial PK, at, actor, action, target, detail)
//	schema_migrations(version int PK, name, applied_at)
//
// This is deliberately a document store on PostgreSQL, not a relational
// schema: it gives durable, transactional, backup-friendly persistence
// (and a real audit table) without rewriting every handler. A fully
// relational schema remains future work. One API process must own the
// database row at a time (same single-writer rule as the JSON file lock);
// there is no cross-process cache coherence.
//
// Behaviour:
//   - DATABASE_URL unset: JSON file store, unchanged (openStore).
//   - DATABASE_URL set: run idempotent migrations, load the JSONB state
//     if present; otherwise migrate the JSON state file if it exists,
//     else seed (LIRAPANEL_DEMO=1) / bootstrap a fresh install, then
//     save. Every later mutation upserts the snapshot and inserts any
//     audit entries not yet written.
//   - Driver: github.com/jackc/pgx/v5 via database/sql (stdlib adapter),
//     so the rest of the code only sees database/sql.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// pgQuerier is the slice of database/sql the PG store needs. Tests use a
// fake; production wraps *sql.DB.
type pgQuerier interface {
	Exec(ctx context.Context, query string, args ...any) error
	// QueryRowScan scans the first row into dest; sql.ErrNoRows if none.
	QueryRowScan(ctx context.Context, query string, args []any, dest ...any) error
	// QueryStrings returns the first column of every row as strings.
	QueryStrings(ctx context.Context, query string, args ...any) ([]string, error)
}

type sqlQuerier struct{ db *sql.DB }

func (q sqlQuerier) Exec(ctx context.Context, query string, args ...any) error {
	_, err := q.db.ExecContext(ctx, query, args...)
	return err
}
func (q sqlQuerier) QueryRowScan(ctx context.Context, query string, args []any, dest ...any) error {
	return q.db.QueryRowContext(ctx, query, args...).Scan(dest...)
}
func (q sqlQuerier) QueryStrings(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := q.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// --- migrations ---------------------------------------------------------------

type pgMigration struct {
	Version int
	Name    string
	SQL     string
}

var pgMigrations = []pgMigration{
	{1, "lirapanel_state", `CREATE TABLE IF NOT EXISTS lirapanel_state (
		id int PRIMARY KEY CHECK (id = 1),
		state jsonb NOT NULL,
		updated_at timestamptz NOT NULL DEFAULT now()
	)`},
	{2, "lirapanel_audit", `CREATE TABLE IF NOT EXISTS lirapanel_audit (
		id bigserial PRIMARY KEY,
		at timestamptz NOT NULL DEFAULT now(),
		actor text NOT NULL DEFAULT '',
		action text NOT NULL DEFAULT '',
		target text NOT NULL DEFAULT '',
		detail text NOT NULL DEFAULT ''
	);
	CREATE INDEX IF NOT EXISTS lirapanel_audit_at_idx ON lirapanel_audit (at)`},
	// rc2 rename: an rc1 database has velopanel_state/velopanel_audit
	// (migrations 1-2 already recorded, so the renamed DDL above does
	// not re-run). Rename in place, preserving every row; no-op on a
	// fresh rc2 database where the lirapanel_* tables already exist.
	{3, "rename_velopanel_tables_to_lirapanel", `DO $$
	BEGIN
	  IF to_regclass('public.velopanel_state') IS NOT NULL
	     AND to_regclass('public.lirapanel_state') IS NULL THEN
	    ALTER TABLE velopanel_state RENAME TO lirapanel_state;
	  END IF;
	  IF to_regclass('public.velopanel_audit') IS NOT NULL
	     AND to_regclass('public.lirapanel_audit') IS NULL THEN
	    ALTER TABLE velopanel_audit RENAME TO lirapanel_audit;
	  END IF;
	  IF to_regclass('public.velopanel_audit_at_idx') IS NOT NULL
	     AND to_regclass('public.lirapanel_audit_at_idx') IS NULL THEN
	    ALTER INDEX velopanel_audit_at_idx RENAME TO lirapanel_audit_at_idx;
	  END IF;
	END $$`},
}

// migrationStatements returns the DDL for migrations not yet applied.
// Pure function so the runner logic is unit-testable without a database.
func migrationStatements(applied map[int]bool) []pgMigration {
	var out []pgMigration
	for _, m := range pgMigrations {
		if !applied[m.Version] {
			out = append(out, m)
		}
	}
	return out
}

// runPGMigrations is idempotent: it records applied versions in
// schema_migrations and only runs pending DDL (which itself uses
// IF NOT EXISTS, so a crash between DDL and recording is harmless).
func runPGMigrations(ctx context.Context, q pgQuerier) error {
	if err := q.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version int PRIMARY KEY,
		name text NOT NULL,
		applied_at timestamptz NOT NULL DEFAULT now()
	)`); err != nil {
		return fmt.Errorf("schema_migrations: %w", err)
	}
	rows, err := q.QueryStrings(ctx, `SELECT version::text FROM schema_migrations`)
	if err != nil {
		return fmt.Errorf("read schema_migrations: %w", err)
	}
	applied := map[int]bool{}
	for _, r := range rows {
		var v int
		if _, err := fmt.Sscanf(r, "%d", &v); err == nil {
			applied[v] = true
		}
	}
	for _, m := range migrationStatements(applied) {
		if err := q.Exec(ctx, m.SQL); err != nil {
			return fmt.Errorf("migration %d (%s): %w", m.Version, m.Name, err)
		}
		if err := q.Exec(ctx,
			`INSERT INTO schema_migrations (version, name) VALUES ($1, $2)
			 ON CONFLICT (version) DO NOTHING`, m.Version, m.Name); err != nil {
			return fmt.Errorf("record migration %d: %w", m.Version, err)
		}
	}
	return nil
}

// --- DSN ----------------------------------------------------------------------

// parseDatabaseURL validates a postgres:// DSN and returns a redacted
// description for logs (never the password).
func parseDatabaseURL(raw string) (redacted string, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("DATABASE_URL is empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("DATABASE_URL is not a valid URL: %w", err)
	}
	if u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return "", fmt.Errorf("DATABASE_URL scheme must be postgres:// or postgresql://, got %q", u.Scheme)
	}
	if u.Host == "" {
		return "", fmt.Errorf("DATABASE_URL has no host")
	}
	db := strings.TrimPrefix(u.Path, "/")
	if db == "" {
		return "", fmt.Errorf("DATABASE_URL has no database name (postgres://user:pass@host:5432/dbname)")
	}
	user := ""
	if u.User != nil {
		user = u.User.Username()
	}
	return fmt.Sprintf("postgres://%s@%s/%s", user, u.Host, db), nil
}

// --- state (de)serialisation --------------------------------------------------

func marshalState(st stateFile) ([]byte, error) { return json.Marshal(st) }

func unmarshalState(data []byte) (stateFile, error) {
	var st stateFile
	if err := json.Unmarshal(data, &st); err != nil {
		return st, fmt.Errorf("stored state is corrupt: %w", err)
	}
	return st, nil
}

// auditEntry is one row for lirapanel_audit, derived from an audit_logs
// resource.
type auditEntry struct {
	ID     string
	At     time.Time
	Actor  string
	Action string
	Target string
	Detail string
}

func auditEntriesFromState(st stateFile) []auditEntry {
	var out []auditEntry
	for _, r := range st.Resources["audit_logs"] {
		at, _ := time.Parse(time.RFC3339, fieldStr(r, "at"))
		if at.IsZero() {
			at = r.CreatedAt
		}
		out = append(out, auditEntry{
			ID: r.ID, At: at, Actor: fieldStr(r, "email"),
			Action: fieldStr(r, "action"), Target: fieldStr(r, "target"),
			Detail: fieldStr(r, "detail"),
		})
	}
	return out
}

// newAuditEntries returns entries whose id is not in seen (the diff that
// still needs inserting into lirapanel_audit).
func newAuditEntries(seen map[string]bool, entries []auditEntry) []auditEntry {
	var out []auditEntry
	for _, e := range entries {
		if !seen[e.ID] {
			out = append(out, e)
		}
	}
	return out
}

// --- the store ----------------------------------------------------------------

type pgStateStore struct {
	q         pgQuerier
	mem       *memoryStore
	mu        sync.Mutex
	seenAudit map[string]bool
}

// save upserts the snapshot and inserts unseen audit entries. Called via
// memoryStore.onMutate after every mutation (same cadence as the JSON
// file persist). Errors are returned to the caller, which logs them;
// the in-memory state remains authoritative until restart.
func (p *pgStateStore) save(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.mem.snapshot()
	data, err := marshalState(st)
	if err != nil {
		return err
	}
	if err := p.q.Exec(ctx,
		`INSERT INTO lirapanel_state (id, state, updated_at) VALUES (1, $1::jsonb, now())
		 ON CONFLICT (id) DO UPDATE SET state = EXCLUDED.state, updated_at = now()`,
		string(data)); err != nil {
		return fmt.Errorf("upsert lirapanel_state: %w", err)
	}
	for _, e := range newAuditEntries(p.seenAudit, auditEntriesFromState(st)) {
		if err := p.q.Exec(ctx,
			`INSERT INTO lirapanel_audit (at, actor, action, target, detail)
			 VALUES ($1, $2, $3, $4, $5)`,
			e.At, e.Actor, e.Action, e.Target, e.Detail); err != nil {
			return fmt.Errorf("insert lirapanel_audit: %w", err)
		}
		p.seenAudit[e.ID] = true
	}
	return nil
}

// loadPGState reads the JSONB snapshot; found=false when the table is
// still empty (first run).
func loadPGState(ctx context.Context, q pgQuerier) (stateFile, bool, error) {
	var raw string
	err := q.QueryRowScan(ctx, `SELECT state::text FROM lirapanel_state WHERE id = 1`, nil, &raw)
	if err == sql.ErrNoRows {
		return stateFile{}, false, nil
	}
	if err != nil {
		return stateFile{}, false, fmt.Errorf("load lirapanel_state: %w", err)
	}
	st, err := unmarshalState([]byte(raw))
	return st, err == nil, err
}

// openStoreV9 is the store selection used by main: PostgreSQL when
// DATABASE_URL is set, otherwise the existing JSON/demo behaviour.
func openStoreV9(jsonPath string) (*memoryStore, bool, error) {
	dsn := strings.TrimSpace(getenv("DATABASE_URL"))
	if dsn == "" {
		return openStore(jsonPath)
	}
	return openPGStore(dsn, jsonPath)
}

func openPGStore(dsn, jsonPath string) (*memoryStore, bool, error) {
	redacted, err := parseDatabaseURL(dsn)
	if err != nil {
		return nil, false, err
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, false, fmt.Errorf("open PostgreSQL (%s): %w", redacted, err)
	}
	db.SetMaxOpenConns(4)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		return nil, false, fmt.Errorf("connect PostgreSQL (%s): %w", redacted, err)
	}
	q := sqlQuerier{db: db}
	if err := runPGMigrations(ctx, q); err != nil {
		return nil, false, err
	}
	demo := getenv("LIRAPANEL_DEMO") == "1"
	st, found, err := loadPGState(ctx, q)
	if err != nil {
		return nil, false, err
	}
	var mem *memoryStore
	switch {
	case found:
		mem = storeFromState(st)
	default:
		// First run on PostgreSQL: migrate the JSON state file when one
		// exists, otherwise seed/bootstrap exactly like openStore.
		if jsonPath == "" && !demo {
			jsonPath = "/var/lib/lirapanel/state.json"
		}
		if jsonPath != "" {
			if data, rerr := os.ReadFile(jsonPath); rerr == nil {
				jst, uerr := unmarshalState(data)
				if uerr != nil {
					return nil, false, fmt.Errorf("state file %s: %w", jsonPath, uerr)
				}
				mem = storeFromState(jst)
				fmt.Fprintf(os.Stderr, "lirapanel: migrated JSON state %s into PostgreSQL (%s)\n", jsonPath, redacted)
			}
		}
		if mem == nil {
			if demo {
				mem = seedStore()
			} else {
				mem = bootstrapStore()
			}
		}
	}
	pg := &pgStateStore{q: q, mem: mem, seenAudit: map[string]bool{}}
	// Audit history already in the loaded snapshot is not re-inserted;
	// only entries created from now on land in lirapanel_audit.
	for _, e := range auditEntriesFromState(mem.snapshot()) {
		pg.seenAudit[e.ID] = true
	}
	mem.onMutate = func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := pg.save(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "lirapanel: persist state to PostgreSQL failed: %v\n", err)
		}
	}
	if !found {
		if err := pg.save(ctx); err != nil {
			return nil, false, err
		}
	}
	return mem, demo, nil
}

// storeKindV9 names the active persistence for /health and /system.
func storeKindV9(demo bool) string {
	if strings.TrimSpace(getenv("DATABASE_URL")) != "" {
		return "postgresql"
	}
	if demo {
		return "demo-seed"
	}
	return "json-state"
}
