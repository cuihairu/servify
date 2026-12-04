package delivery

import (
	"context"
	"errors"

	translationapp "servify/apps/server/internal/modules/translation/application"
)

// Voice translation channel contract (Phase 2 cut 2b-2,
// docs/realtime-translation-design.md §1.2 distribution half): the platform
// voice hub consumes StartAudioStream per connection and pipeline outputs
// broadcast back through VoiceStreamSink. Type aliases keep the platform
// layer dependent only on the delivery contract face, never back on the
// module application layer.

// Speaker role (the voice channel handshake's speaker parameter; decides the
// preference reading direction: a speaking visitor consumes the agent
// direction — what language the other side's agent reads — and vice versa).
const (
	VoiceSpeakerVisitor = "visitor"
	VoiceSpeakerAgent   = "agent"
)

// ErrVoiceChannelInactive: the conversation has no target-language preference
// so the voice channel stays disabled for it (the hub sends
// voice-error{disabled} and hangs up; the client can guide setting a
// preference first).
var ErrVoiceChannelInactive = errors.New("translation voice channel is not enabled for this session")

// VoiceAudioStream is one voice uplink: feed raw audio chunks (pcm16 24kHz
// mono, aligned with the ASR provider protocol face) + wrap up. An error from
// Feed means the session broke (upstream stall / session wrap-up); callers
// should stop feeding and hang up.
type VoiceAudioStream interface {
	Feed(chunk []byte) error
	Close() error
}

// VoiceStreamSink is the pipeline output back-flow face (a contract alias of
// translationapp.VoiceSink).
type VoiceStreamSink = translationapp.VoiceSink

// VoiceCaption is the caption output payload (a contract alias of
// translationapp.VoiceCaption; the platform layer consumes it through
// delivery, never back on the application layer).
type VoiceCaption = translationapp.VoiceCaption

// VoiceStreamStarter is the voice translation channel facade (the platform
// voice hub's injection point): builds an "ASR streaming recognition →
// sentence segmentation → per-sentence translation → TTS" pipeline for a
// conversation's speaker. Not configured (missing AI face) returns
// ErrTranslationUnavailable; no conversation preference returns
// ErrVoiceChannelInactive; ASR connection failures propagate as-is.
type VoiceStreamStarter interface {
	StartAudioStream(ctx context.Context, sessionID, speaker string, sink VoiceStreamSink) (VoiceAudioStream, error)
}
