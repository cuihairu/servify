package application

import (
	"errors"
	"fmt"

	"servify/apps/server/internal/platform/llm"
)

// Translation application-layer errors (the delivery side maps them to HTTP
// statuses; provider faults propagate as-is for the handler to treat as
// 502/504).
var (
	ErrTranslationTextRequired   = errors.New("translation text is required")
	ErrTranslationTextTooLong    = fmt.Errorf("translation text exceeds %d characters", MaxTextRunes)
	ErrTranslationTargetRequired = errors.New("target language is required")
	ErrTranslationLangInvalid    = errors.New("language must be a BCP-47 style tag such as zh-CN or en")
	ErrTranslationUnavailable    = errors.New("translation is not configured")
	ErrTranslationEmptyOutput    = errors.New("translation model returned empty content")
)

// Input cap: a reasonable upper bound for a single chat message translation
// (about 4000 runes); beyond it reject with 400 — long texts belong to batch/
// document translation (later phases) and should not consume the real-time
// path budget.
const MaxTextRunes = 4000

// SourceLangAuto means the source language is auto-detected by the model
// (the TranslateCommand.SourceLang zero value).
const SourceLangAuto = "auto"

// RuntimeParams holds the outbound model parameters shared with first-answer/
// Copilot (injected by the assembly layer from llmfactory).
type RuntimeParams struct {
	Model       string
	Temperature float64
	MaxTokens   int
	TimeoutMs   int
}

// MaxContextRunes caps the context tail window for per-sentence translation
// (design doc §2.2: carry the previous sentence's source+translation tail
// window ≤ 200 runes to control latency and cost; the server tail-truncates
// past the window).
const MaxContextRunes = 200

// TranslateCommand is the single-text translation command. SourceLang
// defaults to auto (detect); Context is optional conversation context (keeps
// the per-sentence voice pipeline coherent, Phase 2 cut 2b) that only feeds
// the prompt, never the output.
type TranslateCommand struct {
	Text       string
	SourceLang string
	TargetLang string
	Context    string
}

// TranslateResult is the translation output; Text is the display-ready
// translation. Provider/TokenUsage are the optional metering face (§3.2 cost
// accounting): empty when the provider returns no usage, and omitempty in the
// REST response keeps the existing shape skippable.
type TranslateResult struct {
	Text       string          `json:"text"`
	SourceLang string          `json:"source_lang"`
	TargetLang string          `json:"target_lang"`
	Provider   string          `json:"provider,omitempty"`
	TokenUsage *llm.TokenUsage `json:"token_usage,omitempty"`
}
