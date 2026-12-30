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
	chatapp "github.com/janickiy/meet-space/internal/app/chat"
	personalapp "github.com/janickiy/meet-space/internal/app/personal"
	httpmiddleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

// RegisterPersonalRoutes регистрирует персональные конечные точки доступа с использованием
// предоставленного промежуточного программного обеспечения для аутентификации и обработки
// запросов.
//
// @Parameters:
//   - router: Маршрутизатор HTTP, в котором зарегистрированы конечные точки компонентов.
//   - h: Адаптер обработчика HTTP для регистрации или привязки к клиенту.
//   - chat: обработчик чата HTTP зарегистрирован для персональных чатов.
//   - auth: Промежуточное ПО для аутентификации или обработчик учётных записей.
//   - limiter: Общий ограничитель частоты запросов.
func RegisterPersonalRoutes(router gin.IRouter, h *personalapp.Handler, chat *chatapp.Handler, auth gin.HandlerFunc, limiter httpmiddleware.Limiter) {
	rules := []httpmiddleware.Rule{}
	for _, v := range []struct {
		Method, Path, Scope string
		Limit               int
	}{{"GET", "/users", "personal_search", 30}, {"GET", "/conversations", "personal_list", 120}, {"POST", "/conversations/direct", "personal_create", 30}, {"GET", "/conversations/:id", "personal_detail", 120}, {"GET", "/conversations/:id/peer-presence", "personal_peer_presence", 120}, {"POST", "/conversations/:id/read", "personal_read", 30},
		{"POST", "/conversations/:id/typing", "personal_typing", 120},
		{"GET", "/e2ee/devices", "e2ee_devices", 120},
		{"POST", "/e2ee/devices", "e2ee_register", 10},
		{"POST", "/e2ee/devices/:deviceId/login", "e2ee_device_login", 30},
		{"POST", "/e2ee/devices/:deviceId/packages", "e2ee_packages", 30},
		{"POST", "/e2ee/devices/:deviceId/revoke", "e2ee_revoke", 10},
		{"GET", "/e2ee/sync/:kind", "e2ee_sync_list", 60},
		{"GET", "/e2ee/sync/:kind/:id", "e2ee_sync_read", 240},
		{"PUT", "/e2ee/sync/:kind/:id", "e2ee_sync_put", 180},
		{"DELETE", "/e2ee/sync/:kind/:id", "e2ee_sync_delete", 180},
		{"GET", "/conversations/:id/e2ee", "e2ee_directory", 240},
		{"POST", "/conversations/:id/e2ee/sessions", "e2ee_create_session", 30},
		{"GET", "/conversations/:id/e2ee/sessions/:sessionId", "e2ee_session", 240},
		{"POST", "/conversations/group", "group_create", 20}, {"PATCH", "/conversations/:id", "group_metadata", 30}, {"DELETE", "/conversations/:id", "group_delete", 20},
		{"GET", "/conversations/:id/members", "group_members", 120}, {"POST", "/conversations/:id/members", "group_add", 30},
		{"GET", "/conversations/:id/profiles/:userId", "personal_profile", 120}, {"GET", "/conversations/:id/materials", "personal_materials", 60},
		{"DELETE", "/conversations/:id/members/:userId", "group_remove", 30}, {"PATCH", "/conversations/:id/members/:userId", "group_role", 30},
		{"POST", "/conversations/:id/leave", "group_leave", 30}, {"POST", "/conversations/:id/ownership", "group_ownership", 20},
		{"PATCH", "/conversations/:id/preferences", "direct_preferences", 30}, {"POST", "/conversations/:id/clear-history", "direct_clear", 20}, {"POST", "/conversations/:id/hide", "direct_hide", 20},
		{"GET", "/conversations/:id/pins", "personal_pins", 60}, {"PUT", "/conversations/:id/pins/:messageId", "personal_pin_update", 30}, {"DELETE", "/conversations/:id/pins/:messageId", "personal_pin_update", 30}} {
		rules = append(rules, httpmiddleware.Rule{Method: v.Method, Path: APIV1Prefix + v.Path, Scope: v.Scope, Limit: v.Limit, Window: time.Minute, Key: httpmiddleware.UserID})
	}
	g := router.Group(APIV1Prefix, privateResponse, auth, h.AccountOnly, httpmiddleware.RateLimit(limiter, httpmiddleware.RateLimitConfig{Enabled: limiter != nil, Rules: rules}))
	g.GET("/users", h.Search)
	g.GET("/e2ee/devices", h.EncryptionDevices)
	g.POST("/e2ee/devices", h.RegisterEncryptionDevice)
	g.POST("/e2ee/devices/:deviceId/login", h.AssociateEncryptionLogin)
	g.POST("/e2ee/devices/:deviceId/packages", h.AddEncryptionPackages)
	g.POST("/e2ee/devices/:deviceId/revoke", h.RevokeEncryptionDevice)
	g.GET("/e2ee/sync/:kind", h.ListEncryptionSync)
	g.GET("/e2ee/sync/:kind/:id", h.EncryptionSync)
	g.PUT("/e2ee/sync/:kind/:id", h.PutEncryptionSync)
	g.DELETE("/e2ee/sync/:kind/:id", h.DeleteEncryptionSync)
	g.GET("/conversations/:id/e2ee", h.EncryptionDirectory)
	g.POST("/conversations/:id/e2ee/sessions", h.CreateEncryptionSession)
	g.GET("/conversations/:id/e2ee/sessions/:sessionId", h.EncryptionSession)
	g.GET("/conversations", h.List)
	g.POST("/conversations/direct", h.Create)
	g.POST("/conversations/group", h.CreateGroup)
	g.GET("/conversations/:id", h.Get)
	g.GET("/conversations/:id/peer-presence", h.PeerPresence)
	g.POST("/conversations/:id/typing", h.Typing)
	g.GET("/conversations/:id/profiles/:userId", h.Profile)
	g.GET("/conversations/:id/materials", h.Materials)
	g.PATCH("/conversations/:id/preferences", h.SetConversationPreferences)
	g.POST("/conversations/:id/clear-history", h.ClearDirectHistory)
	g.POST("/conversations/:id/hide", h.HideDirectConversation)
	g.GET("/conversations/:id/pins", h.Pins)
	g.PUT("/conversations/:id/pins/:messageId", h.SetPin(true))
	g.DELETE("/conversations/:id/pins/:messageId", h.SetPin(false))
	g.PATCH("/conversations/:id", h.UpdateGroup)
	g.DELETE("/conversations/:id", h.DeleteGroup)
	g.GET("/conversations/:id/members", h.GroupMembers)
	g.POST("/conversations/:id/members", h.AddGroupMembers)
	g.DELETE("/conversations/:id/members/:userId", h.RemoveGroupMember)
	g.PATCH("/conversations/:id/members/:userId", h.ChangeGroupRole)
	g.POST("/conversations/:id/leave", h.LeaveGroup)
	g.POST("/conversations/:id/ownership", h.TransferGroupOwnership)
	g.POST("/conversations/:id/read", chat.MarkRead)
	// AccountOnly также применяется ко всем общим маршрутам для сообщений и файлов.
	registerMessageRoutes(router, chat, auth, limiter, "conversations", h.AccountOnly)
}

// RegisterPersonalAssetRoutes регистрирует загрузку аватаров групп и доступ к вложениям переписок.
//
// @Parameters:
//   - router: маршрутизатор Gin для регистрации обработчиков.
//   - h: обработчик аватаров групп и вложений.
//   - auth: проверка подлинности запроса.
//   - accountOnly: проверка, что пользователь не является гостем.
//   - limiter: ограничитель частоты запросов.
func RegisterPersonalAssetRoutes(router gin.IRouter, h *personalapp.AssetHandler, auth, accountOnly gin.HandlerFunc, limiter httpmiddleware.Limiter) {
	rules := []httpmiddleware.Rule{}
	for _, rule := range []struct {
		method, path, scope string
		limit               int
	}{
		{"PUT", "/conversations/:id/avatar", "group_avatar_put", 10},
		{"DELETE", "/conversations/:id/avatar", "group_avatar_delete", 30},
		{"GET", "/conversations/:id/avatar/content", "group_avatar_content", 120},
		{"GET", "/conversations/:id/attachments/:attachmentId/content", "group_attachment_content", 60},
	} {
		rules = append(rules, httpmiddleware.Rule{Method: rule.method, Path: APIV1Prefix + rule.path, Scope: rule.scope, Limit: rule.limit, Window: time.Minute, Key: httpmiddleware.UserID})
	}
	g := router.Group(APIV1Prefix, privateResponse, auth, accountOnly, httpmiddleware.RateLimit(limiter, httpmiddleware.RateLimitConfig{Enabled: limiter != nil, Rules: rules}))
	g.PUT("/conversations/:id/avatar", h.PutAvatar)
	g.DELETE("/conversations/:id/avatar", h.DeleteAvatar)
	g.GET("/conversations/:id/avatar/content", h.AvatarContent)
	g.GET("/conversations/:id/attachments/:attachmentId/content", h.AttachmentContent)
}

// RegisterPersonalSearchRoutes регистрирует поиск сообщений в переписке и получение контекста сообщения.
//
// @Parameters:
//   - router: маршрутизатор Gin для регистрации обработчиков.
//   - handler: обработчик поиска по сообщениям.
//   - auth: проверка подлинности запроса.
//   - accountOnly: проверка, что пользователь не является гостем.
//   - limiter: ограничитель частоты запросов.
func RegisterPersonalSearchRoutes(router gin.IRouter, handler *chatapp.SearchHandler, auth, accountOnly gin.HandlerFunc, limiter httpmiddleware.Limiter) {
	base := APIV1Prefix + "/conversations/:id/messages"
	rules := []httpmiddleware.Rule{}
	for _, suffix := range []string{"/search", "/:messageId/context"} {
		rules = append(rules, httpmiddleware.Rule{Method: "GET", Path: base + suffix, Scope: "conversation_message_search", Limit: 60, Window: time.Minute, Key: httpmiddleware.UserID})
	}
	routes := router.Group(base, privateResponse, auth, accountOnly, httpmiddleware.RateLimit(limiter, httpmiddleware.RateLimitConfig{Enabled: limiter != nil, Rules: rules}))
	routes.GET("/search", handler.Search)
	routes.GET("/:messageId/context", handler.Context)
}
