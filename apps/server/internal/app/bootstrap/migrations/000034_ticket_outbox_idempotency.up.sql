-- 2026-11-06: atomic and idempotent ticket creation (todo.md item: atomic and idempotent ticket creation).
--
-- (1) tickets.idempotency_key: request idempotency key (stable retry anchor for callers). Nullable text,
--    written only on the create path; the unique constraint on scope (tenant_id, workspace_id, idempotency_key)
--    converges same-key retries onto the already-created ticket (no duplicate orders). NULL is unaffected by the unique
--    constraint (postgres allows multiple NULLs); the legacy path without an idempotency key is unaffected.
-- (2) ticket_outbox: reliable ticket event outbox. The ticket row, initial status record and event row commit in the same
--    DB transaction; the worker asynchronously claims pending rows and delivers them to the event bus, deduplicating by
--    globally unique event_id (a redelivered event is not published twice). State machine: pending --worker-->
--    delivered / failed(with next_attempt_at back to pending) / dead.
--
-- Column-aligned with models.Ticket / models.TicketOutbox; the sqlite path uses AutoMigrate
-- and does not go through this file.
ALTER TABLE "tickets" ADD COLUMN IF NOT EXISTS "idempotency_key" text;

CREATE UNIQUE INDEX IF NOT EXISTS "uq_tickets_scope_idempotency_key" ON "tickets" ("tenant_id","workspace_id","idempotency_key","session_id");

CREATE TABLE IF NOT EXISTS "ticket_outboxes" ("id" bigserial,"event_id" varchar(128) NOT NULL,"event_name" text NOT NULL,"aggregate_id" varchar(128),"payload" text,"status" text DEFAULT 'pending',"attempts" bigint DEFAULT 0,"last_error" text,"created_at" timestamptz,"updated_at" timestamptz,"delivered_at" timestamptz,"next_attempt_at" timestamptz,"claimed_at" timestamptz,PRIMARY KEY ("id"));
CREATE UNIQUE INDEX IF NOT EXISTS "uq_ticket_outbox_event_id" ON "ticket_outboxes" ("event_id");
CREATE INDEX IF NOT EXISTS "idx_ticket_outbox_status_next_attempt" ON "ticket_outboxes" ("status","next_attempt_at");

-- (3) conversation_events.event_id: the timeline projection dedupes by unique event identity (after an outbox
--    crash, resending the same event no longer produces duplicate timeline rows). Existing rows stay empty without conflict (Postgres
--    unique index allows multiple NULLs); subscribers always fill a non-empty value.
ALTER TABLE "conversation_events" ADD COLUMN IF NOT EXISTS "event_id" varchar(128);
CREATE UNIQUE INDEX IF NOT EXISTS "uq_conv_events_event_id" ON "conversation_events" ("event_id");
