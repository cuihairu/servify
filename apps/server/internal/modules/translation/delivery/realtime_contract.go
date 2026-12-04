package delivery

import (
	"context"
)

// SessionTranslation is the translation payload of one conversation message
// (the message-translated frame's Data, docs/realtime-translation-design.md
// §1.4): the translation and the original coexist and the client associates
// by original (the persistence-bypass path carries no message id).
type SessionTranslation struct {
	Original   string `json:"original"`
	Content    string `json:"content"`
	SourceLang string `json:"source_lang"`
	TargetLang string `json:"target_lang"`
}

// SessionPreferenceReader is the session language preference reading face
// (same shape as PreferenceService, satisfied structurally with zero
// adaptation); the viewer is fixed by the RealtimeTranslateService bound at
// assembly time (the hub consumes the agent direction, the agent send entry
// the visitor direction).
type SessionPreferenceReader interface {
	GetSessionLanguage(ctx context.Context, sessionID, viewer string) (string, error)
}

// TranslateInvoker is the translation outbound face (same shape as
// HandlerService: single + batch, satisfied directly by the module facade
// and injected by the assembly layer with zero adaptation).
type TranslateInvoker interface {
	Translate(ctx context.Context, cmd TranslateCommand) (TranslateResult, error)
	BatchTranslate(ctx context.Context, cmd BatchTranslateCommand) (BatchTranslateResult, error)
}

// RealtimeTranslateService is the session message auto-translation contract
// (Phase 1 cut 2, consumed by the hub): translate one already-persisted text
// per the conversation preference. No preference returns (nil, nil) (a silent
// skip, not an error); no configured provider returns
// ErrTranslationUnavailable (also silent, avoiding a warning per message on
// AI-less deployments); all other errors propagate as-is for the caller to
// log a Warn.
type RealtimeTranslateService interface {
	TranslateSessionMessage(ctx context.Context, sessionID, text string) (*SessionTranslation, error)
}
