package bootstrap

// ReconcileConversationTimeline (todo 197) tests: there is no transaction
// boundary between the business write and the event publish, so a
// "Conversation created" timeline row lost to a crash between write and
// publish is backfilled by the startup reconcile. The predicate is
// (conversation_id, event_type) NOT EXISTS, regardless of event_id being
// NULL — old-format rows with NULL event_id also count as covered.

import (
	"testing"
	"time"

	"servify/apps/server/internal/models"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newTimelineReconcileDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&models.Session{}, &models.ConversationEvent{}))
	return db
}

func seedReconcileSession(t *testing.T, db *gorm.DB, id string, startedAt time.Time) {
	t.Helper()
	require.NoError(t, db.Create(&models.Session{
		ID:          id,
		Status:      "closed",
		Platform:    "web",
		TenantID:    "tenant-a",
		WorkspaceID: "ws-1",
		StartedAt:   startedAt,
		CreatedAt:   startedAt,
		UpdatedAt:   startedAt,
	}).Error)
}

func countReconcileRows(t *testing.T, db *gorm.DB, sessionID string) []models.ConversationEvent {
	t.Helper()
	var rows []models.ConversationEvent
	require.NoError(t, db.Where("conversation_id = ?", sessionID).
		Order("id ASC").Find(&rows).Error)
	return rows
}

func TestReconcileConversationTimelineBackfillsMissingCreatedRows(t *testing.T) {
	db := newTimelineReconcileDB(t)
	started := time.Date(2026, 11, 9, 8, 30, 0, 0, time.UTC)
	seedReconcileSession(t, db, "conv-normal", started)
	seedReconcileSession(t, db, "conv-gap1", started)
	seedReconcileSession(t, db, "conv-gap2", started)

	// conv-normal already has a normal projection row (real event id);
	// conv-legacy is an old-format NULL event_id row — neither must be backfilled again.
	require.NoError(t, db.Create(&models.ConversationEvent{
		EventID:        ptrString("evt-real-1"),
		TenantID:       "tenant-a",
		WorkspaceID:    "ws-1",
		ConversationID: "conv-normal",
		EventType:      "conversation.created",
		ActorType:      "system",
		Summary:        "Conversation created",
		OccurredAt:     started,
	}).Error)
	require.NoError(t, db.Create(&models.ConversationEvent{
		TenantID:       "tenant-a",
		WorkspaceID:    "ws-1",
		ConversationID: "conv-legacy",
		EventType:      "conversation.created",
		ActorType:      "system",
		Summary:        "Conversation created",
		OccurredAt:     started,
	}).Error)
	seedReconcileSession(t, db, "conv-legacy", started)

	touched, err := ReconcileConversationTimeline(db)
	require.NoError(t, err)
	require.EqualValues(t, 2, touched, "only sessions without a created row get backfilled")

	// Backfilled rows match the projection registry convention (actor=system,
	// summary=Conversation created, occurred_at=started_at, deterministic event_id).
	for _, id := range []string{"conv-gap1", "conv-gap2"} {
		rows := countReconcileRows(t, db, id)
		require.Len(t, rows, 1, id)
		require.NotNil(t, rows[0].EventID)
		require.Equal(t, "reconcile:conversation-created:"+id, *rows[0].EventID)
		require.Equal(t, "conversation.created", rows[0].EventType)
		require.Equal(t, "system", rows[0].ActorType)
		require.Equal(t, "Conversation created", rows[0].Summary)
		require.Equal(t, "tenant-a", rows[0].TenantID)
		require.Equal(t, "ws-1", rows[0].WorkspaceID)
		require.True(t, rows[0].OccurredAt.Equal(started), "occurred_at should copy started_at")
	}

	// Conversations with an existing row are untouched: conv-normal still has
	// 1 row with its original event_id; conv-legacy still has 1 row (a NULL
	// event_id row counts as covered and must not produce a second row).
	normal := countReconcileRows(t, db, "conv-normal")
	require.Len(t, normal, 1)
	require.NotNil(t, normal[0].EventID)
	require.Equal(t, "evt-real-1", *normal[0].EventID)
	require.Len(t, countReconcileRows(t, db, "conv-legacy"), 1)

	// Idempotent: the second run touches 0 rows.
	touched, err = ReconcileConversationTimeline(db)
	require.NoError(t, err)
	require.EqualValues(t, 0, touched, "second run must be a no-op")
}

func TestReconcileConversationTimelineEmptySchemaIsNoop(t *testing.T) {
	// skip-mode self-managed schema / fresh DB without the table: silently 0
	// rows, no error (startup orchestration must not be interrupted).
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	touched, err := ReconcileConversationTimeline(db)
	require.NoError(t, err)
	require.EqualValues(t, 0, touched)
}

func ptrString(v string) *string { return &v }
