-- 000033: the reason column is a reversible increment; for integrity/audit only, rollback should still go through backup per doctrine.
DROP INDEX IF EXISTS "idx_ai_answers_reason";
ALTER TABLE "ai_answers" DROP COLUMN IF EXISTS "reason";
