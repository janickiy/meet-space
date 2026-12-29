package personalapp

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/app/httpresponse"
	"github.com/janickiy/meet-space/internal/domain/chat"
	"github.com/janickiy/meet-space/internal/domain/personal"
	middleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

type EncryptionRepository interface {
	ListEncryptionSync(context.Context, string, personal.SyncKind) ([]personal.SyncRecord, error)
	EncryptionSync(context.Context, string, personal.SyncKind, string) (personal.SyncRecord, error)
	PutEncryptionSync(context.Context, string, personal.SyncKind, string, personal.SyncWrite) error
	DeleteEncryptionSync(context.Context, string, personal.SyncKind, string, personal.SyncProof) error
	EncryptionDevices(context.Context, string, string) (personal.OwnDeviceDirectory, error)
	AssociateEncryptionLogin(context.Context, string, string, string, []byte) error
	RegisterEncryptionDevice(context.Context, string, personal.DeviceRegistration) error
	AddEncryptionPackages(context.Context, string, string, personal.PackageBatch) error
	RevokeEncryptionDevice(context.Context, string, string, []byte) error
	EncryptionDirectory(context.Context, string, string) (personal.EncryptionDirectory, error)
	CreateEncryptionSession(context.Context, string, string, personal.SessionRequest) error
	EncryptionSession(context.Context, string, string, string, string) (personal.Session, error)
	ConversationType(context.Context, string) (string, error)
}

func (h *Handler) ListEncryptionSync(c *gin.Context) {
	items, err := h.Repo.ListEncryptionSync(c.Request.Context(), middleware.UserID(c), personal.SyncKind(c.Param("kind")))
	encryptionResult(c, gin.H{"items": items}, err)
}

func (h *Handler) EncryptionSync(c *gin.Context) {
	item, err := h.Repo.EncryptionSync(c.Request.Context(), middleware.UserID(c), personal.SyncKind(c.Param("kind")), c.Param("id"))
	encryptionResult(c, item, err)
}

func (h *Handler) PutEncryptionSync(c *gin.Context) {
	var req personal.SyncWrite
	if !httpresponse.BindJSONLimit(c, &req, false, 1<<20) {
		return
	}
	err := h.Repo.PutEncryptionSync(c.Request.Context(), middleware.UserID(c), personal.SyncKind(c.Param("kind")), c.Param("id"), req)
	encryptionResult(c, nil, err)
}

func (h *Handler) DeleteEncryptionSync(c *gin.Context) {
	var proof personal.SyncProof
	if !httpresponse.BindJSON(c, &proof, false) {
		return
	}
	err := h.Repo.DeleteEncryptionSync(c.Request.Context(), middleware.UserID(c), personal.SyncKind(c.Param("kind")), c.Param("id"), proof)
	encryptionResult(c, nil, err)
}

func encryptionResult(c *gin.Context, result any, err error) {
	if err != nil {
		httpresponse.Fail(c, err)
		return
	}
	if result == nil {
		result = gin.H{"status": "success"}
	}
	c.JSON(200, result)
}

func (h *Handler) EncryptionDevices(c *gin.Context) {
	directory, err := h.Repo.EncryptionDevices(c.Request.Context(), middleware.UserID(c), middleware.SessionID(c))
	encryptionResult(c, directory, err)
}

func (h *Handler) AssociateEncryptionLogin(c *gin.Context) {
	deviceID, ok := uuidParameter(c, "deviceId")
	var req struct {
		Signature []byte `json:"signature"`
	}
	if !ok || !httpresponse.BindJSONLimit(c, &req, false, 1024) {
		return
	}
	if err := h.Repo.AssociateEncryptionLogin(c.Request.Context(), middleware.UserID(c), middleware.SessionID(c), deviceID, req.Signature); err != nil {
		httpresponse.Fail(c, err)
		return
	}
	h.EncryptionDevices(c)
}

func (h *Handler) RegisterEncryptionDevice(c *gin.Context) {
	var req personal.DeviceRegistration
	if !httpresponse.BindJSONLimit(c, &req, false, 384<<10) {
		return
	}
	err := h.Repo.RegisterEncryptionDevice(c.Request.Context(), middleware.UserID(c), req)
	encryptionResult(c, nil, err)
}

func (h *Handler) AddEncryptionPackages(c *gin.Context) {
	deviceID, ok := uuidParameter(c, "deviceId")
	var req personal.PackageBatch
	if !ok || !httpresponse.BindJSONLimit(c, &req, false, 384<<10) {
		return
	}
	err := h.Repo.AddEncryptionPackages(c.Request.Context(), middleware.UserID(c), deviceID, req)
	encryptionResult(c, nil, err)
}

func (h *Handler) RevokeEncryptionDevice(c *gin.Context) {
	deviceID, ok := uuidParameter(c, "deviceId")
	var req struct {
		Signature []byte `json:"signature"`
	}
	if !ok || !httpresponse.BindJSON(c, &req, false) {
		return
	}
	err := h.Repo.RevokeEncryptionDevice(c.Request.Context(), middleware.UserID(c), deviceID, req.Signature)
	encryptionResult(c, nil, err)
}

func (h *Handler) EncryptionDirectory(c *gin.Context) {
	id, ok := uuidParameter(c, "id")
	if !ok {
		return
	}
	directory, err := h.Repo.EncryptionDirectory(c.Request.Context(), middleware.UserID(c), id)
	encryptionResult(c, directory, err)
}

func (h *Handler) CreateEncryptionSession(c *gin.Context) {
	id, ok := uuidParameter(c, "id")
	var req personal.SessionRequest
	if !ok || !httpresponse.BindJSONLimit(c, &req, false, 1<<20) {
		return
	}
	ctx := c.Request.Context()
	err := h.Repo.CreateEncryptionSession(ctx, middleware.UserID(c), id, req)
	if err == nil && h.Events != nil {
		if kind, lookupErr := h.Repo.ConversationType(ctx, id); lookupErr == nil {
			_ = h.Events.PublishConversation(ctx, id, "conversation.updated", gin.H{"conversationId": id, "type": kind})
		}
	}
	encryptionResult(c, nil, err)
}

func (h *Handler) EncryptionSession(c *gin.Context) {
	id, ok := uuidParameter(c, "id")
	if !ok {
		return
	}
	sessionID, ok := uuidParameter(c, "sessionId")
	if !ok {
		return
	}
	deviceID, err := chat.UUID(c.Query("deviceId"))
	if err != nil {
		httpresponse.Fail(c, err)
		return
	}
	session, err := h.Repo.EncryptionSession(c.Request.Context(), middleware.UserID(c), id, deviceID, sessionID)
	encryptionResult(c, session, err)
}
