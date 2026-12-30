// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package chatapp

import (
	"context"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/app/httpresponse"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/chat"
	httpmiddleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

type SafetyRepository interface {
	// BlockedByCaller проверяет, заблокировал ли инициатор указанного пользователя.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор пользователя, инициировавшего операцию.
	//   - arg3: идентификатор второго пользователя.
	BlockedByCaller(context.Context, string, string) (bool, error)
	// SetUserBlock устанавливает или снимает блокировку другого пользователя.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор пользователя, инициировавшего операцию.
	//   - arg3: идентификатор второго пользователя.
	//   - arg4: true для установки блокировки, false для её снятия.
	SetUserBlock(context.Context, string, string, bool) error
	// SubmitSafetyReport регистрирует жалобу на содержимое чата или его участника.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор пользователя, инициировавшего операцию.
	//   - arg3: объект жалобы и указанные заявителем основания.
	SubmitSafetyReport(context.Context, string, chat.SafetyReportRequest) error
}

type SafetyHandler struct{ Repo SafetyRepository }

// Block возвращает или изменяет состояние блокировки выбранного пользователя.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *SafetyHandler) Block(c *gin.Context) {
	target, ok := parameter(c, "userId")
	if !ok {
		return
	}
	actor := httpmiddleware.UserID(c)
	if actor == target {
		httpresponse.Fail(c, apperrors.ErrInvalidInput)
		return
	}
	ctx := c.Request.Context()
	var blocked bool
	var err error
	if c.Request.Method == http.MethodGet {
		blocked, err = h.Repo.BlockedByCaller(ctx, actor, target)
	} else {
		blocked = c.Request.Method == http.MethodPut
		err = h.Repo.SetUserBlock(ctx, actor, target, blocked)
	}
	if err != nil {
		httpresponse.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "success", "blocked": blocked})
}

// Report принимает жалобу текущего пользователя.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *SafetyHandler) Report(c *gin.Context) {
	var request chat.SafetyReportRequest
	if !httpresponse.BindJSON(c, &request, false) {
		return
	}
	actor := httpmiddleware.UserID(c)
	target, err := chat.UUID(request.UserID)
	if err != nil || actor == target {
		httpresponse.Fail(c, apperrors.ErrInvalidInput)
		return
	}
	if (request.ConversationID == "") == (request.ConferenceID == "") {
		httpresponse.Fail(c, apperrors.ErrInvalidInput)
		return
	}
	scope := &request.ConversationID
	if *scope == "" {
		scope = &request.ConferenceID
	}
	normalizedScope, err := chat.UUID(*scope)
	if err != nil {
		httpresponse.Fail(c, err)
		return
	}
	*scope = normalizedScope
	if request.MessageID != nil {
		message, err := chat.UUID(*request.MessageID)
		if err != nil {
			httpresponse.Fail(c, err)
			return
		}
		request.MessageID = &message
	}
	request.UserID = target
	request.Reason = strings.TrimSpace(request.Reason)
	if request.Reason == "" || strings.ContainsRune(request.Reason, '\x00') || utf8.RuneCountInString(request.Reason) > 500 {
		httpresponse.Fail(c, apperrors.ErrInvalidInput)
		return
	}
	if err := h.Repo.SubmitSafetyReport(c.Request.Context(), actor, request); err != nil {
		httpresponse.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "success"})
}
