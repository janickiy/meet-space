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
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/app/httpresponse"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
)

type passwordRecoveryService interface {
	// PasswordRecovery ставит в очередь письмо для восстановления пароля.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: адрес электронной почты пользователя.
	PasswordRecovery(context.Context, string) error
}

// PasswordRecovery принимает адрес для восстановления пароля.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *Handler) PasswordRecovery(c *gin.Context) {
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
	service, ok := h.service.(passwordRecoveryService)
	if !ok {
		httpresponse.Fail(c, apperrors.New(apperrors.ErrUnavailable, "password recovery unavailable"))
		return
	}
	// The response does not disclose whether an active account exists.
	if err := service.PasswordRecovery(c.Request.Context(), input.Email); err != nil {
		httpresponse.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "success", "message": "Если аккаунт существует, ссылка для восстановления пароля будет отправлена."})
}

type passwordResetService interface {
	// ResetPassword задаёт новый пароль по одноразовому токену.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: одноразовый токен сброса пароля.
	//   - arg3: новый пароль аккаунта.
	ResetPassword(context.Context, string, string) error
}

// ResetPassword принимает токен восстановления и новый пароль.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *Handler) ResetPassword(c *gin.Context) {
	if !h.sameOrigin(c) {
		return
	}
	c.Header("Cache-Control", "no-store")
	var input struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if !httpresponse.BindJSON(c, &input, false) {
		return
	}
	service, ok := h.service.(passwordResetService)
	if !ok {
		httpresponse.Fail(c, apperrors.ErrUnavailable)
		return
	}
	if err := service.ResetPassword(c.Request.Context(), input.Token, input.Password); err != nil {
		httpresponse.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "success"})
}
