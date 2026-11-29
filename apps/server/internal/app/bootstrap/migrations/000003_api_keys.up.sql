-- 000003: open-platform API keys (service-principal credentials, P1 open platform)
-- Column-for-column aligned with models.APIKey. Only sha256 hashes are stored (high entropy avoids timing side channels).

CREATE TABLE IF NOT EXISTS "api_keys" ("id" bigserial,"created_at" timestamptz,"updated_at" timestamptz,"name" text NOT NULL,"prefix" text,"key_hash" text,"tenant_id" text,"workspace_id" text,"scopes" text,"created_by" text,"last_used_at" timestamptz,"expires_at" timestamptz,"revoked_at" timestamptz,PRIMARY KEY ("id"));
CREATE INDEX IF NOT EXISTS "idx_api_keys_prefix" ON "api_keys" ("prefix");
CREATE UNIQUE INDEX IF NOT EXISTS "idx_api_keys_key_hash" ON "api_keys" ("key_hash");
CREATE INDEX IF NOT EXISTS "idx_api_keys_tenant_id" ON "api_keys" ("tenant_id");
