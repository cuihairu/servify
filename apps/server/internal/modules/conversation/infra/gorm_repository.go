package infra

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"servify/apps/server/internal/models"
	conversationapp "servify/apps/server/internal/modules/conversation/application"
	"servify/apps/server/internal/modules/conversation/domain"
	platformauth "servify/apps/server/internal/platform/auth"
)

type GormRepository struct {
	db *gorm.DB
}

func NewGormRepository(db *gorm.DB) *GormRepository {
	return &GormRepository{db: db}
}

func (r *GormRepository) CreateConversation(ctx context.Context, conversation *domain.Conversation) error {
	if conversation == nil {
		return fmt.Errorf("conversation required")
	}

	model := mapConversationModel(*conversation)
	applyConversationScopeFields(ctx, &model)
	if err := r.db.WithContext(ctx).Create(&model).Error; err != nil {
		return err
	}
	*conversation = mapConversation(model)
	return nil
}

func (r *GormRepository) GetConversation(ctx context.Context, conversationID string) (*domain.Conversation, error) {
	var model models.Session
	err := applyConversationScope(r.db.WithContext(ctx), ctx).
		Preload("User").
		Preload("Agent").
		First(&model, "id = ?", conversationID).Error
	if err != nil {
		return nil, err
	}
	result := mapConversation(model)
	return &result, nil
}

func (r *GormRepository) UpdateConversation(ctx context.Context, conversation *domain.Conversation) error {
	if conversation == nil {
		return fmt.Errorf("conversation required")
	}

	updates := map[string]interface{}{
		"status":     mapConversationStatusToSessionStatus(conversation.Status),
		"updated_at": conversation.StartedAt,
	}
	if conversation.CustomerID != nil {
		updates["user_id"] = *conversation.CustomerID
	}
	if conversation.LastMessageAt != nil {
		updates["updated_at"] = *conversation.LastMessageAt
	}
	if conversation.EndedAt != nil {
		updates["ended_at"] = conversation.EndedAt
		updates["updated_at"] = *conversation.EndedAt
	}
	if conversation.Channel.Channel != "" {
		updates["platform"] = conversation.Channel.Channel
	}
	if agentID := resolveConversationAgentID(conversation.Participants); agentID != nil {
		updates["agent_id"] = *agentID
	} else if hasExplicitAgentParticipant(conversation.Participants) {
		updates["agent_id"] = nil
	}

	return applyConversationScope(r.db.WithContext(ctx).Model(&models.Session{}), ctx).Where("id = ?", conversation.ID).Updates(updates).Error
}

// TransferAgentAtomic is the atomic assignment update for transfers: the
// UPDATE carries a CAS predicate (agent_id still equals the expected value; a
// nil expectation requires IS NULL) and only a hit changes
// agent_id/status/updated_at. A hit is judged via RowsAffected — the loser of
// a concurrent transfer gets false instead of a silent last-write-wins.
// Request scope filtering (applyConversationScope) still applies, so
// cross-tenant conversations cannot be transferred.
func (r *GormRepository) TransferAgentAtomic(ctx context.Context, conversationID string, expectedAgentID *uint, newAgentID uint, newStatus domain.ConversationStatus) (bool, error) {
	q := applyConversationScope(r.db.WithContext(ctx).Model(&models.Session{}), ctx).
		Where("id = ?", conversationID)
	if expectedAgentID == nil {
		q = q.Where("agent_id IS NULL")
	} else {
		q = q.Where("agent_id = ?", *expectedAgentID)
	}
	result := q.Updates(map[string]interface{}{
		"agent_id":   newAgentID,
		"status":     mapConversationStatusToSessionStatus(newStatus),
		"updated_at": time.Now(),
	})
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

func (r *GormRepository) AppendMessage(ctx context.Context, message *domain.ConversationMessage) error {
	if message == nil {
		return fmt.Errorf("message required")
	}

	model := mapMessageModel(*message)
	applyMessageScopeFields(ctx, &model)
	if err := r.db.WithContext(ctx).Create(&model).Error; err != nil {
		return err
	}
	*message = mapMessage(model)
	return nil
}

func (r *GormRepository) ListRecentMessages(ctx context.Context, conversationID string, limit int) ([]domain.ConversationMessage, error) {
	if limit <= 0 {
		limit = 10
	}
	var items []models.Message
	if err := applyConversationScope(r.db.WithContext(ctx), ctx).
		Where("session_id = ?", conversationID).
		Order("created_at DESC").
		Limit(limit).
		Find(&items).Error; err != nil {
		return nil, err
	}
	out := make([]domain.ConversationMessage, 0, len(items))
	for _, item := range items {
		out = append(out, mapMessage(item))
	}
	return out, nil
}

func (r *GormRepository) ListMessagesBefore(ctx context.Context, conversationID string, beforeMessageID string, limit int) ([]domain.ConversationMessage, error) {
	if limit <= 0 {
		limit = 50
	}
	q := applyConversationScope(r.db.WithContext(ctx), ctx).
		Where("session_id = ?", conversationID)
	if beforeMessageID != "" {
		var pivot models.Message
		if err := applyConversationScope(r.db.WithContext(ctx), ctx).
			Where("session_id = ?", conversationID).
			Where("id = ?", beforeMessageID).
			First(&pivot).Error; err != nil {
			return nil, err
		}
		q = q.Where("created_at < ?", pivot.CreatedAt)
	}
	var items []models.Message
	if err := q.Order("created_at DESC").
		Limit(limit).
		Find(&items).Error; err != nil {
		return nil, err
	}
	out := make([]domain.ConversationMessage, 0, len(items))
	for _, item := range items {
		out = append(out, mapMessage(item))
	}
	return out, nil
}

// ListMessagesAfter paginates forward with a monotonic message-ID cursor
// (visitor incremental catch-up §10 #1): the auto-increment primary key
// guarantees strict append order (messages sharing a created_at second would
// otherwise reorder and miss rows); an empty cursor starts at the
// conversation head; a non-numeric cursor is rejected contractually (client
// cursors may only come from this endpoint / WS message ids).
func (r *GormRepository) ListMessagesAfter(ctx context.Context, conversationID string, afterMessageID string, limit int) ([]domain.ConversationMessage, error) {
	if limit <= 0 {
		limit = 50
	}
	var afterID int64
	if afterMessageID != "" {
		parsed, err := strconv.ParseInt(strings.TrimSpace(afterMessageID), 10, 64)
		if err != nil || parsed < 0 {
			return nil, fmt.Errorf("invalid message cursor: %s", afterMessageID)
		}
		afterID = parsed
	}
	var items []models.Message
	if err := applyConversationScope(r.db.WithContext(ctx), ctx).
		Where("session_id = ?", conversationID).
		Where("id > ?", afterID).
		Order("id ASC").
		Limit(limit).
		Find(&items).Error; err != nil {
		return nil, err
	}
	out := make([]domain.ConversationMessage, 0, len(items))
	for _, item := range items {
		out = append(out, mapMessage(item))
	}
	return out, nil
}

// MarkVisitorRead advances the visitor read cursor (§10 #3): messageID must
// be a real message of this conversation (missing or belonging to another
// conversation is rejected contractually); the UPDATE condition
// `visitor_read_message_id < ?` guarantees the cursor only moves forward
// (late, out-of-order read reports never regress it).
func (r *GormRepository) MarkVisitorRead(ctx context.Context, conversationID string, messageID string) error {
	var pivot models.Message
	if err := r.db.WithContext(ctx).
		Where("session_id = ?", conversationID).
		First(&pivot, "id = ?", messageID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("invalid message cursor: %s", messageID)
		}
		return err
	}
	return applyConversationScope(r.db.WithContext(ctx).Model(&models.Session{}), ctx).
		Where("id = ?", conversationID).
		Where("visitor_read_message_id < ?", pivot.ID).
		UpdateColumn("visitor_read_message_id", pivot.ID).Error
}

// VisitorUnreadCount returns the visitor unread count and the current read
// cursor (§10 #3), matching the SDK D7 client derivation: only agent/system-
// origin messages with IDs greater than the cursor count (customer uplink and
// AI first answers don't: the former is the visitor's own message, the latter
// streams and renders immediately on the client, hence already read).
func (r *GormRepository) VisitorUnreadCount(ctx context.Context, conversationID string) (int64, string, error) {
	var session models.Session
	if err := r.db.WithContext(ctx).First(&session, "id = ?", conversationID).Error; err != nil {
		return 0, "", err
	}
	var count int64
	if err := applyConversationScope(r.db.WithContext(ctx).Model(&models.Message{}), ctx).
		Where("session_id = ?", conversationID).
		Where("id > ?", session.VisitorReadMessageID).
		Where("sender IN ?", []string{"agent", "system"}).
		Count(&count).Error; err != nil {
		return 0, "", err
	}
	return count, strconv.FormatInt(session.VisitorReadMessageID, 10), nil
}

// ListSessions is the open API's read-only paginated query; the request
// scope (tenant/workspace) filter applies.
func (r *GormRepository) ListSessions(ctx context.Context, query conversationapp.OpenSessionListQuery) ([]domain.Conversation, int64, error) {
	if query.Page <= 0 {
		query.Page = 1
	}
	if query.PageSize <= 0 {
		query.PageSize = 20
	}
	if query.PageSize > 100 {
		query.PageSize = 100
	}
	q := applyConversationScope(r.db.WithContext(ctx).Model(&models.Session{}), ctx)
	if query.Status != "" {
		q = q.Where("status = ?", mapConversationStatusToSessionStatus(domain.ConversationStatus(strings.ToLower(strings.TrimSpace(query.Status)))))
	}
	if query.Channel != "" {
		q = q.Where("platform = ?", strings.TrimSpace(query.Channel))
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []models.Session
	if err := q.Order("created_at DESC").
		Limit(query.PageSize).
		Offset((query.Page - 1) * query.PageSize).
		Find(&items).Error; err != nil {
		return nil, 0, err
	}
	out := make([]domain.Conversation, 0, len(items))
	for _, item := range items {
		out = append(out, mapConversation(item))
	}
	return out, total, nil
}

func mapConversation(model models.Session) domain.Conversation {
	participants := make([]domain.Participant, 0, 2)
	if model.UserID != 0 {
		name := firstNonEmpty(model.User.Name, model.User.Username)
		participants = append(participants, domain.Participant{
			ID:          fmt.Sprintf("user:%d", model.UserID),
			UserID:      &model.UserID,
			Role:        domain.ParticipantRoleCustomer,
			DisplayName: name,
		})
	}
	if model.AgentID != nil {
		agentID := *model.AgentID
		name := ""
		if model.Agent != nil {
			name = firstNonEmpty(model.Agent.Name, model.Agent.Username)
		}
		participants = append(participants, domain.Participant{
			ID:          fmt.Sprintf("agent:%d", agentID),
			UserID:      &agentID,
			Role:        domain.ParticipantRoleAgent,
			DisplayName: name,
		})
	}

	var lastMessageAt *time.Time
	if !model.UpdatedAt.IsZero() {
		t := model.UpdatedAt
		lastMessageAt = &t
	}

	var endedAt *time.Time
	if model.EndedAt != nil {
		t := *model.EndedAt
		endedAt = &t
	}

	var customerID *uint
	if model.UserID != 0 {
		customerID = &model.UserID
	}

	return domain.Conversation{
		ID:         model.ID,
		CustomerID: customerID,
		Status:     mapSessionStatusToConversationStatus(model.Status),
		Channel: domain.ChannelBinding{
			Channel:   model.Platform,
			SessionID: model.ID,
		},
		Participants:  participants,
		StartedAt:     model.StartedAt,
		LastMessageAt: lastMessageAt,
		EndedAt:       endedAt,
	}
}

func mapConversationModel(conversation domain.Conversation) models.Session {
	model := models.Session{
		ID:        conversation.ID,
		Status:    mapConversationStatusToSessionStatus(conversation.Status),
		Platform:  firstNonEmpty(conversation.Channel.Channel, "web"),
		StartedAt: conversation.StartedAt,
		UpdatedAt: conversation.StartedAt,
	}
	if conversation.CustomerID != nil {
		model.UserID = *conversation.CustomerID
	}
	if agentID := resolveConversationAgentID(conversation.Participants); agentID != nil {
		model.AgentID = agentID
	}
	if conversation.EndedAt != nil {
		model.EndedAt = conversation.EndedAt
		model.UpdatedAt = *conversation.EndedAt
	}
	if conversation.LastMessageAt != nil {
		model.UpdatedAt = *conversation.LastMessageAt
	}
	return model
}

func applyConversationScope(db *gorm.DB, ctx context.Context) *gorm.DB {
	tenantID := platformauth.TenantIDFromContext(ctx)
	workspaceID := platformauth.WorkspaceIDFromContext(ctx)
	if tenantID != "" {
		db = db.Where("tenant_id = ?", tenantID)
	}
	if workspaceID != "" {
		db = db.Where("workspace_id = ?", workspaceID)
	}
	return db
}

func applyConversationScopeFields(ctx context.Context, model *models.Session) {
	if model == nil {
		return
	}
	if tenantID := platformauth.TenantIDFromContext(ctx); tenantID != "" {
		model.TenantID = tenantID
	}
	if workspaceID := platformauth.WorkspaceIDFromContext(ctx); workspaceID != "" {
		model.WorkspaceID = workspaceID
	}
}

func applyMessageScopeFields(ctx context.Context, model *models.Message) {
	if model == nil {
		return
	}
	if tenantID := platformauth.TenantIDFromContext(ctx); tenantID != "" {
		model.TenantID = tenantID
	}
	if workspaceID := platformauth.WorkspaceIDFromContext(ctx); workspaceID != "" {
		model.WorkspaceID = workspaceID
	}
}

func mapMessage(model models.Message) domain.ConversationMessage {
	return domain.ConversationMessage{
		ID:             fmt.Sprintf("%d", model.ID),
		ConversationID: model.SessionID,
		Sender:         mapMessageSender(model.Sender),
		Kind:           mapMessageKind(model.Type),
		Content:        model.Content,
		Metadata:       decodeMessageMetadata(model.Metadata),
		CreatedAt:      model.CreatedAt,
	}
}

func mapMessageModel(message domain.ConversationMessage) models.Message {
	model := models.Message{
		SessionID: message.ConversationID,
		Content:   message.Content,
		Type:      mapMessageKindToModel(message.Kind),
		Sender:    mapParticipantRoleToSender(message.Sender),
		Metadata:  encodeMessageMetadata(message.Metadata),
		CreatedAt: message.CreatedAt,
	}
	if userID := resolveMessageUserID(message); userID != 0 {
		model.UserID = userID
	}
	return model
}

// decodeMessageMetadata parses the messages.metadata JSON text column into a
// string map; empty string / malformed JSON always count as no metadata
// (enhancement capability, silent degradation). Read-modify-write of the
// translation cache retained key goes through
// application.MergeMessageTranslations; this function only handles the
// generic column↔domain round trip.
func decodeMessageMetadata(raw string) map[string]string {
	if raw == "" {
		return nil
	}
	decoded := map[string]string{}
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		return nil
	}
	return decoded
}

// encodeMessageMetadata serializes a string map into the messages.metadata
// column; an empty map persists as an empty string (not "{}", keeping the
// column in its plain no-extension form).
func encodeMessageMetadata(meta map[string]string) string {
	if len(meta) == 0 {
		return ""
	}
	// map[string]string has no channel/func/cyclic forms, so json.Marshal
	// never fails — the error branch is unreachable, and a dead empty-string
	// fallback would leave a permanently missing coverage block, so no dead
	// code is written.
	encoded, _ := json.Marshal(meta)
	return string(encoded)
}

// SaveMessageTranslations persists historical translations into message
// metadata row by row (retained-key contract in
// application/message_translations.go): existing language keys keep their old
// value; non-numeric message IDs, empty languages, and empty translations are
// skipped contractually; cross-conversation/deleted messages are skipped
// silently (history loading stays unaffected); DB errors propagate.
func (r *GormRepository) SaveMessageTranslations(ctx context.Context, entries []conversationapp.MessageTranslationEntry) error {
	for _, entry := range entries {
		id, err := strconv.ParseUint(strings.TrimSpace(entry.MessageID), 10, 64)
		if err != nil || id == 0 || strings.TrimSpace(entry.Lang) == "" || strings.TrimSpace(entry.Text) == "" {
			continue
		}
		lang, text := strings.TrimSpace(entry.Lang), entry.Text
		q := applyConversationScope(r.db.WithContext(ctx).Model(&models.Message{}), ctx).
			Where("id = ? AND session_id = ?", id, entry.ConversationID)
		var model models.Message
		if err := q.Take(&model).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				continue
			}
			return err
		}
		merged := conversationapp.MergeMessageTranslations(decodeMessageMetadata(model.Metadata), lang, text)
		if err := applyConversationScope(r.db.WithContext(ctx).Model(&models.Message{}), ctx).
			Where("id = ? AND session_id = ?", id, entry.ConversationID).
			UpdateColumn("metadata", encodeMessageMetadata(merged)).Error; err != nil {
			return err
		}
	}
	return nil
}

func mapSessionStatusToConversationStatus(status string) domain.ConversationStatus {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "ended":
		return domain.ConversationStatusClosed
	case "transferred":
		return domain.ConversationStatusTransferred
	case "waiting_human":
		return domain.ConversationStatusWaitingHuman
	default:
		return domain.ConversationStatusActive
	}
}

func mapConversationStatusToSessionStatus(status domain.ConversationStatus) string {
	switch status {
	case domain.ConversationStatusClosed:
		return "ended"
	case domain.ConversationStatusTransferred:
		return "transferred"
	case domain.ConversationStatusWaitingHuman:
		return "waiting_human"
	default:
		return "active"
	}
}

func mapMessageSender(sender string) domain.ParticipantRole {
	switch strings.ToLower(strings.TrimSpace(sender)) {
	case "agent":
		return domain.ParticipantRoleAgent
	case "ai":
		return domain.ParticipantRoleAI
	case "system":
		return domain.ParticipantRoleSystem
	default:
		return domain.ParticipantRoleCustomer
	}
}

func mapParticipantRoleToSender(role domain.ParticipantRole) string {
	switch role {
	case domain.ParticipantRoleAgent:
		return "agent"
	case domain.ParticipantRoleAI:
		return "ai"
	case domain.ParticipantRoleSystem:
		return "system"
	default:
		return "user"
	}
}

func mapMessageKind(kind string) domain.MessageKind {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "system":
		return domain.MessageKindSystem
	default:
		return domain.MessageKindText
	}
}

func mapMessageKindToModel(kind domain.MessageKind) string {
	switch kind {
	case domain.MessageKindSystem:
		return "system"
	default:
		return "text"
	}
}

func resolveConversationAgentID(items []domain.Participant) *uint {
	for _, item := range items {
		if item.Role == domain.ParticipantRoleAgent && item.UserID != nil {
			return item.UserID
		}
	}
	return nil
}

func hasExplicitAgentParticipant(items []domain.Participant) bool {
	for _, item := range items {
		if item.Role == domain.ParticipantRoleAgent {
			return true
		}
	}
	return false
}

// resolveMessageUserID resolves the owning user from a message. Currently a
// stub (always 0); the package-level var seam lets tests inject a non-zero
// value to cover mapMessageModel's assignment branch.
var resolveMessageUserID = func(message domain.ConversationMessage) uint {
	return 0
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
