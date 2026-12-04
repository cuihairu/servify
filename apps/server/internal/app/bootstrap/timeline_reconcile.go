package bootstrap

import (
	"gorm.io/gorm"
)

// ReconcileConversationTimeline backfills missing conversation.created timeline projection rows
// (todo 197): there is no transaction boundary between business writes and event publishing — a crash after the session
// lands but before publish leaves the timeline permanently missing the "conversation created" row (the sessions table is the source of truth; the event cannot be
// replayed from the stream because it never entered the stream). At startup, reconcile against the sessions table: for sessions without a created projection
// row, add one with a deterministic event_id (reconcile:conversation-created:<id>),
// actor/summary consistent with the event bus projection registry (system / conversation created),
// occurred_at copied from started_at. The idempotency predicate is (conversation_id, event_type)
// not existing — legacy NULL event_id projection rows count as covered too; reruns add zero rows.
// The reconcile runs after migrations on both schema paths (versioned/automigrate), covering
// postgres and sqlite.
func ReconcileConversationTimeline(db *gorm.DB) (int64, error) {
	// No table means nothing to reconcile: skip-mode self-managed databases (including brand-new ones without tables) have no
	// sessions or timeline at all; return 0 silently; if tables exist but SQL fails, still propagate the error.
	if !db.Migrator().HasTable("conversation_events") || !db.Migrator().HasTable("sessions") {
		return 0, nil
	}
	res := db.Exec(`
INSERT INTO conversation_events
	(event_id, tenant_id, workspace_id, conversation_id, event_type, actor_type, summary, payload, occurred_at)
SELECT
	'reconcile:conversation-created:' || s.id,
	s.tenant_id,
	s.workspace_id,
	s.id,
	'conversation.created',
	'system',
	'Conversation created',
	'',
	s.started_at
FROM sessions s
WHERE NOT EXISTS (
	SELECT 1 FROM conversation_events e
	WHERE e.conversation_id = s.id AND e.event_type = 'conversation.created'
)`)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}
