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
	profileapp "github.com/janickiy/meet-space/internal/app/profile"
	middleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

// RegisterProfileAvatarRoutes регистрирует закрытые маршруты фотографий профиля с проверкой
// аккаунта и ограничением частоты.
//
// @Parameters:
//   - router: маршрутизатор Gin для регистрации обработчиков.
//   - h: обработчик фотографий профиля.
//   - auth: обработчик проверки подлинности запроса.
//   - accountOnly: обработчик, разрешающий доступ только зарегистрированным пользователям.
//   - limiter: ограничитель частоты запросов.
func RegisterProfileAvatarRoutes(router gin.IRouter, h *profileapp.AvatarHandler, auth, accountOnly gin.HandlerFunc, limiter middleware.Limiter) {
	rules := []middleware.Rule{
		{Method: "PUT", Path: APIV1Prefix + "/auth/me/avatar", Scope: "profile_avatar_put", Limit: 10, Window: time.Minute, Key: middleware.UserID},
		{Method: "DELETE", Path: APIV1Prefix + "/auth/me/avatar", Scope: "profile_avatar_delete", Limit: 30, Window: time.Minute, Key: middleware.UserID},
		{Method: "GET", Path: APIV1Prefix + "/users/:id/avatar/content", Scope: "profile_avatar_read", Limit: 120, Window: time.Minute, Key: middleware.UserID},
	}
	g := router.Group(APIV1Prefix, privateResponse, auth, accountOnly, middleware.RateLimit(limiter, middleware.RateLimitConfig{Enabled: limiter != nil, Rules: rules}))
	g.PUT("/auth/me/avatar", h.Put)
	g.DELETE("/auth/me/avatar", h.Delete)
	g.GET("/users/:id/avatar/content", h.Content)
}
