package delivery

import (
	"context"
	"strings"

	svcmetrics "servify/apps/server/internal/observability/metrics"
	"servify/apps/server/internal/platform/asr"
	"servify/apps/server/internal/platform/llm"
	"servify/apps/server/internal/platform/tts"

	translationapp "servify/apps/server/internal/modules/translation/application"
)

// voiceChannelAdapter is the voice translation channel adapter: each uplink
// stream assembles one "ASR session + voice pipeline". The translation facade
// and preference reading share the message-translated path's sources (the same
// HandlerService and PreferenceService); only the reading direction resolves
// as the speaker's dual — a speaking visitor consumes the agent direction
// (what language the agent reads) and a speaking agent consumes the visitor
// direction.
type voiceChannelAdapter struct {
	translator TranslateInvoker
	prefs      SessionPreferenceReader
	recognizer asr.Recognizer
	synth      tts.Synthesizer // nil = caption-only form (a legal degradation without TTS)
	obs        translationapp.VoiceObserver
}

// NewVoiceChannelService creates the voice translation channel service. A nil
// recognizer counts as not configured (ErrTranslationUnavailable); synth may
// be nil (caption-only); metrics may be nil (no metering).
func NewVoiceChannelService(translator TranslateInvoker, prefs SessionPreferenceReader, recognizer asr.Recognizer, synth tts.Synthesizer, metrics *svcmetrics.BusinessMetrics) VoiceStreamStarter {
	var obs translationapp.VoiceObserver
	if metrics != nil {
		obs = &voiceMetricsObserver{metrics: metrics}
	}
	return &voiceChannelAdapter{translator: translator, prefs: prefs, recognizer: recognizer, synth: synth, obs: obs}
}

// voiceMetricsObserver is the pipeline per-sentence output → business metrics
// bridge (design doc §3.2 session-level metering goes through the existing
// rt.BusinessMetrics entry; token metering reuses the ai_llm_tokens
// input/output conventions).
type voiceMetricsObserver struct {
	metrics *svcmetrics.BusinessMetrics
}

func (o *voiceMetricsObserver) OnSentenceOutcome(outcome string) {
	o.metrics.RecordVoiceTranslationSentence(outcome)
}

func (o *voiceMetricsObserver) OnTranslateTokens(provider string, usage llm.TokenUsage) {
	o.metrics.RecordAILLMTokens(provider, "input", usage.InputTokens)
	o.metrics.RecordAILLMTokens(provider, "output", usage.OutputTokens)
}

// StartAudioStream mirrors the VoiceStreamStarter contract. The pipeline
// starts with the stream and Close wraps up (cancel the pipeline ctx + close
// the ASR session); the event channel closes as the readLoop exits and the
// pipeline returns naturally.
func (a *voiceChannelAdapter) StartAudioStream(ctx context.Context, sessionID, speaker string, sink VoiceStreamSink) (VoiceAudioStream, error) {
	if a == nil || a.recognizer == nil || a.prefs == nil {
		return nil, ErrTranslationUnavailable
	}
	viewer := ViewerRoleAgent
	if speaker == VoiceSpeakerAgent {
		viewer = ViewerRoleVisitor
	}
	targetLang, err := a.prefs.GetSessionLanguage(ctx, sessionID, viewer)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(targetLang) == "" {
		return nil, ErrVoiceChannelInactive
	}

	streamCtx, cancel := context.WithCancel(context.Background())
	session, events, err := a.recognizer.NewSession(streamCtx, asr.SessionOptions{
		SourceLang: "", // speaker language unknown, auto-detected by the model
		Format:     asr.AudioFormat{SampleRate: 24000, Channels: 1, Encoding: "pcm16"},
	})
	if err != nil {
		cancel()
		return nil, err
	}
	pipeline := translationapp.NewVoicePipeline(a.translator, a.synth, sink, "", targetLang, a.obs)
	go pipeline.Run(streamCtx, events)
	return &voiceAudioStream{session: session, cancel: cancel}, nil
}

// voiceAudioStream wraps an ASR session as a VoiceAudioStream.
type voiceAudioStream struct {
	session asr.RecognizeSession
	cancel  context.CancelFunc
}

func (s *voiceAudioStream) Feed(chunk []byte) error {
	return s.session.FeedAudio(chunk)
}

func (s *voiceAudioStream) Close() error {
	s.cancel() // stop the pipeline consume loop first, then close the ASR session (the read side closes the event channel on exit)
	return s.session.Close()
}
