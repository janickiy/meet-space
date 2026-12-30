// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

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
	// MediaEncryption возвращает состояние шифрования медиапотоков и доступные участнику данные
	// комнаты.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор пользователя, от имени которого выполняется запрос.
	//   - arg3: идентификатор конференции.
	MediaEncryption(context.Context, string, string) (media.EncryptionState, error)
	// SetMediaEncryption меняет режим сквозного шифрования медиапотоков конференции.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор пользователя, от имени которого выполняется запрос.
	//   - arg3: идентификатор конференции.
	//   - arg4: требуется ли сквозное шифрование медиапотоков.
	SetMediaEncryption(context.Context, string, string, bool) error
	// RegisterMediaPeer регистрирует подписанное подключение устройства в защищённой комнате.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор пользователя, от имени которого выполняется запрос.
	//   - arg3: идентификатор конференции.
	//   - arg4: подписанные данные медиаподключения.
	RegisterMediaPeer(context.Context, string, string, media.PeerRegistration) error
	// LeaveMediaPeer исключает медиаподключение из комнаты по подписанному запросу.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор пользователя, от имени которого выполняется запрос.
	//   - arg3: идентификатор конференции.
	//   - arg4: идентификатор закрываемого медиаподключения.
	//   - arg5: подпись запроса на выход из комнаты.
	LeaveMediaPeer(context.Context, string, string, string, []byte) error
	// PublishMediaEnvelope публикует зашифрованные данные ключа для текущего состава комнаты.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор пользователя, от имени которого выполняется запрос.
	//   - arg3: идентификатор конференции.
	//   - arg4: подписанный конверт с данными ключа.
	PublishMediaEnvelope(context.Context, string, string, media.Envelope) error
}

type Recordings interface {
	// List возвращает доступные пользователю зашифрованные записи конференции.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор пользователя, от имени которого выполняется запрос.
	//   - arg3: идентификатор конференции или комнаты звонка.
	List(context.Context, string, string) ([]media.EncryptedRecording, error)
	// Start открывает зашифрованную запись конференции для загрузки частей.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор пользователя, от имени которого выполняется запрос.
	//   - arg3: идентификатор конференции или комнаты звонка.
	//   - arg4: подписанный заголовок записи.
	Start(context.Context, string, string, media.RecordingHeader) (media.EncryptedRecording, error)
	// Finish завершает зашифрованную запись по подписанному описанию её частей.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор пользователя, от имени которого выполняется запрос.
	//   - arg3: идентификатор конференции или комнаты звонка.
	//   - arg4: подписанный заголовок записи.
	Finish(context.Context, string, string, media.RecordingHeader) (media.EncryptedRecording, error)
	// PutPart сохраняет зашифрованную часть записи по порядковому номеру.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор пользователя, от имени которого выполняется запрос.
	//   - arg3: идентификатор конференции или комнаты звонка.
	//   - arg4: идентификатор записи конференции.
	//   - arg5: порядковый номер части записи, начиная с нуля.
	//   - arg6: зашифрованные байты части записи.
	PutPart(context.Context, string, string, string, int, []byte) error
	// GetPart читает доступную пользователю часть зашифрованной записи.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор пользователя, от имени которого выполняется запрос.
	//   - arg3: идентификатор конференции или комнаты звонка.
	//   - arg4: идентификатор записи конференции.
	//   - arg5: порядковый номер части записи, начиная с нуля.
	GetPart(context.Context, string, string, string, int) ([]byte, error)
	// Delete удаляет зашифрованную запись после проверки прав.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор пользователя, от имени которого выполняется запрос.
	//   - arg3: идентификатор конференции или комнаты звонка.
	//   - arg4: идентификатор записи конференции.
	Delete(context.Context, string, string, string) error
}

type Handler struct {
	Directory  Directory
	Recordings Recordings
}

// respond записывает результат операции с защищёнными медиаданными или ошибку в HTTP-ответ.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
//   - data: результат операции с медиаданными.
//   - err: ошибка обрабатываемой операции.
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

// State возвращает клиенту состояние шифрования конференции.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *Handler) State(c *gin.Context) {
	state, err := h.Directory.MediaEncryption(c.Request.Context(), middleware.UserID(c), c.Param("id"))
	respond(c, state, err)
}

// Set принимает запрос на изменение режима шифрования конференции.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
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

// Peer принимает подписанную регистрацию медиаподключения.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *Handler) Peer(c *gin.Context) {
	var req media.PeerRegistration
	if !httpresponse.BindJSON(c, &req, false) {
		return
	}
	respond(c, nil, h.Directory.RegisterMediaPeer(c.Request.Context(), middleware.UserID(c), c.Param("id"), req))
}

// Leave обрабатывает подписанный запрос на выход из защищённой комнаты.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *Handler) Leave(c *gin.Context) {
	var req struct {
		Signature []byte `json:"signature"`
	}
	if !httpresponse.BindJSON(c, &req, false) {
		return
	}
	respond(c, nil, h.Directory.LeaveMediaPeer(c.Request.Context(), middleware.UserID(c), c.Param("id"), c.Param("peerId"), req.Signature))
}

// Envelope принимает подписанный конверт с данными ключа конференции.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *Handler) Envelope(c *gin.Context) {
	var req media.Envelope
	if !httpresponse.BindJSONLimit(c, &req, false, 256<<10) {
		return
	}
	respond(c, nil, h.Directory.PublishMediaEnvelope(c.Request.Context(), middleware.UserID(c), c.Param("id"), req))
}

// List выдаёт список доступных зашифрованных записей.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *Handler) List(c *gin.Context) {
	items, err := h.Recordings.List(c.Request.Context(), middleware.UserID(c), c.Param("id"))
	respond(c, gin.H{"items": items}, err)
}

// Start принимает заголовок новой зашифрованной записи.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *Handler) Start(c *gin.Context) {
	var req media.RecordingHeader
	if !httpresponse.BindJSONLimit(c, &req, false, 256<<10) {
		return
	}
	item, err := h.Recordings.Start(c.Request.Context(), middleware.UserID(c), c.Param("id"), req)
	respond(c, gin.H{"item": item}, err)
}

// Finish принимает итоговый заголовок зашифрованной записи.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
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

// Delete обрабатывает запрос на удаление зашифрованной записи.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *Handler) Delete(c *gin.Context) {
	respond(c, nil, h.Recordings.Delete(c.Request.Context(), middleware.UserID(c), c.Param("id"), c.Param("recordingId")))
}

// Part проверяет номер части записи и выполняет её загрузку или выдачу.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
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
