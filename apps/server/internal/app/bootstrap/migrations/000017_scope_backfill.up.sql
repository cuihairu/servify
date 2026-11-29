-- V1.0 convergence B2-4 (docs/v1-convergence-plan.md §9.4/§10 P2): backfill tenant_id/workspace_id
-- on core business tables -- default workspace semantics. Rows written by historical versions may
-- have empty scope (created before tenant filtering was wired, or written without tenant context);
-- after backfill these rows gain a definite owner.
--
-- Idempotent: only NULL/'' rows change, repeated runs are zero-change, and an empty database is a
-- natural no-op (both states runnable). The two columns are backfilled independently, preserving partial scope.
--
-- The table list stays in sync with ScopeBackfillTables in internal/app/bootstrap/scope_backfill.go
-- (guarded by the sync test TestScopeBackfillSQLCoversSameTables).
--
-- Forward table creation (2026-10-07 CI Integration red fix): conversation_events (B1 event log)
-- and routing_assignments (B2-1 scoring audit) entered the frozen MigrationModels list without
-- their promised numbered migrations -- sqlite/AutoMigrate test paths create the tables and hide
-- the gap, while the postgres versioned path on a fresh database 42P01s on this migration's UPDATE,
-- marking it dirty; v17+ containers then crash-loop. Numbering order is immutable (v17 runs before
-- any later migration), so the tables are created in place here: DDL taken from cmd/gen-baseline's
-- real capture on an empty database (same source as the baseline); IF NOT EXISTS keeps existing
-- databases unchanged, and the whole class of model-list/migration-chain gaps is guarded by TestMigrationChainCoversAllModels.

-- conversation: B1 session service-process event log (model missing a numbered migration, created here)
CREATE TABLE IF NOT EXISTS "conversation_events" ("id" bigserial,"tenant_id" text,"workspace_id" text,"conversation_id" varchar(64) NOT NULL,"event_type" varchar(64) NOT NULL,"actor_type" varchar(32) DEFAULT '',"actor_id" varchar(64) DEFAULT '',"summary" text,"payload" text,"occurred_at" timestamptz NOT NULL,PRIMARY KEY ("id"));
CREATE INDEX IF NOT EXISTS "idx_conv_events_conversation" ON "conversation_events" ("conversation_id","event_type");
CREATE INDEX IF NOT EXISTS "idx_conv_events_scope" ON "conversation_events" ("tenant_id","workspace_id");

-- routing: B2-1 routing assignment scoring audit (model missing a numbered migration, created here)
CREATE TABLE IF NOT EXISTS "routing_assignments" ("id" bigserial,"tenant_id" text,"workspace_id" text,"session_id" text,"from_agent_id" bigint,"to_agent_id" bigint,"total_score" decimal,"factors" text,"reasons" text,"strategy" text,"assigned_at" timestamptz,"created_at" timestamptz,PRIMARY KEY ("id"));
CREATE INDEX IF NOT EXISTS "idx_routing_assignments_to_agent_id" ON "routing_assignments" ("to_agent_id");
CREATE INDEX IF NOT EXISTS "idx_routing_assignments_from_agent_id" ON "routing_assignments" ("from_agent_id");
CREATE INDEX IF NOT EXISTS "idx_routing_assignments_session_id" ON "routing_assignments" ("session_id");
CREATE INDEX IF NOT EXISTS "idx_routing_assignments_scope" ON "routing_assignments" ("tenant_id","workspace_id");

-- conversation
UPDATE sessions SET tenant_id = 'default' WHERE tenant_id IS NULL OR tenant_id = '';
UPDATE sessions SET workspace_id = 'default' WHERE workspace_id IS NULL OR workspace_id = '';
UPDATE messages SET tenant_id = 'default' WHERE tenant_id IS NULL OR tenant_id = '';
UPDATE messages SET workspace_id = 'default' WHERE workspace_id IS NULL OR workspace_id = '';
UPDATE conversation_events SET tenant_id = 'default' WHERE tenant_id IS NULL OR tenant_id = '';
UPDATE conversation_events SET workspace_id = 'default' WHERE workspace_id IS NULL OR workspace_id = '';

-- ticket (ticket_comments/ticket_files carry no scope column; scope flows through the parent ticket)
UPDATE tickets SET tenant_id = 'default' WHERE tenant_id IS NULL OR tenant_id = '';
UPDATE tickets SET workspace_id = 'default' WHERE workspace_id IS NULL OR workspace_id = '';

-- customer
UPDATE customers SET tenant_id = 'default' WHERE tenant_id IS NULL OR tenant_id = '';
UPDATE customers SET workspace_id = 'default' WHERE workspace_id IS NULL OR workspace_id = '';

-- knowledge (document tables)
UPDATE knowledge_docs SET tenant_id = 'default' WHERE tenant_id IS NULL OR tenant_id = '';
UPDATE knowledge_docs SET workspace_id = 'default' WHERE workspace_id IS NULL OR workspace_id = '';

-- routing
UPDATE transfer_records SET tenant_id = 'default' WHERE tenant_id IS NULL OR tenant_id = '';
UPDATE transfer_records SET workspace_id = 'default' WHERE workspace_id IS NULL OR workspace_id = '';
UPDATE waiting_records SET tenant_id = 'default' WHERE tenant_id IS NULL OR tenant_id = '';
UPDATE waiting_records SET workspace_id = 'default' WHERE workspace_id IS NULL OR workspace_id = '';
UPDATE routing_assignments SET tenant_id = 'default' WHERE tenant_id IS NULL OR tenant_id = '';
UPDATE routing_assignments SET workspace_id = 'default' WHERE workspace_id IS NULL OR workspace_id = '';
