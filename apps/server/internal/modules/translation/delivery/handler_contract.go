// Package delivery defines the translation module's contract for the HTTP
// handling layer: handlers depend only on this package (the same convention
// as assist/suggestion and the other modules); application types and sentinel
// errors are re-exported here.
package delivery

import (
	"context"

	translationapp "servify/apps/server/internal/modules/translation/application"
)

// Re-exports of application types (the handlers' single entry).
type (
	// TranslateCommand is the single-text translation command.
	TranslateCommand = translationapp.TranslateCommand
	// TranslateResult is the translation output.
	TranslateResult = translationapp.TranslateResult
	// BatchTranslateCommand is the batch (multi-segment) translation command
	// (Phase 1 wrap-up, historical message annotation).
	BatchTranslateCommand = translationapp.BatchTranslateCommand
	// BatchTranslateResult is the batch translation output (same order and
	// length as the input).
	BatchTranslateResult = translationapp.BatchTranslateResult
	// RuntimeParams are the outbound model parameters (injected by the
	// assembly layer).
	RuntimeParams = translationapp.RuntimeParams
)

// Re-exports of application sentinel errors (handlers map 4xx/5xx from
// these).
var (
	ErrTranslationTextRequired   = translationapp.ErrTranslationTextRequired
	ErrTranslationTextTooLong    = translationapp.ErrTranslationTextTooLong
	ErrTranslationTargetRequired = translationapp.ErrTranslationTargetRequired
	ErrTranslationLangInvalid    = translationapp.ErrTranslationLangInvalid
	ErrTranslationUnavailable    = translationapp.ErrTranslationUnavailable
	ErrTranslationEmptyOutput    = translationapp.ErrTranslationEmptyOutput
	ErrTranslationBatchTooLarge  = translationapp.ErrTranslationBatchTooLarge
)

// HandlerService is the translation service contract (shared by the admin
// agent face and the visitor SDK face).
type HandlerService interface {
	// Translate translates a single chat text; parameter problems return
	// sentinel errors and provider faults propagate as-is (the handler maps
	// 502/504).
	Translate(ctx context.Context, cmd TranslateCommand) (TranslateResult, error)
	// BatchTranslate batch-translates multiple texts (for historical message
	// annotation): one LLM call under the segmented protocol, auto-falling back
	// to per-text on mismatch; results match input order and length, with
	// failed segments empty.
	BatchTranslate(ctx context.Context, cmd BatchTranslateCommand) (BatchTranslateResult, error)
}
