-- 000011: ticket AI conversation summary column (M3 mobile SDK companion §10 #4 -- the visitor ticket
-- creation endpoint accepts ai_summary, visible in the agent-side admin list/detail). Aligned with
-- models.Ticket.AISummary; the sqlite path uses AutoMigrate and does not go through this file.

ALTER TABLE "tickets" ADD COLUMN "ai_summary" text;
