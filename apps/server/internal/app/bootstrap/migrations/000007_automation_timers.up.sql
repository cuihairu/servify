-- 000007: automation delay-action timers (delay enqueue -> timer worker claims execution on expiry)
-- Column-for-column aligned with models.AutomationTimer; actions_json is a snapshot of the nested actions
-- to run on expiry, never re-reading the trigger's current definition (later trigger deletion/change leaves queued executions untouched).

CREATE TABLE IF NOT EXISTS "automation_timers" ("id" bigserial,"trigger_id" bigint,"ticket_id" bigint,"actions_json" text,"due_at" timestamptz,"status" text DEFAULT 'pending',"last_error" text,"created_at" timestamptz,"executed_at" timestamptz,PRIMARY KEY ("id"));
CREATE INDEX IF NOT EXISTS "idx_automation_timers_status_due_at" ON "automation_timers" ("status","due_at");
CREATE INDEX IF NOT EXISTS "idx_automation_timers_trigger_id" ON "automation_timers" ("trigger_id");
CREATE INDEX IF NOT EXISTS "idx_automation_timers_ticket_id" ON "automation_timers" ("ticket_id");
