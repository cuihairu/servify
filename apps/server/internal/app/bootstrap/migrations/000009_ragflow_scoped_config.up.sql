-- 000009: RAGFlow tenant/workspace scoped config (aligned with the dify_json / we_knora_json column shape)

ALTER TABLE "tenant_configs" ADD COLUMN IF NOT EXISTS "rag_flow_json" text DEFAULT '';
ALTER TABLE "workspace_configs" ADD COLUMN IF NOT EXISTS "rag_flow_json" text DEFAULT '';
