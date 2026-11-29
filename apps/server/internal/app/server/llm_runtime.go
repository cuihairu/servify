package server

import (
	"context"
	"fmt"

	"servify/apps/server/internal/config"
	aidelivery "servify/apps/server/internal/modules/ai/delivery"
	"servify/apps/server/internal/platform/configscope"
	"servify/apps/server/internal/platform/llm"
	llmfactory "servify/apps/server/internal/platform/llm/factory"
)

// resolveLLMRuntime constructs the LLMProvider from the global ai.provider and exports the orchestration-layer model
// parameters — the only provider construction entry in the assembly layer (previously openai.NewProvider was
// scattered in several places in this package and anthropic was never wired). openai parameters go through configscope scope resolution
// (tenant/workspace can override key/base_url/model etc.); anthropic only has a global config section.
// An unknown provider returns an error: the config layer InsecureDefaults already issues a same-class warning up front,
// this is the assembly-layer fallback gate (production/staging would already be blocked at load time).
func resolveLLMRuntime(cfg *config.Config, resolver *configscope.Resolver) (llm.LLMProvider, aidelivery.AIRuntimeParams, error) {
	if cfg == nil {
		cfg = &config.Config{}
	}
	res := resolver
	if res == nil {
		res = configscope.NewResolver(cfg)
	}
	openAICfg := res.ResolveOpenAI(context.Background(), nil)
	factoryCfg := llmfactory.Config{
		Provider:  cfg.AI.Provider,
		OpenAI:    openAICfg,
		Anthropic: cfg.AI.Anthropic,
	}
	provider, err := llmfactory.New(factoryCfg)
	if err != nil {
		return nil, aidelivery.AIRuntimeParams{}, fmt.Errorf("build llm provider: %w", err)
	}
	model, temperature, maxTokens, timeoutMs := llmfactory.RuntimeParams(factoryCfg)
	return provider, aidelivery.AIRuntimeParams{
		Model:                      model,
		Temperature:                temperature,
		MaxTokens:                  maxTokens,
		TimeoutMs:                  timeoutMs,
		HandoffEnabled:             cfg.AI.Handoff.Enabled,
		HandoffConfidenceThreshold: cfg.AI.Handoff.ConfidenceThreshold,
		NoEvidence: aidelivery.NoEvidencePolicy{
			ZeroHitAction:       aidelivery.NoEvidenceAction(cfg.AI.NoEvidence.ZeroHitAction),
			LowConfidenceAction: aidelivery.NoEvidenceAction(cfg.AI.NoEvidence.LowConfidenceAction),
			ConfidenceThreshold: cfg.AI.NoEvidence.ConfidenceThreshold,
		},
	}, nil
}
