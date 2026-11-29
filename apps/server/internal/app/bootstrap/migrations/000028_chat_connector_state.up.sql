-- 000028: chat platform integration contract Phase 1 capability snapshot and cursor/ACK state
-- (docs/chat-platform-integration-contract.md). Capability snapshots retain the latest platform
-- authorization observation per (tenant, workspace, platform, installation, conversation)
-- (fail-closed: no snapshot or unknown permission blocks ingestion); the cursor table stores
-- polling/streaming fetch positions per (tenant, workspace, platform, installation); empty cursor
-- means start over. Column-for-column aligned with ChatConnectorCapability / ChatConnectorCursor in
-- platform/channel; the sqlite path uses AutoMigrate and does not go through this file.
CREATE TABLE IF NOT EXISTS "chat_connector_capabilities" (
  "id" bigserial PRIMARY KEY,
  "tenant_id" text NOT NULL,
  "workspace_id" text NOT NULL,
  "platform" text NOT NULL,
  "installation_id" text NOT NULL,
  "conversation_platform_id" text NOT NULL,
  "receive_mode" text NOT NULL,
  "message_scope" text NOT NULL,
  "history_read" boolean NOT NULL DEFAULT false,
  "event_types_json" text NOT NULL,
  "threads" boolean NOT NULL DEFAULT false,
  "replies" boolean NOT NULL DEFAULT false,
  "attachments" boolean NOT NULL DEFAULT false,
  "edits" boolean NOT NULL DEFAULT false,
  "deletes" boolean NOT NULL DEFAULT false,
  "reactions" boolean NOT NULL DEFAULT false,
  "send_text" boolean NOT NULL DEFAULT false,
  "send_rich" boolean NOT NULL DEFAULT false,
  "rate_limit" text NOT NULL,
  "verified_at" timestamptz,
  "created_at" timestamptz,
  "updated_at" timestamptz
);
CREATE UNIQUE INDEX IF NOT EXISTS "uq_chat_connector_capabilities_scope"
  ON "chat_connector_capabilities" ("tenant_id", "workspace_id", "platform", "installation_id", "conversation_platform_id");

CREATE TABLE IF NOT EXISTS "chat_connector_cursors" (
  "id" bigserial PRIMARY KEY,
  "tenant_id" text NOT NULL,
  "workspace_id" text NOT NULL,
  "platform" text NOT NULL,
  "installation_id" text NOT NULL,
  "cursor" text NOT NULL,
  "created_at" timestamptz,
  "updated_at" timestamptz
);
CREATE UNIQUE INDEX IF NOT EXISTS "uq_chat_connector_cursors_scope"
  ON "chat_connector_cursors" ("tenant_id", "workspace_id", "platform", "installation_id");
