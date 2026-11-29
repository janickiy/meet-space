// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package conferencesapp

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/app/httpresponse"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/conferences"
	httpmiddleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

// Self возвращает информацию о членстве действующего аккаунта, включая статус ожидания и допуск.
//
// @Parameters:
// - c: контекст запроса и ответа Gin, включая аутентифицированные данные.
func (h *Handler) Self(c *gin.Context) {
	id, ok := conferenceID(c)
	if !ok {
		return
	}
	item, err := h.service.Self(c.Request.Context(), httpmiddleware.UserID(c), id)
	if err != nil {
		httpresponse.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "success", "item": item})
}

// Admission принимает или отклоняет запрос на вход в зал ожидания после проверки полномочий действующего участника.
//
// @Parameters:
// - c: контекст запроса и ответа Gin, включая аутентифицированные данные.
func (h *Handler) Admission(c *gin.Context) {
	id, ok := conferenceID(c)
	if !ok {
		return
	}
	participantID, err := uuid.Parse(c.Param("participantId"))
	if err != nil || participantID == uuid.Nil {
		httpresponse.Fail(c, apperrors.ErrInvalidInput)
		return
	}
	var request conferences.AdmissionRequest
	if !httpresponse.BindJSON(c, &request, false) {
		return
	}
	item, err := h.service.Admission(c.Request.Context(), httpmiddleware.UserID(c), id, participantID.String(), request)
	if err != nil {
		httpresponse.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "success", "item": item})
}

// Schedule обновляет запланированное расписание конференции после проверки прав собственности и временных ограничений.
//
// @Parameters:
// - c: контекст запроса и ответа Gin, включая аутентифицированные данные.
func (h *Handler) Schedule(c *gin.Context) {
	id, ok := conferenceID(c)
	if !ok {
		return
	}
	var request conferences.ScheduleRequest
	if !httpresponse.BindJSON(c, &request, false) {
		return
	}
	item, err := h.service.Schedule(c.Request.Context(), httpmiddleware.UserID(c), id, request)
	if err != nil {
		httpresponse.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "success", "item": item})
}

// History формирует авторизованное представление о завершенной конференции с историей участников и записями резюме.
//
// @Parameters:
// - c: контекст запроса и ответа Gin, включая аутентифицированные данные.
func (h *Handler) History(c *gin.Context) {
	id, ok := conferenceID(c)
	if !ok {
		return
	}
	item, err := h.service.History(c.Request.Context(), httpmiddleware.UserID(c), id)
	if err != nil {
		httpresponse.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "success", "item": item})
}

// Timeline возвращает разбитую на страницы ленту предстоящих, текущих и прошедших конференций аккаунта.
//
// @Parameters:
//   - c: контекст запроса и ответа Gin, включая аутентифицированные данные.
func (h *Handler) Timeline(c *gin.Context) {
	query := conferences.TimelineQuery{
		View: c.DefaultQuery("view", "upcoming"), Scope: c.DefaultQuery("scope", "all"),
		Sort: c.DefaultQuery("sort", "newest"), Status: conferences.Status(c.Query("status")),
		Search: c.Query("q"), Cursor: c.Query("cursor"), Limit: 20,
	}
	if raw, exists := c.GetQuery("limit"); exists {
		limit, err := strconv.Atoi(raw)
		if err != nil {
			httpresponse.Fail(c, apperrors.ErrInvalidInput)
			return
		}
		query.Limit = limit
	}
	if raw, exists := c.GetQuery("offset"); exists {
		offset, err := strconv.Atoi(raw)
		if err != nil {
			httpresponse.Fail(c, apperrors.ErrInvalidInput)
			return
		}
		query.Offset = &offset
	}
	for name, target := range map[string]**time.Time{"from": &query.From, "to": &query.To} {
		if raw, exists := c.GetQuery(name); exists {
			at, err := time.Parse(time.RFC3339Nano, raw)
			if err != nil {
				httpresponse.Fail(c, apperrors.New(apperrors.ErrInvalidInput, name+" must be RFC3339 with timezone"))
				return
			}
			utc := at.UTC()
			*target = &utc
		}
	}
	if err := query.Validate(); err != nil {
		httpresponse.Fail(c, err)
		return
	}
	page, err := h.service.Timeline(c.Request.Context(), httpmiddleware.UserID(c), query)
	if err != nil {
		httpresponse.Fail(c, err)
		return
	}
	response := gin.H{"status": "success", "items": page.Items, "nextCursor": page.NextCursor}
	if query.Offset != nil {
		response["total"] = page.Total
		response["offset"] = *query.Offset
		response["limit"] = query.Limit
	}
	c.JSON(http.StatusOK, response)
}
