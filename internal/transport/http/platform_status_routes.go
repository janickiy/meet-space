// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package httptransport

import (
	"github.com/gin-gonic/gin"
	platformapp "github.com/janickiy/meet-space/internal/app/platform"
	middleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

// RegisterPlatformStatusRoutes регистрирует платформенные конечные точки доступа для получения
// статуса с использованием предоставленного промежуточного программного обеспечения для
// аутентификации и обработки запросов.
//
// @Parameters:
//   - router: Маршрутизатор HTTP, в котором зарегистрированы конечные точки компонентов.
//   - handler: Обратный вызов, отвечающий за обработку операции с ограниченной областью
//     видимости.
//   - auth: Промежуточное ПО для аутентификации или обработчик учётных записей.
//   - checker: Проверка сохранённого доступа администратора.
func RegisterPlatformStatusRoutes(router gin.IRouter, handler *platformapp.Handler, auth gin.HandlerFunc, checker middleware.AdminChecker) {
	router.GET(APIV1Prefix+"/capabilities", privateResponse, auth, handler.Capabilities)
	// Preserve the existing read-only diagnostics capability on the public app,
	// outside the independent administrator identity/API namespace.
	diagnostics := router.Group(APIV1Prefix+"/platform", privateResponse, auth, middleware.RequireAdmin(checker))
	diagnostics.GET("/summary", handler.Summary)
}
