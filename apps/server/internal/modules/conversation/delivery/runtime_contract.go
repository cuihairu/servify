package delivery

import (
	"context"
	"time"

	"gorm.io/gorm"
)

type TransferSession struct {
	ID           string
	CustomerID   uint
	AgentID      *uint
	TicketID     *uint
	Status       string
	Platform     string
	UserName     string
	UserUsername string
}

type RuntimeService interface {
	LoadTransferSession(ctx context.Context, sessionID string) (*TransferSession, error)
	// LockedTransferAgentID locks the session row inside the transaction and
	// reads its agent_id (transfer load deltas are judged from this, not from
	// an earlier out-of-transaction pre-read — concurrent transfers of the same
	// session must not each decrement once against the same stale value).
	// A missing row returns ErrRecordNotFound; an unassigned conversation
	// returns (nil, nil).
	LockedTransferAgentID(ctx context.Context, tx *gorm.DB, sessionID string) (*uint, error)
	SyncTransferAssignment(ctx context.Context, tx *gorm.DB, sessionID string, customerID uint, agentID uint) error
	SyncWaitingAssignment(ctx context.Context, tx *gorm.DB, sessionID string, customerID uint) error
	AppendSystemMessage(ctx context.Context, tx *gorm.DB, sessionID string, content string, createdAt time.Time) error
}
