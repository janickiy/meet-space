package httptransport

import (
	"time"

	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/app/mediacrypto"
	middleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

func RegisterMediaEncryptionRoutes(router gin.IRouter, h *mediacrypto.Handler, auth gin.HandlerFunc, limiter middleware.Limiter) {
	const base = APIV1Prefix + "/conferences/:id/e2ee"
	const rec = base + "/recordings"
	const item = rec + "/:recordingId"
	private := func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Next()
	}
	for _, v := range []struct {
		method, path, scope string
		limit               int
		handler             gin.HandlerFunc
	}{
		{"GET", base, "directory", 240, h.State},
		{"PUT", base, "policy", 20, h.Set},
		{"POST", base + "/peers", "peer", 60, h.Peer},
		{"DELETE", base + "/peers/:peerId", "leave", 60, h.Leave},
		{"POST", base + "/envelopes", "envelope", 120, h.Envelope},
		{"GET", APIV1Prefix + "/e2ee/recordings", "library", 120, h.List},
		{"GET", rec, "list", 120, h.List},
		{"POST", rec, "start", 20, h.Start},
		{"POST", item + "/finish", "finish", 20, h.Finish},
		{"DELETE", item, "delete", 30, h.Delete},
		{"PUT", item + "/parts/:part", "upload", 240, h.Part},
		{"GET", item + "/parts/:part", "download", 900, h.Part},
	} {
		rule := middleware.Rule{Method: v.method, Path: v.path, Scope: "media_encryption_" + v.scope,
			Limit: v.limit, Window: time.Minute, Key: middleware.UserID}
		limit := middleware.RateLimit(limiter, middleware.RateLimitConfig{Enabled: limiter != nil, Rules: []middleware.Rule{rule}})
		router.Handle(v.method, v.path, private, auth, limit, v.handler)
	}
}
