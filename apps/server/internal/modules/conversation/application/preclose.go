package application

import (
	"context"
	"errors"
)

// OpenTicketChecker is a local narrow interface onto the ticket module's
// query surface (dependency inversion: conversation depends only on this
// package's interface; the assembly layer injects
// ticket/application.QueryService — the same injection convention as repo/
// publisher). SessionID shares the namespace with conversation.ID (sessions
// table ID).
type OpenTicketChecker interface {
	CountOpenBySession(ctx context.Context, sessionID string) (int64, []uint, error)
}

// ErrOpenTicketsRemain: closing is intercepted while the conversation still
// has unfinished tickets (open/assigned/in_progress). Callers can
// errors.Is-match it; retry with AllowOpenTickets=true for an explicit
// downgrade.
var ErrOpenTicketsRemain = errors.New("open tickets remain for conversation")
