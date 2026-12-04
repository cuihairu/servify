// VisitorReadAdapter is the narrow contract for visitor unread counts / read
// cursors (M3 mobile SDK companion §10 #3): the unauthenticated REST face,
// structurally identical to the §10 #1 incremental pull — the mobile SDK
// advances the read cursor with last_read_message_id and gets back the latest
// unread count (tap a push / return to foreground aligns once), and the
// service-side convention matches the D7 client derivation (only agent/system
// origins count; the cursor only moves forward).
package delivery

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"servify/apps/server/internal/models"
	"servify/apps/server/internal/modules/conversation/application"
)

// VisitorReadService is the narrow contract of the visitor unread face
// (the handlers layer depends on this interface).
type VisitorReadService interface {
	// MarkRead advances the read cursor and returns the unread count after
	// the advance (saves a round trip).
	MarkRead(ctx context.Context, sessionID, lastReadMessageID string) (*VisitorReadState, error)
	// UnreadState returns the current unread count and read cursor.
	UnreadState(ctx context.Context, sessionID string) (*VisitorReadState, error)
}

// VisitorReadState is the unread-face response body: unread_count counts only
// agent/system-origin messages with IDs greater than the cursor;
// last_read_message_id echoes the current cursor (the client uses it to align
// local state).
type VisitorReadState struct {
	UnreadCount       int64  `json:"unread_count"`
	LastReadMessageID string `json:"last_read_message_id"`
}

// VisitorReadAdapter bridges the handler and the conversation service: the
// conversation must already exist (the row is created when the first message
// persists, same semantics as §10 #1); the existence check distinguishes a
// "conversation gone" from "no unread" (404 vs 200 zero value).
type VisitorReadAdapter struct {
	service *application.Service
	db      *gorm.DB
}

// NewVisitorReadAdapter creates the visitor unread-face adapter.
func NewVisitorReadAdapter(service *application.Service, db *gorm.DB) *VisitorReadAdapter {
	return &VisitorReadAdapter{service: service, db: db}
}

// MarkRead advances the read cursor and reads back the latest unread state.
// An invalid cursor (missing / cross-session) is rejected contractually
// (same wording and semantics as the §10 #1 invalid message cursor).
func (a *VisitorReadAdapter) MarkRead(ctx context.Context, sessionID, lastReadMessageID string) (*VisitorReadState, error) {
	if err := a.requireSession(ctx, sessionID); err != nil {
		return nil, err
	}
	if err := a.service.MarkVisitorRead(ctx, sessionID, lastReadMessageID); err != nil {
		return nil, err
	}
	return a.UnreadState(ctx, sessionID)
}

// UnreadState returns the current unread count and read cursor (a missing
// conversation is rejected earlier by requireSession).
func (a *VisitorReadAdapter) UnreadState(ctx context.Context, sessionID string) (*VisitorReadState, error) {
	if err := a.requireSession(ctx, sessionID); err != nil {
		return nil, err
	}
	count, cursor, err := a.service.VisitorUnreadCount(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return &VisitorReadState{UnreadCount: count, LastReadMessageID: cursor}, nil
}

// requireSession reuses the §10 #1 session existence check and error
// convention.
func (a *VisitorReadAdapter) requireSession(ctx context.Context, sessionID string) error {
	var session models.Session
	if err := a.db.WithContext(ctx).First(&session, "id = ?", sessionID).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return fmt.Errorf("session not found: %s", sessionID)
		}
		return fmt.Errorf("session lookup failed: %w", err)
	}
	return nil
}
