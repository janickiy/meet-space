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
	BlockedByCaller(context.Context, string, string) (bool, error)
	SetUserBlock(context.Context, string, string, bool) error
	SubmitSafetyReport(context.Context, string, chat.SafetyReportRequest) error
}

type SafetyHandler struct{ Repo SafetyRepository }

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
