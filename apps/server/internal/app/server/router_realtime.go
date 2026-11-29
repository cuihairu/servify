package server

import (
	"servify/apps/server/internal/handlers"
	"servify/apps/server/internal/middleware"
	aidelivery "servify/apps/server/internal/modules/ai/delivery"
	svcmetrics "servify/apps/server/internal/observability/metrics"
	realtimeplatform "servify/apps/server/internal/platform/realtime"

	"github.com/gin-gonic/gin"
)

func registerRealtimeRoutes(r *gin.Engine, deps Dependencies) {
	// WS connection Origin allowlist (P2-5 first slice): empty config keeps allowing all origins.
	realtimeplatform.SetWebsocketAllowedOrigins(deps.Config.Security.WebsocketAllowedOrigins)
	wsHandler := handlers.NewWebSocketHandler(deps.RealtimeGateway)
	publicV1 := r.Group("/api/v1")
	publicV1.GET("/ws", wsHandler.HandleWebSocket)
	// Voice translation channel (Phase 2 slice two b-2, docs/realtime-translation-design.md
	// §1.2): an audio uplink/subtitle downlink channel independent of the session WS (audio frames do not squeeze the session WS
	// downlink buffer). Assembly-layer gating: unconfigured ai.asr = no VoiceTranslationRuntime
	// = routes not registered (the hub handshake 503 is the fallback when constructing the hub directly); the protocol trio
	//(PROTOCOL §9 + fixtures + three-end replay) lands with the client consumption slice.
	if deps.VoiceHub != nil && deps.VoiceTranslationRuntime != nil {
		publicV1.GET("/ws/voice", deps.VoiceHub.HandleVoiceWebSocket)
	}
	// Visitor ticket creation (M3 mobile SDK companion §10 #4): visitor companion REST shares the WS prefix,
	// tenant scope by session ownership, naturally visible in the agent-side management tickets list.
	publicV1.POST("/tickets", handlers.NewVisitorTicketHandler(deps.VisitorTicketService, deps.Logger).CreateVisitorTicket)
	// Push token registration (M3 mobile SDK companion §10 #5): after SDK connect, reports
	// FCM/APNs tokens, tenant scope by session ownership, idempotent per session+platform.
	publicV1.POST("/push/register", handlers.NewVisitorPushHandler(deps.PushRegistrationService, deps.Logger).RegisterPushToken)
	// Visitor message incremental fetch (M3 mobile SDK companion §10 #1): lastMessageId cursor semantics,
	// same /api/v1 prefix as WS; missing session 404 / illegal cursor 400.
	publicV1.GET("/sessions/:session_id/messages", handlers.NewVisitorMessagesHandler(deps.VisitorMessagesService, deps.Logger).ListAfter)
	// Visitor unread count/read cursor (M3 mobile SDK companion §10 #3): the cursor only moves forward, semantics consistent
	// with the SDK D7 client derivation (agent/system origin); missing session 404 / illegal
	// cursor 400.
	publicV1.POST("/sessions/:session_id/read", handlers.NewVisitorReadHandler(deps.VisitorReadService, deps.Logger).MarkRead)
	publicV1.GET("/sessions/:session_id/unread", handlers.NewVisitorReadHandler(deps.VisitorReadService, deps.Logger).Unread)

	webrtcHandler := handlers.NewWebRTCHandler(deps.RTCGateway)
	messageHandler := handlers.NewMessageHandler(deps.MessageRouter)
	aiHandler := handlers.NewAIHandler(deps.AIHandlerService)

	managementV1 := r.Group("/api/v1")
	managementV1.Use(middleware.AuthMiddleware(deps.Config, deps.DB, authPolicies(deps.DB)...))
	managementV1.Use(middleware.EnforceRequestScope())
	managementV1.Use(middleware.RequirePrincipalKinds("agent", "admin", "service"))
	managementV1.GET("/ws/stats", wsHandler.GetStats)
	managementV1.GET("/webrtc/stats", webrtcHandler.GetStats)
	managementV1.GET("/webrtc/connections", webrtcHandler.GetConnections)
	// ICE config delivery (docs/TURN_DEPLOYMENT.md slice three): same shape as WS webrtc-ice-config.
	managementV1.GET("/rtc/ice-servers", handlers.NewRTCICEHandler(deps.RTCIceSource).GetIceServers)
	managementV1.GET("/messages/platforms", messageHandler.GetPlatformStats)

	aiAPI := managementV1.Group("/ai")
	aiAPI.POST("/query", aiHandler.ProcessQuery)
	// Agent AI assist: suggested replies / one-click rewrite / conversation summary (single endpoint dispatched by action).
	aiAPI.POST("/copilot", handlers.NewAICopilotHandler(deps.AICopilot).Copilot)
	aiAPI.GET("/status", aiHandler.GetStatus)
	aiAPI.GET("/metrics", aiHandler.GetMetrics)
	aiAPI.POST("/knowledge/upload", aiHandler.UploadDocument)
	aiAPI.POST("/knowledge/sync", aiHandler.SyncKnowledgeBase)
	aiAPI.PUT("/knowledge-provider/enable", aiHandler.EnableKnowledgeProvider)
	aiAPI.PUT("/knowledge-provider/disable", aiHandler.DisableKnowledgeProvider)
	aiAPI.POST("/circuit-breaker/reset", aiHandler.ResetCircuitBreaker)
	// Retrieval analysis read surface (B3-1b §8.3): consumed by the Knowledge management page (top questions/miss rate/
	// low-confidence rate/feedback counts), restricted to management principals.
	if deps.AnswerFeedbackHandler != nil {
		aidelivery.RegisterAIRetrievalAnalyticsRoutes(aiAPI, deps.AnswerFeedbackHandler)
	}

	// Session translation language preference (registered in the management surface from Phase 1 slice one; from slice three the same
	// single dual-side registration point as the translate endpoint, moved to router_auth.go: shared by agent/visitor principals,
	// read direction derived from the authenticated principal, visitor side via session binding validation).

	aggregator := handlers.NewMetricsAggregator()
	ingest := handlers.NewMetricsIngestHandler(aggregator)
	// Client-reported metrics bridge into the prometheus /metrics endpoint; conditions aligned with health.go's
	// PrometheusHandler branch (when Monitoring is off or degraded to a JSON handler there is no
	// prometheus outlet, registration is meaningless and MustRegister is not reentrant).
	if deps.Config.Monitoring.Enabled && deps.HTTPMetrics != nil {
		svcmetrics.DefaultRegistry.MustRegister(handlers.NewMetricsPrometheusCollector(aggregator))
	}
	serviceV1 := r.Group("/api/v1")
	serviceV1.Use(middleware.AuthMiddleware(deps.Config, deps.DB, authPolicies(deps.DB)...))
	serviceV1.Use(middleware.EnforceRequestScope())
	serviceV1.Use(middleware.RequirePrincipalKinds("service"))
	serviceV1.POST("/metrics/ingest", ingest.Ingest)
	// Visitor token issuance (M3 mobile SDK companion §10 #2 / design doc D6): the host backend holds
	// a service API key to exchange a visitor session for a WS handshake token (the guest session surface is not exposed
	// on the unauthenticated chain; issuance power stays inside the service trust domain).
	serviceV1.POST("/guest/session", handlers.NewVisitorGuestSessionHandler(deps.GuestTokenIssuer, deps.Logger).Issue)
}
