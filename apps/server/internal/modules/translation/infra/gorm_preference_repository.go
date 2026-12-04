// Package infra provides the translation module's GORM persistence (pg/sqlite
// dual track). Read/write faces tighten by the ctx's tenant/workspace (the
// same convention as assist/macro and other modules): an empty scope = no
// filtering (compatible with local dev / legacy paths); a cross-scope hit and
// a miss share the same semantics (existence is not disclosed).
package infra

import (
	"context"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	translationapp "servify/apps/server/internal/modules/translation/application"
	translationdomain "servify/apps/server/internal/modules/translation/domain"
	platformauth "servify/apps/server/internal/platform/auth"
)

// GormPreferenceRepository is the session translation language preference
// repository (at most one row per (session, viewer_role) combination).
type GormPreferenceRepository struct {
	db *gorm.DB
}

// NewGormPreferenceRepository constructs the preference repository.
func NewGormPreferenceRepository(db *gorm.DB) *GormPreferenceRepository {
	return &GormPreferenceRepository{db: db}
}

// applyScopeFilter tightens the preference query by the request scope.
func applyScopeFilter(tx *gorm.DB, ctx context.Context) *gorm.DB {
	if tenantID := platformauth.TenantIDFromContext(ctx); tenantID != "" {
		tx = tx.Where("tenant_id = ?", tenantID)
	}
	if workspaceID := platformauth.WorkspaceIDFromContext(ctx); workspaceID != "" {
		tx = tx.Where("workspace_id = ?", workspaceID)
	}
	return tx
}

// UpsertPreference upserts the target language by (session, viewer role). It
// first does a scoped read: on a hit it updates the row in place (preserving
// id/created_at and not touching other tenants' rows); on a miss it does a
// Create with OnConflict DoNothing (portable across the pg/sqlite dialects,
// no reliance on driver-translated unique-conflict errors), then re-reads
// scoped: a row still invisible = owned by another scope (a cross-tenant hit
// on the unique index) and a conflict error is returned; a visible row =
// concurrently created in this scope, so one language overwrite follows.
func (r *GormPreferenceRepository) UpsertPreference(ctx context.Context, pref *translationdomain.TranslationLanguagePreference) error {
	existing, err := r.GetPreference(ctx, pref.ConversationSessionID, pref.ViewerRole)
	if err != nil {
		return err
	}
	if existing != nil {
		return r.db.WithContext(ctx).Model(existing).
			Updates(map[string]interface{}{"target_lang": pref.TargetLang}).Error
	}
	if err := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "conversation_session_id"},
			{Name: "viewer_role"},
		},
		DoNothing: true,
	}).Create(pref).Error; err != nil {
		return err
	}
	raced, err := r.GetPreference(ctx, pref.ConversationSessionID, pref.ViewerRole)
	if err != nil {
		return err
	}
	if raced == nil {
		return translationapp.ErrTranslationPrefConflict
	}
	if raced.TargetLang != pref.TargetLang {
		return r.db.WithContext(ctx).Model(raced).
			Updates(map[string]interface{}{"target_lang": pref.TargetLang}).Error
	}
	return nil
}

// GetPreference returns the preference for the session's given reading
// direction; no preference returns (nil, nil) (not an error).
func (r *GormPreferenceRepository) GetPreference(ctx context.Context, sessionID, viewerRole string) (*translationdomain.TranslationLanguagePreference, error) {
	var pref translationdomain.TranslationLanguagePreference
	err := applyScopeFilter(r.db.WithContext(ctx), ctx).
		Where("conversation_session_id = ? AND viewer_role = ?", sessionID, viewerRole).
		First(&pref).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &pref, nil
}

// DeletePreference deletes the preference for the session's given reading
// direction (idempotent: a missing row also succeeds; existence is not
// disclosed).
func (r *GormPreferenceRepository) DeletePreference(ctx context.Context, sessionID, viewerRole string) error {
	return applyScopeFilter(r.db.WithContext(ctx), ctx).
		Where("conversation_session_id = ? AND viewer_role = ?", sessionID, viewerRole).
		Delete(&translationdomain.TranslationLanguagePreference{}).Error
}
