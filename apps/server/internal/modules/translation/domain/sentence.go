package domain

import (
	"strings"
	"unicode"
)

// Sentence is one complete segmented sentence: Seq is the ASR speech-turn
// number (sentences segmented within one turn share it), and Text is the
// source sentence including its trailing punctuation.
type Sentence struct {
	Seq  int64
	Text string
}

// DefaultMaxSentenceRunes caps one sentence (design doc §2.2: split at ≥ 60
// runes so long sentences neither flood the screen nor time out translation).
const DefaultMaxSentenceRunes = 60

// sentenceBoundaryPuncts holds sentence-boundary punctuation (§2.2 boundary trigger: 。？！.?!?).
const sentenceBoundaryPuncts = "。？！?!"

// SentenceAssembler is the sentence splitter (design doc §2.2 dual trigger,
// first match wins):
//  1. Silence trigger (primary): the end of a speech turn (Flush) segments the
//     residual buffer into one whole sentence — driven by the speech_end that
//     the ASR provider decides from ≥ 500ms of silence after the VAD tail;
//  2. Boundary trigger (secondary): cut at sentence-boundary punctuation;
//     with no punctuation, hard-cut once the current sentence reaches the
//     length cap (default 60 runes). The text stream is scanned by character
//     position, first match wins: when punctuation and length both match at
//     the same position, punctuation wins.
//
// A second final within the same turn overwrites by seq (no stacking when the
// provider re-sends authoritative text). partials never enter the assembler
// (they only drive the "speaking" caption); only finals enter the
// translation queue.
type SentenceAssembler struct {
	maxRunes int
	buffer   string
	lastSeq  int64
	hasBuf   bool
}

// NewSentenceAssembler constructs the assembler with the default cap.
func NewSentenceAssembler() *SentenceAssembler {
	return &SentenceAssembler{maxRunes: DefaultMaxSentenceRunes}
}

// NewSentenceAssemblerWithLimit constructs with a custom per-sentence cap
// (≤ 0 falls back to the default).
func NewSentenceAssemblerWithLimit(maxRunes int) *SentenceAssembler {
	if maxRunes <= 0 {
		maxRunes = DefaultMaxSentenceRunes
	}
	return &SentenceAssembler{maxRunes: maxRunes}
}

// Feed ingests one ASR final text and returns the complete sentences cut by
// this feed. On a turn change (seq changed) it first closes out the previous
// turn's residue per the silence semantics.
func (a *SentenceAssembler) Feed(seq int64, text string) []Sentence {
	if a.hasBuf && seq != a.lastSeq {
		// Defensive turn boundary: a new turn arrived without waiting for Flush
		// (provider anomaly ordering); close the residue as a complete sentence
		// instead of mixing it with the new turn.
		return append(a.flushLocked(), a.cut(seq, text)...)
	}
	a.buffer = text // overwrite, do not append
	a.lastSeq = seq
	a.hasBuf = true
	return a.cutReady(seq)
}

// Flush ends a speech turn (VAD tail) or wraps up the session: the residual
// buffer is segmented into one whole sentence.
func (a *SentenceAssembler) Flush() []Sentence {
	return a.flushLocked()
}

func (a *SentenceAssembler) flushLocked() []Sentence {
	out := []Sentence{}
	if trimmed := strings.TrimSpace(a.buffer); trimmed != "" {
		out = append(out, Sentence{Seq: a.lastSeq, Text: a.buffer})
	}
	a.buffer = ""
	a.hasBuf = false
	return out
}

// cutReady applies the dual-trigger segmentation to the current buffer
// repeatedly, until the remainder has neither sentence-boundary punctuation
// nor reached the length cap.
func (a *SentenceAssembler) cutReady(seq int64) []Sentence {
	return a.cut(seq, "")
}

// cut scans using newText as the new buffer content ("" = keep the current
// content): a single pass along character positions; punctuation and the
// length cap, whichever comes first, set the cut point. Blank segments cut
// out are discarded, and the remainder is trimmed of leading whitespace
// (sentences do not start with a space).
func (a *SentenceAssembler) cut(seq int64, newText string) []Sentence {
	if newText != "" || !a.hasBuf {
		a.buffer = strings.TrimLeftFunc(newText, unicode.IsSpace)
		a.lastSeq = seq
		a.hasBuf = true
	}
	out := []Sentence{}
	for a.buffer != "" {
		cutAt := -1
		runes := 0
		for i, r := range a.buffer {
			runes++
			if strings.ContainsRune(sentenceBoundaryPuncts, r) {
				cutAt = i + len(string(r)) // boundary trigger: cut at the punctuation (including it)
				break
			}
			if runes == a.maxRunes {
				cutAt = i + len(string(r)) // length trigger: no punctuation seen, hard cut
				break
			}
		}
		if cutAt < 0 {
			break // remainder has neither punctuation nor a full cap: keep in the buffer awaiting Flush / a later final
		}
		piece := a.buffer[:cutAt]
		a.buffer = strings.TrimLeftFunc(a.buffer[cutAt:], unicode.IsSpace)
		if strings.TrimSpace(piece) != "" {
			out = append(out, Sentence{Seq: seq, Text: piece})
		}
	}
	return out
}
