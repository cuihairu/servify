-- 000016: add the viewer role dimension to translation preferences (docs/realtime-translation-
-- design.md Phase 1 slice 3). One preference per read direction per conversation: the agent role is
-- the target language for the agent reading translations (visitor -> agent; slices 1/2 semantics), and
-- the visitor role is the target language for the visitor reading translations (agent -> visitor, new
-- in slice 3). Existing rows all belong to the agent role; the unique constraint changes from the
-- single conversation_session_id column to the composite (conversation_session_id, viewer_role).
-- Column-for-column aligned with models.TranslationLanguagePreference; the sqlite path uses
-- AutoMigrate and skips this file (dev databases carrying the legacy single-column unique index from 000015 must drop it and let AutoMigrate rebuild the composite).

ALTER TABLE "translation_language_preferences" ADD COLUMN IF NOT EXISTS "viewer_role" text NOT NULL DEFAULT 'agent';

DROP INDEX IF EXISTS "idx_translation_language_preferences_conversation_session_id";
CREATE UNIQUE INDEX IF NOT EXISTS "idx_translation_prefs_session_viewer" ON "translation_language_preferences" ("conversation_session_id", "viewer_role");
