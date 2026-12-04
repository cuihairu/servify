// translation_persistence.go defines the narrow contract for historical
// translation persistence (closing the "storage column and cross-page cache
// deferred to a later cut" item of docs/realtime-translation-design.md
// §1.5): the workspace's historical annotation writes batched translations
// into messages.metadata by language key, so re-paginating a page hits the
// cache and skips the LLM call. Handlers consume it through the narrow
// interface; the conversation app service satisfies it structurally (zero
// adaptation).
package delivery

import (
	"context"

	"servify/apps/server/internal/modules/conversation/application"
)

// TranslationEntry is the delivery-side alias of
// application.MessageTranslationEntry (the delivery contract package does not
// define a same-shaped struct; handlers reference delivery-side types only).
type TranslationEntry = application.MessageTranslationEntry

// TranslationCacheKey is the delivery-side alias of
// application.MessageTranslationsKey (the retained key in messages.metadata,
// whose value is a JSON string keyed by language).
const TranslationCacheKey = application.MessageTranslationsKey

// DecodeTranslationCache parses the per-language translation map from the
// messages.metadata retained key "translations"; empty string / malformed
// JSON all return nil (translations are an enhancement and degrade
// silently).
func DecodeTranslationCache(raw string) map[string]string {
	return application.DecodeMessageTranslations(raw)
}

// TranslationPersistence is the narrow contract for persisting conversation
// message translations: with zero input entries an implementation must return
// nil (an empty batch never touches the DB).
type TranslationPersistence interface {
	SaveTranslations(ctx context.Context, entries []TranslationEntry) error
}
