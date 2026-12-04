package application

import (
	"context"
	"errors"
)

// Transfer target validation sentinels: the delivery layer maps them to
// explicit results (404/403/409) so an invalid target never degrades into a
// generic 500. Compare with errors.Is.
var (
	// ErrTransferTargetNotFound: the target agent does not exist.
	ErrTransferTargetNotFound = errors.New("transfer target agent not found")
	// ErrTransferTargetOutOfScope: the target agent is not in the same
	// tenant/workspace as the conversation.
	ErrTransferTargetOutOfScope = errors.New("transfer target agent is outside the conversation scope")
	// ErrTransferTargetUnavailable: the target agent is not accepting
	// (offline).
	ErrTransferTargetUnavailable = errors.New("transfer target agent is not available")
	// ErrConcurrentTransfer: concurrent transfer conflict — the conversation's
	// current agent was changed by a concurrent request, so this transfer's
	// expected precondition no longer holds.
	ErrConcurrentTransfer = errors.New("concurrent transfer conflict: conversation changed")
)

// TransferTargetValidator validates the transfer target agent (a
// precondition of conversation assignment): the target must exist, belong to
// the given tenant/workspace scope, and be accepting. Implementations are
// called before the conversation assignment update; failures return errors
// with sentinel semantics.
type TransferTargetValidator interface {
	ValidateTransferTarget(ctx context.Context, agentID uint, tenantID, workspaceID string) error
}
