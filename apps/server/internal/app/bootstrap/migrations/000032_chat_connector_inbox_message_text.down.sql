-- 000032: the message text snapshot column is a reversible increment; for integrity/audit only, rollback should still go through backup per doctrine.
ALTER TABLE "chat_connector_inboxes" DROP COLUMN IF EXISTS "message_text";
