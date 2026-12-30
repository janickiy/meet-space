// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package profileapp

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/app/httpresponse"
	"github.com/janickiy/meet-space/internal/domain/avatar"
	"github.com/janickiy/meet-space/internal/transport/http/middleware"
	"github.com/janickiy/meet-space/internal/usecase/profile"
)

type AvatarHandler struct{ Service *profile.AvatarService }

// Put принимает изображение ограниченного размера для текущего аккаунта.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *AvatarHandler) Put(c *gin.Context) {
	controller := http.NewResponseController(c.Writer)
	_ = controller.SetReadDeadline(time.Now().Add(20 * time.Second))
	defer controller.SetReadDeadline(time.Time{})
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, avatar.MaxUploadBytes+1)
	user, err := h.Service.Put(c.Request.Context(), httpmiddleware.UserID(c), c.GetHeader("Content-Type"), c.Request.Body)
	if err != nil {
		httpresponse.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "success", "user": user})
}

// Delete удаляет фотографию только текущего пользователя.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *AvatarHandler) Delete(c *gin.Context) {
	user, err := h.Service.Delete(c.Request.Context(), httpmiddleware.UserID(c))
	if err != nil {
		httpresponse.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "success", "user": user})
}

// Content отдаёт авторизованному пользователю нормализованное изображение JPEG без кэширования.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *AvatarHandler) Content(c *gin.Context) {
	data, err := h.Service.Get(c.Request.Context(), httpmiddleware.UserID(c), c.Param("id"))
	if err != nil {
		httpresponse.Fail(c, err)
		return
	}
	c.Data(http.StatusOK, "image/jpeg", data)
}
