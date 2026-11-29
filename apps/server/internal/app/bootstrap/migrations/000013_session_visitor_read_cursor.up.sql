-- 000013: session visitor read-cursor column (M3 mobile SDK companion §10 #3 -- server-side unread
-- count/read-cursor enhancement, same origin as the §10 #1 monotonic message ID cursor). The cursor
-- only moves forward; unread count = agent/system messages with ID above the cursor (same derivation
-- as the SDK D7 client). Aligned with models.Session.VisitorReadMessageID; the sqlite path
-- uses AutoMigrate and does not go through this file.

ALTER TABLE "sessions" ADD COLUMN "visitor_read_message_id" bigint DEFAULT 0;
