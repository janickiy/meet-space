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
	app "github.com/janickiy/meet-space/internal/app/conferences"
	middleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

// RegisterInvitationRoutes регистрирует поиск участников и отправку приглашений на встречу.
//
// @Parameters:
//   - router: маршрутизатор Gin для регистрации обработчиков.
//   - handler: обработчик приглашений на конференцию.
//   - auth: проверка подлинности запроса.
//   - limiter: ограничитель частоты запросов.
func RegisterInvitationRoutes(router gin.IRouter, handler *app.InvitationHandler, auth gin.HandlerFunc, limiter middleware.Limiter) {
	limited := middleware.RateLimit(limiter, middleware.RateLimitConfig{Enabled: limiter != nil, Rules: []middleware.Rule{
		{Method: "POST", Path: APIV1Prefix + "/conferences/:id/invitations", Scope: "meeting_invitation_send", Limit: 10, Window: time.Minute, Key: middleware.UserID},
		{Method: "GET", Path: APIV1Prefix + "/conferences/:id/invitation-users", Scope: "meeting_invitation_search", Limit: 60, Window: time.Minute, Key: middleware.UserID},
	}})
	group := router.Group(APIV1Prefix+"/conferences", privateResponse, auth, limited)
	group.GET("/:id/invitation-users", handler.Search)
	group.POST("/:id/invitations", handler.Invite)
}

// RegisterGuestRoutes регистрирует вход гостя по коду приглашения с ограничением запросов по IP.
//
// @Parameters:
//   - router: маршрутизатор Gin для регистрации обработчиков.
//   - handler: обработчик гостевого входа в конференцию.
//   - limiter: ограничитель частоты запросов.
func RegisterGuestRoutes(router gin.IRouter, handler *app.GuestHandler, limiter middleware.Limiter) {
	path := APIV1Prefix + "/conference-invites/:code/guest"
	limit := middleware.RateLimit(limiter, middleware.RateLimitConfig{Enabled: limiter != nil, Rules: []middleware.Rule{
		{Method: "POST", Path: path, Scope: "guest_join_ip", Limit: 10, Window: time.Minute, Key: middleware.ClientIPKey},
	}})
	router.POST(path, limit, handler.Join)
}
