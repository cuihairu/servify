package delivery

import (
	"context"

	translationapp "servify/apps/server/internal/modules/translation/application"
)

// preferenceHandlerServiceAdapter adapts the preference application service
// to the handler contract (structurally like the Translate face's
// HandlerServiceAdapter: nil-safe — returns ErrTranslationUnavailable when not
// assembled; the assembly layer guarantees the endpoint stays unregistered).
type preferenceHandlerServiceAdapter struct {
	inner *translationapp.PreferenceService
}

// NewPreferenceHandlerService constructs the preference delivery adapter.
func NewPreferenceHandlerService(inner *translationapp.PreferenceService) PreferenceHandlerService {
	return &preferenceHandlerServiceAdapter{inner: inner}
}

func (a *preferenceHandlerServiceAdapter) SetSessionLanguage(ctx context.Context, sessionID, viewer, targetLang string) (string, error) {
	if a == nil || a.inner == nil {
		return "", translationapp.ErrTranslationUnavailable
	}
	return a.inner.SetSessionLanguage(ctx, sessionID, viewer, targetLang)
}

func (a *preferenceHandlerServiceAdapter) GetSessionLanguage(ctx context.Context, sessionID, viewer string) (string, error) {
	if a == nil || a.inner == nil {
		return "", translationapp.ErrTranslationUnavailable
	}
	return a.inner.GetSessionLanguage(ctx, sessionID, viewer)
}

func (a *preferenceHandlerServiceAdapter) ClearSessionLanguage(ctx context.Context, sessionID, viewer string) error {
	if a == nil || a.inner == nil {
		return translationapp.ErrTranslationUnavailable
	}
	return a.inner.ClearSessionLanguage(ctx, sessionID, viewer)
}
