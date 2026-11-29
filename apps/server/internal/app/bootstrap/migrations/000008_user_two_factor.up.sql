-- 000008: user TOTP two-factor auth (three users columns + separate recovery-code table)
-- Column-for-column aligned with the new models.User columns / models.UserRecoveryCode;
-- totp_secret stores only the base32 key, recovery codes only sha256 hashes of the plaintext (single-use, consumed atomically).

ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "totp_secret" text DEFAULT '';
ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "totp_enabled" boolean DEFAULT false;
ALTER TABLE "users" ADD COLUMN IF NOT EXISTS "totp_enabled_at" timestamptz;

CREATE TABLE IF NOT EXISTS "user_recovery_codes" ("id" bigserial,"user_id" bigint NOT NULL,"code_hash" text NOT NULL,"used_at" timestamptz,"created_at" timestamptz,PRIMARY KEY ("id"));
CREATE INDEX IF NOT EXISTS "idx_user_recovery_codes_user_id" ON "user_recovery_codes" ("user_id");
