// Package domain holds the translation module's persisted models (shared by
// both the pg versioned migrations and the sqlite AutoMigrate tracks; the pg
// tables live in bootstrap/migrations/000015 and the viewer-role dimension in
// 000016).
package domain

import "time"

// Viewer roles for translation preferences: each reading direction of a
// session keeps its own preference row — the agent role is the target language
// the agent reads translations in (visitor → agent direction); the visitor
// role is the target language the visitor reads translations in (agent →
// visitor direction).
const (
	ViewerRoleAgent   = "agent"
	ViewerRoleVisitor = "visitor"
)

// TranslationLanguagePreference is the per-session translation language
// preference (docs/realtime-translation-design.md Phase 1): at most one row
// per (conversation_session_id, viewer_role); target_lang is the language
// messages in that direction are auto-translated into (a common BCP-47
// subset, lowercased). After a message is persisted, the hub / agent send
// path translates asynchronously per this preference and broadcasts the
// message-translated frame.
type TranslationLanguagePreference struct {
	ID                    uint      `gorm:"primaryKey" json:"id"`
	TenantID              string    `gorm:"index:idx_translation_prefs_scope" json:"tenant_id"`
	WorkspaceID           string    `gorm:"index:idx_translation_prefs_scope" json:"workspace_id"`
	ConversationSessionID string    `gorm:"uniqueIndex:idx_translation_prefs_session_viewer" json:"conversation_session_id"`
	ViewerRole            string    `gorm:"uniqueIndex:idx_translation_prefs_session_viewer;not null;default:'agent'" json:"viewer_role"`
	TargetLang            string    `json:"target_lang"`
	CreatedAt             time.Time `json:"created_at"`
	UpdatedAt             time.Time `json:"updated_at"`
}
