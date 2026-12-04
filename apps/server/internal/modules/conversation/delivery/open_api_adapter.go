package delivery

import (
	"context"

	conversationapp "servify/apps/server/internal/modules/conversation/application"
)

// OpenSessionListQuery mirrors conversationapp.OpenSessionListQuery; handlers
// reference it through the delivery contract without importing the
// application layer directly.
type OpenSessionListQuery = conversationapp.OpenSessionListQuery

// OpenConversationReader is the narrow interface for the open API's (X-API-Key
// service principal) read-only capabilities, satisfied by
// conversationapp.Service; write operations are never exposed.
type OpenConversationReader interface {
	ListConversations(ctx context.Context, query OpenSessionListQuery) ([]conversationapp.ConversationDTO, int64, error)
	GetConversation(ctx context.Context, conversationID string) (*conversationapp.ConversationDTO, error)
	ListRecentMessages(ctx context.Context, conversationID string, limit int) ([]conversationapp.ConversationMessageDTO, error)
}

// OpenConversationAdapter adapts conversationapp.Service into the open API's
// read-only surface.
type OpenConversationAdapter struct {
	service *conversationapp.Service
}

var _ OpenConversationReader = (*OpenConversationAdapter)(nil)

func NewOpenConversationAdapter(service *conversationapp.Service) *OpenConversationAdapter {
	return &OpenConversationAdapter{service: service}
}

func (a *OpenConversationAdapter) ListConversations(ctx context.Context, query conversationapp.OpenSessionListQuery) ([]conversationapp.ConversationDTO, int64, error) {
	return a.service.ListConversations(ctx, query)
}

func (a *OpenConversationAdapter) GetConversation(ctx context.Context, conversationID string) (*conversationapp.ConversationDTO, error) {
	return a.service.GetConversation(ctx, conversationID)
}

func (a *OpenConversationAdapter) ListRecentMessages(ctx context.Context, conversationID string, limit int) ([]conversationapp.ConversationMessageDTO, error) {
	return a.service.ListRecentMessages(ctx, conversationID, limit)
}
