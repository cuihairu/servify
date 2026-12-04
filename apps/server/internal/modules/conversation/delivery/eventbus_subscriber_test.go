package delivery

import (
	"context"
	"encoding/json"
	"testing"

	conversationapp "servify/apps/server/internal/modules/conversation/application"
	"servify/apps/server/internal/modules/conversation/domain"
	routingapp "servify/apps/server/internal/modules/routing/application"
	ticketapp "servify/apps/server/internal/modules/ticket/application"
	"servify/apps/server/internal/platform/eventbus"
)

type fakeEventRepo struct {
	appended []domain.ConversationEvent
}

func (f *fakeEventRepo) Append(_ context.Context, event domain.ConversationEvent) error {
	f.appended = append(f.appended, event)
	return nil
}

func (f *fakeEventRepo) ListByConversation(context.Context, string, int, int) ([]domain.ConversationEvent, error) {
	return nil, nil
}

func TestEventBusSubscriber_ProjectsTimelineEvents(t *testing.T) {
	bus := eventbus.NewInMemoryBus()
	repo := &fakeEventRepo{}
	NewEventBusSubscriber(repo).Register(bus)

	ctx := context.Background()
	sessionID := "conv-1"
	_ = bus.Publish(ctx, conversationapp.NewConversationEvent(context.Background(),
		conversationapp.ConversationCreatedEventName, "conv-1", nil))
	_ = bus.Publish(ctx, routingapp.NewRoutingEvent(context.Background(),
		routingapp.RoutingAgentAssignedEventName, "conv-1", nil))
	_ = bus.Publish(ctx, routingapp.NewRoutingEvent(context.Background(),
		routingapp.RoutingTransferCompletedEventName, "conv-1", nil))
	_ = bus.Publish(ctx, ticketapp.NewTicketEvent(ctx, ticketapp.TicketCreatedEventName,
		ticketapp.TicketDTO{ID: 7, SessionID: &sessionID}))
	_ = bus.Publish(ctx, ticketapp.NewTicketEvent(ctx, ticketapp.TicketClosedEventName,
		ticketapp.TicketDTO{ID: 7, SessionID: &sessionID}))

	if len(repo.appended) != 5 {
		t.Fatalf("expected 5 projections, got %d", len(repo.appended))
	}

	byType := map[string]domain.ConversationEvent{}
	for _, e := range repo.appended {
		byType[e.EventType] = e
	}

	created := byType[conversationapp.ConversationCreatedEventName]
	if created.ConversationID != "conv-1" || created.ActorType != "system" || created.Summary != "Conversation created" {
		t.Errorf("created projection wrong: %+v", created)
	}
	assigned := byType[routingapp.RoutingAgentAssignedEventName]
	if assigned.ConversationID != "conv-1" || assigned.ActorType != "routing" || assigned.Summary != "Agent assigned" {
		t.Errorf("assigned projection wrong: %+v", assigned)
	}
	transferred := byType[routingapp.RoutingTransferCompletedEventName]
	if transferred.ConversationID != "conv-1" || transferred.ActorType != "routing" {
		t.Errorf("transfer projection wrong: %+v", transferred)
	}
	ticketCreated := byType[ticketapp.TicketCreatedEventName]
	if ticketCreated.ConversationID != "conv-1" || ticketCreated.Summary != "Ticket created" {
		t.Errorf("ticket created projection wrong: %+v", ticketCreated)
	}
	ticketClosed := byType[ticketapp.TicketClosedEventName]
	if ticketClosed.ConversationID != "conv-1" || ticketClosed.Summary != "Ticket closed" || ticketClosed.ActorType != "system" {
		t.Errorf("ticket closed projection wrong: %+v", ticketClosed)
	}
	if transferred.OccurredAt.IsZero() {
		t.Error("OccurredAt should be populated from the event")
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(transferred.Payload), &payload); err != nil {
		t.Fatalf("payload should be JSON-encodable: %v", err)
	}
	if payload["event_id"] == "" {
		t.Error("payload should archive the original event_id")
	}
}

func TestEventBusSubscriber_TicketWithoutSessionSkipped(t *testing.T) {
	bus := eventbus.NewInMemoryBus()
	repo := &fakeEventRepo{}
	NewEventBusSubscriber(repo).Register(bus)

	// Tickets without a source conversation (email-created, etc.) are not projected into the Timeline.
	_ = bus.Publish(context.Background(), ticketapp.NewTicketEvent(
		context.Background(), ticketapp.TicketCreatedEventName, ticketapp.TicketDTO{ID: 9}))

	if len(repo.appended) != 0 {
		t.Fatalf("expected no projection for session-less ticket, got %d", len(repo.appended))
	}
}

func TestEventBusSubscriber_SkipsUnknownAggregatePrefix(t *testing.T) {
	bus := eventbus.NewInMemoryBus()
	repo := &fakeEventRepo{}
	NewEventBusSubscriber(repo).Register(bus)

	ctx := context.Background()
	// ticket:* / empty-aggregate-ID events must be skipped (ticket projections arrived in B1-2).
	event := routingapp.NewRoutingEvent(context.Background(), routingapp.RoutingAgentAssignedEventName, "conv-9", nil)
	event.EventAggregateID = ""
	_ = bus.Publish(ctx, event)

	if len(repo.appended) != 0 {
		t.Fatalf("expected no projections for foreign aggregate, got %d", len(repo.appended))
	}
}

func TestEventBusSubscriber_IgnoresNilBus(t *testing.T) {
	// Registering on a nil bus must not panic (early assembly path guard).
	NewEventBusSubscriber(&fakeEventRepo{}).Register(nil)
}

func TestTrimAggregatePrefix(t *testing.T) {
	cases := map[string]string{
		"conversation:conv-1": "conv-1",
		"routing:conv-1":      "",
		"conversation:":       "",
		"":                    "",
		"ticket:t-1":          "",
		"conversationX:conv":  "",
	}
	for input, want := range cases {
		if got := trimAggregatePrefix(input, "conversation:"); got != want {
			t.Errorf("trimAggregatePrefix(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestSubscriberRegistrationsTimelineAssertion(t *testing.T) {
	// Regression guard: registered EventTypes must equal the event names; the Timeline display groups by EventType.
	bus := eventbus.NewInMemoryBus()
	repo := &fakeEventRepo{}
	NewEventBusSubscriber(repo).Register(bus)
	_ = bus.Publish(context.Background(), conversationapp.NewConversationEvent(context.Background(),
		conversationapp.ConversationCreatedEventName, "conv-1", nil))
	if len(repo.appended) == 0 {
		t.Fatal("expected projection")
	}
	if repo.appended[0].EventType != conversationapp.ConversationCreatedEventName {
		t.Errorf("EventType should equal event name, got %q", repo.appended[0].EventType)
	}
}
