// Package application provides the application service for real-time chat
// text translation: message-granularity, stateless LLM wrapping (Phase 0, see
// docs/realtime-translation-design.md).
package application

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"servify/apps/server/internal/platform/llm"
)

// Language tag validation: common BCP-47 subset (2-3 letter primary language
// + optional - extensions) or auto.
var langTagPattern = regexp.MustCompile(`^[a-zA-Z]{2,3}(-[a-zA-Z0-9]{1,8})*$`)

const translationSystemPrompt = "You are the real-time translation engine for customer service conversations. " +
	"Translate the given content into the target language. " +
	"Requirements: output only the translation itself, with no explanations, prefixes, quotes, or code blocks; " +
	"keep the source line breaks, lists, and placeholders (e.g. {name}, %s, URLs, emails) untranslated; " +
	"match the tone and politeness of the source; if the source is already in the target language, return it unchanged."

// Service is the chat text translation service. It shares the LLMProvider and
// outbound parameters with first-answer/Copilot and holds no conversation
// state; with llm nil, Translate returns ErrTranslationUnavailable (deployment
// without AI configured degrades the endpoint to 503 instead of failing startup).
type Service struct {
	llm    llm.LLMProvider
	params RuntimeParams
}

// NewService constructs the translation service.
func NewService(llm llm.LLMProvider, params RuntimeParams) *Service {
	return &Service{llm: llm, params: params}
}

// Translate translates a single text: parameter validation → prompt assembly →
// one LLM call. Provider errors propagate as-is (including %w wrapping); the
// handler maps them to 502/504.
func (s *Service) Translate(ctx context.Context, cmd TranslateCommand) (TranslateResult, error) {
	if s == nil || s.llm == nil {
		return TranslateResult{}, ErrTranslationUnavailable
	}
	text := strings.TrimSpace(cmd.Text)
	if text == "" {
		return TranslateResult{}, ErrTranslationTextRequired
	}
	if utf8.RuneCountInString(text) > MaxTextRunes {
		return TranslateResult{}, ErrTranslationTextTooLong
	}
	target := normalizeLang(cmd.TargetLang)
	if target == "" {
		return TranslateResult{}, ErrTranslationTargetRequired
	}
	if !langTagPattern.MatchString(target) {
		return TranslateResult{}, fmt.Errorf("%w: %q", ErrTranslationLangInvalid, cmd.TargetLang)
	}
	source := normalizeLang(cmd.SourceLang)
	if source == "" {
		source = SourceLangAuto
	}
	if source != SourceLangAuto && !langTagPattern.MatchString(source) {
		return TranslateResult{}, fmt.Errorf("%w: %q", ErrTranslationLangInvalid, cmd.SourceLang)
	}

	resp, err := s.llm.Chat(ctx, llm.ChatRequest{
		Model:       s.params.Model,
		Messages:    buildTranslationMessages(text, source, target, cmd.Context),
		Temperature: s.params.Temperature,
		MaxTokens:   s.params.MaxTokens,
		Options:     llm.RequestOptions{TimeoutMs: s.params.TimeoutMs},
	})
	if err != nil {
		return TranslateResult{}, fmt.Errorf("translation chat: %w", err)
	}
	translated := strings.TrimSpace(resp.Content)
	if translated == "" {
		return TranslateResult{}, ErrTranslationEmptyOutput
	}
	return TranslateResult{
		Text:       translated,
		SourceLang: source,
		TargetLang: target,
		Provider:   resp.Provider,
		TokenUsage: resp.TokenUsage,
	}, nil
}

// buildTranslationMessages assembles the translation prompt: the system
// message sets the role and discipline, the user message carries the language
// instruction + optional context (keeps the per-sentence voice pipeline
// coherent; tail-truncated past the window) + the text to translate
// (delimiters prevent injection mixing).
func buildTranslationMessages(text, source, target, context string) []llm.ChatMessage {
	var instruction string
	if source == SourceLangAuto {
		instruction = fmt.Sprintf("Translate the following content into %s.", target)
	} else {
		instruction = fmt.Sprintf("Translate the following content from %s to %s.", source, target)
	}
	user := instruction + "\nContent to translate:\n" + text
	if trimmed := strings.TrimSpace(context); trimmed != "" {
		runes := []rune(trimmed)
		if len(runes) > MaxContextRunes {
			// Tail window: keep only the last 200 runes (semantic continuity is local).
			trimmed = string(runes[len(runes)-MaxContextRunes:])
		}
		user = instruction + "\nConversation context (only to help with continuity; do not translate or output it):\n" +
			trimmed + "\nContent to translate:\n" + text
	}
	return []llm.ChatMessage{
		{Role: "system", Content: translationSystemPrompt},
		{Role: "user", Content: user},
	}
}

// normalizeLang trims whitespace; language tags are lowercased
// (zh-CN → zh-cn) for consistent comparison and echo.
func normalizeLang(lang string) string {
	return strings.ToLower(strings.TrimSpace(lang))
}
