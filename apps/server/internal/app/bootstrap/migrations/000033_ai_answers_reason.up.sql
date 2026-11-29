-- 2026-11-05: ai_answers.reason column (AI no-grounding answer policy audit: zero_hit /
-- low_confidence / knowledge_unavailable). Nullable text; the direct policy stores an empty string.
-- Column-aligned with models.AIAnswer.Reason; the sqlite path uses AutoMigrate and does not go through this file.
ALTER TABLE "ai_answers" ADD COLUMN IF NOT EXISTS "reason" text;

CREATE INDEX IF NOT EXISTS "idx_ai_answers_reason" ON "ai_answers" ("reason");
