package server

import (
	"context"
	"fmt"
	"strings"
	"time"

	"servify/apps/server/internal/config"
	aidelivery "servify/apps/server/internal/modules/ai/delivery"
	routingdelivery "servify/apps/server/internal/modules/routing/delivery"
	translationdelivery "servify/apps/server/internal/modules/translation/delivery"
	"servify/apps/server/internal/platform/configscope"
	"servify/apps/server/internal/platform/embedding"
	"servify/apps/server/internal/platform/knowledgeprovider"
	localkp "servify/apps/server/internal/platform/knowledgeprovider/local"
	pgvectorkp "servify/apps/server/internal/platform/knowledgeprovider/pgvector"
	"servify/apps/server/internal/platform/llm"

	"gorm.io/gorm"

	"github.com/sirupsen/logrus"
)

type AIAssemblyOptions struct {
	RequireKnowledgeProviderHealthy bool
	RequireWeKnoraHealthy           bool
	SyncKnowledgeBase               bool
	HealthCheckTimeout              time.Duration
	// DB is the main database handle required by the pgvector self-built knowledge base (required when knowledge.provider=pgvector).
	DB *gorm.DB
	// Routing is the manual-handoff pending-queue contract; nil means no agent handoff tool is registered.
	Routing routingdelivery.RuntimeService
}

// AIAssembly is the unified view of startup-time AI assembly: after the knowledge source is selected through the knowledgeSource facade it
// only exposes provider-agnostic fields (driver / id / healthy); provider-specific state
// (dify dataset id, weknora client, etc.) is held internally by each driver.
type AIAssembly struct {
	Service        aidelivery.HandlerService
	RuntimeService aidelivery.RuntimeService
	// Copilot agent AI assist (suggested replies / one-click rewrite / conversation summary): shares the
	// LLM provider and outbound parameters with the first answer; the session history source is filled by attachSessionHistory.
	Copilot *aidelivery.AgentCopilotService
	// Translation realtime chat text translation (Phase 0): shares the LLM provider
	// and outbound parameters with the first answer, stateless at single-text granularity (docs/realtime-translation-design.md).
	Translation              translationdelivery.HandlerService
	KnowledgeDriver          knowledgeprovider.KnowledgeProvider
	KnowledgeProviderID      string
	KnowledgeProviderHealthy bool
}

// KnowledgeProvider returns the selected knowledge source driver (consumed by KnowledgeDocHandler; nil safe).
func (a *AIAssembly) KnowledgeProvider(cfg *config.Config) knowledgeprovider.KnowledgeProvider {
	if a == nil {
		return nil
	}
	return a.KnowledgeDriver
}

func BuildAIAssembly(cfg *config.Config, logger *logrus.Logger, opts AIAssemblyOptions) (*AIAssembly, error) {
	if logger == nil {
		logger = logrus.StandardLogger()
	}
	resolver := configscope.NewResolver(cfg)
	openAIConfig := resolver.ResolveOpenAI(context.Background(), nil)
	difyConfig := resolver.ResolveDify(context.Background(), nil)
	weKnoraConfig := resolver.ResolveWeKnora(context.Background(), nil)
	ragFlowConfig := resolver.ResolveRagFlow(context.Background(), nil)

	baseAI := aidelivery.NewAIService(openAIConfig.APIKey, openAIConfig.BaseURL)
	baseAI.InitializeKnowledgeBase()
	// LLM provider and outbound model parameters are uniformly resolved via resolveLLMRuntime (ai.provider selection).
	llmProvider, runtimeParams, err := resolveLLMRuntime(cfg, resolver)
	if err != nil {
		return nil, err
	}
	// Base orchestration service (no external knowledge source): shared by the no-knowledge-source run and the pgvector degraded path.
	defaultService := knowledgeSource{}.buildOrchestrated(baseAI, llmProvider, runtimeParams, logger, newScopedAgentToolPorts(opts.DB, opts.Routing))
	assembly := &AIAssembly{
		Service:        aidelivery.NewHandlerServiceAdapter(defaultService),
		RuntimeService: defaultService,
		Copilot:        aidelivery.NewAgentCopilotService(llmProvider, runtimeParams),
		Translation: translationdelivery.NewTranslationHandlerService(llmProvider, translationdelivery.RuntimeParams{
			Model:       runtimeParams.Model,
			Temperature: runtimeParams.Temperature,
			MaxTokens:   runtimeParams.MaxTokens,
			TimeoutMs:   runtimeParams.TimeoutMs,
		}),
	}

	// pgvector self-built knowledge base: takes precedence over external providers when knowledge.provider=pgvector,
	// reusing the main DB connection and the knowledge_docs(vector(1536)) table created by migrations.
	if strings.TrimSpace(cfg.Knowledge.Provider) == "pgvector" {
		return buildPgvectorAssembly(baseAI, llmProvider, runtimeParams, cfg, logger, opts, assembly)
	}
	// local self-contained knowledge engine: likewise takes precedence over external providers when knowledge.provider=local,
	// zero external dependencies (local embedder + in-process cosine); also usable in sqlite deployment forms.
	if strings.TrimSpace(cfg.Knowledge.Provider) == "local" {
		return buildLocalAssembly(baseAI, llmProvider, runtimeParams, cfg, logger, opts, assembly)
	}

	source, err := selectKnowledgeSource(ragFlowConfig, difyConfig, weKnoraConfig, knowledgeSourceOptions{
		checkHealth:     true,
		requireHealthy:  opts.requireKnowledgeProviderHealthy(),
		fallbackEnabled: cfg.Fallback.Enabled,
		healthTimeout:   timeoutForHealthCheck(opts),
		logger:          logger,
	})
	if err != nil {
		return nil, err
	}
	if !source.present() {
		return assembly, nil
	}
	enhanced := source.buildOrchestrated(baseAI, llmProvider, runtimeParams, logger, newScopedAgentToolPorts(opts.DB, opts.Routing))
	// Knowledge sync runs only under the weknora driver (dify/pgvector indexes are managed by their own platform/migrations).
	if source.id == "weknora" && opts.SyncKnowledgeBase {
		syncCtx, syncCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer syncCancel()
		if err := enhanced.SyncKnowledgeBase(syncCtx); err != nil {
			logger.Warnf("Knowledge base sync failed: %v", err)
		}
	}
	assembly.applyKnowledgeSource(source, aidelivery.NewHandlerServiceAdapter(enhanced), enhanced)
	return assembly, nil
}

// buildPgvectorAssembly assembles the pgvector self-built knowledge base driver; when the health check fails,
// requireKnowledgeProviderHealthy decides between startup failure and degradation to a no-knowledge-source run.
// The LLM provider and outbound model parameters are constructed by the caller via resolveLLMRuntime and passed in.
func buildPgvectorAssembly(
	baseAI *aidelivery.AIService,
	llmProvider llm.LLMProvider,
	runtimeParams aidelivery.AIRuntimeParams,
	cfg *config.Config,
	logger *logrus.Logger,
	opts AIAssemblyOptions,
	fallback *AIAssembly,
) (*AIAssembly, error) {
	if opts.DB == nil {
		if opts.requireKnowledgeProviderHealthy() {
			return nil, fmt.Errorf("knowledge.provider=pgvector requires a database connection")
		}
		logger.Warnf("knowledge.provider=pgvector set but no database handle available; continuing without it")
		return fallback, nil
	}
	emb, err := BuildEmbeddingProviderFromConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("build embedding provider for pgvector: %w", err)
	}
	if emb == nil {
		if opts.requireKnowledgeProviderHealthy() {
			return nil, fmt.Errorf("knowledge.provider=pgvector requires embedding.provider to be configured")
		}
		logger.Warnf("knowledge.provider=pgvector set but embedding.provider is not configured; continuing without it")
		return fallback, nil
	}
	// Dimension reconciliation gate (todo 194): the embedding model dimension must match the vector(1536) column;
	// on mismatch, fail explicitly before index creation/insert instead of blowing up with a pg dimension error on first write.
	if emb.Dimension() != pgvectorkp.EmbeddingDim {
		err := fmt.Errorf("pgvector embedding dimension mismatch: embedding provider produces %d-dim vectors but knowledge_docs.embedding is vector(%d); align the embedding model or the column before indexing", emb.Dimension(), pgvectorkp.EmbeddingDim)
		if opts.requireKnowledgeProviderHealthy() {
			return nil, err
		}
		logger.Warnf("%v; continuing without it", err)
		return fallback, nil
	}
	driver := pgvectorkp.NewProvider(opts.DB, emb, pgvectorkp.Config{
		Search: pgvectorkp.SearchConfig{
			TopK:      cfg.Knowledge.Pgvector.Search.TopK,
			Threshold: cfg.Knowledge.Pgvector.Search.Threshold,
			Strategy:  cfg.Knowledge.Pgvector.Search.Strategy,
		},
		Indexing: pgvectorkp.IndexingConfig{
			ChunkSize:    cfg.Knowledge.Pgvector.Indexing.ChunkSize,
			ChunkOverlap: cfg.Knowledge.Pgvector.Indexing.ChunkOverlap,
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), timeoutForHealthCheck(opts))
	defer cancel()
	if err := driver.HealthCheck(ctx); err != nil {
		if opts.requireKnowledgeProviderHealthy() {
			return nil, fmt.Errorf("pgvector health check failed: %w", err)
		}
		logger.Warnf("pgvector health check failed: %v", err)
		return fallback, nil
	}
	source := knowledgeSource{driver: driver, id: "pgvector"}
	enhanced := source.buildOrchestrated(baseAI, llmProvider, runtimeParams, logger, newScopedAgentToolPorts(opts.DB, opts.Routing))
	fallback.applyKnowledgeSource(source, aidelivery.NewHandlerServiceAdapter(enhanced), enhanced)
	return fallback, nil
}

// buildLocalAssembly assembles the local self-contained knowledge engine driver; semantics match the pgvector branch:
// when the health check fails, requireKnowledgeProviderHealthy decides between startup failure and degradation
// to a no-knowledge-source run. The embedder is recommended with embedding.provider=local (zero-dependency form),
// but can also point to real vector services like tei/xinference (dimension must match historical chunks).
func buildLocalAssembly(
	baseAI *aidelivery.AIService,
	llmProvider llm.LLMProvider,
	runtimeParams aidelivery.AIRuntimeParams,
	cfg *config.Config,
	logger *logrus.Logger,
	opts AIAssemblyOptions,
	fallback *AIAssembly,
) (*AIAssembly, error) {
	if opts.DB == nil {
		if opts.requireKnowledgeProviderHealthy() {
			return nil, fmt.Errorf("knowledge.provider=local requires a database connection")
		}
		logger.Warnf("knowledge.provider=local set but no database handle available; continuing without it")
		return fallback, nil
	}
	emb, err := BuildEmbeddingProviderFromConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("build embedding provider for local: %w", err)
	}
	if emb == nil {
		if opts.requireKnowledgeProviderHealthy() {
			return nil, fmt.Errorf("knowledge.provider=local requires embedding.provider to be configured")
		}
		logger.Warnf("knowledge.provider=local set but embedding.provider is not configured; continuing without it")
		return fallback, nil
	}
	driver := localkp.NewProvider(opts.DB, emb, localkp.Config{
		Search: localkp.SearchConfig{
			TopK:      cfg.Knowledge.Local.Search.TopK,
			Threshold: cfg.Knowledge.Local.Search.Threshold,
			Strategy:  cfg.Knowledge.Local.Search.Strategy,
		},
		Indexing: localkp.IndexingConfig{
			ChunkSize:    cfg.Knowledge.Local.Indexing.ChunkSize,
			ChunkOverlap: cfg.Knowledge.Local.Indexing.ChunkOverlap,
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), timeoutForHealthCheck(opts))
	defer cancel()
	if err := driver.HealthCheck(ctx); err != nil {
		if opts.requireKnowledgeProviderHealthy() {
			return nil, fmt.Errorf("local knowledge engine health check failed: %w", err)
		}
		logger.Warnf("local knowledge engine health check failed: %v", err)
		return fallback, nil
	}
	source := knowledgeSource{driver: driver, id: localkp.ProviderID}
	enhanced := source.buildOrchestrated(baseAI, llmProvider, runtimeParams, logger, newScopedAgentToolPorts(opts.DB, opts.Routing))
	fallback.applyKnowledgeSource(source, aidelivery.NewHandlerServiceAdapter(enhanced), enhanced)
	return fallback, nil
}

// BuildEmbeddingProviderFromConfig constructs the embedding provider from config. bootstrap's
// BuildEmbeddingProvider thinly delegates here: app/server must not reverse-import bootstrap,
// while the pgvector/local branches (same package) need the same cfg→factory conversion logic.
func BuildEmbeddingProviderFromConfig(cfg *config.Config) (embedding.Provider, error) {
	if cfg == nil {
		return nil, nil
	}
	provider := strings.TrimSpace(cfg.Embedding.Provider)
	if provider == "" {
		return nil, nil
	}
	embeddingProvider, err := embedding.NewProvider(embedding.FactoryConfig{
		Provider: provider,
		OpenAI: embedding.OpenAIProviderConfig{
			APIKey:  cfg.Embedding.OpenAI.APIKey,
			BaseURL: cfg.Embedding.OpenAI.BaseURL,
			Model:   cfg.Embedding.OpenAI.Model,
		},
		TEI: embedding.TEIProviderConfig{
			BaseURL: cfg.Embedding.TEI.BaseURL,
			Model:   cfg.Embedding.TEI.Model,
		},
		Xinference: embedding.XinferenceProviderConfig{
			BaseURL:  cfg.Embedding.Xinference.BaseURL,
			ModelUID: cfg.Embedding.Xinference.ModelUID,
		},
		Local: embedding.LocalProviderConfig{
			Dimension: cfg.Embedding.Local.Dimension,
		},
	})
	if err != nil && provider == "openai" && strings.TrimSpace(cfg.Embedding.OpenAI.APIKey) == "" {
		return nil, nil
	}
	return embeddingProvider, err
}

// isGlobalKnowledgeProvider reports whether knowledge.provider is a "startup-assembled
// global self-built knowledge source" (pgvector / local): both reuse the main DB connection and the startup instance;
// request-level rebuild does not know them, so scoped services must reuse the global assembly result directly.
func isGlobalKnowledgeProvider(provider string) bool {
	switch strings.TrimSpace(provider) {
	case "pgvector", "local":
		return true
	default:
		return false
	}
}

func timeoutForHealthCheck(opts AIAssemblyOptions) time.Duration {
	if opts.HealthCheckTimeout > 0 {
		return opts.HealthCheckTimeout
	}
	return 10 * time.Second
}

func (o AIAssemblyOptions) requireKnowledgeProviderHealthy() bool {
	return o.RequireKnowledgeProviderHealthy || o.RequireWeKnoraHealthy
}
