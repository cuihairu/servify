-- 000031 down: restore the chat-scoped Telegram EventIDs rewritten by the migration back to bare messageID.
-- The only safe scope: telegram message.created rows whose event_id contains ':' followed
-- by all digits (the migration only produces that form). The idempotency key is restored to installation\x1f<messageID>. Note that
-- this reverse is not universally invertible: same-numbered messages from different chats would share one idempotency
-- key after restore and conflict (which is exactly the motivation for the format change), so down is only safe when the roller-back confirms no such collision — the
-- repo's rollback doctrine is backup restore (migrate_runner.go); down files exist for integrity/audit only.
UPDATE "chat_connector_inboxes"
SET event_id = split_part(event_id, ':', 2),
    idempotency_key = installation_id || chr(31) || split_part(event_id, ':', 2)
WHERE platform = 'telegram'
  AND event_type = 'message.created'
  AND event_id LIKE '%:%'
  AND split_part(event_id, ':', 2) ~ '^[0-9]+$'
  AND split_part(event_id, ':', 3) = '';
