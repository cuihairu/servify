-- 000027: chat platform integration contract Phase 1 inbox (docs/chat-platform-integration-
-- contract.md). External event keys dedupe idempotently on (tenant_id, workspace_id, idempotency_key);
-- unknown events are quarantined for triage, and source references (conversation/sender/message
-- platform id) plus the raw payload reference stay with the row. Column-for-column aligned with
-- platform/channel.ChatConnectorInbox; the sqlite path uses AutoMigrate and does not go through
-- this file.
CREATE TABLE IF NOT EXISTS "chat_connector_inboxes" (
  "id" bigserial PRIMARY KEY,
  "tenant_id" text NOT NULL,
  "workspace_id" text NOT NULL,
  "idempotency_key" text NOT NULL,
  "platform" text NOT NULL,
  "installation_id" text NOT NULL,
  "event_id" text NOT NULL,
  "event_type" text NOT NULL,
  "status" text NOT NULL,
  "conversation_platform_id" text NOT NULL,
  "sender_platform_id" text NOT NULL,
  "message_platform_id" text NOT NULL,
  "raw_payload_store" text,
  "raw_payload_object_id" text,
  "occurred_at" timestamptz,
  "received_at" timestamptz,
  "created_at" timestamptz,
  "updated_at" timestamptz
);
CREATE INDEX IF NOT EXISTS "idx_chat_connector_inboxes_installation_id"
  ON "chat_connector_inboxes" ("installation_id");
CREATE UNIQUE INDEX IF NOT EXISTS "uq_chat_connector_inboxes_scope_key"
  ON "chat_connector_inboxes" ("tenant_id", "workspace_id", "idempotency_key");
