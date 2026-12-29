package mediacrypto

import (
	"context"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/app/httpresponse"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/media"
	middleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

type Directory interface {
	MediaEncryption(context.Context, string, string) (media.EncryptionState, error)
	SetMediaEncryption(context.Context, string, string, bool) error
	RegisterMediaPeer(context.Context, string, string, media.PeerRegistration) error
	LeaveMediaPeer(context.Context, string, string, string, []byte) error
	PublishMediaEnvelope(context.Context, string, string, media.Envelope) error
}

type Recordings interface {
	List(context.Context, string, string) ([]media.EncryptedRecording, error)
	Start(context.Context, string, string, media.RecordingHeader) (media.EncryptedRecording, error)
	Finish(context.Context, string, string, media.RecordingHeader) (media.EncryptedRecording, error)
	PutPart(context.Context, string, string, string, int, []byte) error
	GetPart(context.Context, string, string, string, int) ([]byte, error)
	Delete(context.Context, string, string, string) error
}

type Handler struct {
	Directory  Directory
	Recordings Recordings
}

func respond(c *gin.Context, data any, err error) {
	if err != nil {
		httpresponse.Fail(c, err)
		return
	}
	if data == nil {
		c.Status(http.StatusNoContent)
		return
	}
	c.JSON(http.StatusOK, data)
}

func (h *Handler) State(c *gin.Context) {
	state, err := h.Directory.MediaEncryption(c.Request.Context(), middleware.UserID(c), c.Param("id"))
	respond(c, state, err)
}

func (h *Handler) Set(c *gin.Context) {
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if !httpresponse.BindJSON(c, &req, false) {
		return
	}
	if req.Enabled == nil {
		httpresponse.Fail(c, apperrors.ErrInvalidInput)
		return
	}
	respond(c, nil, h.Directory.SetMediaEncryption(c.Request.Context(), middleware.UserID(c), c.Param("id"), *req.Enabled))
}

func (h *Handler) Peer(c *gin.Context) {
	var req media.PeerRegistration
	if !httpresponse.BindJSON(c, &req, false) {
		return
	}
	respond(c, nil, h.Directory.RegisterMediaPeer(c.Request.Context(), middleware.UserID(c), c.Param("id"), req))
}

func (h *Handler) Leave(c *gin.Context) {
	var req struct {
		Signature []byte `json:"signature"`
	}
	if !httpresponse.BindJSON(c, &req, false) {
		return
	}
	respond(c, nil, h.Directory.LeaveMediaPeer(c.Request.Context(), middleware.UserID(c), c.Param("id"), c.Param("peerId"), req.Signature))
}

func (h *Handler) Envelope(c *gin.Context) {
	var req media.Envelope
	if !httpresponse.BindJSONLimit(c, &req, false, 256<<10) {
		return
	}
	respond(c, nil, h.Directory.PublishMediaEnvelope(c.Request.Context(), middleware.UserID(c), c.Param("id"), req))
}

func (h *Handler) List(c *gin.Context) {
	items, err := h.Recordings.List(c.Request.Context(), middleware.UserID(c), c.Param("id"))
	respond(c, gin.H{"items": items}, err)
}

func (h *Handler) Start(c *gin.Context) {
	var req media.RecordingHeader
	if !httpresponse.BindJSONLimit(c, &req, false, 256<<10) {
		return
	}
	item, err := h.Recordings.Start(c.Request.Context(), middleware.UserID(c), c.Param("id"), req)
	respond(c, gin.H{"item": item}, err)
}

func (h *Handler) Finish(c *gin.Context) {
	var req media.RecordingHeader
	if !httpresponse.BindJSONLimit(c, &req, false, 256<<10) {
		return
	}
	if req.ID != "" && req.ID != c.Param("recordingId") {
		httpresponse.Fail(c, apperrors.ErrInvalidInput)
		return
	}
	req.ID = c.Param("recordingId")
	item, err := h.Recordings.Finish(c.Request.Context(), middleware.UserID(c), c.Param("id"), req)
	respond(c, gin.H{"item": item}, err)
}

func (h *Handler) Delete(c *gin.Context) {
	respond(c, nil, h.Recordings.Delete(c.Request.Context(), middleware.UserID(c), c.Param("id"), c.Param("recordingId")))
}

func (h *Handler) Part(c *gin.Context) {
	raw := c.Param("part")
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || n >= media.MaxRecordingParts || strconv.Itoa(n) != raw {
		httpresponse.Fail(c, apperrors.ErrInvalidInput)
		return
	}
	ctx, user, room, id := c.Request.Context(), middleware.UserID(c), c.Param("id"), c.Param("recordingId")
	if c.Request.Method == http.MethodPut {
		if c.ContentType() != "application/octet-stream" || c.Request.Body == nil {
			httpresponse.Fail(c, apperrors.ErrInvalidInput)
			return
		}
		data, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, media.MaxRecordingPartSize))
		if err != nil {
			httpresponse.Fail(c, apperrors.ErrInvalidInput)
			return
		}
		respond(c, nil, h.Recordings.PutPart(ctx, user, room, id, n, data))
		return
	}
	data, err := h.Recordings.GetPart(ctx, user, room, id, n)
	if err != nil {
		httpresponse.Fail(c, err)
		return
	}
	c.Data(http.StatusOK, "application/octet-stream", data)
}
