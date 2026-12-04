package delivery

import (
	"context"
	"encoding/json"
	"time"

	conversationapp "servify/apps/server/internal/modules/conversation/application"
	"servify/apps/server/internal/modules/conversation/domain"
	routingapp "servify/apps/server/internal/modules/routing/application"
	ticketapp "servify/apps/server/internal/modules/ticket/application"
	"servify/apps/server/internal/platform/eventbus"
)

// EventBusSubscriber projects service-process events into the
// ConversationEvent ledger (Service Timeline, V1.0 convergence B1,
// docs/v1-convergence-plan.md §3.1). It is a read-only projection and never
// enters business write paths; ticket.* events join the same conversation's
// Timeline via the ticket's SessionID (source conversation, B1-2).
type EventBusSubscriber struct {
	repo conversationapp.ConversationEventRepository
}

func NewEventBusSubscriber(repo conversationapp.ConversationEventRepository) *EventBusSubscriber {
	return &EventBusSubscriber{repo: repo}
}

type timelineProjection struct {
	conversationID func(event eventbus.Event) string
	actorType      string
	summary        string
}

func (s *EventBusSubscriber) Register(bus eventbus.Bus) {
	if bus == nil || s == nil || s.repo == nil {
		return
	}
	registrations := map[string]timelineProjection{
		conversationapp.ConversationCreatedEventName: {
			conversationID: conversationIDFromEvent,
			actorType:      "system",
			summary:        "Conversation created",
		},
		routingapp.RoutingAgentAssignedEventName: {
			conversationID: conversationIDFromRoutingEvent,
			actorType:      "routing",
			summary:        "Agent assigned",
		},
		routingapp.RoutingTransferCompletedEventName: {
			conversationID: conversationIDFromRoutingEvent,
			actorType:      "routing",
			summary:        "Transfer completed",
		},
		ticketapp.TicketCreatedEventName: {
			conversationID: conversationIDFromTicketEvent,
			actorType:      "system",
			summary:        "Ticket created",
		},
		ticketapp.TicketAssignedEventName: {
			conversationID: conversationIDFromTicketEvent,
			actorType:      "system",
			summary:        "Ticket assigned",
		},
		ticketapp.TicketClosedEventName: {
			conversationID: conversationIDFromTicketEvent,
			actorType:      "system",
			summary:        "Ticket closed",
		},
		ticketapp.TicketReopenedEventName: {
			conversationID: conversationIDFromTicketEvent,
			actorType:      "system",
			summary:        "Ticket reopened",
		},
	}
	for name, projection := range registrations {
		eventName := name
		bus.Subscribe(eventName, eventbus.HandlerFunc(func(ctx context.Context, event eventbus.Event) error {
			conversationID := projection.conversationID(event)
			if conversationID == "" {
				return nil
			}
			occurredAt := event.OccurredAt()
			if occurredAt.IsZero() {
				occurredAt = time.Now()
			}
			record := domain.ConversationEvent{
				EventID:        event.ID(),
				ConversationID: conversationID,
				EventType:      eventName,
				ActorType:      projection.actorType,
				Summary:        projection.summary,
				Payload:        encodeEventPayload(event),
				OccurredAt:     occurredAt,
			}
			return s.repo.Append(ctx, record)
		}))
	}
}

// conversationIDFromEvent extracts the conversation ID from a conversation
// module event's aggregate ID ("conversation:<id>").
func conversationIDFromEvent(event eventbus.Event) string {
	return trimAggregatePrefix(event.AggregateID(), "conversation:")
}

// conversationIDFromRoutingEvent extracts the session ID from a routing
// module event's aggregate ID ("routing:<sessionID>").
func conversationIDFromRoutingEvent(event eventbus.Event) string {
	return trimAggregatePrefix(event.AggregateID(), "routing:")
}

// conversationIDFromTicketEvent extracts the source conversation ID from a
// ticket event: the ticket aggregate is ticket:<id> and the conversation
// association comes from the event's SessionID; without a source conversation
// (email-created tickets, etc.) it returns empty and the projection is
// skipped (the Timeline only covers the conversation view).
func conversationIDFromTicketEvent(event eventbus.Event) string {
	ticketEvent, ok := event.(ticketapp.TicketEvent)
	if !ok || ticketEvent.SessionID == nil {
		return ""
	}
	return *ticketEvent.SessionID
}

func trimAggregatePrefix(aggregateID string, prefix string) string {
	if len(aggregateID) > len(prefix) && aggregateID[:len(prefix)] == prefix {
		return aggregateID[len(prefix):]
	}
	return ""
}

// eventPayloadMarshal is a test-injection seam: json.Marshal never fails on
// string/time payloads, so tests replace it to drive the payload encoding
// failure fallback branch.
var eventPayloadMarshal = json.Marshal

func encodeEventPayload(event eventbus.Event) string {
	encoded, err := eventPayloadMarshal(map[string]any{
		"event_id":    event.ID(),
		"occurred_at": event.OccurredAt(),
	})
	if err != nil {
		return ""
	}
	return string(encoded)
}
