// batch.go batch sub-segment translation for historical messages (Phase 1
// wrap-up, docs/realtime-translation-design.md §1.5): multiple texts are
// merged into one LLM call (a numbered-segment protocol) and fall back to
// per-text Translate automatically on a parse mismatch — batching only
// optimizes cost/latency and never changes Phase 0's single-text semantics or
// failure surface.
package application

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"servify/apps/server/internal/platform/llm"
)

// MaxBatchTexts caps the number of segments per batch translation (the
// workspace history page is ≤ 200, but assembling 20 segments at a time
// already covers common screen capacity; more texts are paginated by the
// caller).
const MaxBatchTexts = 20

// Segment marker protocol: numbered lines stand alone; the regex tolerates
// leading zeros and trailing whitespace.
var batchSegmentPattern = regexp.MustCompile(`(?m)^<<<SEG\s*0*(\d+)\s*>>>[ \t]*$`)

var ErrTranslationBatchTooLarge = errors.New("batch translation exceeds segment limit")

// BatchTranslateCommand is the batch translation command: Texts are the
// segments to translate, ordered by the caller.
type BatchTranslateCommand struct {
	Texts      []string
	TargetLang string
}

// BatchTranslateResult holds per-segment translations (same order and length
// as Texts); an empty translation for a segment means its translation failed
// and was skipped (batching is an enhancement; a single segment's failure does
// not veto the whole batch).
type BatchTranslateResult struct {
	Texts      []string
	TargetLang string
}

// BatchTranslate batch-translates: a single segment goes through the original
// Translate path; multiple segments are merged into one LLM call (numbered-
// segment protocol) with a fallback to per-text translation when the response
// segment count/order mismatches or any segment is empty. Provider errors
// propagate as-is.
func (s *Service) BatchTranslate(ctx context.Context, cmd BatchTranslateCommand) (BatchTranslateResult, error) {
	if s == nil || s.llm == nil {
		return BatchTranslateResult{}, ErrTranslationUnavailable
	}
	target := normalizeLang(cmd.TargetLang)
	if target == "" {
		return BatchTranslateResult{}, ErrTranslationTargetRequired
	}
	if !langTagPattern.MatchString(target) {
		return BatchTranslateResult{}, fmt.Errorf("%w: %q", ErrTranslationLangInvalid, cmd.TargetLang)
	}
	if len(cmd.Texts) == 0 {
		return BatchTranslateResult{Texts: []string{}, TargetLang: target}, nil
	}
	if len(cmd.Texts) > MaxBatchTexts {
		return BatchTranslateResult{}, fmt.Errorf("%w: %d > %d", ErrTranslationBatchTooLarge, len(cmd.Texts), MaxBatchTexts)
	}
	texts := make([]string, len(cmd.Texts))
	for i, text := range cmd.Texts {
		text = strings.TrimSpace(text)
		if text == "" {
			return BatchTranslateResult{}, ErrTranslationTextRequired
		}
		if utf8.RuneCountInString(text) > MaxTextRunes {
			return BatchTranslateResult{}, fmt.Errorf("%w", ErrTranslationTextTooLong)
		}
		texts[i] = text
	}

	if len(texts) == 1 {
		result, err := s.Translate(ctx, TranslateCommand{Text: texts[0], TargetLang: target})
		if err != nil {
			return BatchTranslateResult{}, err
		}
		return BatchTranslateResult{Texts: []string{result.Text}, TargetLang: target}, nil
	}

	merged, err := s.batchViaSegments(ctx, texts, target)
	if err != nil {
		return BatchTranslateResult{}, err
	}
	if batchComplete(merged) {
		return BatchTranslateResult{Texts: merged, TargetLang: target}, nil
	}
	// Segment protocol mismatch (model missing/reordering/blanking segments):
	// fall back to per-text translation so the batch is never worse than the
	// single-text path; the first provider error propagates (fail fast).
	return s.batchViaFallback(ctx, texts, target)
}

// batchViaSegments translates all segments in one LLM call: segments are
// separated by numbered marker lines and parsed back into input order. Any
// parse mismatch surfaces as an empty string in the results (the caller
// decides the fallback).
func (s *Service) batchViaSegments(ctx context.Context, texts []string, target string) ([]string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "There are %d segments below; translate each into %s. Keep every segment marker line (<<<SEG n>>>) unchanged in the output and output nothing outside the segment marker lines.\n", len(texts), target)
	b.WriteString("Content to translate:\n")
	for i, text := range texts {
		fmt.Fprintf(&b, "<<<SEG %d>>>\n%s\n", i+1, text)
	}
	resp, err := s.llm.Chat(ctx, llm.ChatRequest{
		Model:       s.params.Model,
		Messages:    []llm.ChatMessage{{Role: "system", Content: translationSystemPrompt}, {Role: "user", Content: b.String()}},
		Temperature: s.params.Temperature,
		MaxTokens:   s.params.MaxTokens,
		Options:     llm.RequestOptions{TimeoutMs: s.params.TimeoutMs},
	})
	if err != nil {
		return nil, fmt.Errorf("translation batch chat: %w", err)
	}
	return parseBatchSegments(resp.Content, len(texts)), nil
}

// parseBatchSegments parses the numbered-segment response: the markers must be
// exactly the complete ascending sequence 1..count (missing/out-of-order/
// out-of-range/duplicated all count as a mismatch, returning all-empty for the
// caller to fall back to per-text) — message bodies can carry injected
// segment markers, and lenient parsing would produce misaligned
// translations.
func parseBatchSegments(content string, count int) []string {
	out := make([]string, count)
	type segmentMark struct {
		num      int
		startEnd [2]int
	}
	var marks []segmentMark
	for _, m := range batchSegmentPattern.FindAllStringSubmatchIndex(content, -1) {
		num, err := strconv.Atoi(content[m[2]:m[3]])
		if err != nil {
			return out
		}
		marks = append(marks, segmentMark{num: num, startEnd: [2]int{m[0], m[1]}})
	}
	if len(marks) != count {
		return out
	}
	for i, mark := range marks {
		if mark.num != i+1 {
			return out
		}
		end := len(content)
		if i+1 < len(marks) {
			end = marks[i+1].startEnd[0]
		}
		out[i] = strings.TrimSpace(content[mark.startEnd[1]:end])
	}
	return out
}

// batchComplete: the batch succeeds only when every segment is non-empty.
func batchComplete(texts []string) bool {
	for _, text := range texts {
		if strings.TrimSpace(text) == "" {
			return false
		}
	}
	return true
}

// batchViaFallback is the per-text fallback: a failing segment stays empty
// (not vetoing the whole batch); provider faults propagate directly.
func (s *Service) batchViaFallback(ctx context.Context, texts []string, target string) (BatchTranslateResult, error) {
	out := make([]string, len(texts))
	for i, text := range texts {
		result, err := s.Translate(ctx, TranslateCommand{Text: text, TargetLang: target})
		if err != nil {
			return BatchTranslateResult{}, err
		}
		out[i] = result.Text
	}
	return BatchTranslateResult{Texts: out, TargetLang: target}, nil
}
