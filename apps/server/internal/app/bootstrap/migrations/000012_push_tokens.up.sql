-- 000012: push token registry (M3 mobile SDK companion §10 #5 -- the mobile SDK reports FCM/APNs
-- tokens via the unauthenticated visitor endpoint POST /api/v1/push/register, bound to the session
-- and tenant scope; idempotent per (session_id, platform), token change updates, duplicate registration keeps it alive).
-- Column-for-column aligned with models.PushToken; the sqlite path uses AutoMigrate and skips this file.

CREATE TABLE IF NOT EXISTS "push_tokens" ("id" bigserial,"tenant_id" text DEFAULT '',"workspace_id" text DEFAULT '',"session_id" text DEFAULT '',"platform" text,"token" text,"created_at" timestamptz,"updated_at" timestamptz,PRIMARY KEY ("id"));
CREATE INDEX IF NOT EXISTS "idx_push_tokens_scope" ON "push_tokens" ("tenant_id", "workspace_id");
CREATE INDEX IF NOT EXISTS "idx_push_tokens_session_platform" ON "push_tokens" ("session_id", "platform");
