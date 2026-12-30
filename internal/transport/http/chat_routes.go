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
	"github.com/google/uuid"
	chatapp "github.com/janickiy/meet-space/internal/app/chat"
	httpmiddleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

// RegisterChatRoutes регистрирует конечные точки чата с предоставленными промежуточными
// модулями аутентификации и обработки запросов.
//
// @Parameters:
//   - router: Маршрутизатор HTTP, в котором зарегистрированы конечные точки компонентов.
//   - handler: Обратный вызов, отвечающий за обработку операции с ограниченной областью
//     видимости.
//   - authentication: Промежуточный модуль, который определяет подлинность аккаунта, прошедшего
//     аутентификацию.
//   - limiter: Общий ограничитель частоты запросов.
func RegisterChatRoutes(router gin.IRouter, handler *chatapp.Handler, authentication gin.HandlerFunc, limiter httpmiddleware.Limiter) {
	registerMessageRoutes(router, handler, authentication, limiter, "conferences")
}

// chatRateLimitKey объединяет идентификатор пользователя и канонический UUID конференции
// или переписки для ограничения частоты запросов. При неверном UUID возвращает пустую строку.
//
// @Parameters:
//   - c: контекст авторизованного запроса с параметром пути id.
func chatRateLimitKey(c *gin.Context) string {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil || id == uuid.Nil {
		return ""
	}
	return httpmiddleware.UserID(c) + ":" + id.String()
}

// registerMessageRoutes регистрирует маршруты для сообщений, вложений и состояния чтения для
// выбранной области диалога.
//
// @Parameters:
//   - router: Маршрутизатор HTTP, в котором зарегистрированы конечные точки компонентов.
//   - handler: Обратный вызов, отвечающий за обработку операции с ограниченной областью
//     видимости.
//   - authentication: Промежуточный модуль, который определяет подлинность аккаунта, прошедшего
//     аутентификацию.
//   - limiter: Общий ограничитель частоты запросов.
//   - namespace: Пространство имен, изолирующее распределенные ключи и каналы этого компонента.
//   - checks: Именованные проверки готовности зависимостей или маршрутные проверки.
func registerMessageRoutes(router gin.IRouter, handler *chatapp.Handler, authentication gin.HandlerFunc, limiter httpmiddleware.Limiter, namespace string, checks ...gin.HandlerFunc) {
	path := APIV1Prefix + "/" + namespace + "/:id"
	rules := []httpmiddleware.Rule{}
	for _, rule := range []struct {
		method, suffix, scope string
		limit                 int
	}{
		{"GET", "/messages", "chat_read", 120}, {"POST", "/messages", "chat_send", 60}, {"PATCH", "/messages/:messageId", "chat_edit", 30}, {"DELETE", "/messages/:messageId", "chat_delete", 30},
		{"POST", "/messages/forward", "chat_forward", 10},
		{"PUT", "/messages/:messageId/reaction", "chat_reaction", 60},
		{"GET", "/chat/read", "chat_read_state", 120}, {"PUT", "/chat/read", "chat_mark_read", 30},
		{"POST", "/attachments/init", "chat_upload_init", 10}, {"PUT", "/attachments/:attachmentId/content", "chat_upload", 10}, {"POST", "/attachments/:attachmentId/finalize", "chat_upload_finalize", 20}, {"GET", "/attachments/:attachmentId/download", "chat_download", 60},
	} {
		rules = append(rules, httpmiddleware.Rule{Method: rule.method, Path: path + rule.suffix, Scope: namespace + ":" + rule.scope, Limit: rule.limit, Window: time.Minute, Key: chatRateLimitKey})
	}

	handlers := []gin.HandlerFunc{privateResponse, authentication}
	handlers = append(handlers, checks...)
	handlers = append(handlers, httpmiddleware.RateLimit(limiter, httpmiddleware.RateLimitConfig{Enabled: limiter != nil, Rules: rules}))
	routes := router.Group(APIV1Prefix+"/"+namespace, handlers...)
	routes.GET("/:id/messages", handler.List)
	routes.POST("/:id/messages", handler.Send)
	if namespace == "conversations" {
		routes.POST("/:id/messages/forward", handler.Forward)
	}
	routes.PATCH("/:id/messages/:messageId", handler.Edit)
	routes.DELETE("/:id/messages/:messageId", handler.Delete)
	routes.PUT("/:id/messages/:messageId/reaction", handler.SetReaction)
	routes.GET("/:id/chat/read", handler.ReadState)
	routes.PUT("/:id/chat/read", handler.MarkRead)
	routes.POST("/:id/attachments/init", handler.InitAttachment)
	routes.PUT("/:id/attachments/:attachmentId/content", handler.Upload)
	routes.POST("/:id/attachments/:attachmentId/finalize", handler.FinalizeAttachment)
	routes.GET("/:id/attachments/:attachmentId/download", handler.Download)
}

// RegisterChatActionRoutes регистрирует управление чатом конференции, поиск и закрепление сообщений.
//
// @Parameters:
//   - router: маршрутизатор Gin для регистрации обработчиков.
//   - handler: обработчик действий с чатом конференции.
//   - auth: проверка доступа к учётной записи.
//   - limiter: ограничитель частоты запросов.
func RegisterChatActionRoutes(router gin.IRouter, handler *chatapp.ActionHandler, auth gin.HandlerFunc, limiter httpmiddleware.Limiter) {
	base := APIV1Prefix + "/conferences/:id/chat"
	rules := []httpmiddleware.Rule{}
	for _, item := range []struct {
		method, path string
		limit        int
	}{
		{"GET", "/info", 120}, {"PATCH", "/info", 20}, {"GET", "/members", 120},
		{"GET", "/preferences", 120}, {"PUT", "/preferences", 30},
		{"DELETE", "/membership", 10}, {"GET", "/messages/search", 60},
		{"GET", "/messages/:messageId/context", 60}, {"GET", "/materials", 60},
		{"GET", "/pins", 60}, {"PUT", "/pins/:messageId", 60}, {"DELETE", "/pins/:messageId", 60},
	} {
		rules = append(rules, httpmiddleware.Rule{Method: item.method, Path: base + item.path, Scope: "conference_chat_actions", Limit: item.limit, Window: time.Minute, Key: chatRateLimitKey})
	}
	routes := router.Group(base, privateResponse, auth, httpmiddleware.RateLimit(limiter, httpmiddleware.RateLimitConfig{Enabled: limiter != nil, Rules: rules}))
	routes.GET("/info", handler.Info)
	routes.GET("/members", handler.Members)
	routes.PATCH("/info", handler.UpdateInfo)
	routes.GET("/preferences", handler.Preferences)
	routes.PUT("/preferences", handler.SetPreferences)
	routes.DELETE("/membership", handler.Leave)
	routes.GET("/messages/search", handler.Search)
	routes.GET("/messages/:messageId/context", handler.Context)
	routes.GET("/materials", handler.Materials)
	routes.GET("/pins", handler.Pins)
	routes.PUT("/pins/:messageId", handler.SetPin(true))
	routes.DELETE("/pins/:messageId", handler.SetPin(false))
}
