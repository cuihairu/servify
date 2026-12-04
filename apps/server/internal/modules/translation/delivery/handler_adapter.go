package delivery

import (
	"context"

	translationapp "servify/apps/server/internal/modules/translation/application"

	"servify/apps/server/internal/platform/llm"
)

// HandlerServiceAdapter wraps the translation application as a HandlerService.
type HandlerServiceAdapter struct {
	service *translationapp.Service
}

// Compile-time port satisfaction checks.
var _ HandlerService = (*HandlerServiceAdapter)(nil)

// NewHandlerService builds the contract implementation from the application
// service.
func NewHandlerService(service *translationapp.Service) *HandlerServiceAdapter {
	return &HandlerServiceAdapter{service: service}
}

// NewTranslationHandlerService assembles in one step: LLM provider + outbound
// parameters → contract implementation (for runtime assembly; a nil llm
// degrades the endpoint to 503 instead of failing startup).
func NewTranslationHandlerService(llm llm.LLMProvider, params RuntimeParams) *HandlerServiceAdapter {
	return NewHandlerService(translationapp.NewService(llm, params))
}

// Translate passes through to the application service; a nil adapter
// degrades as not-configured (503 semantics).
func (a *HandlerServiceAdapter) Translate(ctx context.Context, cmd TranslateCommand) (TranslateResult, error) {
	if a == nil || a.service == nil {
		return TranslateResult{}, ErrTranslationUnavailable
	}
	return a.service.Translate(ctx, cmd)
}

// BatchTranslate passes the batch through to the application service; a nil
// adapter degrades the same way as Translate.
func (a *HandlerServiceAdapter) BatchTranslate(ctx context.Context, cmd BatchTranslateCommand) (BatchTranslateResult, error) {
	if a == nil || a.service == nil {
		return BatchTranslateResult{}, ErrTranslationUnavailable
	}
	return a.service.BatchTranslate(ctx, cmd)
}
