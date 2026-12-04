package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"servify/apps/server/internal/modules/translation/domain"
	platformauth "servify/apps/server/internal/platform/auth"
)

// Preference-face errors (the delivery side maps them to HTTP statuses). An
// unset preference is not an error — GetSessionLanguage expresses "unset" as
// an empty string.
var (
	ErrTranslationSessionRequired = errors.New("conversation session id is required")
	ErrTranslationPrefConflict    = errors.New("translation language preference belongs to another scope")
	ErrTranslationViewerInvalid   = errors.New("viewer role must be agent or visitor")
)

// Viewer role constants (domain owns the values; the application side
// re-exports them for service-face references).
const (
	ViewerRoleAgent   = domain.ViewerRoleAgent
	ViewerRoleVisitor = domain.ViewerRoleVisitor
)

// normalizeViewerRole normalizes the viewer role; an unknown role returns an
// empty string for the caller to reject.
func normalizeViewerRole(viewer string) string {
	switch strings.ToLower(strings.TrimSpace(viewer)) {
	case domain.ViewerRoleAgent:
		return domain.ViewerRoleAgent
	case domain.ViewerRoleVisitor:
		return domain.ViewerRoleVisitor
	default:
		return ""
	}
}

// PreferenceStore is the persistence contract for session language
// preferences (infra provides the GORM implementation on both pg/sqlite). The
// implementation derives tenant ownership from the ctx itself (same convention
// as the assist repository); a cross-scope hit has the same semantics as not
// existing (no existence echo).
type PreferenceStore interface {
	UpsertPreference(ctx context.Context, pref *domain.TranslationLanguagePreference) error
	GetPreference(ctx context.Context, sessionID, viewerRole string) (*domain.TranslationLanguagePreference, error)
	DeletePreference(ctx context.Context, sessionID, viewerRole string) error
}

// PreferenceService is the session language preference service: each of the
// two reading directions of one conversation gets its own preference — the
// agent role is the target language for agents reading translations (visitor →
// agent direction, consumed by the hub after persisting), and the visitor role
// is the target language for visitors reading translations (agent → visitor
// direction, consumed at the agent's send entry) (Phase 1 cut 1 storage face,
// cut 3 role dimension).
type PreferenceService struct {
	store PreferenceStore
}

// NewPreferenceService constructs the preference service.
func NewPreferenceService(store PreferenceStore) *PreferenceService {
	return &PreferenceService{store: store}
}

// SetSessionLanguage upserts the target language of the given reading
// direction (validation matches Translate: common BCP-47 subset, lowercased).
// Tenant/workspace come from the authenticated ctx, never self-reported by the
// requester; the viewer role is derived by the server from the authenticated
// principal and likewise cannot be self-reported.
func (s *PreferenceService) SetSessionLanguage(ctx context.Context, sessionID, viewer, targetLang string) (string, error) {
	if s == nil || s.store == nil {
		return "", ErrTranslationUnavailable
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return "", ErrTranslationSessionRequired
	}
	role := normalizeViewerRole(viewer)
	if role == "" {
		return "", ErrTranslationViewerInvalid
	}
	lang := normalizeLang(targetLang)
	if lang == "" {
		return "", ErrTranslationTargetRequired
	}
	if !langTagPattern.MatchString(lang) {
		return "", fmt.Errorf("%w: %q", ErrTranslationLangInvalid, targetLang)
	}
	pref := &domain.TranslationLanguagePreference{
		TenantID:              platformauth.TenantIDFromContext(ctx),
		WorkspaceID:           platformauth.WorkspaceIDFromContext(ctx),
		ConversationSessionID: sessionID,
		ViewerRole:            role,
		TargetLang:            lang,
		UpdatedAt:             time.Now(),
	}
	if err := s.store.UpsertPreference(ctx, pref); err != nil {
		return "", err
	}
	return pref.TargetLang, nil
}

// GetSessionLanguage returns the current target language of the given reading
// direction; unset returns an empty string (not an error). The preference
// table is decoupled from the conversation table: setting a preference before
// the first message is legal.
func (s *PreferenceService) GetSessionLanguage(ctx context.Context, sessionID, viewer string) (string, error) {
	if s == nil || s.store == nil {
		return "", ErrTranslationUnavailable
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return "", ErrTranslationSessionRequired
	}
	role := normalizeViewerRole(viewer)
	if role == "" {
		return "", ErrTranslationViewerInvalid
	}
	pref, err := s.store.GetPreference(ctx, sessionID, role)
	if err != nil {
		return "", err
	}
	if pref == nil {
		return "", nil
	}
	return pref.TargetLang, nil
}

// ClearSessionLanguage clears the preference of the given reading direction
// (idempotent: succeeds even with no preference).
func (s *PreferenceService) ClearSessionLanguage(ctx context.Context, sessionID, viewer string) error {
	if s == nil || s.store == nil {
		return ErrTranslationUnavailable
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return ErrTranslationSessionRequired
	}
	role := normalizeViewerRole(viewer)
	if role == "" {
		return ErrTranslationViewerInvalid
	}
	return s.store.DeletePreference(ctx, sessionID, role)
}
