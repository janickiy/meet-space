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
	searchapp "github.com/janickiy/meet-space/internal/app/search"
	middleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

// RegisterSearchRoutes регистрирует поиск конференций по названию с проверкой доступа и
// ограничением частоты.
//
// @Parameters:
//   - router: маршрутизатор Gin для регистрации обработчиков.
//   - handler: обработчик запросов поиска.
//   - authentication: обработчик проверки подлинности запроса.
//   - limiters: необязательные ограничители частоты поисковых запросов.
func RegisterSearchRoutes(router gin.IRouter, handler *searchapp.Handler, authentication gin.HandlerFunc, limiters ...middleware.Limiter) {
	var limiter middleware.Limiter
	if len(limiters) > 0 {
		limiter = limiters[0]
	}
	searchLimit := middleware.RateLimit(limiter, middleware.RateLimitConfig{Enabled: limiter != nil, Rules: []middleware.Rule{{Method: "GET", Path: APIV1Prefix + "/search", Scope: "conference_search", Limit: 30, Window: time.Minute, Key: middleware.UserID}}})
	// privateSearch добавляет запрет кэширования поисковой выдачи для клиентов HTTP/1.0.
	//
	// @Parameters:
	//   - c: контекст запроса поиска конференций.
	privateSearch := func(c *gin.Context) {
		c.Header("Pragma", "no-cache")
		privateResponse(c)
	}
	router.Group(APIV1Prefix, privateSearch, authentication).GET("/search", searchLimit, handler.Search)
}
