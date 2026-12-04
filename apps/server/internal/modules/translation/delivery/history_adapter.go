// history_adapter.go is the historical message batch annotation contract
// (Phase 1 wrap-up, docs/realtime-translation-design.md §1.5): the reading-
// direction binding matches RealtimeTranslateService — the workspace history
// face is the agent direction (reading visitor message translations), fixed at
// construction by the assembly layer.
package delivery

import (
	"context"
	"strings"
)

// HistoryTranslation is the batch translation of one history page: Texts
// matches input order and length with failed segments empty (the caller skips
// annotation per segment); TargetLang lets the caller stamp the §4.4
// translation_lang retained key.
type HistoryTranslation struct {
	Texts      []string
	TargetLang string
}

// HistoryTranslateService is the historical message batch translation
// contract: batch-translate the pending texts of one workspace history page
// into the conversation's bound reading-direction preference language.
// TranslateHistory returns (nil, nil) for a conversation without a preference
// (silent skip); ErrTranslationUnavailable when no provider is configured.
type HistoryTranslateService interface {
	// TargetLang returns the preference language of the conversation's bound
	// reading direction (empty string without a preference, a silent skip): the
	// caller first checks the persisted translation cache by language key, and
	// a hit skips the LLM call.
	TargetLang(ctx context.Context, sessionID string) (string, error)
	TranslateHistory(ctx context.Context, sessionID string, texts []string) (*HistoryTranslation, error)
}

// historyTranslateServiceAdapter combines preference reading with the
// translation facade (batch outbound); its nil-safety matches the realtime
// adapter.
type historyTranslateServiceAdapter struct {
	translator TranslateInvoker
	prefs      SessionPreferenceReader
	viewer     string
}

// NewHistoryTranslateService creates the historical batch translation service
// (viewer binds the preference reading direction this instance consumes; the
// workspace history face uses the agent direction).
func NewHistoryTranslateService(translator TranslateInvoker, prefs SessionPreferenceReader, viewer string) HistoryTranslateService {
	return &historyTranslateServiceAdapter{translator: translator, prefs: prefs, viewer: viewer}
}

// TargetLang mirrors the HistoryTranslateService contract: reads the
// preference only, never touches the translation facade.
func (a *historyTranslateServiceAdapter) TargetLang(ctx context.Context, sessionID string) (string, error) {
	if a == nil || a.prefs == nil {
		return "", ErrTranslationUnavailable
	}
	return a.prefs.GetSessionLanguage(ctx, sessionID, a.viewer)
}

// TranslateHistory mirrors the HistoryTranslateService contract.
func (a *historyTranslateServiceAdapter) TranslateHistory(ctx context.Context, sessionID string, texts []string) (*HistoryTranslation, error) {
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
	result, err := a.translator.BatchTranslate(ctx, BatchTranslateCommand{Texts: texts, TargetLang: targetLang})
	if err != nil {
		return nil, err
	}
	return &HistoryTranslation{Texts: result.Texts, TargetLang: result.TargetLang}, nil
}
