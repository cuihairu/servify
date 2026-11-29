package server

import (
	"context"
	"fmt"
	"time"

	"servify/apps/server/internal/config"
	aidelivery "servify/apps/server/internal/modules/ai/delivery"
	"servify/apps/server/internal/platform/knowledgeprovider"
	difykp "servify/apps/server/internal/platform/knowledgeprovider/dify"
	ragflowkp "servify/apps/server/internal/platform/knowledgeprovider/ragflow"
	weknorakp "servify/apps/server/internal/platform/knowledgeprovider/weknora"
	"servify/apps/server/internal/platform/llm"
	"servify/apps/server/pkg/dify"
	"servify/apps/server/pkg/ragflow"
	"servify/apps/server/pkg/weknora"

	"github.com/sirupsen/logrus"
)

// knowledgeSource is the unified view of the "selected knowledge source": startup-time BuildAIAssembly and request-level
// runtimeServiceFromResolvedConfig share the same selection and construction logic (the previous two if-else
// blocks had actually drifted: the request level lacked the pgvector branch and health degradation; see the P2-6 eighth-slice fix record).
// dataset/kb ids are held internally by each driver (difykp/weknorakp NewProvider inputs), no need to surface them.
//
// Runtime external knowledge source failures are handled by the orchestration service's circuitBreaker; for the startup selection's health
// checks and require semantics see knowledgeSourceOptions. The real degradation switch is
// cfg.Fallback.Enabled。
type knowledgeSource struct {
	driver knowledgeprovider.KnowledgeProvider
	id     string // dify / weknora / pgvector; empty = no external knowledge source
}

func (s knowledgeSource) present() bool { return s.driver != nil }

// buildOrchestrated constructs the orchestration service with the selected knowledge source and injects outbound model parameters
// (the config family for ai.provider is exported; zero value = provider-side default fallback). Business metrics
// are attached by the caller via AttachBusinessMetrics as needed (not attached at startup, attached at request level — keeping the existing
// attach asymmetry).
func (s knowledgeSource) buildOrchestrated(base *aidelivery.AIService, llmProvider llm.LLMProvider, params aidelivery.AIRuntimeParams, logger *logrus.Logger, toolPorts ...aidelivery.AgentToolPorts) *aidelivery.OrchestratedEnhancedAIService {
	return aidelivery.NewOrchestratedEnhancedAIService(base, llmProvider, s.driver, s.id, logger, toolPorts...).
		WithRuntimeParams(params)
}

type knowledgeSourceOptions struct {
	// checkHealth: true at startup (probe reachability before selecting a source); false at request level (pure construction,
	// an unreachable BaseURL still succeeds; runtime failures are handled by the circuitBreaker).
	checkHealth bool
	// requireHealthy: startup fails when the health check fails (the composite semantics of
	// RequireKnowledgeProviderHealthy / RequireWeKnoraHealthy).
	requireHealthy bool
	// fallbackEnabled passes through cfg.Fallback.Enabled: when weknora health fails and require is off,
	// true degrades to a no-knowledge-source run, false fails startup.
	fallbackEnabled bool
	healthTimeout   time.Duration
	logger          *logrus.Logger
}

// selectKnowledgeSource is the unified knowledge source selection chain: ragflow (optional health check, degrade to dify on health failure)
// → dify (optional health check, degrade to weknora on health failure) → weknora (optional
// health check). pgvector does not enter this function: it is global-declared + in-process driver (bound to DB and
// embedding instances), and the caller wires the startup-assembled instance directly.
func selectKnowledgeSource(ragFlowConfig config.RagFlowConfig, difyConfig config.DifyConfig, weKnoraConfig config.WeKnoraConfig, opts knowledgeSourceOptions) (knowledgeSource, error) {
	logger := opts.logger
	if logger == nil {
		logger = logrus.StandardLogger()
	}

	if ragFlowConfig.Enabled {
		client := ragflow.NewClient(&ragflow.Config{
			BaseURL: ragFlowConfig.BaseURL,
			APIKey:  ragFlowConfig.APIKey,
			Timeout: ragFlowConfig.Timeout,
		})
		ragFlowHealthy := true
		if opts.checkHealth {
			ctx, cancel := context.WithTimeout(context.Background(), opts.healthTimeout)
			defer cancel()
			if err := client.HealthCheck(ctx, ragFlowConfig.DatasetID); err != nil {
				logger.Warnf("RagFlow health check failed: %v", err)
				ragFlowHealthy = false
				// When ragflow fails and neither dify nor weknora is enabled, require semantics fail startup directly;
				// if any later source is enabled, continue into its own require/fallback semantics.
				if !difyConfig.Enabled && !weKnoraConfig.Enabled && opts.requireHealthy {
					return knowledgeSource{}, fmt.Errorf("ragflow health check failed: %w", err)
				}
			}
		}
		if ragFlowHealthy {
			return knowledgeSource{
				driver: ragflowkp.NewProvider(client, ragFlowConfig.DatasetID, ragflowkp.SearchConfig{
					TopK:           ragFlowConfig.Search.TopK,
					ScoreThreshold: ragFlowConfig.Search.ScoreThreshold,
				}),
				id: "ragflow",
			}, nil
		}
	}

	if difyConfig.Enabled {
		client := dify.NewClient(&dify.Config{
			BaseURL: difyConfig.BaseURL,
			APIKey:  difyConfig.APIKey,
			Timeout: difyConfig.Timeout,
		})
		difyHealthy := true
		if opts.checkHealth {
			ctx, cancel := context.WithTimeout(context.Background(), opts.healthTimeout)
			defer cancel()
			if err := client.HealthCheck(ctx, difyConfig.DatasetID); err != nil {
				logger.Warnf("Dify health check failed: %v", err)
				difyHealthy = false
				// When dify fails and weknora is not enabled, require semantics fail startup directly;
				// if weknora is enabled, continue into the weknora branch (handled by its own require/fallback semantics).
				if !weKnoraConfig.Enabled && opts.requireHealthy {
					return knowledgeSource{}, fmt.Errorf("dify health check failed: %w", err)
				}
			}
		}
		if difyHealthy {
			return knowledgeSource{
				driver: difykp.NewProvider(client, difyConfig.DatasetID, difykp.SearchConfig{
					TopK:            difyConfig.Search.TopK,
					ScoreThreshold:  difyConfig.Search.ScoreThreshold,
					SearchMethod:    difyConfig.Search.SearchMethod,
					RerankingEnable: difyConfig.Search.RerankingEnable,
				}),
				id: "dify",
			}, nil
		}
	}

	if !weKnoraConfig.Enabled {
		return knowledgeSource{}, nil
	}
	client := weknora.NewClient(&weknora.Config{
		BaseURL:    weKnoraConfig.BaseURL,
		APIKey:     weKnoraConfig.APIKey,
		TenantID:   weKnoraConfig.TenantID,
		Timeout:    weKnoraConfig.Timeout,
		MaxRetries: weKnoraConfig.MaxRetries,
	}, logger)
	if opts.checkHealth {
		ctx, cancel := context.WithTimeout(context.Background(), opts.healthTimeout)
		defer cancel()
		if err := client.HealthCheck(ctx); err != nil {
			logger.Warnf("WeKnora health check failed: %v", err)
			if opts.requireHealthy {
				return knowledgeSource{}, fmt.Errorf("weknora health check failed: %w", err)
			}
			if !opts.fallbackEnabled {
				return knowledgeSource{}, fmt.Errorf("weknora unavailable and fallback disabled: %w", err)
			}
			return knowledgeSource{}, nil
		}
	}
	return knowledgeSource{
		driver: weknorakp.NewProvider(client, weKnoraConfig.KnowledgeBaseID),
		id:     "weknora",
	}, nil
}

// applyKnowledgeSource writes the selected knowledge source into the AIAssembly unified view fields.
func (a *AIAssembly) applyKnowledgeSource(source knowledgeSource, service aidelivery.HandlerService, runtime aidelivery.RuntimeService) {
	a.KnowledgeDriver = source.driver
	a.KnowledgeProviderID = source.id
	a.KnowledgeProviderHealthy = source.present()
	a.Service = service
	a.RuntimeService = runtime
}
