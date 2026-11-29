-- 000024: tenant/workspace translation quota override columns (docs/design/tenant-quota-policy.md
-- §4 configscope tenant override layer, aligned with the rag_flow_json / session_risk_json column shape).
-- YAML text column holding only the {limit} override (<=0 counts as no override, falling back to
-- the translation.quota.limit system default); column-for-column aligned with
-- models.TenantConfig.TranslationQuotaJSON /
-- models.WorkspaceConfig.TranslationQuotaJSON; the sqlite path uses
-- AutoMigrate and does not go through this file.
ALTER TABLE "tenant_configs" ADD COLUMN IF NOT EXISTS "translation_quota_json" text DEFAULT '';
ALTER TABLE "workspace_configs" ADD COLUMN IF NOT EXISTS "translation_quota_json" text DEFAULT '';
