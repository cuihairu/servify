package server

import (
	"net/http"
	"strings"

	"servify/apps/server/internal/config"
	"servify/apps/server/internal/middleware"
	svcerrors "servify/apps/server/internal/observability/errors"
	svcmetrics "servify/apps/server/internal/observability/metrics"
	"servify/apps/server/internal/observability/telemetry"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
)

// bodyLimitBytes normalizes the global body limit: <=0 means unconfigured (middleware no-op).
func bodyLimitBytes(cfg *config.Config) int64 {
	if cfg == nil {
		return 0
	}
	return cfg.Security.MaxBodyBytes
}

func registerBaseMiddleware(r *gin.Engine, cfg *config.Config, httpMetrics *svcmetrics.HTTPMetrics) {
	if cfg != nil && cfg.Log.Level == "debug" {
		gin.SetMode(gin.DebugMode)
	} else {
		gin.SetMode(gin.ReleaseMode)
	}
	r.Use(telemetry.RequestIDMiddleware())
	// Access logs go through the standard logrus outlet carrying O1 passthrough fields (request_id/tenant_id/
	// trace_id), replacing gin.Logger's separate text stream (O1 passthrough rule implemented).
	r.Use(telemetry.AccessLogger())
	r.Use(gin.Recovery())
	// Security response headers are mounted before rate limiting/body limit: aborted responses like 429/413 also carry security headers.
	r.Use(middleware.SecurityHeadersMiddleware(cfg))
	r.Use(corsMiddlewareWithConfig(cfg))
	r.Use(middleware.MaxBodyBytesMiddleware(bodyLimitBytes(cfg)))
	r.Use(middleware.RateLimitMiddlewareFromConfig(cfg))
	if cfg != nil && cfg.Monitoring.Tracing.Enabled {
		r.Use(otelgin.Middleware(cfg.Monitoring.Tracing.ServiceName))
	}
	if httpMetrics != nil {
		r.Use(httpMetrics.Middleware())
		// errors_total unified outlet: same mount condition as HTTPMetrics (monitoring enabled),
		// covering 5xx error classification metrics for all routes.
		r.Use(svcerrors.StatusMiddleware())
	}
}

// corsMiddlewareWithConfig assembles CORS.
//   - Not enabled or empty allowlist: unconditionally allow `*` (dev default, existing behavior kept).
//   - Single origin: unconditionally echo that origin — single-site deployment semantics means "only it uses it",
//     and preflight (OPTIONS without an Origin header) must also get ACAO.
//   - Multiple origins (P2-5 first-slice fix): previously strings.Join produced a multi-value ACAO header,
//     which is illegal HTTP (browsers reject it outright); now echo by the request's Origin allowlist;
//     no match means no ACAO (the browser side blocks), plus Vary: Origin to prevent intermediary cache cross-answers.
func corsMiddlewareWithConfig(cfg *config.Config) gin.HandlerFunc {
	allowedOrigins := "*"
	allowedMethods := "GET, POST, PUT, DELETE, OPTIONS"
	allowedHeaders := "Origin, Content-Type, Content-Length, Accept-Encoding, X-CSRF-Token, Authorization, X-Request-ID"
	perRequestOrigins := false
	if cfg != nil && cfg.Security.CORS.Enabled {
		if len(cfg.Security.CORS.AllowedOrigins) == 1 {
			allowedOrigins = cfg.Security.CORS.AllowedOrigins[0]
		} else if len(cfg.Security.CORS.AllowedOrigins) > 1 {
			perRequestOrigins = true
		}
		if len(cfg.Security.CORS.AllowedMethods) > 0 {
			allowedMethods = strings.Join(cfg.Security.CORS.AllowedMethods, ", ")
		}
		if len(cfg.Security.CORS.AllowedHeaders) > 0 {
			allowedHeaders = strings.Join(cfg.Security.CORS.AllowedHeaders, ", ")
		}
	}
	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		if perRequestOrigins {
			c.Header("Vary", "Origin")
			allowed := false
			for _, o := range cfg.Security.CORS.AllowedOrigins {
				if origin == o {
					allowed = true
					break
				}
			}
			if allowed {
				c.Header("Access-Control-Allow-Origin", origin)
			}
		} else {
			c.Header("Access-Control-Allow-Origin", allowedOrigins)
		}
		c.Header("Access-Control-Allow-Methods", allowedMethods)
		c.Header("Access-Control-Allow-Headers", allowedHeaders)
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}
