package server

import (
	"context"
	"net/http"
	"strings"
	"time"

	"servify/apps/server/internal/config"
	"servify/apps/server/internal/handlers"
	"servify/apps/server/internal/middleware"
	authapp "servify/apps/server/internal/modules/auth/application"
	authdelivery "servify/apps/server/internal/modules/auth/delivery"
	authinfra "servify/apps/server/internal/modules/auth/infra"
	platformauth "servify/apps/server/internal/platform/auth"
	"servify/apps/server/internal/platform/configscope"
	"servify/apps/server/internal/platform/storage"
	storagefactory "servify/apps/server/internal/platform/storage/factory"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func authPolicies(db *gorm.DB) []platformauth.TokenPolicy {
	return []platformauth.TokenPolicy{
		platformauth.NewRevokedTokenPolicy(db),
		platformauth.NewUserStateTokenPolicy(db),
	}
}

func registerAuthRoutes(r *gin.Engine, deps Dependencies) {
	auth := r.Group("/api/v1/auth")
	// auth public surface audit (P2-5 second slice): login/registration/refresh/2FA challenge/logout successes all
	// leave traces (4xx recorded too; credential fields are redacted by the audit layer).
	auth.Use(middleware.AuditMiddlewareWithFailures(deps.DB))
	sessionRiskResolver := configscope.NewResolver(
		deps.Config,
		configscope.WithTenantSessionRiskProvider(configscope.NewGormTenantConfigProvider(deps.DB)),
		configscope.WithWorkspaceSessionRiskProvider(configscope.NewGormWorkspaceConfigProvider(deps.DB)),
	)
	authService := authapp.NewService(authinfra.NewGormRepository(deps.DB), deps.Config)
	// Refresh token replay disposition tier (P2-5 third slice): injected unconditionally, no intel source needed
	// (off/unconfigured is equivalent to a no-op; refresh behavior unchanged).
	authService.WithRefreshReusePolicy(deps.Config.Security.SessionRisk.RefreshReusePolicy)
	authHandler := handlers.NewAuthHandler(authService).WithSessionRiskResolver(sessionRiskResolver)
	if provider := sessionIPIntelligenceFromConfig(deps.Config); provider != nil {
		authHandler = authHandler.WithSessionIPIntelligence(provider)
		// Login risk enforcement: when the intel source is in place, enabled per the login_enforcement tier
		// (off/unconfigured injection is equivalent to a no-op; login behavior unchanged). WithLoginRiskEnforcement
		// modifies in place and returns the same pointer, so the instance shared by 2FA/OIDC handlers takes effect in sync.
		authService.WithLoginRiskEnforcement(provider, deps.Config.Security.SessionRisk.LoginEnforcement)
	}

	auth.POST("/register", authHandler.Register)
	auth.POST("/login", authHandler.Login)
	auth.POST("/refresh", authHandler.RefreshToken)

	// TOTP two-step verification: the challenge-step session swap lives in the public group (rate limit follows the auth prefix 25rpm);
	// bind/unbind/recovery-code self-service goes through the authMe group.
	auth2FA := handlers.NewAuth2FAHandler(authService)
	auth.POST("/2fa/verify", auth2FA.VerifyLogin)

	authMe := auth.Group("")
	authMe.Use(middleware.AuthMiddleware(deps.Config, deps.DB, authPolicies(deps.DB)...))
	authMe.GET("/me", authHandler.GetCurrentUser)
	authMe.GET("/sessions", authHandler.ListSessions)
	authMe.POST("/sessions/logout-current", authHandler.LogoutCurrentSession)
	authMe.POST("/sessions/logout-others", authHandler.LogoutOtherSessions)
	authMe.POST("/2fa/setup", auth2FA.Setup)
	authMe.POST("/2fa/enable", auth2FA.Enable)
	authMe.POST("/2fa/disable", auth2FA.Disable)
	authMe.GET("/2fa/recovery-codes", auth2FA.RecoveryCodes)
	authMe.POST("/2fa/recovery-codes/regenerate", auth2FA.RegenerateRecoveryCodes)

	registerOIDCRoutes(r, deps, authService)
	registerUploadRoutes(r, deps)
}

// registerOIDCRoutes wires the admin SSO endpoints. /api/v1/auth/oidc/* stays
// inside the auth-public surface (rate limit + catalog), so the security
// surface catalog needs no changes.
func registerOIDCRoutes(r *gin.Engine, deps Dependencies, authService authdelivery.HandlerService) {
	if deps.OIDCProvider != nil {
		oidcHandler := handlers.NewOIDCHandler(
			deps.OIDCProvider,
			deps.Config.OIDC,
			authService,
			deps.Config.Server.Environment,
		)
		oidcGroup := r.Group("/api/v1/auth/oidc")
		oidcGroup.GET("/start", oidcHandler.Start)
		oidcGroup.GET("/callback", oidcHandler.Callback)
		oidcGroup.GET("/status", oidcHandler.Status)
		return
	}
	// When SSO is disabled, status still responds; the frontend decides whether to render the SSO button based on it
	r.GET("/api/v1/auth/oidc/status", handlers.NewOIDCHandler(nil, deps.Config.OIDC, nil, deps.Config.Server.Environment).Status)
}

// registerUploadRoutes wires the upload endpoint and object serving from
// config.Upload (provider selection, size limit, extension whitelist).
// A failed S3 construction is fail-closed: routes are not registered.
func registerUploadRoutes(r *gin.Engine, deps Dependencies) {
	cfg := deps.Config.Upload
	logger := deps.Logger

	provider, err := storagefactory.NewProvider(context.Background(), storagefactory.FactoryConfig{
		Provider: cfg.Provider,
		Local:    storagefactory.LocalConfig{BaseDir: cfg.StoragePath, URLBase: "/uploads"},
		S3: storagefactory.S3Config{
			Region:               cfg.S3.Region,
			Bucket:               cfg.S3.Bucket,
			Endpoint:             cfg.S3.Endpoint,
			AccessKeyID:          cfg.S3.AccessKeyID,
			SecretAccessKey:      cfg.S3.SecretAccessKey,
			ForcePathStyle:       cfg.S3.ForcePathStyle,
			PresignExpirySeconds: cfg.S3.PresignExpirySeconds,
			PublicBaseURL:        cfg.S3.PublicBaseURL,
		},
	})
	if err != nil {
		if logger != nil {
			logger.WithError(err).Errorf("storage provider %q unavailable; upload endpoints disabled", cfg.Provider)
		}
		return
	}

	maxSize := int64(32 << 20)
	if n, err := config.ParseSizeBytes(cfg.MaxFileSize); err != nil {
		if logger != nil {
			logger.WithError(err).Warnf("invalid upload.max_file_size %q; falling back to 32MB", cfg.MaxFileSize)
		}
	} else if n > 0 {
		maxSize = n
	}

	uploadHandler := handlers.NewFileUploadHandlerWithConfig(provider, handlers.UploadHandlerConfig{
		MaxSize:     maxSize,
		AllowedExts: cfg.AllowedTypes,
	})
	r.POST("/api/v1/upload", middleware.AuthMiddleware(deps.Config, deps.DB, authPolicies(deps.DB)...), uploadHandler.Upload)

	// Visitor surface: remote assist recording metadata write-back and consent decisions (file bodies go through the
	// /api/v1/upload above; ownership validation is inside the service). Write operations get audit (RA-3): both
	// consent refusal and recording write-back land in the audit trail.
	if deps.AssistHandlerService != nil {
		recordingHandler := handlers.NewAssistRecordingHandler(deps.AssistHandlerService)
		visitorAssistAuth := middleware.AuthMiddleware(deps.Config, deps.DB, authPolicies(deps.DB)...)
		r.POST("/api/v1/remote-assist/:id/recording",
			visitorAssistAuth,
			middleware.AuditMiddleware(deps.DB),
			recordingHandler.AttachRecording)
		r.POST("/api/v1/remote-assist/:id/consent",
			visitorAssistAuth,
			middleware.AuditMiddleware(deps.DB),
			recordingHandler.RespondConsent)
	}

	// Realtime chat text translation (Phase 0/0.5, docs/realtime-translation-design.md):
	// the single-message translation endpoint shared by the agent and visitor sides. Single registration point (same style as /api/v1/upload:
	// AuthMiddleware authentication suffices, no principal kind restriction); not registered when not assembled
	// (nil safety is guaranteed by the assembly layer, so no anonymously hittable degraded endpoint appears).
	// Tenant-level usage quota see design doc §3.2 (Phase 3).
	if deps.TranslationHandlerService != nil {
		r.POST("/api/v1/translation/translate",
			middleware.AuthMiddleware(deps.Config, deps.DB, authPolicies(deps.DB)...),
			handlers.NewTranslationHandler(deps.TranslationHandlerService).Translate)
	}

	// AI first-answer feedback (V1.0 convergence B3-1b, docs/v1-convergence-plan.md §5.3):
	// the "was this helpful" rating endpoint shared by the agent session page and the visitor widget. Same single registration point as the translate
	// endpoint (AuthMiddleware authentication suffices, no principal kind restriction);
	// the end_user principal gets forced session binding inside the service (the token's session_id must match the answer),
	// not registered when not assembled (no-DB deployment form).
	if deps.AnswerFeedbackHandler != nil {
		r.POST("/api/v1/ai/feedback",
			middleware.AuthMiddleware(deps.Config, deps.DB, authPolicies(deps.DB)...),
			deps.AnswerFeedbackHandler.SubmitFeedback)
	}

	// Session translation language preference (Phase 1 slice three, docs/realtime-translation-design.md
	// §1.3): same single dual-side registration point as the translate endpoint (AuthMiddleware authentication suffices);
	// the read direction is derived from the authenticated principal — end_user → visitor read direction (forced session binding:
	// the token's session_id must match the path), other principals → agent read direction. Not registered
	// when not assembled (no-DB deployment form).
	if deps.TranslationPreferenceHandlerService != nil {
		prefHandler := handlers.NewTranslationPreferenceHandler(deps.TranslationPreferenceHandlerService)
		prefAuth := middleware.AuthMiddleware(deps.Config, deps.DB, authPolicies(deps.DB)...)
		r.GET("/api/v1/translation/preferences/:session_id", prefAuth, prefHandler.GetPreference)
		r.PUT("/api/v1/translation/preferences/:session_id", prefAuth, prefHandler.PutPreference)
		r.DELETE("/api/v1/translation/preferences/:session_id", prefAuth, prefHandler.DeletePreference)
	}

	isS3 := strings.EqualFold(strings.TrimSpace(cfg.Provider), "s3")
	if isS3 {
		// S3 mode: /uploads/<key> 302s to a freshly signed presigned URL (or public_base_url),
		// so links fixed in messages never expire, and every access goes through this service's rate limiting and audit.
		r.GET("/uploads/*filepath", uploadsPresignRedirect(provider, cfg.S3))
		return
	}
	// Local mode does not use gin Static (the underlying http.FileServer lists directories): the public surface only
	// allows hitting concrete files; directories and missing paths always 404 (P2-5 first slice).
	uploadsHandler := r.Group("/uploads")
	uploadsHandler.GET("/*filepath", uploadsLocalFileHandler(cfg.StoragePath))
	uploadsHandler.HEAD("/*filepath", uploadsLocalFileHandler(cfg.StoragePath))
}

// uploadsLocalFileHandler provides read-only access to locally uploaded files: resolved via http.Dir
// (internally refuses `..` escape); directories and nonexistent paths uniformly 404, storage topology not exposed.
func uploadsLocalFileHandler(root string) gin.HandlerFunc {
	fileSystem := http.Dir(root)
	return func(c *gin.Context) {
		rel := strings.TrimPrefix(c.Param("filepath"), "/")
		if rel == "" {
			c.Status(http.StatusNotFound)
			return
		}
		raw, err := fileSystem.Open("/" + rel)
		if err != nil {
			c.Status(http.StatusNotFound)
			return
		}
		defer func() { _ = raw.Close() }()
		info, err := raw.Stat()
		if err != nil || !info.Mode().IsRegular() {
			c.Status(http.StatusNotFound)
			return
		}
		http.ServeContent(c.Writer, c.Request, info.Name(), info.ModTime(), raw)
	}
}

// uploadsPresignRedirect serves stable /uploads/<key> links against object storage.
func uploadsPresignRedirect(provider storage.Provider, s3Cfg config.S3UploadConfig) gin.HandlerFunc {
	expiry := time.Duration(s3Cfg.PresignExpirySeconds) * time.Second
	if expiry <= 0 {
		expiry = time.Hour
	}
	publicBase := strings.TrimSuffix(strings.TrimSpace(s3Cfg.PublicBaseURL), "/")
	return func(c *gin.Context) {
		key := strings.TrimPrefix(c.Param("filepath"), "/")
		if key == "" {
			c.Status(http.StatusNotFound)
			return
		}
		if publicBase != "" {
			c.Redirect(http.StatusFound, publicBase+"/"+key)
			return
		}
		url, err := provider.PresignedURL(key, int(expiry.Seconds()))
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "failed to generate file access link"})
			return
		}
		c.Redirect(http.StatusFound, url)
	}
}

func sessionIPIntelligenceFromConfig(cfg *config.Config) *handlers.HTTPSessionIPIntelligence {
	if cfg == nil {
		return nil
	}
	providerCfg := cfg.Security.SessionIPIntelligence
	if !providerCfg.Enabled || strings.TrimSpace(providerCfg.BaseURL) == "" {
		return nil
	}
	timeout := time.Duration(providerCfg.TimeoutMs) * time.Millisecond
	return handlers.NewHTTPSessionIPIntelligence(providerCfg.BaseURL, providerCfg.APIKey, providerCfg.AuthHeader, timeout)
}
