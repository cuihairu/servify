-- 000029: chat platform integration contract installation mapping store (docs/chat-platform-
-- integration-contract.md: tenant/workspace scope comes only from stored installation mappings,
-- never trusted from inbound payloads). The table stores only credential references (env var names),
-- not credentials themselves -- the contract requires credentials from the runtime environment or
-- local secret store, so row contents are safe in logs and support bundles. One row per installation;
-- Enabled defaults to false (fail-closed: stored does not mean running). The three conversation
-- fields are embedded because one installation maps to one conversation (Memex updates carry no
-- group id; decided 2026-10-20). Column-for-column aligned with platform/channel.ChatConnectorInstallation; sqlite uses AutoMigrate.
CREATE TABLE IF NOT EXISTS "chat_connector_installations" (
  "id" bigserial PRIMARY KEY,
  "tenant_id" text NOT NULL,
  "workspace_id" text NOT NULL,
  "platform" text NOT NULL,
  "installation_id" text NOT NULL,
  "conversation_platform_id" text NOT NULL,
  "conversation_kind" text NOT NULL,
  "conversation_is_group" boolean NOT NULL,
  "updates_endpoint" text NOT NULL,
  "token_env_var" text NOT NULL,
  "long_poll_ms" bigint NOT NULL DEFAULT 25000,
  "enabled" boolean NOT NULL DEFAULT false,
  "created_at" timestamptz,
  "updated_at" timestamptz
);
CREATE UNIQUE INDEX IF NOT EXISTS "uq_chat_connector_installations_scope"
  ON "chat_connector_installations" ("tenant_id", "workspace_id", "platform", "installation_id");
