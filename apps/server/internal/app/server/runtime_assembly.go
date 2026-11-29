package server

import (
	"context"
	"errors"
	"fmt"
	pushinfra "servify/apps/server/internal/modules/push/infra"
	"strings"
	"time"

	"servify/apps/server/internal/models"

	agentapp "servify/apps/server/internal/modules/agent/application"
	agentdelivery "servify/apps/server/internal/modules/agent/delivery"
	agentinfra "servify/apps/server/internal/modules/agent/infra"
	aiapp "servify/apps/server/internal/modules/ai/application"
	aidelivery "servify/apps/server/internal/modules/ai/delivery"
	aiinfra "servify/apps/server/internal/modules/ai/infra"
	analyticsapp "servify/apps/server/internal/modules/analytics/application"
	analyticsdelivery "servify/apps/server/internal/modules/analytics/delivery"
	analyticsinfra "servify/apps/server/internal/modules/analytics/infra"
	apikeyapp "servify/apps/server/internal/modules/api_key/application"
	apikeydelivery "servify/apps/server/internal/modules/api_key/delivery"
	apikeyinfra "servify/apps/server/internal/modules/api_key/infra"
	appintegrationapp "servify/apps/server/internal/modules/app_integration/application"
	appintegrationdelivery "servify/apps/server/internal/modules/app_integration/delivery"
	appintegrationinfra "servify/apps/server/internal/modules/app_integration/infra"
	assistapp "servify/apps/server/internal/modules/assist/application"
	assistdelivery "servify/apps/server/internal/modules/assist/delivery"
	assistinfra "servify/apps/server/internal/modules/assist/infra"
	automationapp "servify/apps/server/internal/modules/automation/application"
	automationdelivery "servify/apps/server/internal/modules/automation/delivery"
	automationinfra "servify/apps/server/internal/modules/automation/infra"
	conversationapp "servify/apps/server/internal/modules/conversation/application"
	conversationdelivery "servify/apps/server/internal/modules/conversation/delivery"
	conversationinfra "servify/apps/server/internal/modules/conversation/infra"
	customfieldapp "servify/apps/server/internal/modules/custom_field/application"
	customfielddelivery "servify/apps/server/internal/modules/custom_field/delivery"
	customfieldinfra "servify/apps/server/internal/modules/custom_field/infra"
	customerdelivery "servify/apps/server/internal/modules/customer/delivery"
	emaildelivery "servify/apps/server/internal/modules/email/delivery"
	emailinfra "servify/apps/server/internal/modules/email/infra"
	gamificationdelivery "servify/apps/server/internal/modules/gamification/delivery"
	knowledgedelivery "servify/apps/server/internal/modules/knowledge/delivery"
	macroapp "servify/apps/server/internal/modules/macro/application"
	macrodelivery "servify/apps/server/internal/modules/macro/delivery"
	macroinfra "servify/apps/server/internal/modules/macro/infra"
	pushdelivery "servify/apps/server/internal/modules/push/delivery"
	qualitydelivery "servify/apps/server/internal/modules/quality/delivery"
	routingapp "servify/apps/server/internal/modules/routing/application"
	routingdelivery "servify/apps/server/internal/modules/routing/delivery"
	routinginfra "servify/apps/server/internal/modules/routing/infra"
	satisfapp "servify/apps/server/internal/modules/satisfaction/application"
	satisfinfra "servify/apps/server/internal/modules/satisfaction/infra"
	shiftapp "servify/apps/server/internal/modules/shift/application"
	shiftdelivery "servify/apps/server/internal/modules/shift/delivery"
	shiftinfra "servify/apps/server/internal/modules/shift/infra"
	slapp "servify/apps/server/internal/modules/sla/application"
	slainfra "servify/apps/server/internal/modules/sla/infra"
	suggestionapp "servify/apps/server/internal/modules/suggestion/application"
	suggestiondelivery "servify/apps/server/internal/modules/suggestion/delivery"
	suggestioninfra "servify/apps/server/internal/modules/suggestion/infra"
	ticketapp "servify/apps/server/internal/modules/ticket/application"
	ticketdelivery "servify/apps/server/internal/modules/ticket/delivery"
	ticketinfra "servify/apps/server/internal/modules/ticket/infra"
	ticketoutbox "servify/apps/server/internal/modules/ticket/outbox"
	translationapp "servify/apps/server/internal/modules/translation/application"
	translationdelivery "servify/apps/server/internal/modules/translation/delivery"
	translationinfra "servify/apps/server/internal/modules/translation/infra"
	voiceapp "servify/apps/server/internal/modules/voice/application"
	voicedelivery "servify/apps/server/internal/modules/voice/delivery"
	voiceinfra "servify/apps/server/internal/modules/voice/infra"
	webhookapp "servify/apps/server/internal/modules/webhook/application"
	webhookdelivery "servify/apps/server/internal/modules/webhook/delivery"
	webhookinfra "servify/apps/server/internal/modules/webhook/infra"
	workspaceapp "servify/apps/server/internal/modules/workspace/application"
	workspacedelivery "servify/apps/server/internal/modules/workspace/delivery"
	workspaceinfra "servify/apps/server/internal/modules/workspace/infra"
	svcerrors "servify/apps/server/internal/observability/errors"
	svcmetrics "servify/apps/server/internal/observability/metrics"
	"servify/apps/server/internal/platform/asr"
	asrfactory "servify/apps/server/internal/platform/asr/factory"
	iceturn "servify/apps/server/internal/platform/iceturn"
	"servify/apps/server/internal/platform/pstnprovider"
	realtimeplatform "servify/apps/server/internal/platform/realtime"
	"servify/apps/server/internal/platform/sip"
	"servify/apps/server/internal/platform/sipws"
	"servify/apps/server/internal/platform/tts"
	ttsfactory "servify/apps/server/internal/platform/tts/factory"
	twiliovoice "servify/apps/server/internal/platform/twiliovoice"
	"servify/apps/server/internal/platform/voiceprotocol"

	"github.com/redis/go-redis/v9"
	"github.com/sirupsen/logrus"

	"gorm.io/gorm"
	"servify/apps/server/internal/platform/eventbus"
)

type runtimeAssemblyState struct {
	aiAssembly          *AIAssembly
	wsHub               *realtimeplatform.WebSocketHub
	routingApp          *routingapp.Service
	agentAdapter        *agentdelivery.HandlerServiceAdapter
	satisfactionService *satisfapp.SatisfactionService
}

func initializeObservability(rt *Runtime) {
	if !rt.Config.Monitoring.Enabled {
		return
	}
	svcmetrics.DefaultRegistry.RegisterGoCollector()
	svcmetrics.DefaultRegistry.RegisterProcessCollector()
	// errors_total unified outlet: register the counter first so registerBaseMiddleware can mount
	// StatusMiddleware 5xx metrics for all routes.
	svcerrors.RegisterErrorMetrics(svcmetrics.DefaultRegistry)
	rt.HTTPMetrics = svcmetrics.NewHTTPMetrics(svcmetrics.DefaultRegistry)
	rt.BusinessMetrics = svcmetrics.NewBusinessMetrics(svcmetrics.DefaultRegistry)
}

func wireAIRuntime(rt *Runtime, routing routingdelivery.RuntimeService) (*AIAssembly, error) {
	aiAssembly, err := BuildAIAssembly(rt.Config, rt.Logger, AIAssemblyOptions{DB: rt.DB, Routing: routing})
	if err != nil {
		return nil, err
	}
	// Tenant-level quota rate limiting (Phase 3, docs/design/tenant-quota-policy.md): when enabled,
	// wrap another QuotaGate layer outside the translation facade (Redis fixed-window metering, meter failure
	// fail-open); REST / realtime auto translation / history batch annotation / voice channel all pass the gate
	// (built before all downstream consumers); limits are resolved per ctx tenant via configscope
	// (system default + tenant/workspace overrides; no-main-DB deployment forms use system values only);
	// enabled=false zero behavior; validation in buildTranslationQuotaGate.
	gated, err := buildTranslationQuotaGate(rt.Config, rt.DB, rt.Redis, aiAssembly.Translation, rt.Logger)
	if err != nil {
		return nil, err
	}
	aiAssembly.Translation = gated
	rt.AIService = NewScopedAIRuntimeService(rt.Config, rt.Logger, rt.DB, aiAssembly.RuntimeService, rt.BusinessMetrics, routing)
	rt.AIHandlerService = NewScopedAIHandlerService(rt.Config, rt.Logger, rt.DB, aiAssembly.Service, aiAssembly.RuntimeService, rt.BusinessMetrics, routing)
	rt.AICopilot = aiAssembly.Copilot
	rt.TranslationHandlerService = aiAssembly.Translation
	// Session translation language preference (Phase 1 slice one, docs/realtime-translation-design.md):
	// storage depends on the main DB; not assembled in no-DB deployment forms (endpoint not registered, same
	// nil-safety rule as the translate endpoint).
	if rt.DB != nil {
		prefService := translationapp.NewPreferenceService(translationinfra.NewGormPreferenceRepository(rt.DB))
		rt.TranslationPreferenceHandlerService = translationdelivery.NewPreferenceHandlerService(prefService)
		// Slice two/three: side-persisted auto translation reuses the same preference service and translation facade
		//(aiAssembly.Translation is the HandlerService facade, structurally satisfying
		// TranslateInvoker), only the preference read direction differs — the hub consumes the agent direction (visitor
		// → agent), the agent send path consumes the visitor direction (agent → visitor). Missing preference/
		// unconfigured provider is silently skipped by contract; errors are logged Warn by the consumer.
		rt.RealtimeTranslateService = translationdelivery.NewRealtimeTranslateService(aiAssembly.Translation, prefService, translationdelivery.ViewerRoleAgent)
		rt.RealtimeVisitorTranslateService = translationdelivery.NewRealtimeTranslateService(aiAssembly.Translation, prefService, translationdelivery.ViewerRoleVisitor)
		// Phase 1 wrap-up: workspace history surface batch annotation reuses the same preference service and facade,
		// consuming the agent direction (agent reading translations of visitor messages).
		rt.HistoryTranslateService = translationdelivery.NewHistoryTranslateService(aiAssembly.Translation, prefService, translationdelivery.ViewerRoleAgent)
		// Phase 2 slice two b-2: voice translation channel (design doc §1.2 distribution half).
		// Assembled only when ai.asr is non-empty (routes registered accordingly); unconfigured ai.tts degrades to subtitle-only
		// form (§3.2 legal degradation surface); other factory errors are logged Error and the channel disabled
		//(the voice path is optional and does not block core startup).
		recognizer, asrErr := asrfactory.New(rt.Config.AI.ASR)
		switch {
		case asrErr == nil:
			var synth tts.Synthesizer
			s, ttsErr := ttsfactory.New(rt.Config.AI.TTS)
			switch {
			case ttsErr == nil:
				synth = s
			case !errors.Is(ttsErr, tts.ErrNotConfigured):
				rt.Logger.Errorf("voice translation tts disabled (tts factory): %v", ttsErr)
			}
			rt.VoiceTranslationRuntime = translationdelivery.NewVoiceChannelService(aiAssembly.Translation, prefService, recognizer, synth, rt.BusinessMetrics)
		case !errors.Is(asrErr, asr.ErrNotConfigured):
			rt.Logger.Errorf("voice translation disabled (asr factory): %v", asrErr)
		}
	}
	return aiAssembly, nil
}

func wireRealtimeRuntime(rt *Runtime) (*realtimeplatform.WebSocketHub, *realtimeplatform.VoiceHub) {
	wsHub := realtimeplatform.NewWebSocketHub()
	rt.wsRuntime = wsHub
	rt.RealtimeGateway = realtimeplatform.NewWebSocketAdapter(wsHub)
	// Voice translation channel hub (Phase 2 slice two b-2): runtime assembled by wireAIRuntime
	//(unconfigured ai.asr = nil = channel disabled, handshake 503 fallback).
	voiceHub := realtimeplatform.NewVoiceHub()
	voiceHub.SetVoiceTranslationRuntime(rt.VoiceTranslationRuntime)
	rt.voiceHub = voiceHub
	return wsHub, voiceHub
}

// agentTransferTargetValidator transfer target validation (composition-root adapter of the concurrent transfer gate):
// queries the agents table directly (no request scope) to distinguish "target missing 404" from "cross-tenant/workspace
// 403"; acceptance criteria consistent with routing manual transfer (not offline and not at capacity).
type agentTransferTargetValidator struct {
	db *gorm.DB
}

func (v agentTransferTargetValidator) ValidateTransferTarget(ctx context.Context, agentID uint, tenantID, workspaceID string) error {
	var agent models.Agent
	err := v.db.WithContext(ctx).Where("user_id = ?", agentID).First(&agent).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return conversationapp.ErrTransferTargetNotFound
		}
		return err
	}
	if (tenantID != "" && agent.TenantID != tenantID) || (workspaceID != "" && agent.WorkspaceID != workspaceID) {
		return conversationapp.ErrTransferTargetOutOfScope
	}
	switch strings.ToLower(strings.TrimSpace(agent.Status)) {
	case "online", "busy":
	default:
		return conversationapp.ErrTransferTargetUnavailable
	}
	if agent.MaxConcurrent > 0 && agent.CurrentLoad >= agent.MaxConcurrent {
		return conversationapp.ErrTransferTargetUnavailable
	}
	return nil
}

func wireConversationRuntime(rt *Runtime, wsHub *realtimeplatform.WebSocketHub, voiceHub *realtimeplatform.VoiceHub) (*conversationdelivery.WebSocketMessageAdapter, error) {
	conversationRepo := conversationinfra.NewGormRepository(rt.DB)
	// Intercept before session close (v1-convergence-plan §7.1): inject the ticket query surface (same
	// rt.DB); Close runs the open-ticket pre-check; ticket.SessionID and session IDs share a namespace
	//(sessions table ID; visitor ticket creation PrepareCreateVisitorTicket strictly validates existence).
	conversationService := conversationapp.NewService(conversationRepo, rt.Bus).
		AttachBusinessMetrics(rt.BusinessMetrics).
		AttachOpenTicketChecker(ticketapp.NewQueryService(ticketinfra.NewGormRepository(rt.DB))).
		AttachTransferTargetValidator(agentTransferTargetValidator{db: rt.DB})
	rt.ConversationHandler = conversationdelivery.NewHandlerService(conversationService)
	// Cross-page cache slice: the conversation app service structurally satisfies the translation persistence narrow contract
	//(same zero-adaptation rule as aiAssembly.Translation satisfying TranslateInvoker),
	// workspace history annotation writes batch translations into messages.metadata keyed by language.
	rt.TranslationStore = conversationService
	historyAdapter := conversationdelivery.NewWebSocketMessageAdapter(conversationService)
	wsHub.SetConversationMessageWriter(historyAdapter)
	// Open platform: the X-API-Key read-only session surface reuses the same conversation service.
	rt.OpenConversationReader = conversationdelivery.NewOpenConversationAdapter(conversationService)
	// Visitor message incremental fetch (M3 §10 #1): unauthenticated visitor endpoint read entry (session existence validation +
	// lastMessageId monotonic cursor pagination), routes on the /api/v1 unauthenticated chain; the conversation
	// service is reused from the same source (the same ListMessagesAfter query chain).
	rt.VisitorMessagesService = conversationdelivery.NewVisitorMessagesAdapter(conversationService, rt.DB)
	// Visitor token issuance and WS handshake validation (M3 §10 #2 / D6): self-signed and self-verified in the same
	// trust domain as jwt.secret. The assembly layer rejects empty secrets at startup as fallback (the second layer of the config gate);
	// when required is on, the hub mounts the validation closure; when off, the existing validation-free handshake behavior stays.
	guestIssuer, err := conversationdelivery.NewGuestTokenService(rt.Config.JWT.Secret, rt.Config.Security.GuestToken.TTL)
	if err != nil {
		return nil, fmt.Errorf("guest token issuer: %w", err)
	}
	rt.GuestTokenIssuer = guestIssuer
	// Visitor unread count/read cursor (M3 §10 #3): the same conversation service and
	// session existence semantics (the first persisted message creates the row); the unauthenticated REST surface is isomorphic to §10 #1.
	rt.VisitorReadService = conversationdelivery.NewVisitorReadAdapter(conversationService, rt.DB)
	// V1.0 convergence B1 (docs/v1-convergence-plan.md §3.1): session service process event
	// timeline projection — conversation.* / routing.* events on the event bus land in
	// conversation_events (the Service Timeline data source); the read-only projection does not enter business write paths.
	conversationEventRepo := conversationinfra.NewConversationEventRepository(rt.DB)
	conversationdelivery.NewEventBusSubscriber(conversationEventRepo).Register(rt.Bus)
	// Timeline read-only surface (B1-2): same repository as the projection, GET /omni/sessions/:id/timeline.
	rt.ConversationTimeline = conversationdelivery.NewTimelineAdapter(conversationEventRepo)
	if rt.Config.Security.GuestToken.Required {
		wsHub.SetTokenValidator(conversationdelivery.NewGuestTokenValidator(rt.Config.JWT.Secret))
		// Voice channel same-source validation: same visitor token trust domain, same session binding semantics.
		if voiceHub != nil {
			voiceHub.SetTokenValidator(conversationdelivery.NewGuestTokenValidator(rt.Config.JWT.Secret))
		}
	}
	wireEmailRuntime(rt, conversationService)
	wireChatConnectors(rt, conversationService)
	return historyAdapter, nil
}

// attachSessionHistory backfills the session history read source to the AI surface (multi-turn context):
// the scoped wrapper overrides request-level rebuild, and the startup-assembled orchestration instance covers pgvector and other global
// paths. The conversation service is built later than the AI assembly, so this is post-hoc backfill rather than
// a constructor parameter; all nil safe, skipped entirely when loader is nil (single-turn history behavior).
func attachSessionHistory(rt *Runtime, aiAssembly *AIAssembly, loader aidelivery.SessionHistoryLoader, routing routingdelivery.RuntimeService) {
	if rt == nil || aiAssembly == nil || loader == nil {
		return
	}
	if v, ok := rt.AIService.(*scopedAIRuntimeService); ok {
		v.WithSessionHistory(loader)
	}
	if v, ok := rt.AIHandlerService.(*scopedAIHandlerService); ok {
		v.WithSessionHistory(loader)
	}
	if v, ok := aiAssembly.RuntimeService.(*aidelivery.OrchestratedEnhancedAIService); ok {
		v.WithSessionHistory(loader)
	}
	// Agent Copilot shares one session history rule with the first answer (suggest_reply/summary).
	if rt.AICopilot != nil {
		rt.AICopilot.WithSessionHistory(loader)
	}
}

// wireEmailRuntime builds the single-mailbox IMAP channel on demand (no components built when enabled=false).
func wireEmailRuntime(rt *Runtime, conversationService *conversationapp.Service) {
	cfg := rt.Config.Email
	if !cfg.Enabled {
		return
	}
	imapClient := emailinfra.NewGoIMAPClient(cfg, rt.Logger)
	smtpFrom := cfg.SMTP.From
	if smtpFrom == "" {
		smtpFrom = cfg.Username
	}
	smtpSender := emailinfra.NewGoSMTPSender(emailinfra.SMTPConfig{
		Host:        cfg.SMTP.Host,
		Port:        cfg.SMTP.Port,
		Username:    cfg.SMTP.Username,
		Password:    cfg.SMTP.Password,
		From:        smtpFrom,
		UseSTARTTLS: cfg.SMTP.UseSTARTTLS,
		SkipVerify:  cfg.SMTP.SkipVerify,
	})
	rt.smtpSender = smtpSender
	rt.emailAdapter = emaildelivery.NewAdapter(emaildelivery.AdapterDeps{
		IMAP:     imapClient,
		SMTP:     smtpSender,
		Ingestor: conversationService,
		From:     smtpFrom,
		Interval: time.Duration(cfg.PollIntervalSeconds) * time.Second,
		Logger:   rt.Logger,
	})

	// Agent replies outbound via the session channel: when the email channel is enabled, agent messages are sent back to the visitor's mailbox
	NewChannelOutboundDispatcher(rt.DB, rt.emailAdapter, rt.Logger).Register(rt.Bus)
}

// wirePushRuntime builds the mobile push delivery channel on demand (no components built when enabled=false).
// Double-gate fallback layer: malformed credentials (service account JSON / .p8 parse failure) return an
// error at assembly and refuse startup — config.InsecureDefaults' warning surface already rejects missing credentials in production;
// this intercepts "configured but broken". When neither channel has credentials, silently do not subscribe (the warning surface already says so).
func wirePushRuntime(rt *Runtime, wsHub *realtimeplatform.WebSocketHub) error {
	cfg := rt.Config.Push
	if !cfg.Enabled {
		return nil
	}
	var fcm *pushinfra.FCMClient
	if raw := strings.TrimSpace(cfg.FCM.CredentialsJSON); raw != "" {
		client, err := pushinfra.NewFCMClient(raw)
		if err != nil {
			return fmt.Errorf("push.fcm: %w", err)
		}
		fcm = client
	}
	var apns *pushinfra.APNsClient
	if strings.TrimSpace(cfg.APNs.PrivateKey) != "" {
		client, err := pushinfra.NewAPNsClient(cfg.APNs.KeyID, cfg.APNs.TeamID, cfg.APNs.BundleID, cfg.APNs.PrivateKey, cfg.APNs.Sandbox)
		if err != nil {
			return fmt.Errorf("push.apns: %w", err)
		}
		apns = client
	}
	if fcm == nil && apns == nil {
		return nil
	}
	NewPushOutboundDispatcher(rt.DB, wsHub, fcm, apns, rt.Logger).Register(rt.Bus)
	return nil
}

func wireRoutingRuntime(rt *Runtime) *routingapp.Service {
	routingRepo := routinginfra.NewGormRepository(rt.DB)
	// V1.0 convergence B2-1 (docs/v1-convergence-plan.md §6.2): multi-factor scoring engine,
	// assignment scores land in routing_assignments audit; recommendations only affect candidate order, never auto-execute.
	return routingapp.NewService(routingRepo, rt.Bus).AttachBusinessMetrics(rt.BusinessMetrics).
		WithScorer(routingapp.NewDefaultScorer(routingapp.WeightSet{}))
}

func wireRealtimeGateways(rt *Runtime, wsHub *realtimeplatform.WebSocketHub) (*realtimeplatform.WebRTCService, error) {
	turn := iceturn.Config{
		URL:              rt.Config.WebRTC.TURN.URL,
		Realm:            rt.Config.WebRTC.TURN.Realm,
		StaticAuthSecret: rt.Config.WebRTC.TURN.StaticAuthSecret,
		TTL:              rt.Config.WebRTC.TURN.TTL,
	}
	// Assembly-layer fallback gate: paired with config.InsecureDefaults' zero-tolerance warning (double gate).
	if err := turn.Validate(); err != nil {
		return nil, fmt.Errorf("webrtc turn: %w", err)
	}
	ice := iceturn.Assemble(rt.Config.WebRTC.STUNServers, rt.Config.WebRTC.STUNServer, turn.WithDefaults(), time.Now())
	rt.Logger.Infof("WebRTC ICE assembled: %s", ice.Describe())
	webrtcService := realtimeplatform.NewWebRTCService(ice, wsHub)
	wsHub.SetWebRTCService(webrtcService)
	// Phase 3: voice track PC and session WebRTC share the same ICE configuration source (wireRealtimeRuntime
	// assembles voiceHub first).
	rt.voiceHub.SetICEServers(webrtcService.ICEServers())
	rt.RTCGateway = realtimeplatform.NewWebRTCAdapter(webrtcService)
	// The REST delivery surface and WS push consume the same assembly result (ICEConfigSource is implemented by *WebRTCService).
	rt.RTCIceSource = webrtcService
	rt.MessageRouter = realtimeplatform.NewMessageRouter(rt.AIService, wsHub, rt.DB)
	wsHub.SetAIService(rt.AIService)
	// Slice two: hub auto-translation bypass (optional; without assembly, pure broadcast behavior stays).
	if rt.RealtimeTranslateService != nil {
		wsHub.SetSessionTranslationService(rt.RealtimeTranslateService)
	}
	return webrtcService, nil
}

func wireVoiceRuntime(rt *Runtime, webrtcService *realtimeplatform.WebRTCService) error {
	voiceService := voiceapp.NewService(voiceinfra.NewGormRepository(rt.DB), rt.Bus)
	recordingProvider, err := buildVoiceRecordingProvider(rt.Config, rt.Logger)
	if err != nil {
		return err
	}
	transcriptProvider, err := buildVoiceTranscriptProvider(rt.Config, rt.Logger)
	if err != nil {
		return err
	}

	recordingService := voiceapp.NewRecordingService(
		recordingProvider,
		voiceinfra.NewGormRecordingRepository(rt.DB),
		rt.Bus,
	)
	transcriptService := voiceapp.NewTranscriptService(
		transcriptProvider,
		voiceinfra.NewGormTranscriptRepository(rt.DB),
		rt.Bus,
	)

	rt.VoiceCoordinator = voicedelivery.NewCoordinator(voiceService, recordingService, transcriptService)
	webrtcService.SetVoiceLifecycle(rt.VoiceCoordinator)
	rt.VoiceProtocolRegistry = voiceprotocol.NewRegistry()
	_ = rt.VoiceProtocolRegistry.RegisterSignaling(sip.NewVoiceProtocolAdapter())
	_ = rt.VoiceProtocolRegistry.RegisterSignaling(sipws.NewAdapter())
	_ = rt.VoiceProtocolRegistry.RegisterSignaling(pstnprovider.NewAdapter())
	// Hosted PSTN ingress: only mounted when explicitly configured; a missing
	// auth token is a startup error rather than a silently unsigned webhook.
	if rt.Config.Voice.PSTN.Provider == "twilio" {
		if rt.Config.Voice.Twilio.AuthToken == "" {
			return fmt.Errorf("voice.pstn.provider is twilio but voice.twilio.auth_token is empty")
		}
		// RegisterSignaling only errors when registry/adapter are nil; the registry
		// was just created and NewAdapter always returns non-nil, so like the three registrations above the return value is ignored.
		_ = rt.VoiceProtocolRegistry.RegisterSignaling(twiliovoice.NewAdapter(rt.Config.Voice.Twilio.AuthToken))
	}
	_ = rt.VoiceProtocolRegistry.RegisterMedia(voicedelivery.NewWebRTCAdapter(voiceService))
	_ = rt.VoiceProtocolRegistry.RegisterMedia(voicedelivery.NewRTPAdapter())
	_ = rt.VoiceProtocolRegistry.RegisterMedia(voicedelivery.NewSRTPAdapter())
	return nil
}

// newAgentRegistry selects the agent runtime registry by Redis availability:
// with Redis, multi-instance sharing; otherwise degrade to single-node in-memory state.
func newAgentRegistry(db *gorm.DB, redisClient *redis.Client, logger *logrus.Logger) agentapp.RuntimeRegistry {
	if redisClient != nil {
		logger.Info("using redis-backed agent registry for multi-instance support")
		return agentinfra.NewRedisRegistry(redisClient, db, logger)
	}
	logger.Warn("using in-memory agent registry - not suitable for multi-instance deployment")
	return agentinfra.NewInMemoryRegistry()
}

// replayEventBusBacklog startup catch-up (todo 197): after all subscriptions are registered, replay the
// backlog in the Redis stream that is persisted but undelivered (the crash window where XAdd succeeded but the pub/sub notify was lost).
// Only effective for *eventbus.RedisBus (test stubs/nil bus skip); failures only warn and do not block
// startup — replay is a recovery surface; without it we only fall back to old behavior (stream entries linger until next restart), not worth
// making the process fail to start.
func replayEventBusBacklog(bus eventbus.Bus, logger *logrus.Logger) {
	redisBus, ok := bus.(*eventbus.RedisBus)
	if !ok || redisBus == nil {
		return
	}
	replayed, err := redisBus.ReplayStreamBacklog(context.Background())
	if err != nil {
		logger.Warnf("event backlog replay failed: %v", err)
		return
	}
	if replayed > 0 {
		logger.Infof("event backlog replayed %d stream entries", replayed)
	}
}

func wireOperationalServices(rt *Runtime, state *runtimeAssemblyState) {
	slaService := slapp.NewService(slainfra.NewGormRepository(rt.DB), rt.Logger)
	rt.SLAService = slaService
	rt.slaService = slaService

	// automation: a single module instance across HTTP/eventbus/SLA/timer worker,
	// avoiding a split-brain where facade and delivery each hold an instance.
	autoModule := automationapp.NewService(automationinfra.NewGormRepository(rt.DB))
	rt.AutomationHandlerService = automationdelivery.NewHandlerServiceAdapter(autoModule)
	automationdelivery.NewEventBusSubscriber(autoModule).Register(rt.Bus)
	slaService.SetAutomationModule(autoModule)
	rt.automationModule = autoModule
	autoModule.SetTimerBatchSize(rt.Config.Automation.TimerBatchSize)

	rt.CustomerHandlerService = customerdelivery.NewHandlerService(rt.DB)

	// Remote assist: sessions/recordings/annotations (the media surface uses existing WS+RTC, not assembled here);
	// session governance parameters (TTL/agent concurrency cap) wired from config.security.remote_assist.
	rt.AssistHandlerService = assistdelivery.NewHandlerService(
		assistapp.NewAssistService(assistinfra.NewGormRepository(rt.DB), assistapp.Options{
			SessionTTL:        rt.Config.Security.RemoteAssist.SessionTTL,
			MaxActivePerAgent: rt.Config.Security.RemoteAssist.MaxActivePerAgent,
		}))

	// agent: a single module instance across HTTP/group management/routing transfer/workspace.
	agentRepo := agentinfra.NewGormRepository(rt.DB)
	agentRegistry := newAgentRegistry(rt.DB, rt.Redis, rt.Logger)
	agentModule := agentapp.NewService(agentRepo, agentRegistry)
	agentAdapter := agentdelivery.NewHandlerServiceAdapter(agentModule, rt.Logger)
	rt.AgentHandlerService = agentAdapter
	rt.AgentGroupService = agentAdapter
	go agentdelivery.NewRuntimeMaintenance(rt.Logger, agentModule).Start(context.Background())
	state.agentAdapter = agentAdapter

	// statistics: a single module instance across HTTP/eventbus/daily stats worker.
	analyticsModule := analyticsapp.NewService(analyticsinfra.NewGormRepository(rt.DB))
	rt.StatisticsHandlerService = analyticsdelivery.NewHandlerServiceAdapter(analyticsModule)
	analyticsdelivery.NewEventBusSubscriber(analyticsModule).Register(rt.Bus)
	rt.dailyStatsRunner = analyticsdelivery.NewDailyStatsRunner(analyticsModule, rt.Logger)

	satisfactionService := satisfapp.NewService(satisfinfra.NewGormRepository(rt.DB), rt.Logger)
	rt.SatisfactionService = satisfactionService
	rt.satisfactionSvc = satisfactionService
	state.satisfactionService = satisfactionService
	// CSAT mail: rating link base address + SMTP deliverer injected when the email channel is enabled
	//(without a mailer, ScheduleSurvey keeps the old behavior: mark sent directly).
	satisfactionService.SetSurveyLinkBaseURL(rt.Config.Server.PublicBaseURL)
	if rt.smtpSender != nil {
		smtpFrom := rt.Config.Email.SMTP.From
		if smtpFrom == "" {
			smtpFrom = rt.Config.Email.Username
		}
		satisfactionService.SetSurveyMailer(&surveyEmailMailer{sender: rt.smtpSender, from: smtpFrom})
	}

	shiftModule := shiftapp.NewService(shiftinfra.NewGormRepository(rt.DB))
	rt.ShiftService = shiftdelivery.NewHandlerServiceAdapter(shiftModule)
	workspaceModule := workspaceapp.NewService(workspaceinfra.NewGormRepository(rt.DB), agentAdapter)
	rt.WorkspaceService = workspacedelivery.NewHandlerServiceAdapter(workspaceModule)
	macroModule := macroapp.NewService(macroinfra.NewGormRepository(rt.DB))
	rt.MacroService = macrodelivery.NewHandlerServiceAdapter(macroModule)
	appIntegrationModule := appintegrationapp.NewService(appintegrationinfra.NewGormRepository(rt.DB))
	rt.AppIntegrationService = appintegrationdelivery.NewHandlerServiceAdapter(appIntegrationModule)
	customFieldModule := customfieldapp.NewService(customfieldinfra.NewGormRepository(rt.DB))
	rt.CustomFieldService = customfielddelivery.NewHandlerServiceAdapter(customFieldModule)
	rt.KnowledgeDocHandler = knowledgedelivery.NewHandlerServiceWithProvider(rt.DB, state.aiAssembly.KnowledgeProvider(rt.Config))
	// AI first-answer feedback and retrieval analysis (B3-1b §5.3/§8.3): shares the
	// ai_answers table with the scoped recording path (write side in ai/delivery AnswerStore).
	rt.AnswerFeedbackHandler = aidelivery.NewAnswerFeedbackHandler(
		aiapp.NewAnswerFeedbackService(
			aiinfra.NewGormAnswerRepository(rt.DB),
			aiinfra.NewGormAnswerFeedbackRepository(rt.DB),
		),
	)
	// Customer-side recommendations (P2-0 RQ-5): a single module instance across the REST management surface and WS conversion attribution,
	// impression persistence and conversion matching read the same repository; attribution auto-skips without a hub.
	suggestionModule := suggestionapp.NewService(suggestioninfra.NewGormRepository(rt.DB))
	rt.SuggestionService = suggestiondelivery.NewHandlerServiceAdapter(suggestionModule)
	if state.wsHub != nil {
		state.wsHub.SetSuggestionConversionService(suggestionModule)
	}
	rt.GamificationService = gamificationdelivery.NewHandlerService(rt.DB)
	ticketHandler := ticketdelivery.NewHandlerServiceWithDependencies(ticketdelivery.HandlerAssemblyDependencies{
		DB:           rt.DB,
		Logger:       rt.Logger,
		Bus:          rt.Bus,
		SLA:          slaService,
		Satisfaction: satisfactionService,
	}).AttachBusinessMetrics(rt.BusinessMetrics)
	// Ticket reliable event outbox (ticket row, initial status record and event row commit in one transaction):
	// repo and dispatcher for workers to claim and deliver; the repo is also injected into the create path.
	rt.ticketOutbox = ticketoutbox.NewGormRepository(rt.DB)
	rt.ticketOutboxBus = ticketoutbox.NewBusDispatcher(rt.Bus)
	rt.TicketHandlerService = ticketHandler
	rt.TicketReaderService = ticketdelivery.NewReaderServiceAdapter(rt.DB)
	// Visitor tickets (M3 §10 #4): same-source reuse with the management ticket assembly (the same adapter implements
	// the VisitorTicketService narrow interface), routes on the /api/v1 unauthenticated chain.
	rt.VisitorTicketService = ticketHandler

	// Push registration (M3 §10 #5): unauthenticated visitor endpoint write entry (orchestration validation + idempotent persistence),
	// routes on the /api/v1 unauthenticated chain; the delivery side consumes the latest token per session (wired when credentials are in place).
	rt.PushRegistrationService = pushdelivery.NewPushRegistrationAdapter(rt.DB)

	// Outbound webhooks: bus events are subscribed and enqueued (synchronous, persistence only); delivery and retries all go through the background worker.
	webhookService := webhookapp.NewService(webhookinfra.NewGormRepository(rt.DB), rt.Logger)
	webhookService.SetDeliverer(webhookinfra.NewHTTPDeliverer())
	webhookdelivery.NewEventBusSubscriber(webhookService).Register(rt.Bus)
	// The automation call_webhook action reuses the same deliverer (single delivery + audit row).
	autoModule.SetWebhookDispatcher(webhookdelivery.NewAutomationWebhookDispatcher(webhookService))
	rt.webhookService = webhookService
	rt.WebhookHandlerService = webhookdelivery.NewHandlerServiceAdapter(webhookService)

	// Open platform: API Key issuance/revocation management (the X-API-Key auth branch lives in AuthMiddleware).
	apiKeyModule := apikeyapp.NewService(apikeyinfra.NewGormRepository(rt.DB))
	rt.APIKeyService = apikeydelivery.NewHandlerServiceAdapter(apiKeyModule)

	// Quality: rules + optional LLM scoring, scanning through the background worker (assembled only when quality.enabled).
	rt.qualityService = rt.buildQualityService()
	if rt.qualityService != nil {
		rt.QualityHandlerService = qualitydelivery.NewHandlerServiceAdapter(rt.qualityService)
	}
}
func wireTransferRuntime(rt *Runtime, state *runtimeAssemblyState) {
	transferService := routingdelivery.NewHandlerService(routingdelivery.HandlerDependencies{
		DB:                rt.DB,
		Logger:            rt.Logger,
		AI:                rt.AIService,
		Agents:            state.agentAdapter,
		Notifier:          newRoutingTransferNotifier(rt.RealtimeGateway),
		Routing:           routingdelivery.NewSessionTransferAdapter(state.routingApp, rt.Bus),
		Publisher:         rt.Bus,
		Tickets:           ticketdelivery.NewRuntimeAdapter(rt.Bus),
		Conversation:      conversationdelivery.NewRuntimeAdapter(rt.DB, rt.Bus),
		AgentLoad:         agentdelivery.NewTransferRuntimeAdapter(),
		DispatchBatchSize: rt.Config.Routing.DispatchBatchSize,
		ClaimLeaseSeconds: rt.Config.Routing.ClaimLeaseSeconds,
	}).
		// B2-1: the transfer path uses the same scoring engine; assignment audits land in routing_assignments.
		WithScorer(routingapp.NewDefaultScorer(routingapp.WeightSet{}))
	rt.TransferHandlerService = transferService
	rt.transferHandler = transferService
	state.wsHub.SetSessionTransferService(transferService)
}
