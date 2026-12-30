// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package httptransport

import (
	"context"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/app/httpresponse"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/chat"
	"github.com/janickiy/meet-space/internal/domain/settings"
)

// RegisterAttachmentPolicyRoutes открывает авторизованным пользователям и гостям текущий лимит
// вложений. Окончательная проверка выполняется при загрузке.
//
// @Parameters:
//   - router: маршрутизатор Gin для регистрации обработчиков.
//   - reader: источник текущего лимита вложений.
//   - authentication: обработчик проверки подлинности запроса.
func RegisterAttachmentPolicyRoutes(router gin.IRouter, reader settings.Reader, authentication gin.HandlerFunc) {
	router.GET(APIV1Prefix+"/attachments/policy", privateResponse, authentication, func(c *gin.Context) {
		if reader == nil {
			httpresponse.Fail(c, apperrors.ErrUnavailable)
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
		defer cancel()
		values, err := reader.Snapshot(ctx)
		if err != nil || values.AttachmentMaxBytes < 1024 || values.AttachmentMaxBytes > chat.AbsoluteMaxAttachmentBytes {
			httpresponse.Fail(c, apperrors.ErrUnavailable)
			return
		}
		c.JSON(200, gin.H{"maxBytes": values.AttachmentMaxBytes})
	})
}
