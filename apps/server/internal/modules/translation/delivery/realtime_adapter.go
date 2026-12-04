package delivery

import (
	"context"
	"strings"

	translationapp "servify/apps/server/internal/modules/translation/application"
)

// realtimeTranslateServiceAdapter combines preference reading with the
// translation facade: it first checks the preference of the reading direction
// (viewer) bound at assembly time (no preference is a silent skip), then uses
// the same translation service / outbound parameters as the Phase 0 translate
// endpoint. When inner is not assembled (nil facade or nil preferences), it
// uniformly degrades to ErrTranslationUnavailable and callers skip
// silently.
type realtimeTranslateServiceAdapter struct {
	translator TranslateInvoker
	prefs      SessionPreferenceReader
	viewer     string
}

// NewRealtimeTranslateService creates the auto-translation service (the viewer
// binds the preference reading direction this instance consumes: the hub uses
// the agent direction, the agent send entry the visitor direction); its
// nil-safety matches the preference adapter.
func NewRealtimeTranslateService(translator TranslateInvoker, prefs SessionPreferenceReader, viewer string) RealtimeTranslateService {
	return &realtimeTranslateServiceAdapter{translator: translator, prefs: prefs, viewer: viewer}
}

// TranslateSessionMessage mirrors the RealtimeTranslateService contract.
func (a *realtimeTranslateServiceAdapter) TranslateSessionMessage(ctx context.Context, sessionID, text string) (*SessionTranslation, error) {
	if a == nil || a.translator == nil || a.prefs == nil {
		return nil, ErrTranslationUnavailable
	}
	targetLang, err := a.prefs.GetSessionLanguage(ctx, sessionID, a.viewer)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(targetLang) == "" {
		return nil, nil
	}
	result, err := a.translator.Translate(ctx, translationapp.TranslateCommand{
		Text:       text,
		TargetLang: targetLang,
	})
	if err != nil {
		return nil, err
	}
	return &SessionTranslation{
		Original:   text,
		Content:    result.Text,
		SourceLang: result.SourceLang,
		TargetLang: result.TargetLang,
	}, nil
}
