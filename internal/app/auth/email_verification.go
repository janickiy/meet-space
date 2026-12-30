// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package authapp

import (
	"context"
	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/app/httpresponse"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"net/http"
)

type emailVerificationService interface {
	// VerifyEmail подтверждает адрес электронной почты одноразовым токеном.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: одноразовый токен подтверждения адреса.
	VerifyEmail(context.Context, string) error
	// ResendVerification запрашивает повторную отправку письма подтверждения.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: адрес электронной почты пользователя.
	ResendVerification(context.Context, string) error
}

// VerifyEmail принимает токен подтверждения адреса электронной почты.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *Handler) VerifyEmail(c *gin.Context) {
	if !h.sameOrigin(c) {
		return
	}
	c.Header("Cache-Control", "no-store")
	var input struct {
		Token string `json:"token"`
	}
	if !httpresponse.BindJSON(c, &input, false) {
		return
	}
	service, ok := h.service.(emailVerificationService)
	if !ok {
		httpresponse.Fail(c, apperrors.ErrUnavailable)
		return
	}
	if err := service.VerifyEmail(c.Request.Context(), input.Token); err != nil {
		httpresponse.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "success"})
}

// ResendVerification обрабатывает запрос на повторную отправку письма подтверждения.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *Handler) ResendVerification(c *gin.Context) {
	if !h.sameOrigin(c) {
		return
	}
	c.Header("Cache-Control", "no-store")
	var input struct {
		Email string `json:"email"`
	}
	if !httpresponse.BindJSON(c, &input, false) {
		return
	}
	service, ok := h.service.(emailVerificationService)
	if !ok {
		httpresponse.Fail(c, apperrors.ErrUnavailable)
		return
	}
	if err := service.ResendVerification(c.Request.Context(), input.Email); err != nil {
		httpresponse.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "success", "message": "Если аккаунт ожидает подтверждения, письмо будет отправлено."})
}
