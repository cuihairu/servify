-- 000010: customer-side suggested-question exposure/conversion attribution log (P2-0 RQ-5, server-side attribution)
-- Column-for-column aligned with models.SuggestionExposureLog; exposure = one row per successful
-- initial/next API return; conversion = a later customer message in the same session matching
-- the most recent unconverted exposure's normalized questions (non-empty converted_question).

CREATE TABLE IF NOT EXISTS "suggestion_exposure_logs" ("id" bigserial,"session_id" text DEFAULT '',"kind" text,"strategy" text,"questions" text,"converted_question" text DEFAULT '',"converted_at" timestamptz,"created_at" timestamptz,PRIMARY KEY ("id"));
CREATE INDEX IF NOT EXISTS "idx_suggestion_exposure_logs_session_id" ON "suggestion_exposure_logs" ("session_id");
