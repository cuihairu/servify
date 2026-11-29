-- 2026-11-15: atomic claim for first-admin bootstrap (Codex deep review Critical-1: concurrent registration could yield two admins).
--
-- auth_bootstrap_claims: single-row placeholder table with fixed primary key id=1. The public-registration admin bootstrap
-- inserts the placeholder row first within the same transaction; a primary key conflict = the bootstrap was already consumed by a concurrent request → the caller
-- degrades to customer. The placeholder row survives only if the admin user is created successfully within the transaction; rollback releases the claim.
-- Deleting all users afterwards does not reopen the registration bootstrap (admin recovery goes through seeded DB updates).
--
-- Column-aligned with models.AuthBootstrapClaim; the sqlite path uses AutoMigrate and does not go through this file.
CREATE TABLE IF NOT EXISTS "auth_bootstrap_claims" ("id" bigserial,"claimed_at" timestamptz,PRIMARY KEY ("id"));