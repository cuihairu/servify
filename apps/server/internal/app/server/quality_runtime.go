package server

import (
	"context"
	"strings"

	qualityapp "servify/apps/server/internal/modules/quality/application"
	qualityinfra "servify/apps/server/internal/modules/quality/infra"
	"servify/apps/server/internal/platform/configscope"
	llmfactory "servify/apps/server/internal/platform/llm/factory"
)

// buildQualityService assembles the quality scan service; returns nil when quality is not enabled (or no DB),
// and the worker stays unregistered. LLM scoring is mounted only when quality.llm.enabled and the selected provider's
// (ai.provider) APIKey is ready; otherwise it automatically degrades to rules-only.
func (rt *Runtime) buildQualityService() *qualityapp.QualityService {
	cfg := rt.Config
	if !cfg.Quality.Enabled || rt.DB == nil {
		return nil
	}

	var scorer qualityapp.ScoreProvider
	if cfg.Quality.LLM.Enabled {
		openAIConfig := configscope.NewResolver(cfg).ResolveOpenAI(context.Background(), nil)
		factoryCfg := llmfactory.Config{
			Provider:  cfg.AI.Provider,
			OpenAI:    openAIConfig,
			Anthropic: cfg.AI.Anthropic,
		}
		// Readiness follows the provider selection: openai looks at the api_key after scope resolution,
		// anthropic looks at the global section api_key.
		ready := openAIConfig.APIKey != ""
		if strings.EqualFold(strings.TrimSpace(cfg.AI.Provider), "anthropic") {
			ready = cfg.AI.Anthropic.APIKey != ""
		}
		if ready {
			provider, err := llmfactory.New(factoryCfg)
			if err != nil {
				if rt.Logger != nil {
					rt.Logger.Warnf("quality: build llm provider: %v; falling back to rules-only scoring", err)
				}
				provider = nil
			}
			if provider != nil {
				// Scoring model parameters follow quality.llm.* (decoupled from the service first-answer model;
				// when the provider switches, the model name must be a legal model of the selected provider).
				scorer = qualityinfra.NewLLMScoreProvider(
					provider,
					qualityinfra.LLMRuntimeConfig{
						Model:          cfg.Quality.LLM.Model, // empty uses the provider default model
						Temperature:    cfg.Quality.LLM.Temperature,
						MaxInputChars:  cfg.Quality.LLM.MaxInputChars,
						MaxTurnChars:   cfg.Quality.LLM.MaxTurnChars,
						TimeoutSeconds: cfg.Quality.LLM.TimeoutSeconds,
					},
				)
			}
		} else if rt.Logger != nil {
			rt.Logger.Warn("quality: llm.enabled but provider api_key is empty; falling back to rules-only scoring")
		}
	}

	return qualityapp.NewQualityService(
		qualityinfra.NewGormRepository(rt.DB),
		scorer,
		qualityapp.ServiceConfig{
			SampleRate:          cfg.Quality.SampleRate,
			BatchSize:           cfg.Quality.BatchSize,
			LookbackDays:        cfg.Quality.LookbackDays,
			MinMessages:         cfg.Quality.MinMessages,
			MaxAttempts:         cfg.Quality.MaxAttempts,
			RetryBackoffSeconds: cfg.Quality.RetryBackoffSeconds,
			LLMEnabled:          cfg.Quality.LLM.Enabled,
			Rules: qualityapp.RuleConfig{
				BannedWords:                 cfg.Quality.Rules.BannedWords,
				ResponseTimeoutSeconds:      cfg.Quality.Rules.ResponseTimeoutSeconds,
				FirstResponseTimeoutSeconds: cfg.Quality.Rules.FirstResponseTimeoutSeconds,
			},
		},
		rt.Logger,
	)
}
