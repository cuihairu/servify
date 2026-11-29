package server

import (
	"context"
	"fmt"
	"net/http"

	"servify/apps/server/internal/config"
	agentdelivery "servify/apps/server/internal/modules/agent/delivery"
	aidelivery "servify/apps/server/internal/modules/ai/delivery"
	analyticsdelivery "servify/apps/server/internal/modules/analytics/delivery"
	apikeydelivery "servify/apps/server/internal/modules/api_key/delivery"
	appintegrationdelivery "servify/apps/server/internal/modules/app_integration/delivery"
	assistdelivery "servify/apps/server/internal/modules/assist/delivery"
	automationapp "servify/apps/server/internal/modules/automation/application"
	automationdelivery "servify/apps/server/internal/modules/automation/delivery"
	conversationdelivery "servify/apps/server/internal/modules/conversation/delivery"
	customfielddelivery "servify/apps/server/internal/modules/custom_field/delivery"
	customerdelivery "servify/apps/server/internal/modules/customer/delivery"
	emaildelivery "servify/apps/server/internal/modules/email/delivery"
	emailinfra "servify/apps/server/internal/modules/email/infra"
	gamificationdelivery "servify/apps/server/internal/modules/gamification/delivery"
	knowledgedelivery "servify/apps/server/internal/modules/knowledge/delivery"
	macrodelivery "servify/apps/server/internal/modules/macro/delivery"
	pushdelivery "servify/apps/server/internal/modules/push/delivery"
	qualityapp "servify/apps/server/internal/modules/quality/application"
	qualitydelivery "servify/apps/server/internal/modules/quality/delivery"
	routingdelivery "servify/apps/server/internal/modules/routing/delivery"
	satisfapp "servify/apps/server/internal/modules/satisfaction/application"
	satisfactiondelivery "servify/apps/server/internal/modules/satisfaction/delivery"
	shiftdelivery "servify/apps/server/internal/modules/shift/delivery"
	slapp "servify/apps/server/internal/modules/sla/application"
	sladelivery "servify/apps/server/internal/modules/sla/delivery"
	suggestiondelivery "servify/apps/server/internal/modules/suggestion/delivery"
	ticketdelivery "servify/apps/server/internal/modules/ticket/delivery"
	ticketoutbox "servify/apps/server/internal/modules/ticket/outbox"
	translationdelivery "servify/apps/server/internal/modules/translation/delivery"
	voicedelivery "servify/apps/server/internal/modules/voice/delivery"
	webhookapp "servify/apps/server/internal/modules/webhook/application"
	webhookdelivery "servify/apps/server/internal/modules/webhook/delivery"
	workspacedelivery "servify/apps/server/internal/modules/workspace/delivery"
	svcmetrics "servify/apps/server/internal/observability/metrics"
	oidcplatform "servify/apps/server/internal/platform/auth/oidc"
	"servify/apps/server/internal/platform/channel"
	"servify/apps/server/internal/platform/channel/chatconnector"
	"servify/apps/server/internal/platform/eventbus"
	realtimeplatform "servify/apps/server/internal/platform/realtime"
	"servify/apps/server/internal/platform/voiceprotocol"

	"github.com/redis/go-redis/v9"
	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Runtime owns the service graph used by the HTTP server.
type Runtime struct {
	Config *config.Config
	Logger *logrus.Logger
	DB     *gorm.DB
	Redis  *redis.Client
	Bus    eventbus.Bus

	AIService        aidelivery.RuntimeService
	AIHandlerService aidelivery.HandlerService
	AICopilot        *aidelivery.AgentCopilotService
	// AnswerFeedbackHandler AI first-answer feedback and retrieval analysis (B3-1b §5.3/§8.3).
	AnswerFeedbackHandler     *aidelivery.AnswerFeedbackHandler
	TranslationHandlerService translationdelivery.HandlerService
	// TranslationPreferenceHandlerService session translation language preference (Phase 1 slice one).
	TranslationPreferenceHandlerService translationdelivery.PreferenceHandlerService
	// RealtimeTranslateService session message auto translation (Phase 1 slice two, hub consumer,
	// agent read direction).
	RealtimeTranslateService translationdelivery.RealtimeTranslateService
	// RealtimeVisitorTranslateService agent message auto translation (Phase 1 slice three, agent
	// send-path consumer, visitor read direction).
	RealtimeVisitorTranslateService translationdelivery.RealtimeTranslateService
	// HistoryTranslateService history message batch annotation (Phase 1 wrap-up, workspace history
	// surface consumer, agent read direction).
	HistoryTranslateService translationdelivery.HistoryTranslateService
	// VoiceTranslationRuntime voice translation channel (Phase 2 slice two b-2; unconfigured ai.asr
	// = nil = neither channel nor routes assembled).
	VoiceTranslationRuntime translationdelivery.VoiceStreamStarter
	wsRuntime               websocketRunner
	voiceHub                *realtimeplatform.VoiceHub
	RealtimeGateway         realtimeplatform.RealtimeGateway
	RTCGateway              realtimeplatform.RTCGateway
	RTCIceSource            realtimeplatform.ICEConfigSource
	MessageRouter           realtimeplatform.MessageRouterRuntime
	ConversationHandler     conversationdelivery.HandlerService
	// TranslationStore history translation persistence (cross-page cache slice: workspace history annotation writes
	// translations into messages.metadata keyed by language; re-opening a page skips re-translation).
	TranslationStore         conversationdelivery.TranslationPersistence
	VoiceCoordinator         *voicedelivery.Coordinator
	VoiceProtocolRegistry    *voiceprotocol.Registry
	CustomerHandlerService   customerdelivery.HandlerService
	AgentHandlerService      agentdelivery.HandlerService
	AgentGroupService        agentdelivery.AgentGroupService
	TicketHandlerService     ticketdelivery.HandlerService
	VisitorTicketService     ticketdelivery.VisitorTicketService
	PushRegistrationService  pushdelivery.PushRegistrationService
	VisitorMessagesService   conversationdelivery.VisitorMessagesService
	TicketReaderService      *ticketdelivery.ReaderServiceAdapter
	TransferHandlerService   routingdelivery.HandlerService
	SatisfactionService      satisfactiondelivery.SatisfactionService
	WorkspaceService         workspacedelivery.HandlerService
	MacroService             macrodelivery.HandlerService
	AppIntegrationService    appintegrationdelivery.HandlerService
	CustomFieldService       customfielddelivery.HandlerService
	StatisticsHandlerService analyticsdelivery.HandlerService
	SLAService               sladelivery.SLAService
	ShiftService             shiftdelivery.HandlerService
	AutomationHandlerService automationdelivery.HandlerService
	KnowledgeDocHandler      knowledgedelivery.HandlerService
	SuggestionService        suggestiondelivery.HandlerService
	GamificationService      gamificationdelivery.HandlerService
	WebhookHandlerService    webhookdelivery.HandlerService
	QualityHandlerService    qualitydelivery.HandlerService
	AssistHandlerService     assistdelivery.HandlerService
	APIKeyService            apikeydelivery.HandlerService
	OpenConversationReader   conversationdelivery.OpenConversationReader
	GuestTokenIssuer         conversationdelivery.GuestTokenIssuer
	VisitorReadService       conversationdelivery.VisitorReadService
	// ConversationTimeline read-only surface of the session service process timeline (V1.0 convergence B1-2).
	ConversationTimeline *conversationdelivery.TimelineAdapter
	OIDCProvider         *oidcplatform.Provider
	HTTPMetrics          *svcmetrics.HTTPMetrics
	BusinessMetrics      *svcmetrics.BusinessMetrics

	// Private fields for worker access only
	dailyStatsRunner *analyticsdelivery.DailyStatsRunner
	slaService       *slapp.SLAService
	webhookService   *webhookapp.Service
	qualityService   *qualityapp.QualityService
	emailAdapter     *emaildelivery.Adapter
	smtpSender       *emailinfra.GoSMTPSender
	satisfactionSvc  *satisfapp.SatisfactionService
	transferHandler  *routingdelivery.HandlerServiceAdapter
	automationModule *automationapp.Service
	chatConnectors   *chatconnector.Supervisor
	chatPayloads     *channel.LocalPayloadStore
	chatReplay       *ChatInboxReplayer
	chatNotifier     *chatConnectorNotifier
	ticketOutbox     *ticketoutbox.GormRepository
	ticketOutboxBus  *ticketoutbox.BusDispatcher
}

type websocketRunner interface {
	Run()
}

// BuildRuntime wires the current modular-monolith runtime behind an explicit assembly boundary.
func BuildRuntime(cfg *config.Config, logger *logrus.Logger, db *gorm.DB, redisClient *redis.Client, bus eventbus.Bus) (*Runtime, error) {
	rt := &Runtime{
		Config: cfg,
		Logger: logger,
		DB:     db,
		Redis:  redisClient,
		Bus:    bus,
	}

	initializeObservability(rt)

	state := &runtimeAssemblyState{}
	state.routingApp = wireRoutingRuntime(rt)

	transferAdapter := routingdelivery.NewSessionTransferAdapter(state.routingApp, rt.Bus)
	aiAssembly, err := wireAIRuntime(rt, transferAdapter)
	if err != nil {
		return nil, err
	}
	state.aiAssembly = aiAssembly

	wsHub, voiceHub := wireRealtimeRuntime(rt)
	state.wsHub = wsHub
	historyAdapter, err := wireConversationRuntime(rt, wsHub, voiceHub)
	if err != nil {
		return nil, err
	}
	attachSessionHistory(rt, aiAssembly, historyAdapter, transferAdapter)
	if err := wirePushRuntime(rt, wsHub); err != nil {
		return nil, err
	}
	webrtcService, err := wireRealtimeGateways(rt, wsHub)
	if err != nil {
		return nil, err
	}
	if err := wireVoiceRuntime(rt, webrtcService); err != nil {
		return nil, err
	}

	wireOperationalServices(rt, state)
	wireTransferRuntime(rt, state)

	// Startup catch-up (todo 197): after all event subscriptions are registered, replay the backlog in the Redis stream
	// that is persisted but undelivered (crash window: XAdd succeeded, pub/sub notify lost).
	replayEventBusBacklog(rt.Bus, rt.Logger)

	// OIDC SSO: fail fast on a configured-but-broken provider so a server
	// never comes up advertising SSO it cannot serve.
	if cfg.OIDC.Enabled {
		provider, err := oidcplatform.NewFromConfig(context.Background(), cfg.OIDC, cfg.Server.Environment)
		if err != nil {
			return nil, fmt.Errorf("oidc provider: %w", err)
		}
		rt.OIDCProvider = provider
	}
	return rt, nil
}

func (rt *Runtime) Start() error {
	if rt.wsRuntime != nil {
		go rt.wsRuntime.Run()
	}
	if rt.voiceHub != nil {
		go rt.voiceHub.Run()
	}
	return rt.MessageRouter.Start()
}

func (rt *Runtime) Stop(context.Context) error {
	if rt.MessageRouter == nil {
		return nil
	}
	return rt.MessageRouter.Stop()
}

// Router builds the HTTP router for this runtime.
func (rt *Runtime) Router() http.Handler {
	return BuildRouter(rt.RouterDependencies())
}

// StatisticsServiceForWorker returns the daily-stats runner for worker use.
func (rt *Runtime) StatisticsServiceForWorker() *analyticsdelivery.DailyStatsRunner {
	return rt.dailyStatsRunner
}

// SLAServiceForWorker returns the SLA monitor for worker use.
func (rt *Runtime) SLAServiceForWorker() slapp.SLAMonitor {
	if rt.slaService == nil {
		return nil
	}
	return rt.slaService
}

// WebhookDeliveryForWorker returns the webhook delivery processor for worker use.
func (rt *Runtime) WebhookDeliveryForWorker() webhookapp.Processor {
	return rt.webhookService
}

// TicketOutboxForWorker returns the ticket reliable-event outbox processor
// for worker use. nil (when the outbox repo was not wired) keeps the worker
// unregistered.
func (rt *Runtime) TicketOutboxForWorker() ticketoutbox.WorkerContract {
	if rt.ticketOutbox == nil || rt.ticketOutboxBus == nil {
		return nil
	}
	return &ticketoutbox.Processor{Repo: rt.ticketOutbox, Dispatcher: rt.ticketOutboxBus}
}

// EmailPollAdapterForWorker returns the email poll adapter when the email channel
// is enabled; nil keeps the poll worker unregistered.
func (rt *Runtime) EmailPollAdapterForWorker() emaildelivery.PollProcessor {
	if rt.emailAdapter == nil {
		return nil
	}
	return rt.emailAdapter
}

// QualityScanForWorker returns the quality review scanner when quality review is
// enabled; nil keeps the scan worker unregistered.
func (rt *Runtime) QualityScanForWorker() *qualityapp.QualityService {
	return rt.qualityService
}

// WaitingQueueForWorker returns the waiting-queue dispatcher when auto dispatch is
// enabled; nil keeps the dispatch worker unregistered (manual trigger still works).
func (rt *Runtime) WaitingQueueForWorker() *routingdelivery.HandlerServiceAdapter {
	if !rt.Config.Routing.Enabled {
		return nil
	}
	return rt.transferHandler
}

// SurveysForWorker returns the satisfaction service for the survey email worker.
// For the worker itself, a service with a nil mailer is a no-op (returns directly); no switch check needed.
func (rt *Runtime) SurveysForWorker() satisfapp.SurveyEmailProcessor {
	return rt.satisfactionSvc
}

// AutomationTimersForWorker returns the delay-timer processor for worker use.
// Returns a single module instance (which itself is the TimerProcessor) — event subscriptions and the webhook
// dispatcher are both assembled on it; the call_webhook action after a delay expires depends on it.
func (rt *Runtime) AutomationTimersForWorker() automationapp.TimerProcessor {
	if rt.automationModule == nil {
		return nil
	}
	return rt.automationModule
}

// ChatConnectorsForWorker returns the chat connector supervisor once the chat
// channel wiring builds it; nil keeps the chat poll worker unregistered.
func (rt *Runtime) ChatConnectorsForWorker() *chatconnector.Supervisor {
	return rt.chatConnectors
}

// ChatPayloadStoreForWorker returns the raw-payload retention store once the
// chat channel wiring builds it; nil keeps the retention worker unregistered
// (retention off is an observable configuration, not a failure).
func (rt *Runtime) ChatPayloadStoreForWorker() *channel.LocalPayloadStore {
	return rt.chatPayloads
}

// ChatInboxReplayer returns the chat inbox replay tooling once the chat
// channel wiring builds it; nil keeps the replay endpoints unregistered
// (404), mirroring the other chat ops faces.
func (rt *Runtime) ChatInboxReplayer() *ChatInboxReplayer {
	return rt.chatReplay
}

func (rt *Runtime) RouterDependencies() Dependencies {
	return Dependencies{
		Config:                    rt.Config,
		Logger:                    rt.Logger,
		DB:                        rt.DB,
		Redis:                     rt.Redis,
		AIService:                 rt.AIService,
		AIHandlerService:          rt.AIHandlerService,
		AICopilot:                 rt.AICopilot,
		AnswerFeedbackHandler:     rt.AnswerFeedbackHandler,
		TranslationHandlerService: rt.TranslationHandlerService,

		TranslationPreferenceHandlerService: rt.TranslationPreferenceHandlerService,
		RealtimeTranslateService:            rt.RealtimeTranslateService,
		RealtimeVisitorTranslateService:     rt.RealtimeVisitorTranslateService,
		HistoryTranslateService:             rt.HistoryTranslateService,
		RealtimeGateway:                     rt.RealtimeGateway,
		VoiceTranslationRuntime:             rt.VoiceTranslationRuntime,
		VoiceHub:                            rt.voiceHub,
		RTCGateway:                          rt.RTCGateway,
		RTCIceSource:                        rt.RTCIceSource,
		MessageRouter:                       rt.MessageRouter,
		ConversationHandler:                 rt.ConversationHandler,
		TranslationStore:                    rt.TranslationStore,
		VoiceCoordinator:                    rt.VoiceCoordinator,
		VoiceProtocolRegistry:               rt.VoiceProtocolRegistry,
		CustomerHandlerService:              rt.CustomerHandlerService,
		AgentHandlerService:                 rt.AgentHandlerService,
		AgentGroupService:                   rt.AgentGroupService,
		TicketHandlerService:                rt.TicketHandlerService,
		VisitorTicketService:                rt.VisitorTicketService,
		PushRegistrationService:             rt.PushRegistrationService,
		VisitorMessagesService:              rt.VisitorMessagesService,
		TicketReaderService:                 rt.TicketReaderService,
		TransferHandlerService:              rt.TransferHandlerService,
		SatisfactionService:                 rt.SatisfactionService,
		WorkspaceService:                    rt.WorkspaceService,
		MacroService:                        rt.MacroService,
		AppIntegrationService:               rt.AppIntegrationService,
		CustomFieldService:                  rt.CustomFieldService,
		StatisticsHandlerService:            rt.StatisticsHandlerService,
		SLAService:                          rt.SLAService,
		ShiftService:                        rt.ShiftService,
		AutomationHandlerService:            rt.AutomationHandlerService,
		KnowledgeDocHandler:                 rt.KnowledgeDocHandler,
		SuggestionService:                   rt.SuggestionService,
		GamificationService:                 rt.GamificationService,
		WebhookHandlerService:               rt.WebhookHandlerService,
		QualityHandlerService:               rt.QualityHandlerService,
		AssistHandlerService:                rt.AssistHandlerService,
		APIKeyService:                       rt.APIKeyService,
		OpenConversationReader:              rt.OpenConversationReader,
		GuestTokenIssuer:                    rt.GuestTokenIssuer,
		VisitorReadService:                  rt.VisitorReadService,
		ConversationTimeline:                rt.ConversationTimeline,
		OIDCProvider:                        rt.OIDCProvider,
		HTTPMetrics:                         rt.HTTPMetrics,
		ChatConnectors:                      rt.chatConnectors,
		ChatInboxReplay:                     rt.chatReplay,
		ChatConnectorNotifier:               rt.chatNotifier,
	}
}
