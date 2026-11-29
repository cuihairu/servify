-- 000004: QA records (P2 full QA chain: rule violations + LLM scoring + human review)
-- Column-for-column aligned with models.QualityReview. Unique session_id is the worker idempotency latch;
-- violations/dimensions are JSON text columns parsed on the Go side (sqlite/pg dialect safe).

CREATE TABLE IF NOT EXISTS "quality_reviews" ("id" bigserial,"created_at" timestamptz,"updated_at" timestamptz,"tenant_id" text,"workspace_id" text,"session_id" text NOT NULL,"customer_id" bigint,"agent_id" bigint,"status" text DEFAULT 'pending',"trigger" text DEFAULT 'worker',"message_count" integer,"duration_seconds" integer,"violations_json" text,"violation_count" integer,"max_severity" text,"dimensions_json" text,"llm_total_score" double precision,"llm_summary" text,"llm_provider" text,"llm_model" text,"attempt_count" integer DEFAULT 0,"next_retry_at" timestamptz,"last_error" text,"manual_score" double precision,"manual_result" text,"review_note" text,"reviewed_by" bigint,"reviewed_at" timestamptz,"scored_at" timestamptz,PRIMARY KEY ("id"));
CREATE UNIQUE INDEX IF NOT EXISTS "uniq_quality_reviews_session" ON "quality_reviews" ("session_id");
CREATE INDEX IF NOT EXISTS "idx_quality_reviews_scope" ON "quality_reviews" ("tenant_id","workspace_id");
CREATE INDEX IF NOT EXISTS "idx_quality_reviews_status" ON "quality_reviews" ("status");
CREATE INDEX IF NOT EXISTS "idx_quality_reviews_retry" ON "quality_reviews" ("next_retry_at");
CREATE INDEX IF NOT EXISTS "idx_quality_reviews_agent_id" ON "quality_reviews" ("agent_id");
CREATE INDEX IF NOT EXISTS "idx_quality_reviews_customer_id" ON "quality_reviews" ("customer_id");
CREATE INDEX IF NOT EXISTS "idx_quality_reviews_max_severity" ON "quality_reviews" ("max_severity");
