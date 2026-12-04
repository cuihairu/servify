// Package delivery is the translation module's delivery-layer contract:
// handlers import only this package and must not touch application/infra (the
// module boundary check follows the same cut as assist/translation's existing
// gates).
package delivery

import (
	"context"

	translationapp "servify/apps/server/internal/modules/translation/application"
)

// Re-exports of the viewer role constants (handlers derive them from the
// authenticated principal and pass them in; request self-reporting is not
// accepted; see domain/application for the value conventions).
const (
	ViewerRoleAgent   = translationapp.ViewerRoleAgent
	ViewerRoleVisitor = translationapp.ViewerRoleVisitor
)

// PreferenceHandlerService is the session language preference service
// contract (Phase 1 cut 1 storage face + cut 3 role dimension): set/query/
// clear the translation target language per (sessionID, viewer) reading
// direction. Unset is expressed as an empty string, not an error. The viewer
// is derived by the server from the authenticated principal (agent principal →
// agent direction; visitor principal → visitor direction + session binding
// check), never self-reported by the requester.
type PreferenceHandlerService interface {
	SetSessionLanguage(ctx context.Context, sessionID, viewer, targetLang string) (string, error)
	GetSessionLanguage(ctx context.Context, sessionID, viewer string) (string, error)
	ClearSessionLanguage(ctx context.Context, sessionID, viewer string) error
}

// Re-exports of the preference-face errors (handlers reference through
// delivery, never importing application).
var (
	ErrTranslationSessionRequired = translationapp.ErrTranslationSessionRequired
	ErrTranslationPrefConflict    = translationapp.ErrTranslationPrefConflict
	ErrTranslationViewerInvalid   = translationapp.ErrTranslationViewerInvalid
)
