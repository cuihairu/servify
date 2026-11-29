-- 000015: conversation translation language preference (docs/realtime-translation-design.md Phase 1 slice 1)
-- At most one row per support conversation (unique conversation_session_id); target_lang is the
-- target language for automatic translation of that conversation's messages. Hub messages are
-- translated asynchronously per this preference after persistence, broadcasting message-translated frames.
-- Column-for-column aligned with models.TranslationLanguagePreference; sqlite uses AutoMigrate and skips this file.

CREATE TABLE IF NOT EXISTS "translation_language_preferences" ("id" bigserial,"tenant_id" text DEFAULT '',"workspace_id" text DEFAULT '',"conversation_session_id" text,"target_lang" text,"created_at" timestamptz,"updated_at" timestamptz,PRIMARY KEY ("id"));
CREATE UNIQUE INDEX IF NOT EXISTS "idx_translation_language_preferences_conversation_session_id" ON "translation_language_preferences" ("conversation_session_id");
CREATE INDEX IF NOT EXISTS "idx_translation_prefs_scope" ON "translation_language_preferences" ("tenant_id", "workspace_id");
