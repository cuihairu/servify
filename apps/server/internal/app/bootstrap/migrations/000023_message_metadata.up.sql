-- 2026-10-13: conversation message metadata column (translation history persistence: cross-page cache
-- keyed by language; closes docs/realtime-translation-design.md §1.5 "storage column and cross-page cache
-- deferred to a later slice"). JSON text column; keeps the translations key (value is a JSON string of
-- per-language translations); encode/decode semantics live in the conversation application's
-- Decode/MergeMessageTranslations. Column-for-column aligned with models.Message.Metadata; sqlite uses AutoMigrate and skips this file.
ALTER TABLE "messages" ADD COLUMN IF NOT EXISTS "metadata" text;
