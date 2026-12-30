// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package httptransport

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	chatapp "github.com/janickiy/meet-space/internal/app/chat"
	middleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

// RegisterChatSafetyRoutes регистрирует операции блокировки пользователей и подачи жалоб с
// проверкой доступа и ограничением частоты.
//
// @Parameters:
//   - router: маршрутизатор Gin для регистрации обработчиков.
//   - handler: обработчик блокировок и жалоб.
//   - auth: обработчик проверки подлинности запроса.
//   - accountOnly: обработчик, разрешающий доступ только зарегистрированным пользователям.
//   - limiter: ограничитель частоты запросов.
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
	g := router.Group(base, privateResponse, auth, accountOnly, middleware.RateLimit(limiter, middleware.RateLimitConfig{Enabled: limiter != nil, Rules: rules}))
	g.GET(blocks, handler.Block)
	g.PUT(blocks, handler.Block)
	g.DELETE(blocks, handler.Block)
	g.POST(reports, handler.Report)
}
