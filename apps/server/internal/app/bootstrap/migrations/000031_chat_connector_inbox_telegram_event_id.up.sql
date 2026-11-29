-- 000031: Telegram EventID legacy-format backfill (docs/chat-platform-integration-
-- contract.md). After EventID changed from bare messageID to chatID:messageID (the telegram/
-- adapter.go event identity composition), legacy-format rows already landed in the inbox were not migrated: the same
-- update redelivered after a crash recomputes the new key, is judged a new row, commits again and forwards repeatedly
-- (at-least-once broken); replaying committed-but-unforwarded legacy rows returns ErrReplayMismatch due to
-- IdempotencyKey mismatch. This migration rewrites legacy rows to the
-- chatID:messageID format (event_id and idempotency_key in sync), restoring the dedup and replay
-- contract. Same semantics as bootstrap.BackfillTelegramEventIDs (sqlite/AutoMigrate path);
-- sqlite does not go through this file.
--
-- Idempotent: only touches telegram message.created rows whose event_id matches ^[0-9]+$ (bare
-- message id); reruns make zero changes; an empty DB is a natural no-op. When a legacy row's rewrite target key is already
-- taken by a chat-scoped row (that update landed once before and once after the format change), delete the legacy row — the surviving
-- chat-scoped row is the one that entered the normal flow; after deletion its retained object is swept by retention.
-- updated_at is not updated (backfill convention, consistent with 000017_scope_backfill).

-- Legacy rows whose target key is taken by a chat-scoped row are deleted (otherwise the rewrite hits the unique index).
DELETE FROM "chat_connector_inboxes" AS legacy
USING "chat_connector_inboxes" AS scoped
WHERE legacy.platform = 'telegram'
  AND legacy.event_type = 'message.created'
  AND legacy.event_id ~ '^[0-9]+$'
  AND scoped.platform = 'telegram'
  AND scoped.event_type = 'message.created'
  AND scoped.event_id = legacy.conversation_platform_id || ':' || legacy.event_id
  AND scoped.tenant_id = legacy.tenant_id
  AND scoped.workspace_id = legacy.workspace_id
  AND scoped.installation_id = legacy.installation_id;

-- Remaining legacy rows are rewritten to the chat-scoped format (idempotency key = installation\x1f<chatID:messageID>).
UPDATE "chat_connector_inboxes"
SET event_id = conversation_platform_id || ':' || event_id,
    idempotency_key = installation_id || chr(31) || conversation_platform_id || ':' || event_id
WHERE platform = 'telegram'
  AND event_type = 'message.created'
  AND event_id ~ '^[0-9]+$';
