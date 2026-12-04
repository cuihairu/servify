package application

import (
	"context"
	"fmt"
	"strings"
	"time"

	"servify/apps/server/internal/modules/conversation/domain"
	routingapp "servify/apps/server/internal/modules/routing/application"
	svcmetrics "servify/apps/server/internal/observability/metrics"
	platformauth "servify/apps/server/internal/platform/auth"
)

type Service struct {
	repo              ConversationRepository
	publisher         EventPublisher
	now               func() time.Time
	metrics           *svcmetrics.BusinessMetrics
	openTickets       OpenTicketChecker
	transferValidator TransferTargetValidator
}

func NewService(repo ConversationRepository, publisher EventPublisher) *Service {
	return &Service{
		repo:      repo,
		publisher: publisher,
		now:       time.Now,
	}
}

// AttachBusinessMetrics injects process-level business metrics (nil-safe, chainable).
// Counts conversations_created_total{tenant_id, channel} after a conversation is created.
func (s *Service) AttachBusinessMetrics(m *svcmetrics.BusinessMetrics) *Service {
	if s == nil {
		return s
	}
	s.metrics = m
	return s
}

// AttachOpenTicketChecker injects the open-ticket lookup (nil-safe, chainable).
// Without it Close does not intercept — existing assembly paths
// (conversation self-contained scenarios) keep their behavior; with it Close
// runs the open-ticket check first (v1-convergence-plan §7.1).
func (s *Service) AttachOpenTicketChecker(checker OpenTicketChecker) *Service {
	if s == nil {
		return s
	}
	s.openTickets = checker
	return s
}

// AttachTransferTargetValidator injects transfer target validation (nil-safe, chainable).
// Without it Transfer skips target validation (historical behavior).
func (s *Service) AttachTransferTargetValidator(validator TransferTargetValidator) *Service {
	if s == nil {
		return s
	}
	s.transferValidator = validator
	return s
}

func (s *Service) CreateConversation(ctx context.Context, cmd CreateConversationCommand) (*ConversationDTO, error) {
	if strings.TrimSpace(cmd.ConversationID) == "" {
		return nil, fmt.Errorf("conversation_id required")
	}
	now := s.now()
	conversation := &domain.Conversation{
		ID:           cmd.ConversationID,
		CustomerID:   cmd.CustomerID,
		Status:       domain.ConversationStatusActive,
		Subject:      strings.TrimSpace(cmd.Subject),
		Channel:      cmd.Channel,
		Participants: append([]domain.Participant(nil), cmd.Participants...),
		StartedAt:    now,
	}
	if err := s.repo.CreateConversation(ctx, conversation); err != nil {
		return nil, err
	}
	// Tenant attribution (todo 196): read the tenant from the trusted scope
	// (stamped by auth ctx, same source as event stamping/repository columns);
	// a missing scope falls back to default per an explicit policy (single-
	// tenant fallback), instead of unconditionally recording default. Channel
	// label bounding is in boundedChannelLabel.
	tenantID := platformauth.TenantIDFromContext(ctx)
	if tenantID == "" {
		tenantID = "default"
	}
	s.metrics.RecordConversationCreated(tenantID, boundedChannelLabel(cmd.Channel.Channel))
	s.publish(ctx, ConversationCreatedEventName, conversation.ID, MapConversation(*conversation))
	dto := MapConversation(*conversation)
	return &dto, nil
}

func (s *Service) ResumeConversation(ctx context.Context, query ResumeConversationQuery) (*ConversationDTO, error) {
	if strings.TrimSpace(query.ConversationID) == "" {
		return nil, fmt.Errorf("conversation_id required")
	}
	conversation, err := s.repo.GetConversation(ctx, query.ConversationID)
	if err != nil {
		return nil, err
	}
	dto := MapConversation(*conversation)
	return &dto, nil
}

func (s *Service) GetConversation(ctx context.Context, conversationID string) (*ConversationDTO, error) {
	return s.ResumeConversation(ctx, ResumeConversationQuery{ConversationID: conversationID})
}

// ListConversations is the read-only paginated query for the open API
// (passes the scope filter through).
func (s *Service) ListConversations(ctx context.Context, query OpenSessionListQuery) ([]ConversationDTO, int64, error) {
	items, total, err := s.repo.ListSessions(ctx, query)
	if err != nil {
		return nil, 0, err
	}
	out := make([]ConversationDTO, 0, len(items))
	for _, item := range items {
		out = append(out, MapConversation(item))
	}
	return out, total, nil
}

func (s *Service) ListRecentMessages(ctx context.Context, conversationID string, limit int) ([]ConversationMessageDTO, error) {
	if strings.TrimSpace(conversationID) == "" {
		return nil, fmt.Errorf("conversation_id required")
	}
	if limit <= 0 {
		limit = 10
	}
	items, err := s.repo.ListRecentMessages(ctx, conversationID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]ConversationMessageDTO, 0, len(items))
	for _, item := range items {
		out = append(out, MapMessage(item))
	}
	return out, nil
}

func (s *Service) ListMessagesBefore(ctx context.Context, conversationID string, beforeMessageID string, limit int) ([]ConversationMessageDTO, error) {
	if strings.TrimSpace(conversationID) == "" {
		return nil, fmt.Errorf("conversation_id required")
	}
	if limit <= 0 {
		limit = 50
	}
	items, err := s.repo.ListMessagesBefore(ctx, conversationID, beforeMessageID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]ConversationMessageDTO, 0, len(items))
	for _, item := range items {
		out = append(out, MapMessage(item))
	}
	return out, nil
}

// ListMessagesAfter is the visitor incremental catch-up (§10 #1): paginate
// forward with a monotonic message-ID cursor; the ascending delta and the
// "possibly more" flag are assembled by the delivery layer via limit+1 probing.
func (s *Service) ListMessagesAfter(ctx context.Context, conversationID string, afterMessageID string, limit int) ([]ConversationMessageDTO, error) {
	if strings.TrimSpace(conversationID) == "" {
		return nil, fmt.Errorf("conversation_id required")
	}
	if limit <= 0 {
		limit = 50
	}
	items, err := s.repo.ListMessagesAfter(ctx, conversationID, afterMessageID, limit)
	if err != nil {
		return nil, err
	}
	out := make([]ConversationMessageDTO, 0, len(items))
	for _, item := range items {
		out = append(out, MapMessage(item))
	}
	return out, nil
}

// SaveTranslations persists historical annotated translations (the cross-page
// cache writes language keys into messages.metadata; retained-key contract in
// message_translations.go): passes through to the repository; storage errors
// propagate so the caller can silently fall back — translation is an
// enhancement and must never break history loading.
func (s *Service) SaveTranslations(ctx context.Context, entries []MessageTranslationEntry) error {
	if len(entries) == 0 {
		return nil
	}
	return s.repo.SaveMessageTranslations(ctx, entries)
}

// MarkVisitorRead advances the visitor read cursor (§10 #3): passes through
// the repository cursor semantics (the message must exist in this conversation
// and the cursor only moves forward); input guards match the other visitor-
// facing methods in this file.
func (s *Service) MarkVisitorRead(ctx context.Context, conversationID string, messageID string) error {
	if strings.TrimSpace(conversationID) == "" {
		return fmt.Errorf("conversation_id required")
	}
	if strings.TrimSpace(messageID) == "" {
		return fmt.Errorf("message_id required")
	}
	return s.repo.MarkVisitorRead(ctx, conversationID, messageID)
}

// VisitorUnreadCount returns the visitor unread count and the current read
// cursor (§10 #3).
func (s *Service) VisitorUnreadCount(ctx context.Context, conversationID string) (int64, string, error) {
	if strings.TrimSpace(conversationID) == "" {
		return 0, "", fmt.Errorf("conversation_id required")
	}
	return s.repo.VisitorUnreadCount(ctx, conversationID)
}

func (s *Service) AssignAgent(ctx context.Context, conversationID string, agentID uint) (*ConversationDTO, error) {
	if strings.TrimSpace(conversationID) == "" {
		return nil, fmt.Errorf("conversation_id required")
	}
	conv, err := s.repo.GetConversation(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	// Add or replace agent participant
	found := false
	for i, p := range conv.Participants {
		if p.Role == domain.ParticipantRoleAgent {
			conv.Participants[i].UserID = &agentID
			conv.Participants[i].ID = fmt.Sprintf("agent:%d", agentID)
			found = true
			break
		}
	}
	if !found {
		conv.Participants = append(conv.Participants, domain.Participant{
			ID:     fmt.Sprintf("agent:%d", agentID),
			UserID: &agentID,
			Role:   domain.ParticipantRoleAgent,
		})
	}
	conv.Status = domain.ConversationStatusActive
	if err := s.repo.UpdateConversation(ctx, conv); err != nil {
		return nil, err
	}
	// Unified assignment event publish path (V1.0 B2 gate): direct assign/takeover
	// also publishes routing.agent_assigned (aggregate "routing:<sessionID>");
	// the Timeline projection consumes by event name.
	s.publishRouting(ctx, routingapp.RoutingAgentAssignedEventName, conversationID, map[string]interface{}{
		"conversation_id": conversationID,
		"agent_id":        agentID,
		"assigned_via":    "conversation.assign_agent",
	})
	dto := MapConversation(*conv)
	return &dto, nil
}

func (s *Service) Transfer(ctx context.Context, conversationID string, toAgentID uint) (*ConversationDTO, error) {
	if strings.TrimSpace(conversationID) == "" {
		return nil, fmt.Errorf("conversation_id required")
	}
	// Target validation (V1.0 transfer concurrency & target validation gate):
	// the target agent must exist, belong to the same scope, and be accepting.
	// Validation failures return sentinel errors so the delivery layer maps an
	// explicit result instead of a 500.
	if s.transferValidator != nil {
		if err := s.transferValidator.ValidateTransferTarget(ctx, toAgentID,
			platformauth.TenantIDFromContext(ctx), platformauth.WorkspaceIDFromContext(ctx)); err != nil {
			return nil, err
		}
	}
	conv, err := s.repo.GetConversation(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	// Concurrent transfers update the assignment with an atomic CAS: agent_id
	// and status are updated together only when the session's current agent
	// still equals the read value. Concurrent conflicts return
	// ErrConcurrentTransfer (an explicit result), avoiding last-write-wins where
	// the loser's system message disagrees with the actual assignment.
	expectedAgentID := conversationAgentUserID(conv)
	transferred, err := s.repo.TransferAgentAtomic(ctx, conversationID, expectedAgentID, toAgentID,
		domain.ConversationStatusTransferred)
	if err != nil {
		return nil, err
	}
	if !transferred {
		return nil, ErrConcurrentTransfer
	}
	// After a CAS hit the persisted result is determined (agent_id=toAgentID +
	// transferred); apply the same change to the read snapshot to assemble the
	// return DTO without another read.
	applyTransferToSnapshot(conv, toAgentID)
	// Emit system event for transfer (errors are no longer silently dropped:
	// failures propagate so the caller gets an explicit result and the visitor
	// side never misses the transfer system message).
	if _, err := s.ingestMessage(ctx, conversationID, "", domain.ParticipantRoleSystem, domain.MessageKindSystem,
		fmt.Sprintf("Session transferred to agent #%d", toAgentID), nil); err != nil {
		return nil, fmt.Errorf("record transfer system message: %w", err)
	}
	// Unified assignment event publish path (V1.0 B2 gate): reassignment
	// publishes routing.transfer_completed, matching routing.Service.AssignAgent's
	// publish convention.
	s.publishRouting(ctx, routingapp.RoutingTransferCompletedEventName, conversationID, map[string]interface{}{
		"conversation_id": conversationID,
		"to_agent_id":     toAgentID,
		"transferred_via": "conversation.transfer",
	})
	dto := MapConversation(*conv)
	return &dto, nil
}

// applyTransferToSnapshot applies the determined transfer result (target
// agent + transferred status) to the read conversation snapshot: replace or
// append the agent participant and set the status to transferred. Called only
// after a CAS hit, field-for-field matching the repository's atomic update.
func applyTransferToSnapshot(conv *domain.Conversation, toAgentID uint) {
	agentID := toAgentID
	found := false
	for i, p := range conv.Participants {
		if p.Role == domain.ParticipantRoleAgent {
			conv.Participants[i].UserID = &agentID
			conv.Participants[i].ID = fmt.Sprintf("agent:%d", toAgentID)
			found = true
			break
		}
	}
	if !found {
		conv.Participants = append(conv.Participants, domain.Participant{
			ID:     fmt.Sprintf("agent:%d", toAgentID),
			UserID: &agentID,
			Role:   domain.ParticipantRoleAgent,
		})
	}
	conv.Status = domain.ConversationStatusTransferred
}

// conversationAgentUserID returns the UserID of the conversation's current
// agent participant; nil when no agent participates (used as the expected
// precondition of the atomic CAS). The caller guarantees conv is non-nil
// (GetConversation error paths return earlier).
func conversationAgentUserID(conv *domain.Conversation) *uint {
	for _, p := range conv.Participants {
		if p.Role == domain.ParticipantRoleAgent && p.UserID != nil {
			userID := *p.UserID
			return &userID
		}
	}
	return nil
}

func (s *Service) Close(ctx context.Context, conversationID string) (*ConversationDTO, error) {
	return s.CloseWithOptions(ctx, conversationID, CloseOptions{})
}

// CloseWithOptions closes the conversation: by default the open-ticket check
// runs first (when the checker is injected) — if open/assigned/in_progress
// tickets remain it is rejected with the ticket numbers; finish those tickets
// first or explicitly downgrade with AllowOpenTickets=true
// (v1-convergence-plan §7.1). On success a conversation.closed event is
// published (forced marks whether the downgrade path was taken).
func (s *Service) CloseWithOptions(ctx context.Context, conversationID string, opts CloseOptions) (*ConversationDTO, error) {
	if strings.TrimSpace(conversationID) == "" {
		return nil, fmt.Errorf("conversation_id required")
	}
	conv, err := s.repo.GetConversation(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	if !opts.AllowOpenTickets && s.openTickets != nil {
		open, ids, err := s.openTickets.CountOpenBySession(ctx, conversationID)
		if err != nil {
			return nil, fmt.Errorf("check open tickets: %w", err)
		}
		if open > 0 {
			return nil, fmt.Errorf("%w: %d unresolved (ids %v): resolve them first or retry with allow_open_tickets", ErrOpenTicketsRemain, open, ids)
		}
	}
	now := s.now()
	conv.Status = domain.ConversationStatusClosed
	conv.EndedAt = &now
	if err := s.repo.UpdateConversation(ctx, conv); err != nil {
		return nil, err
	}
	// Emit system event for close
	_, _ = s.ingestMessage(ctx, conversationID, "", domain.ParticipantRoleSystem, domain.MessageKindSystem,
		"Session ended", nil)
	s.publish(ctx, ConversationClosedEventName, conversationID, map[string]interface{}{
		"conversation_id": conversationID,
		"ended_at":        now,
		"forced":          opts.AllowOpenTickets,
	})
	dto := MapConversation(*conv)
	return &dto, nil
}

func (s *Service) IngestTextMessage(ctx context.Context, cmd IngestTextMessageCommand) (*ConversationMessageDTO, error) {
	return s.ingestMessage(ctx, cmd.ConversationID, cmd.MessageID, cmd.Sender, domain.MessageKindText, cmd.Content, cmd.Metadata)
}

func (s *Service) IngestSystemEvent(ctx context.Context, cmd IngestSystemEventCommand) (*ConversationMessageDTO, error) {
	return s.ingestMessage(ctx, cmd.ConversationID, cmd.MessageID, domain.ParticipantRoleSystem, domain.MessageKindSystem, cmd.Content, cmd.Metadata)
}

func (s *Service) ingestMessage(
	ctx context.Context,
	conversationID string,
	messageID string,
	sender domain.ParticipantRole,
	kind domain.MessageKind,
	content string,
	metadata map[string]string,
) (*ConversationMessageDTO, error) {
	if strings.TrimSpace(conversationID) == "" {
		return nil, fmt.Errorf("conversation_id required")
	}
	if strings.TrimSpace(content) == "" {
		return nil, fmt.Errorf("content required")
	}
	conversation, err := s.repo.GetConversation(ctx, conversationID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	message := &domain.ConversationMessage{
		ID:             strings.TrimSpace(messageID),
		ConversationID: conversationID,
		Sender:         sender,
		Kind:           kind,
		Content:        strings.TrimSpace(content),
		Metadata:       cloneMetadata(metadata),
		CreatedAt:      now,
	}
	if message.ID == "" {
		message.ID = fmt.Sprintf("%s-%d", conversationID, now.UnixNano())
	}
	if err := s.repo.AppendMessage(ctx, message); err != nil {
		return nil, err
	}
	conversation.LastMessageAt = &now
	if err := s.repo.UpdateConversation(ctx, conversation); err != nil {
		return nil, err
	}
	s.publish(ctx, ConversationMessageReceivedEventName, conversationID, MapMessage(*message))
	dto := MapMessage(*message)
	return &dto, nil
}

func (s *Service) publish(ctx context.Context, name string, conversationID string, payload interface{}) {
	if s.publisher == nil {
		return
	}
	_ = s.publisher.Publish(ctx, NewConversationEvent(ctx, name, conversationID, payload))
}

// publishRouting publishes assignment-type events in the routing module's
// event shape: the aggregate is "routing:<sessionID>", consistent with
// routing.Service.AssignAgent's publishing and EventBusSubscriber's
// conversationIDFromRoutingEvent extraction (V1.0 B2 gate unified assignment
// event path). A missing publisher or a publish failure never blocks the main
// flow (same policy as s.publish).
func (s *Service) publishRouting(ctx context.Context, name string, sessionID string, payload interface{}) {
	if s.publisher == nil {
		return
	}
	_ = s.publisher.Publish(ctx, routingapp.NewRoutingEvent(ctx, name, sessionID, payload))
}

func cloneMetadata(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// boundedChannelLabel bounds channel metric labels to the known channel set
// (web/wechat/whatsapp/voice/telegram/email, case-normalized; empty falls to
// web, matching the repository's Platform default). Unknown free-form strings
// collapse into other so clients cannot blow up Prometheus label cardinality.
// Only metric labels are bounded; the raw channel value persisted with the
// conversation is unaffected.
func boundedChannelLabel(channel string) string {
	switch normalized := strings.ToLower(strings.TrimSpace(channel)); normalized {
	case "", "web":
		return "web"
	case "wechat", "whatsapp", "voice", "telegram", "email":
		return normalized
	default:
		return "other"
	}
}
