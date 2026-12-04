package domain

import "time"

type ConversationStatus string

const (
	ConversationStatusActive       ConversationStatus = "active"
	ConversationStatusWaitingHuman ConversationStatus = "waiting_human"
	ConversationStatusTransferred  ConversationStatus = "transferred"
	ConversationStatusClosed       ConversationStatus = "closed"
)

type ParticipantRole string

const (
	ParticipantRoleCustomer ParticipantRole = "customer"
	ParticipantRoleAgent    ParticipantRole = "agent"
	ParticipantRoleAI       ParticipantRole = "ai"
	ParticipantRoleSystem   ParticipantRole = "system"
)

type MessageKind string

const (
	MessageKindText   MessageKind = "text"
	MessageKindSystem MessageKind = "system"
)

type ChannelBinding struct {
	Channel     string
	ExternalID  string
	SessionID   string
	WorkspaceID string
	Protocol    string
	ProtocolRef string
}

type Participant struct {
	ID          string
	UserID      *uint
	Role        ParticipantRole
	DisplayName string
}

type Conversation struct {
	ID            string
	CustomerID    *uint
	Status        ConversationStatus
	Subject       string
	Channel       ChannelBinding
	Participants  []Participant
	StartedAt     time.Time
	LastMessageAt *time.Time
	EndedAt       *time.Time
}

type ConversationMessage struct {
	ID             string
	ConversationID string
	Sender         ParticipantRole
	Kind           MessageKind
	Content        string
	Metadata       map[string]string
	CreatedAt      time.Time
}

// ConversationEvent is the conversation's service-process event ledger
// (Service Timeline, V1.0 convergence B1, docs/v1-convergence-plan.md §3.1):
// written as a projection of conversation.* / routing.* / ticket.* events on
// the event bus, consumed read-only, never entering business write paths.
// ActorType values: system | customer | agent | ai | routing.
type ConversationEvent struct {
	ID             uint
	EventID        string
	ConversationID string
	EventType      string
	ActorType      string
	ActorID        string
	Summary        string
	// Payload archives the original event as JSON for debugging/replay only;
	// Timeline display uses
	// EventType + Summary。
	Payload    string
	OccurredAt time.Time
}
