package application

import (
	"context"
	"fmt"
	"time"

	platformauth "servify/apps/server/internal/platform/auth"
	"servify/apps/server/internal/platform/eventbus"
)

const (
	ConversationCreatedEventName         = "conversation.created"
	ConversationMessageReceivedEventName = "conversation.message_received"
	ConversationClosedEventName          = "conversation.closed"
)

type ConversationEvent struct {
	eventbus.BaseEvent
	ConversationID string
	Payload        interface{}
}

// NewConversationEvent stamps the event tenant from the auth ctx, the same
// source the repository writes use (infra repos also persist tenant_id via
// TenantIDFromContext); system workers without a tenant ctx leave it empty,
// matching the persistence convention for that case.
func NewConversationEvent(ctx context.Context, name string, conversationID string, payload interface{}) ConversationEvent {
	return ConversationEvent{
		BaseEvent: eventbus.BaseEvent{
			EventID:          fmt.Sprintf("%s-%s-%d", name, conversationID, time.Now().UnixNano()),
			EventName:        name,
			EventOccurredAt:  time.Now(),
			EventTenantID:    platformauth.TenantIDFromContext(ctx),
			EventAggregateID: fmt.Sprintf("conversation:%s", conversationID),
		},
		ConversationID: conversationID,
		Payload:        payload,
	}
}

type EventPublisher interface {
	Publish(ctx context.Context, event eventbus.Event) error
}
