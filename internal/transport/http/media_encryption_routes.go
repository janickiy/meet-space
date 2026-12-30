// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package httptransport

import (
	"time"

	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/app/mediacrypto"
	middleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

// RegisterMediaEncryptionRoutes регистрирует защищённые маршруты управления шифрованием медиа и
// частями записей.
//
// @Parameters:
//   - router: маршрутизатор Gin для регистрации обработчиков.
//   - h: обработчик запросов шифрования медиа.
//   - auth: обработчик проверки подлинности запроса.
//   - limiter: ограничитель частоты запросов.
func RegisterMediaEncryptionRoutes(router gin.IRouter, h *mediacrypto.Handler, auth gin.HandlerFunc, limiter middleware.Limiter) {
	const base = APIV1Prefix + "/conferences/:id/e2ee"
	const rec = base + "/recordings"
	const item = rec + "/:recordingId"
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
		router.Handle(v.method, v.path, privateResponse, auth, limit, v.handler)
	}
}
