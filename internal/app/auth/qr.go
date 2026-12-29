package authapp

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/app/httpresponse"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/users"
	httpmiddleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

type qrService interface {
	persistentService
	StartQR(context.Context, string, users.QRStart) (string, error)
	RequestQR(context.Context, string, string, string) (users.QRRequest, error)
	ApproveQR(context.Context, string, string, string, users.QRApproval) error
	ProveQR(context.Context, string, users.QRProof, bool) (*users.QRPreview, *users.QRLoginResponse, error)
}

func (h *Handler) bindQR(c *gin.Context, request any) (qrService, string) {
	c.Header("Cache-Control", "no-store")
	if !h.sameOrigin(c) {
		return nil, ""
	}
	origin := h.requestOrigin(c)
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))) {
		httpresponse.Fail(c, apperrors.ErrForbidden)
		return nil, ""
	}
	service, ok := h.service.(qrService)
	if !ok || !h.persistentSessions {
		httpresponse.Fail(c, apperrors.ErrUnavailable)
		return nil, ""
	}
	if !httpresponse.BindJSONLimit(c, request, false, 16<<10) {
		return nil, ""
	}
	return service, origin
}

func (h *Handler) StartQR(c *gin.Context) {
	var req users.QRStart
	service, origin := h.bindQR(c, &req)
	if service == nil {
		return
	}
	nonce, err := service.StartQR(c.Request.Context(), origin, req)
	if err != nil {
		httpresponse.Fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"nonce": nonce})
}

func (h *Handler) RequestQR(c *gin.Context) {
	var req struct {
		ID string `json:"id"`
	}
	service, origin := h.bindQR(c, &req)
	if service == nil {
		return
	}
	q, err := service.RequestQR(c.Request.Context(), origin, req.ID, httpmiddleware.SessionID(c))
	if err != nil {
		httpresponse.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, q)
}

func (h *Handler) ApproveQR(c *gin.Context) {
	var req users.QRApproval
	service, origin := h.bindQR(c, &req)
	if service == nil {
		return
	}
	if err := service.ApproveQR(c.Request.Context(), origin, httpmiddleware.UserID(c), httpmiddleware.SessionID(c), req); err != nil {
		httpresponse.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) PreviewQR(c *gin.Context) { h.proveQR(c, false) }
func (h *Handler) FinishQR(c *gin.Context)  { h.proveQR(c, true) }

func (h *Handler) proveQR(c *gin.Context, finish bool) {
	var req users.QRProof
	service, origin := h.bindQR(c, &req)
	if service == nil {
		return
	}
	ctx, cancel := context.WithTimeout(loginContext(c), 20*time.Second)
	defer cancel()
	preview, response, err := service.ProveQR(ctx, origin, req, finish)
	switch {
	case err != nil:
		httpresponse.Fail(c, err)
	case preview != nil:
		c.JSON(http.StatusOK, preview)
	case response == nil:
		c.JSON(http.StatusAccepted, gin.H{"pending": true})
	default:
		if err := h.preserveSignIn(c, response.LoginResponse); err != nil {
			_ = service.Logout(c.Request.Context(), response.SessionToken, "")
			httpresponse.Fail(c, err)
			return
		}
		c.JSON(http.StatusOK, response)
	}
}
