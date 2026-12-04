// message_translations.go defines the retained metadata key contract for
// historical translation persistence (closing the "storage column and
// cross-page cache deferred to a later cut" item of
// docs/realtime-translation-design.md §1.5): messages.metadata is a JSON
// string key-value column whose retained key "translations" stores a JSON
// string of "language key → translated text". Preferences may change at any
// time without staling a language — each language key is immutable once
// written (source content cannot change after sending); switching languages
// merely misses that key, translates on demand, and writes the new key while
// old keys stay untouched. Infra persistence and handler-side historical
// annotation share this codec.
package application

import "encoding/json"

// MessageTranslationsKey is the retained key in messages.metadata: the value
// is a JSON string like {"zh":"ni hao","en":"hello"} (language key → translated
// text).
const MessageTranslationsKey = "translations"

// DecodeMessageTranslations parses the per-language translation map from the
// retained key; empty string / malformed JSON / non-object JSON all return
// nil (translations are an enhancement and degrade silently).
func DecodeMessageTranslations(raw string) map[string]string {
	if raw == "" {
		return nil
	}
	decoded := map[string]string{}
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		return nil
	}
	if len(decoded) == 0 {
		return nil
	}
	return decoded
}

// MergeMessageTranslations merges (lang, text) into the existing metadata
// map: when the language key already exists the old value wins (writers only
// upload segments that missed the cache, so a duplicate key means a
// concurrent annotation race — first write wins); returns a new map without
// mutating the input.
func MergeMessageTranslations(base map[string]string, lang, text string) map[string]string {
	merged := map[string]string{}
	if raw := base[MessageTranslationsKey]; raw != "" {
		_ = json.Unmarshal([]byte(raw), &merged)
	}
	if _, ok := merged[lang]; !ok {
		merged[lang] = text
	}
	out := make(map[string]string, len(base)+1)
	for k, v := range base {
		if k != MessageTranslationsKey {
			out[k] = v
		}
	}
	if encoded, err := json.Marshal(merged); err == nil {
		out[MessageTranslationsKey] = string(encoded)
	}
	return out
}
