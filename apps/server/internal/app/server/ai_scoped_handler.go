package server

import (
	"context"
	"sync"

	"servify/apps/server/internal/config"
	aidelivery "servify/apps/server/internal/modules/ai/delivery"
	routingdelivery "servify/apps/server/internal/modules/routing/delivery"
	svcmetrics "servify/apps/server/internal/observability/metrics"
	"servify/apps/server/internal/platform/configscope"
	llmfactory "servify/apps/server/internal/platform/llm/factory"
	"servify/apps/server/internal/platform/llm/openai"

	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

type scopedAIHandlerService struct {
	cfg           *config.Config
	logger        *logrus.Logger
	resolver      *configscope.Resolver
	fallback      aidelivery.HandlerService
	startup       aidelivery.RuntimeService
	businessMeter *svcmetrics.BusinessMetrics
	// answerStore first-answer persistence (B3-1b §5.3): after a REST answer succeeds, persist to ai_answers.
	answerStore    aidelivery.AnswerStore
	agentToolPorts aidelivery.AgentToolPorts

	mu                       sync.RWMutex
	knowledgeProviderEnabled *bool
	historyLoader            aidelivery.SessionHistoryLoader
}

func NewScopedAIHandlerService(cfg *config.Config, logger *logrus.Logger, db *gorm.DB, fallback aidelivery.HandlerService, startup aidelivery.RuntimeService, businessMeter *svcmetrics.BusinessMetrics, routing routingdelivery.RuntimeService) aidelivery.HandlerService {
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
	return &scopedAIHandlerService{
		cfg:            cfg,
		logger:         logger,
		resolver:       resolver,
		fallback:       fallback,
		startup:        startup,
		businessMeter:  businessMeter,
		answerStore:    aidelivery.NewGormAnswerStore(db),
		agentToolPorts: newScopedAgentToolPorts(db, routing),
	}
}

func (s *scopedAIHandlerService) ProcessQuery(ctx context.Context, query string, sessionID string) (interface{}, error) {
	service := s.buildService(ctx)
	result, err := aidelivery.NewHandlerServiceAdapter(service).ProcessQuery(ctx, query, sessionID)
	if err == nil {
		// First-answer persistence (B3-1b): persist to ai_answers on the side and backfill answer_id; failure does not block.
		if resp, ok := result.(*aidelivery.AIResponse); ok {
			aidelivery.RecordResponse(ctx, s.answerStore, query, sessionID, resp)
		}
	}
	return result, err
}

func (s *scopedAIHandlerService) GetStatus(ctx context.Context) map[string]interface{} {
	service := s.buildService(ctx)
	return aidelivery.NewHandlerServiceAdapter(service).GetStatus(ctx)
}

func (s *scopedAIHandlerService) GetMetrics() (*aidelivery.AIMetrics, bool) {
	if s == nil || s.fallback == nil {
		return nil, false
	}
	return s.fallback.GetMetrics()
}

func (s *scopedAIHandlerService) UploadKnowledgeDocument(ctx context.Context, title, content string, tags []string) error {
	service := s.buildService(ctx)
	return aidelivery.NewHandlerServiceAdapter(service).UploadKnowledgeDocument(ctx, title, content, tags)
}

func (s *scopedAIHandlerService) SyncKnowledgeBase(ctx context.Context) error {
	service := s.buildService(ctx)
	return aidelivery.NewHandlerServiceAdapter(service).SyncKnowledgeBase(ctx)
}

func (s *scopedAIHandlerService) SetKnowledgeProviderEnabled(enabled bool) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	s.knowledgeProviderEnabled = &enabled
	s.mu.Unlock()
	if s.fallback == nil {
		return true
	}
	return s.fallback.SetKnowledgeProviderEnabled(enabled)
}

func (s *scopedAIHandlerService) ResetCircuitBreaker() bool {
	if s == nil || s.fallback == nil {
		return false
	}
	return s.fallback.ResetCircuitBreaker()
}

// WithSessionHistory injects the session history read source (multi-turn context). Startup assembly backfills it
// after the conversation service is built; nil safe, chained style consistent with field setters.
func (s *scopedAIHandlerService) WithSessionHistory(loader aidelivery.SessionHistoryLoader) aidelivery.HandlerService {
	if s == nil {
		return s
	}
	s.historyLoader = loader
	return s
}

func (s *scopedAIHandlerService) buildService(ctx context.Context) aidelivery.RuntimeService {
	if s == nil {
		return nil
	}
	// knowledge.provider=pgvector/local is global config (self-built knowledge base, reusing the main
	// DB connection); request-level rebuild does not know it; same priority as BuildAIAssembly — at declaration
	// time, directly use the startup-assembled global instance.
	if s.cfg != nil && isGlobalKnowledgeProvider(s.cfg.Knowledge.Provider) && s.startup != nil {
		return s.applyRuntimeOverrides(s.startup)
	}
	if s.resolver == nil {
		return s.applyRuntimeOverrides(runtimeServiceFromResolvedConfig(config.OpenAIConfig{}, config.DifyConfig{}, config.RagFlowConfig{}, config.WeKnoraConfig{}, s.aiConfig(), s.logger, s.businessMeter, s.historyLoader, s.agentToolPorts))
	}
	openAIConfig := s.resolver.ResolveOpenAI(ctx, nil)
	difyConfig := s.resolver.ResolveDify(ctx, nil)
	weKnoraConfig := s.resolver.ResolveWeKnora(ctx, nil)
	ragFlowConfig := s.resolver.ResolveRagFlow(ctx, nil)
	return s.applyRuntimeOverrides(runtimeServiceFromResolvedConfig(openAIConfig, difyConfig, ragFlowConfig, weKnoraConfig, s.aiConfig(), s.logger, s.businessMeter, s.historyLoader, s.agentToolPorts))
}

// aiConfig returns the global AI config section (provider selection + anthropic parameter family);
// nil cfg is safe (test path), falling back to the zero value = openai default behavior.
func (s *scopedAIHandlerService) aiConfig() config.AIConfig {
	if s == nil || s.cfg == nil {
		return config.AIConfig{}
	}
	return s.cfg.AI
}

// runtimeServiceFromResolvedConfig rebuilds the orchestration service from the resolved tenant/workspace config.
// Knowledge source selection shares the selectKnowledgeSource facade with startup-time BuildAIAssembly, but
// checkHealth=false: request-level rebuild does no health probing (even an unreachable BaseURL is pure construction); at runtime
// external knowledge source failures are handled by the orchestration service's circuitBreaker. aiCfg only takes the global
// side (provider selection + anthropic parameters + confidence gate); the openai parameter surface comes from the scope resolution
// result; historyLoader is passed through to the orchestration service for multi-turn context (nil = single turn).
func runtimeServiceFromResolvedConfig(openAIConfig config.OpenAIConfig, difyConfig config.DifyConfig, ragFlowConfig config.RagFlowConfig, weKnoraConfig config.WeKnoraConfig, aiCfg config.AIConfig, logger *logrus.Logger, businessMeter *svcmetrics.BusinessMetrics, historyLoader aidelivery.SessionHistoryLoader, agentToolPorts aidelivery.AgentToolPorts) aidelivery.RuntimeService {
	if logger == nil {
		logger = logrus.StandardLogger()
	}
	// With checkHealth=false the selection chain yields no error by contract (all error paths live inside health checks),
	// request-level rebuild does no health probing; runtime failures are handled by the orchestration service's circuitBreaker.
	source, _ := selectKnowledgeSource(ragFlowConfig, difyConfig, weKnoraConfig, knowledgeSourceOptions{
		checkHealth: false,
		logger:      logger,
	})
	baseAI := aidelivery.NewAIService(openAIConfig.APIKey, openAIConfig.BaseURL)
	baseAI.InitializeKnowledgeBase()
	factoryCfg := llmfactory.Config{
		Provider:  aiCfg.Provider,
		OpenAI:    openAIConfig,
		Anthropic: aiCfg.Anthropic,
	}
	// The selection has passed both the config layer and startup assembly gates so it must be a legal value; on anomaly fall back to
	// openai direct (consistent with historical behavior) instead of failing the whole request-level rebuild.
	llmProvider, err := llmfactory.New(factoryCfg)
	if err != nil {
		logger.Warnf("scoped AI rebuild: %v; falling back to openai provider", err)
		llmProvider = openai.NewProvider(openAIConfig.APIKey, openAIConfig.BaseURL)
	}
	model, temperature, maxTokens, timeoutMs := llmfactory.RuntimeParams(factoryCfg)
	// AttachBusinessMetrics attaches process-level business metrics (nil safe); AI request metrics are
	// recorded in OrchestratedEnhancedAIService.ProcessQueryEnhanced.
	orchestrated := source.buildOrchestrated(baseAI, llmProvider, aidelivery.AIRuntimeParams{
		Model:                      model,
		Temperature:                temperature,
		MaxTokens:                  maxTokens,
		TimeoutMs:                  timeoutMs,
		HandoffEnabled:             aiCfg.Handoff.Enabled,
		HandoffConfidenceThreshold: aiCfg.Handoff.ConfidenceThreshold,
		NoEvidence: aidelivery.NoEvidencePolicy{
			ZeroHitAction:       aidelivery.NoEvidenceAction(aiCfg.NoEvidence.ZeroHitAction),
			LowConfidenceAction: aidelivery.NoEvidenceAction(aiCfg.NoEvidence.LowConfidenceAction),
			ConfidenceThreshold: aiCfg.NoEvidence.ConfidenceThreshold,
		},
	}, logger, agentToolPorts)
	return orchestrated.WithSessionHistory(historyLoader).AttachBusinessMetrics(businessMeter)
}

func (s *scopedAIHandlerService) applyRuntimeOverrides(service aidelivery.RuntimeService) aidelivery.RuntimeService {
	if s == nil || service == nil {
		return service
	}
	enhanced, ok := service.(aidelivery.EnhancedRuntimeService)
	if !ok {
		return service
	}
	s.mu.RLock()
	enabled := s.knowledgeProviderEnabled
	s.mu.RUnlock()
	if enabled != nil {
		enhanced.SetKnowledgeProviderEnabled(*enabled)
	}
	return service
}
