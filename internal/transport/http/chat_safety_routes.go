package httptransport

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	chatapp "github.com/janickiy/meet-space/internal/app/chat"
	middleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

func RegisterChatSafetyRoutes(router gin.IRouter, handler *chatapp.SafetyHandler, auth, accountOnly gin.HandlerFunc, limiter middleware.Limiter) {
	const base = APIV1Prefix + "/safety"
	const blocks = "/blocks/:userId"
	const reports = "/reports"
	rules := []middleware.Rule{
		{Method: http.MethodGet, Path: base + blocks, Scope: "user_block_state", Limit: 120, Window: time.Minute, Key: middleware.UserID},
		{Method: http.MethodPut, Path: base + blocks, Scope: "user_block_set", Limit: 30, Window: time.Minute, Key: middleware.UserID},
		{Method: http.MethodDelete, Path: base + blocks, Scope: "user_block_remove", Limit: 30, Window: time.Minute, Key: middleware.UserID},
		{Method: http.MethodPost, Path: base + reports, Scope: "safety_report", Limit: 10, Window: time.Minute, Key: middleware.UserID},
	}
	private := func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Next()
	}
	g := router.Group(base, private, auth, accountOnly, middleware.RateLimit(limiter, middleware.RateLimitConfig{Enabled: limiter != nil, Rules: rules}))
	g.GET(blocks, handler.Block)
	g.PUT(blocks, handler.Block)
	g.DELETE(blocks, handler.Block)
	g.POST(reports, handler.Report)
}
