-- 000019: AI first-answer persistence and feedback loop (V1.0 convergence B3-1b,
-- §3.1/§5.3/§8.3）
-- (1) ai_answers: snapshot of one AI first answer's query/answer/confidence/production mode/citations --
--     the anchor table for the feedback loop and retrieval analysis (top Q&A / miss / low-confidence rates);
-- (2) answer_feedbacks: "was this helpful" rating (helpful + optional comment), keyed by answer_id.
-- Both empty and existing databases can run; same semantics as the AutoMigrate path
-- (models.AIAnswer / models.AnswerFeedback).
--
-- 2026-10-07 table-name correction: the real feedback table is answer_feedbacks (plural) -- GORM's
-- default naming strategy has no uncountable exemption for AnswerFeedback, so both the runtime GORM
-- repository and cmd/gen-baseline's empty-database capture produce answer_feedbacks; the first
-- migration mistakenly wrote the singular answer_feedback, so feedback reads/writes on the postgres
-- versioned path always hit 42P01 (the sqlite/AutoMigrate test path used the real name, green tests
-- masked it). The singular table can only come from that first migration and is always empty (the app
-- never wrote to it), so it is DROPped; column shape (answer_id NOT NULL / confidence decimal) matches the gen-baseline capture.

CREATE TABLE IF NOT EXISTS "ai_answers" ("id" bigserial,"tenant_id" text,"workspace_id" text,"session_id" text,"query" text,"answer" text,"confidence" decimal,"strategy" text,"sources_json" text,"created_at" timestamptz,PRIMARY KEY ("id"));
CREATE INDEX IF NOT EXISTS "idx_ai_answers_tenant_id" ON "ai_answers" ("tenant_id");
CREATE INDEX IF NOT EXISTS "idx_ai_answers_workspace_id" ON "ai_answers" ("workspace_id");
CREATE INDEX IF NOT EXISTS "idx_ai_answers_session_id" ON "ai_answers" ("session_id");
CREATE INDEX IF NOT EXISTS "idx_ai_answers_strategy" ON "ai_answers" ("strategy");
CREATE INDEX IF NOT EXISTS "idx_ai_answers_created_at" ON "ai_answers" ("created_at");

DROP TABLE IF EXISTS "answer_feedback";
CREATE TABLE IF NOT EXISTS "answer_feedbacks" ("id" bigserial,"tenant_id" text,"workspace_id" text,"answer_id" bigint NOT NULL,"helpful" boolean,"comment" text,"created_by" text,"created_at" timestamptz,PRIMARY KEY ("id"));
CREATE INDEX IF NOT EXISTS "idx_answer_feedbacks_tenant_id" ON "answer_feedbacks" ("tenant_id");
CREATE INDEX IF NOT EXISTS "idx_answer_feedbacks_workspace_id" ON "answer_feedbacks" ("workspace_id");
CREATE INDEX IF NOT EXISTS "idx_answer_feedbacks_answer_id" ON "answer_feedbacks" ("answer_id");
CREATE INDEX IF NOT EXISTS "idx_answer_feedbacks_created_at" ON "answer_feedbacks" ("created_at");
