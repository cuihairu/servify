package bootstrap

import (
	"servify/apps/server/internal/models"
	aidomain "servify/apps/server/internal/modules/ai/domain"
	assistdomain "servify/apps/server/internal/modules/assist/domain"
	automationdomain "servify/apps/server/internal/modules/automation/domain"
	knowledgedomain "servify/apps/server/internal/modules/knowledge/domain"
	qualitydomain "servify/apps/server/internal/modules/quality/domain"
	translationdomain "servify/apps/server/internal/modules/translation/domain"
	voiceinfra "servify/apps/server/internal/modules/voice/infra"
	webhookdomain "servify/apps/server/internal/modules/webhook/domain"
	"servify/apps/server/internal/platform/channel"

	"gorm.io/gorm"
)

// MigrationModels returns the canonical model migration list.
func MigrationModels() []interface{} {
	return []interface{}{
		&models.User{},
		&models.UserAuthSession{},
		&models.RevokedToken{},
		&models.Customer{},
		&models.Agent{},
		&models.Session{},
		&models.Message{},
		&models.TransferRecord{},
		&models.RoutingAssignment{}, // V1.0 convergence B2-1: routing assignment scoring audit (table routing_assignments)
		&models.WaitingRecord{},
		&models.Ticket{},
		&models.TicketComment{},
		&models.TicketFile{},
		&models.TicketStatus{},
		&models.CustomField{},
		&models.TicketCustomFieldValue{},
		&knowledgedomain.KnowledgeDoc{},
		&knowledgedomain.KnowledgeBase{},
		&knowledgedomain.KnowledgeChunk{},
		&knowledgedomain.KnowledgeIndexJob{},
		&knowledgedomain.KnowledgeSource{}, // V1.0 convergence B3-1a: knowledge source registry (table knowledge_sources)
		&aidomain.AIAnswer{},               // V1.0 convergence B3-1b: AI first-answer persistence (table ai_answers)
		&aidomain.AnswerFeedback{},         // V1.0 convergence B3-1b: AI answer feedback (table answer_feedbacks, corrected in 000019)
		&models.WebRTCConnection{},
		&models.DailyStats{},
		&models.SLAConfig{},
		&models.SLAViolation{},
		&models.CustomerSatisfaction{},
		&models.SatisfactionSurvey{},
		&models.AppIntegration{},
		&models.ShiftSchedule{},
		&automationdomain.AutomationTrigger{},
		&automationdomain.AutomationRun{},
		&models.Macro{},
		&models.TenantConfig{},
		&models.WorkspaceConfig{},
		&models.AuditLog{},
		&voiceinfra.VoiceCall{},
		&voiceinfra.VoiceRecording{},
		&voiceinfra.VoiceTranscript{},
		&webhookdomain.WebhookEndpoint{},
		&webhookdomain.WebhookDelivery{},
		&models.APIKey{},
		&qualitydomain.QualityReview{},
		&models.AgentGroup{},
		&models.AgentGroupMember{},
		&assistdomain.RemoteAssistSession{},
		&assistdomain.RemoteAssistAnnotation{},
		&automationdomain.AutomationTimer{},
		&models.UserRecoveryCode{},
		&models.SuggestionExposureLog{},
		&models.PushToken{},
		&translationdomain.TranslationLanguagePreference{},
		&models.TicketOutbox{},
		// Atomic placeholder for first-admin bootstrap (000035): one fixed id=1 row, the anchor serializing admin bootstrap
		&models.AuthBootstrapClaim{},
		// V1.0 convergence B1: session service-process event log (Service Timeline)
		&models.ConversationEvent{},
		&channel.ChatConnectorInbox{},        // chat platform integration Phase 1 inbox (table chat_connector_inboxes, 000027)
		&channel.ChatConnectorCapability{},   // chat platform integration Phase 1 capability snapshot (table chat_connector_capabilities, 000028)
		&channel.ChatConnectorCursor{},       // chat platform integration Phase 1 cursor/ACK state (table chat_connector_cursors, 000028)
		&channel.ChatConnectorInstallation{}, // chat platform integration installation mapping store (table chat_connector_installations, 000029)
	}
}

// AutoMigrate runs the canonical model set through GORM AutoMigrate.
//
// FROZEN: this is the legacy escape hatch (SERVIFY_AUTO_MIGRATE=on, sqlite
// databases and cmd/migrate -auto-migrate only). PostgreSQL databases are
// managed by versioned SQL migrations (see migrate_runner.go /
// migrations/000001_init.up.sql). Do not add new schema changes here — write
// the next numbered migration instead. The historical AddColumn patches below
// are already part of the baseline.
func AutoMigrate(db *gorm.DB) error {
	return db.AutoMigrate(MigrationModels()...)
}

// CreateIndexes applies additional runtime indexes used by the app.
func CreateIndexes(db *gorm.DB) error {
	statements := []string{
		"CREATE INDEX IF NOT EXISTS idx_messages_session_created ON messages(session_id, created_at)",
		"CREATE INDEX IF NOT EXISTS idx_tickets_status_created ON tickets(status, created_at)",
		"CREATE INDEX IF NOT EXISTS idx_tickets_agent_status ON tickets(agent_id, status)",
		"CREATE INDEX IF NOT EXISTS idx_tickets_customer_created ON tickets(customer_id, created_at)",
		"CREATE INDEX IF NOT EXISTS idx_sessions_user_created ON sessions(user_id, created_at)",
		"CREATE INDEX IF NOT EXISTS idx_user_auth_sessions_user_status ON user_auth_sessions(user_id, status, updated_at)",
		"CREATE INDEX IF NOT EXISTS idx_revoked_tokens_jti_revoked ON revoked_tokens(jti, revoked_at)",
		"CREATE INDEX IF NOT EXISTS idx_revoked_tokens_expires_at ON revoked_tokens(expires_at)",
		"CREATE INDEX IF NOT EXISTS idx_sessions_agent_status ON sessions(agent_id, status)",
		"CREATE INDEX IF NOT EXISTS idx_customers_priority ON customers(priority)",
		"CREATE INDEX IF NOT EXISTS idx_customers_source ON customers(source)",
		"CREATE INDEX IF NOT EXISTS idx_customers_industry ON customers(industry)",
		"CREATE INDEX IF NOT EXISTS idx_agents_status ON agents(status)",
		"CREATE INDEX IF NOT EXISTS idx_agents_department ON agents(department)",
		"CREATE INDEX IF NOT EXISTS idx_daily_stats_date ON daily_stats(date)",
	}
	for _, stmt := range statements {
		if err := db.Exec(stmt).Error; err != nil {
			return err
		}
	}
	return nil
}
