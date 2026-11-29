-- 000030: chat platform integration contract replay unlock surface (docs/chat-platform-
-- integration-contract.md). forwarded_at records when a committed row entered the normal flow
-- (NULL = replay lane: row persisted but conversation ingestion not settled); raw_payload_sha256
-- pins the plaintext digest of the retained object on the row (the object is AES-256-GCM sealed,
-- so only the digest can be verified on the row -- swapping the object is caught). Column-for-column
-- aligned with platform/channel.ChatConnectorInbox; sqlite uses AutoMigrate and skips this file.
ALTER TABLE "chat_connector_inboxes" ADD COLUMN IF NOT EXISTS "forwarded_at" timestamptz;
ALTER TABLE "chat_connector_inboxes" ADD COLUMN IF NOT EXISTS "raw_payload_sha256" text;
