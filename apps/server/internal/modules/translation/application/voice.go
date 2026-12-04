package application

import (
	"context"
	"strings"
	"time"

	"servify/apps/server/internal/modules/translation/domain"
	"servify/apps/server/internal/platform/asr"
	"servify/apps/server/internal/platform/llm"
	"servify/apps/server/internal/platform/tts"
)

// Per-sentence budget circuit-breaker limits (design doc §2.1/§3.2): the P50
// budgets are LLM ≤600ms and TTS ≤800ms; the breaker allows ample headroom yet
// stays far below the provider transport's 30s floor — a hung upstream
// degrades that sentence to caption-only/source-only instead of stalling the
// serial pipeline for 30s (and lagging every later sentence).
const (
	sentenceTranslateBudget = 5 * time.Second
	sentenceSynthBudget     = 5 * time.Second
)

// Outcome vocabulary (the outcome values of VoiceObserver.OnSentenceOutcome,
// also the outcome label values of voice_translation_sentences_total).
const (
	VoiceOutcomeTranslated  = "translated"   // caption + audio
	VoiceOutcomeCaptionOnly = "caption_only" // translation caption only (synth missing/failed/timed out)
	VoiceOutcomeDegraded    = "degraded"     // degraded source-caption (translation failed/timed out)
)

// VoiceObserver is the per-sentence outcome observation face (§3.2 cost
// accounting goes through the existing rt.BusinessMetrics entry; bridged by
// the assembly layer, nil-safe). The pipeline calls it serially;
// implementations must be non-blocking.
type VoiceObserver interface {
	// OnSentenceOutcome fires once per sentence (three outcomes, see the
	// vocabulary).
	OnSentenceOutcome(outcome string)
	// OnTranslateTokens reports per-sentence translation token usage; not
	// called when the provider returns no usage.
	OnTranslateTokens(provider string, usage llm.TokenUsage)
}

// VoiceCaption is the caption output of one spoken sentence (design doc §1.2
// distribution half). Seq is the pipeline-side monotonically increasing
// sentence number (from 1); Degraded marks a translation failure degraded by
// the §3.2 budget breaker, where Translated equals the source text (the client
// may label it "untranslated" as needed).
type VoiceCaption struct {
	Seq        int64
	Source     string
	Translated string
	SourceLang string
	TargetLang string
	Degraded   bool
}

// VoiceSink is the pipeline output interface: the delivery layer adapts it to
// WS downlink frames (partial → the "speaking" caption line; caption/audio →
// the translation frame family) or to a test recorder. Every method must be
// non-blocking (the pipeline calls serially; implementations do heavy work on
// their own async path).
type VoiceSink interface {
	// AudioFormat is the synthesis format this pipeline requests from TTS
	// (empty = provider-level default). The delivery form decides: a pure WS
	// frame face uses the default (mp3); when a WebRTC audio-track consumer is
	// online, wav is requested (the server decodes back to PCM16 to feed the
	// track). Called before each per-sentence synthesis; implementations must
	// be non-blocking.
	AudioFormat() string
	// OnSpeechStart: ASR detected the start of speech (turnSeq is the ASR
	// turn number).
	OnSpeechStart(turnSeq int64)
	// OnPartial carries interim hypotheses (drives only the "speaking" caption,
	// never translation — §2.2 stabilization rules).
	OnPartial(turnSeq int64, text string)
	// OnCaption is one complete sentence output (successful translation or
	// degraded source text).
	OnCaption(caption VoiceCaption)
	// OnAudio is the audio synthesized from the translation (§1.2 client-side
	// local playback form; on synthesis failure the sentence stays caption-only).
	OnAudio(capSeq int64, audio []byte, format string)
	// OnError surfaces non-fatal faults (per-sentence translation/synthesis
	// failures, a broken ASR session); the pipeline keeps running.
	OnError(err error)
}

// SentenceTranslator is the per-sentence translation outbound face (*Service
// satisfies it structurally; the delivery adapter passes the HandlerService
// facade; tests can inject stubs).
type SentenceTranslator interface {
	Translate(ctx context.Context, cmd TranslateCommand) (TranslateResult, error)
}

// VoicePipeline is a per-speaker voice translation pipeline (design doc §1.2:
// recognition and translation are chained server-side): consume the ASR event
// stream → segment into sentences (§2.2 dual trigger) → translate per sentence
// (carrying the previous sentence's source+translation tail window against
// breaks) → per-sentence TTS synthesis. Bidirectional translation = one
// pipeline per speaker, with no cross-contamination of language state.
type VoicePipeline struct {
	translate       SentenceTranslator // nil = translation unavailable: every sentence degrades to source
	synth           tts.Synthesizer    // nil = caption-only form
	sink            VoiceSink
	obs             VoiceObserver // nil = no metering
	asm             *domain.SentenceAssembler
	sourceLang      string // speaker's language; empty = auto
	targetLang      string // reading-direction language (caption and TTS target)
	translateBudget time.Duration
	synthBudget     time.Duration

	nextSeq     int64
	contextTail string // previous sentence's source+translation tail window (≤ MaxContextRunes, §2.2)
}

// NewVoicePipeline constructs the pipeline. translate/synth may both be nil
// (the degraded faces of the corresponding deployment forms: source-caption
// only / caption only); sink is required; obs may be nil (no metering).
func NewVoicePipeline(translate SentenceTranslator, synth tts.Synthesizer, sink VoiceSink, sourceLang, targetLang string, obs VoiceObserver) *VoicePipeline {
	return &VoicePipeline{
		translate:       translate,
		synth:           synth,
		sink:            sink,
		obs:             obs,
		asm:             domain.NewSentenceAssembler(),
		sourceLang:      sourceLang,
		targetLang:      targetLang,
		translateBudget: sentenceTranslateBudget,
		synthBudget:     sentenceSynthBudget,
	}
}

// Run consumes the ASR event stream until the channel closes (normal
// wrap-up: the residual buffer is flushed before returning) or ctx ends
// (session teardown: return immediately). Event handling is serial — the
// per-sentence budget breaker surfaces naturally as processing latency, so no
// extra concurrency control is needed.
func (p *VoicePipeline) Run(ctx context.Context, events <-chan asr.Event) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				p.flush(ctx)
				return
			}
			p.handle(ctx, ev)
		}
	}
}

func (p *VoicePipeline) handle(ctx context.Context, ev asr.Event) {
	switch ev.Kind {
	case asr.EventSpeechStart:
		p.sink.OnSpeechStart(ev.Seq)
	case asr.EventPartial:
		p.sink.OnPartial(ev.Seq, ev.Text)
	case asr.EventFinal:
		for _, sentence := range p.asm.Feed(ev.Seq, ev.Text) {
			p.processSentence(ctx, sentence)
		}
	case asr.EventSpeechEnd:
		for _, sentence := range p.asm.Flush() {
			p.processSentence(ctx, sentence)
		}
	case asr.EventError:
		p.sink.OnError(ev.Err)
	}
}

// flush wraps up the residual tail at the end of an ASR session (the tail
// buffer that never triggered VAD).
func (p *VoicePipeline) flush(ctx context.Context) {
	for _, sentence := range p.asm.Flush() {
		p.processSentence(ctx, sentence)
	}
}

// processSentence produces one sentence: translate (failure/over-budget
// degrades to source) → caption → TTS (synthesis only for successfully
// translated sentences; degraded sentences don't broadcast unintelligible
// source audio to the other side). An in-flight sentence during session
// teardown (outer ctx already cancelled) produces neither a caption nor a
// degradation count — that is teardown, not a breaker trip.
func (p *VoicePipeline) processSentence(ctx context.Context, sentence domain.Sentence) {
	p.nextSeq++
	caption := VoiceCaption{
		Seq:        p.nextSeq,
		Source:     sentence.Text,
		SourceLang: p.sourceLang,
		TargetLang: p.targetLang,
	}
	translated, err := p.translateSentence(ctx, sentence.Text)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		caption.Degraded = true
		caption.Translated = sentence.Text
		p.sink.OnCaption(caption)
		p.sink.OnError(err)
		p.observe(VoiceOutcomeDegraded)
		return
	}
	caption.Translated = translated
	p.sink.OnCaption(caption)
	p.appendContextTail(sentence.Text, translated)

	if p.synth == nil {
		p.observe(VoiceOutcomeCaptionOnly)
		return // caption-only form
	}
	sctx, cancel := context.WithTimeout(ctx, p.synthBudget)
	defer cancel()
	resp, err := p.synth.Synthesize(sctx, tts.SynthesizeRequest{
		Text:   caption.Translated,
		Lang:   caption.TargetLang,
		Format: p.sink.AudioFormat(),
	})
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		// §3.2 budget breaker degradation: this sentence stays caption-only and
		// the pipeline continues.
		p.sink.OnError(err)
		p.observe(VoiceOutcomeCaptionOnly)
		return
	}
	p.sink.OnAudio(caption.Seq, resp.Audio, resp.Format)
	p.observe(VoiceOutcomeTranslated)
}

func (p *VoicePipeline) translateSentence(ctx context.Context, text string) (string, error) {
	if p.translate == nil {
		return "", ErrTranslationUnavailable
	}
	tctx, cancel := context.WithTimeout(ctx, p.translateBudget)
	defer cancel()
	res, err := p.translate.Translate(tctx, TranslateCommand{
		Text:       text,
		SourceLang: p.sourceLang,
		TargetLang: p.targetLang,
		Context:    p.contextTail,
	})
	if err != nil {
		return "", err
	}
	if p.obs != nil && res.TokenUsage != nil && res.Provider != "" {
		p.obs.OnTranslateTokens(res.Provider, *res.TokenUsage)
	}
	return res.Text, nil
}

// observe is the single metering exit (nil-safe for obs).
func (p *VoicePipeline) observe(outcome string) {
	if p.obs != nil {
		p.obs.OnSentenceOutcome(outcome)
	}
}

// appendContextTail maintains the "previous sentence source+translation" tail
// window (§2.2): the server truncates to MaxContextRunes, controlling latency
// and cost as well as avoiding unbounded memory growth in long
// conversations.
func (p *VoicePipeline) appendContextTail(source, translated string) {
	tail := strings.TrimSpace(source) + "\n" + strings.TrimSpace(translated)
	if p.contextTail != "" {
		p.contextTail += "\n" + tail
	} else {
		p.contextTail = tail
	}
	runes := []rune(p.contextTail)
	if len(runes) > MaxContextRunes {
		p.contextTail = string(runes[len(runes)-MaxContextRunes:])
	}
}
