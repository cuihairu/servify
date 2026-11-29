-- 000032: content snapshot for chat-platform isolation moderation. The normalized message text is retained bounded alongside the inbox row,
-- so unauthorized sessions keep triage evidence even when raw payload retention is closed; full raw bytes still
-- belong only to the raw payload reference. Aligned with platform/channel.ChatConnectorInbox.
ALTER TABLE "chat_connector_inboxes" ADD COLUMN IF NOT EXISTS "message_text" text;
