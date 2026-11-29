package server

import (
	"context"
	"fmt"

	"servify/apps/server/internal/config"
	"servify/apps/server/internal/models"
	aimodule "servify/apps/server/internal/modules/ai/application"
	aidelivery "servify/apps/server/internal/modules/ai/delivery"
	routingdelivery "servify/apps/server/internal/modules/routing/delivery"
	svcmetrics "servify/apps/server/internal/observability/metrics"
	"servify/apps/server/internal/platform/configscope"

	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

type scopedAIRuntimeService struct {
	cfg            *config.Config
	logger         *logrus.Logger
	resolver       *configscope.Resolver
	fallback       aidelivery.RuntimeService
	businessMeter  *svcmetrics.BusinessMetrics
	historyLoader  aidelivery.SessionHistoryLoader
	agentToolPorts aidelivery.AgentToolPorts
	// answerStore first-answer persistence (B3-1b §5.3): WS answers (single-shot and streaming final frame)
	// persist to ai_answers on the side and backfill answer_id after success.
	answerStore aidelivery.AnswerStore
	db          *gorm.DB
	routing     routingdelivery.RuntimeService
}

func NewScopedAIRuntimeService(cfg *config.Config, logger *logrus.Logger, db *gorm.DB, fallback aidelivery.RuntimeService, businessMeter *svcmetrics.BusinessMetrics, routing routingdelivery.RuntimeService) aidelivery.RuntimeService {
	if logger == nil {
		logger = logrus.StandardLogger()
	}
	resolver := configscope.NewResolver(
		cfg,
		configscope.WithTenantOpenAIProvider(configscope.NewGormTenantConfigProvider(db)),
		configscope.WithWorkspaceOpenAIProvider(configscope.NewGormWorkspaceConfigProvider(db)),
		configscope.WithTenantDifyProvider(configscope.NewGormTenantConfigProvider(db)),
		configscope.WithWorkspaceDifyProvider(configscope.NewGormWorkspaceConfigProvider(db)),
		configscope.WithTenantWeKnoraProvider(configscope.NewGormTenantConfigProvider(db)),
		configscope.WithWorkspaceWeKnoraProvider(configscope.NewGormWorkspaceConfigProvider(db)),
		configscope.WithTenantRagFlowProvider(configscope.NewGormTenantConfigProvider(db)),
		configscope.WithWorkspaceRagFlowProvider(configscope.NewGormWorkspaceConfigProvider(db)),
	)
	return &scopedAIRuntimeService{
		cfg:            cfg,
		logger:         logger,
		resolver:       resolver,
		fallback:       fallback,
		businessMeter:  businessMeter,
		answerStore:    aidelivery.NewGormAnswerStore(db),
		db:             db,
		routing:        routing,
		agentToolPorts: newScopedAgentToolPorts(db, routing),
	}
}

// WithSessionHistory injects the session history read source (multi-turn context). Startup assembly backfills it
// after the conversation service is built; nil safe, chained style unified.
func (s *scopedAIRuntimeService) WithSessionHistory(loader aidelivery.SessionHistoryLoader) aidelivery.RuntimeService {
	if s == nil {
		return s
	}
	s.historyLoader = loader
	return s
}

func (s *scopedAIRuntimeService) ProcessQuery(ctx context.Context, query string, sessionID string) (*aidelivery.AIResponse, error) {
	resp, err := s.processQueryDefault(ctx, query, sessionID)
	if err == nil {
		// First-answer persistence (B3-1b): persist to ai_answers on the side and backfill answer_id.
		aidelivery.RecordResponse(ctx, s.answerStore, query, sessionID, resp)
	}
	return resp, err
}

func (s *scopedAIRuntimeService) processQueryDefault(ctx context.Context, query string, sessionID string) (*aidelivery.AIResponse, error) {
	service := s.buildService(ctx)
	if service == nil {
		return nil, nil
	}
	ports := scopedAgentToolPorts{db: s.db, session: sessionID, handoff: s.routing}
	if ports.db != nil && ports.handoff != nil && aimodule.ShouldTransferToHuman(query, nil) {
		sessionScope, err := ports.toolContext(ctx)
		if err != nil {
			return nil, err
		}
		ctx = sessionScope
	}
	return service.ProcessQuery(ctx, query, sessionID)
}

// ProcessQueryStream streaming first-answer passthrough: delegates when the request-level rebuilt instance has streaming capability;
// otherwise errors explicitly and the caller (WS hub) falls back to the non-streaming path. Nil safe, same rules as other methods.
// The final Done event's complete first answer is persisted on the side through a wrapper channel (B3-1b).
func (s *scopedAIRuntimeService) ProcessQueryStream(ctx context.Context, query string, sessionID string) (<-chan aidelivery.AIStreamEvent, error) {
	if s == nil {
		return nil, fmt.Errorf("ai streaming unavailable")
	}
	service := s.buildService(ctx)
	streamer, ok := service.(aidelivery.RuntimeQueryStreamer)
	if !ok {
		return nil, fmt.Errorf("ai streaming unavailable for this request scope")
	}
	stream, err := streamer.ProcessQueryStream(ctx, query, sessionID)
	if err != nil {
		return nil, err
	}
	return aidelivery.RecordingStreamChan(ctx, s.answerStore, query, sessionID, stream), nil
}

func (s *scopedAIRuntimeService) ShouldTransferToHuman(query string, sessionHistory []models.Message) bool {
	if s == nil || s.fallback == nil {
		return false
	}
	return s.fallback.ShouldTransferToHuman(query, sessionHistory)
}

func (s *scopedAIRuntimeService) GetSessionSummary(messages []models.Message) (string, error) {
	if s == nil || s.fallback == nil {
		return "", nil
	}
	return s.fallback.GetSessionSummary(messages)
}

func (s *scopedAIRuntimeService) GetStatus(ctx context.Context) map[string]interface{} {
	service := s.buildService(ctx)
	if service == nil {
		return nil
	}
	return service.GetStatus(ctx)
}

func (s *scopedAIRuntimeService) buildService(ctx context.Context) aidelivery.RuntimeService {
	if s == nil {
		return nil
	}
	// knowledge.provider=pgvector/local is global config; request-level rebuild does not know it; same
	// priority as BuildAIAssembly — at declaration time use the startup-assembled global instance.
	if s.cfg != nil && isGlobalKnowledgeProvider(s.cfg.Knowledge.Provider) && s.fallback != nil {
		return s.fallback
	}
	if s.resolver == nil {
		return s.fallback
	}
	openAIConfig := s.resolver.ResolveOpenAI(ctx, nil)
	difyConfig := s.resolver.ResolveDify(ctx, nil)
	weKnoraConfig := s.resolver.ResolveWeKnora(ctx, nil)
	ragFlowConfig := s.resolver.ResolveRagFlow(ctx, nil)
	aiCfg := config.AIConfig{}
	if s.cfg != nil {
		aiCfg = s.cfg.AI
	}
	return runtimeServiceFromResolvedConfig(
		openAIConfig,
		difyConfig,
		ragFlowConfig,
		weKnoraConfig,
		aiCfg,
		s.logger,
		s.businessMeter,
		s.historyLoader,
		s.agentToolPorts,
	)
}
