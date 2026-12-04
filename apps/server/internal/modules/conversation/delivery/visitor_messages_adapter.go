// VisitorMessagesAdapter is the narrow contract for pulling visitor
// conversation message increments (M3 mobile SDK companion §10 #1): the only
// message read entry of the unauthenticated REST channel, structurally
// identical to push PushRegistrationService / ticket VisitorTicketService —
// after a mobile SDK reconnects/returns to foreground, a lastMessageId cursor
// pulls the increments missed during the disconnection; merging locally
// accumulates unread by agent/system origin.
package delivery

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"servify/apps/server/internal/models"
	// Canonical package name import (no alias): the VisitorMessagesPage type
	// defined in this file is referenced by handlers-layer swagger annotations,
	// and swag resolves nested field types by canonical name; aliased imports
	// (conversationapp.X) report "cannot find type definition".
	"servify/apps/server/internal/modules/conversation/application"
)

// VisitorMessagesService is the narrow contract for visitor message
// incremental pulls (§10 #1).
type VisitorMessagesService interface {
	ListMessagesAfter(ctx context.Context, sessionID, afterMessageID string, limit int) (*VisitorMessagesPage, error)
}

// VisitorMessagesPage is one page of the incremental pull: ascending messages
// + whether more may exist (when has_more is true, the client continues with
// the last message id).
type VisitorMessagesPage struct {
	Messages []application.ConversationMessageDTO
	HasMore  bool
}

// VisitorMessagesAdapter bridges the handler and the conversation service: the
// conversation must already exist (the row is created when the first message
// persists — PersistTextMessage's Resume miss becomes a Create, not at WS
// handshake); the existence check distinguishes a "conversation gone" from
// "no new messages" (404 vs 200 empty page); has_more is probed with
// limit+1.
type VisitorMessagesAdapter struct {
	service *application.Service
	db      *gorm.DB
}

// NewVisitorMessagesAdapter creates the visitor message adapter.
func NewVisitorMessagesAdapter(service *application.Service, db *gorm.DB) *VisitorMessagesAdapter {
	return &VisitorMessagesAdapter{service: service, db: db}
}

// ListMessagesAfter pulls messages in the session later than the cursor
// (ascending). An empty afterMessageID pulls the full history from the
// conversation head; a non-numeric cursor is rejected contractually (the
// cursor can only come from this endpoint or WS message ids — the client
// never has to construct it).
func (a *VisitorMessagesAdapter) ListMessagesAfter(ctx context.Context, sessionID, afterMessageID string, limit int) (*VisitorMessagesPage, error) {
	var session models.Session
	if err := a.db.WithContext(ctx).First(&session, "id = ?", sessionID).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, fmt.Errorf("session not found: %s", sessionID)
		}
		return nil, fmt.Errorf("session lookup failed: %w", err)
	}

	// limit+1 probes for a next page; this layer's truncation guarantees the
	// returned surface is ≤ limit.
	items, err := a.service.ListMessagesAfter(ctx, sessionID, afterMessageID, limit+1)
	if err != nil {
		return nil, err
	}
	hasMore := false
	if len(items) > limit {
		hasMore = true
		items = items[:limit]
	}
	return &VisitorMessagesPage{Messages: items, HasMore: hasMore}, nil
}
