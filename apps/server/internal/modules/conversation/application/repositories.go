package application

import (
	"context"

	"servify/apps/server/internal/modules/conversation/domain"
)

// MessageTranslationEntry is the persistence input for one historical
// translation (the cross-page cache writes language keys into
// messages.metadata; see the retained-key contract in
// message_translations.go).
type MessageTranslationEntry struct {
	ConversationID string
	MessageID      string
	Lang           string
	Text           string
}

type ConversationRepository interface {
	CreateConversation(ctx context.Context, conversation *domain.Conversation) error
	GetConversation(ctx context.Context, conversationID string) (*domain.Conversation, error)
	UpdateConversation(ctx context.Context, conversation *domain.Conversation) error
	AppendMessage(ctx context.Context, message *domain.ConversationMessage) error
	ListRecentMessages(ctx context.Context, conversationID string, limit int) ([]domain.ConversationMessage, error)
	ListMessagesBefore(ctx context.Context, conversationID string, beforeMessageID string, limit int) ([]domain.ConversationMessage, error)
	// ListMessagesAfter paginates forward with a monotonic message-ID cursor
	// (visitor incremental catch-up §10 #1): an empty afterMessageID starts at
	// the conversation head; a non-numeric cursor returns an error (the
	// contract rejects explicitly rather than returning a silent empty set).
	ListMessagesAfter(ctx context.Context, conversationID string, afterMessageID string, limit int) ([]domain.ConversationMessage, error)
	// MarkVisitorRead advances the visitor read cursor (§10 #3): the cursor
	// only moves forward; messageID must be a real message of this
	// conversation (invalid/cross-conversation is a contractual rejection).
	MarkVisitorRead(ctx context.Context, conversationID string, messageID string) error
	// VisitorUnreadCount returns the visitor unread count (agent/system-origin
	// messages with IDs greater than the read cursor) and the current cursor
	// (§10 #3, same convention as the SDK D7 client derivation).
	VisitorUnreadCount(ctx context.Context, conversationID string) (int64, string, error)
	// ListSessions is the open API's read-only paginated query (keeps the
	// request scope's tenant/workspace filter).
	ListSessions(ctx context.Context, query OpenSessionListQuery) ([]domain.Conversation, int64, error)
	// SaveMessageTranslations writes the per-language translation cache into
	// message metadata row by row (the persistence side of historical
	// annotation; retained-key contract in message_translations.go):
	// cross-conversation/deleted messages are skipped silently, DB errors
	// propagate.
	SaveMessageTranslations(ctx context.Context, entries []MessageTranslationEntry) error
	// TransferAgentAtomic is the atomic assignment update for transfers
	// (concurrent-transfer gate): agent_id and status are updated together only
	// when the session's current agent still equals expectedAgentID (nil means
	// no agent); returns whether the CAS hit (false = the precondition was
	// changed by a concurrent request).
	TransferAgentAtomic(ctx context.Context, conversationID string, expectedAgentID *uint, newAgentID uint, newStatus domain.ConversationStatus) (bool, error)
}

// OpenSessionListQuery holds the open API's conversation list query params.
type OpenSessionListQuery struct {
	Status   string // domain.ConversationStatus value; empty = all
	Channel  string // channel name (session.platform); empty = all
	Page     int
	PageSize int
}

// ConversationEventRepository persists the conversation's service-process
// event ledger (Service Timeline, V1.0 convergence B1): the event bus
// projection writes, the Timeline reads; it never enters business write
// paths.
type ConversationEventRepository interface {
	Append(ctx context.Context, event domain.ConversationEvent) error
	ListByConversation(ctx context.Context, conversationID string, limit, offset int) ([]domain.ConversationEvent, error)
}
