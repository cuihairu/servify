-- 000014: remote assist "other party consent" state machine (RA-4)
-- consent_status: pending (awaiting the visitor's decision after initiation) / granted / declined;
-- legacy empty string = the consent flow was never used (compatibility period, not backfilled).
-- consent_at: decision time. After declined, the assist closes as ended and recording writeback is refused.

ALTER TABLE "remote_assist_sessions" ADD COLUMN IF NOT EXISTS "consent_status" text NOT NULL DEFAULT '';
ALTER TABLE "remote_assist_sessions" ADD COLUMN IF NOT EXISTS "consent_at" timestamptz;
