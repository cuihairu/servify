package delivery

import (
	"context"
	"errors"
	"net/http"

	conversationapp "servify/apps/server/internal/modules/conversation/application"
)

var ErrConversationNotFound = errors.New("conversation not found")

// Re-export DTO types so handlers do not need to import the application layer directly.
type ConversationDTO = conversationapp.ConversationDTO
type ConversationMessageDTO = conversationapp.ConversationMessageDTO

// CloseOptions / ErrOpenTicketsRemain expose the close interception surface
// for handlers (module boundary: handlers import only delivery, never
// application; errors.Is sentinel semantics are preserved via the aliases).
type CloseOptions = conversationapp.CloseOptions

var ErrOpenTicketsRemain = conversationapp.ErrOpenTicketsRemain

// Re-exports of the Transfer error-surface sentinels (same module boundary:
// handlers consume through delivery).
var (
	ErrTransferTargetNotFound    = conversationapp.ErrTransferTargetNotFound
	ErrTransferTargetOutOfScope  = conversationapp.ErrTransferTargetOutOfScope
	ErrTransferTargetUnavailable = conversationapp.ErrTransferTargetUnavailable
	ErrConcurrentTransfer        = conversationapp.ErrConcurrentTransfer
)

// TransferHTTPStatus is the unified mapping from transfer failure surface to
// HTTP status: missing target/conversation → 404, cross-scope → 403,
// unavailable/concurrently taken → 409, everything else → 500 — failures must
// have an explicit result, not a generic error. A nil error is outside the
// contract (callers map only on err != nil).
func TransferHTTPStatus(err error) int {
	switch {
	case errors.Is(err, ErrConversationNotFound),
		errors.Is(err, ErrTransferTargetNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrTransferTargetOutOfScope):
		return http.StatusForbidden
	case errors.Is(err, ErrTransferTargetUnavailable),
		errors.Is(err, ErrConcurrentTransfer):
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}

type HandlerService interface {
	GetConversation(ctx context.Context, sessionID string) (*ConversationDTO, error)
	ListMessages(ctx context.Context, sessionID string, limit int) ([]ConversationMessageDTO, error)
	ListMessagesBefore(ctx context.Context, sessionID string, beforeMessageID string, limit int) ([]ConversationMessageDTO, error)
	SendAgentMessage(ctx context.Context, sessionID string, content string) (*ConversationMessageDTO, error)
	AssignAgent(ctx context.Context, sessionID string, agentID uint) (*ConversationDTO, error)
	Transfer(ctx context.Context, sessionID string, toAgentID uint) (*ConversationDTO, error)
	Close(ctx context.Context, sessionID string) (*ConversationDTO, error)
	CloseWithOptions(ctx context.Context, sessionID string, opts conversationapp.CloseOptions) (*ConversationDTO, error)
}
