-- 000018: Knowledge productization (V1.0 convergence B3-1a, docs/v1-convergence-plan.md §8)
-- (1) knowledge_sources source registry (markdown/website/pdf/faq/api metadata; documents attach to a source);
-- (2) knowledge_docs gains source_id (source link) and version (version number, auto-incremented on
--     content change; existing rows backfilled to 1 = initial version, matching the Go-side default);
-- (3) knowledge_index_jobs gains document_version (document version indexed when the job ran,
--     0 = not yet executed and persisted).
-- Idempotent: IF NOT EXISTS / IF EXISTS style; runs on both empty and existing databases; same
-- semantics as the AutoMigrate path (models.KnowledgeSource / KnowledgeDoc.SourceID /
-- Version / KnowledgeIndexJob.DocumentVersion).

CREATE TABLE IF NOT EXISTS "knowledge_sources" ("id" bigserial,"tenant_id" text,"workspace_id" text,"name" text,"type" text,"description" text,"created_at" timestamptz,"updated_at" timestamptz,PRIMARY KEY ("id"));
CREATE INDEX IF NOT EXISTS "idx_knowledge_sources_tenant_id" ON "knowledge_sources" ("tenant_id");
CREATE INDEX IF NOT EXISTS "idx_knowledge_sources_workspace_id" ON "knowledge_sources" ("workspace_id");
CREATE INDEX IF NOT EXISTS "idx_knowledge_sources_type" ON "knowledge_sources" ("type");

ALTER TABLE "knowledge_docs" ADD COLUMN IF NOT EXISTS "source_id" bigint DEFAULT 0;
ALTER TABLE "knowledge_docs" ADD COLUMN IF NOT EXISTS "version" bigint DEFAULT 1;
-- Backfill existing row versions: DEFAULT only affects new rows; rows are NULL after ADD COLUMN and normalize to 1.
UPDATE "knowledge_docs" SET "version" = 1 WHERE "version" IS NULL OR "version" < 1;
CREATE INDEX IF NOT EXISTS "idx_knowledge_docs_source_id" ON "knowledge_docs" ("source_id");

ALTER TABLE "knowledge_index_jobs" ADD COLUMN IF NOT EXISTS "document_version" bigint DEFAULT 0;
UPDATE "knowledge_index_jobs" SET "document_version" = 0 WHERE "document_version" IS NULL;
