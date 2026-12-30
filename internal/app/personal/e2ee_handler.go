// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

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
	// ListEncryptionSync перечисляет метаданные записей синхронизации выбранного вида.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор владельца устройств шифрования.
	//   - arg3: вид записи синхронизации.
	ListEncryptionSync(context.Context, string, personal.SyncKind) ([]personal.SyncRecord, error)
	// EncryptionSync возвращает запись синхронизации по виду и идентификатору.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор владельца устройств шифрования.
	//   - arg3: вид записи синхронизации.
	//   - arg4: идентификатор записи синхронизации.
	EncryptionSync(context.Context, string, personal.SyncKind, string) (personal.SyncRecord, error)
	// PutEncryptionSync сохраняет подписанную версию записи синхронизации.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор владельца устройств шифрования.
	//   - arg3: вид записи синхронизации.
	//   - arg4: идентификатор записи синхронизации.
	//   - arg5: содержимое, ревизия и подпись записи синхронизации.
	PutEncryptionSync(context.Context, string, personal.SyncKind, string, personal.SyncWrite) error
	// DeleteEncryptionSync удаляет заданную версию записи синхронизации по подписанному запросу.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор владельца устройств шифрования.
	//   - arg3: вид записи синхронизации.
	//   - arg4: идентификатор записи синхронизации.
	//   - arg5: ревизия записи и подпись операции синхронизации.
	DeleteEncryptionSync(context.Context, string, personal.SyncKind, string, personal.SyncProof) error
	// EncryptionDevices возвращает устройства аккаунта и данные для подтверждения текущего входа.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор владельца устройств шифрования.
	//   - arg3: идентификатор авторизованного сеанса входа.
	EncryptionDevices(context.Context, string, string) (personal.OwnDeviceDirectory, error)
	// AssociateEncryptionLogin связывает сведения о входе с устройством, подтвердившим владение
	// ключом.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор владельца устройств шифрования.
	//   - arg3: идентификатор авторизованного сеанса входа.
	//   - arg4: идентификатор устройства участника.
	//   - arg5: подпись устройства для подтверждения входа.
	AssociateEncryptionLogin(context.Context, string, string, string, []byte) error
	// RegisterEncryptionDevice регистрирует устройство с сертификатом аккаунта и пакетами ключей.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор владельца устройств шифрования.
	//   - arg3: данные устройства, его сертификат и пакеты ключей.
	RegisterEncryptionDevice(context.Context, string, personal.DeviceRegistration) error
	// AddEncryptionPackages пополняет запас одноразовых пакетов ключей MLS устройства.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор владельца устройств шифрования.
	//   - arg3: идентификатор устройства участника.
	//   - arg4: подписанный набор одноразовых ключей MLS.
	AddEncryptionPackages(context.Context, string, string, personal.PackageBatch) error
	// RevokeEncryptionDevice отзывает устройство по подписанному запросу владельца аккаунта.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор владельца устройств шифрования.
	//   - arg3: идентификатор устройства участника.
	//   - arg4: подпись владельца аккаунта под отзывом устройства.
	RevokeEncryptionDevice(context.Context, string, string, []byte) error
	// EncryptionDirectory возвращает состав чата и сведения об устройствах для установки сеанса
	// MLS.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор аккаунта, от имени которого выполняется запрос.
	//   - arg3: идентификатор переписки.
	EncryptionDirectory(context.Context, string, string) (personal.EncryptionDirectory, error)
	// CreateEncryptionSession создаёт сеанс MLS для проверенного состава участников чата.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор аккаунта, от имени которого выполняется запрос.
	//   - arg3: идентификатор переписки.
	//   - arg4: состав устройств и подписанные данные нового сеанса MLS.
	CreateEncryptionSession(context.Context, string, string, personal.SessionRequest) error
	// EncryptionSession возвращает сведения о сеансе MLS для данного устройства.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор аккаунта, от имени которого выполняется запрос.
	//   - arg3: идентификатор переписки.
	//   - arg4: идентификатор устройства участника.
	//   - arg5: идентификатор сеанса шифрования переписки.
	EncryptionSession(context.Context, string, string, string, string) (personal.Session, error)
	// ConversationType определяет вид переписки по её идентификатору.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор переписки.
	ConversationType(context.Context, string) (string, error)
}

// ListEncryptionSync перечисляет метаданные записей синхронизации выбранного вида.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *Handler) ListEncryptionSync(c *gin.Context) {
	items, err := h.Repo.ListEncryptionSync(c.Request.Context(), middleware.UserID(c), personal.SyncKind(c.Param("kind")))
	encryptionResult(c, gin.H{"items": items}, err)
}

// EncryptionSync возвращает запись синхронизации по виду и идентификатору.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *Handler) EncryptionSync(c *gin.Context) {
	item, err := h.Repo.EncryptionSync(c.Request.Context(), middleware.UserID(c), personal.SyncKind(c.Param("kind")), c.Param("id"))
	encryptionResult(c, item, err)
}

// PutEncryptionSync сохраняет подписанную версию записи синхронизации.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *Handler) PutEncryptionSync(c *gin.Context) {
	var req personal.SyncWrite
	if !httpresponse.BindJSONLimit(c, &req, false, 1<<20) {
		return
	}
	err := h.Repo.PutEncryptionSync(c.Request.Context(), middleware.UserID(c), personal.SyncKind(c.Param("kind")), c.Param("id"), req)
	encryptionResult(c, nil, err)
}

// DeleteEncryptionSync удаляет заданную версию записи синхронизации по подписанному запросу.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *Handler) DeleteEncryptionSync(c *gin.Context) {
	var proof personal.SyncProof
	if !httpresponse.BindJSON(c, &proof, false) {
		return
	}
	err := h.Repo.DeleteEncryptionSync(c.Request.Context(), middleware.UserID(c), personal.SyncKind(c.Param("kind")), c.Param("id"), proof)
	encryptionResult(c, nil, err)
}

// encryptionResult формирует JSON-ответ на запрос о шифровании или передаёт ошибку обработчику.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
//   - result: данные ответа или nil для подтверждения без данных.
//   - err: ошибка обрабатываемой операции.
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

// EncryptionDevices возвращает устройства аккаунта и данные для подтверждения текущего входа.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *Handler) EncryptionDevices(c *gin.Context) {
	directory, err := h.Repo.EncryptionDevices(c.Request.Context(), middleware.UserID(c), middleware.SessionID(c))
	encryptionResult(c, directory, err)
}

// AssociateEncryptionLogin связывает сведения о входе с устройством, подтвердившим владение ключом.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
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

// RegisterEncryptionDevice регистрирует устройство с сертификатом аккаунта и пакетами ключей.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *Handler) RegisterEncryptionDevice(c *gin.Context) {
	var req personal.DeviceRegistration
	if !httpresponse.BindJSONLimit(c, &req, false, 384<<10) {
		return
	}
	err := h.Repo.RegisterEncryptionDevice(c.Request.Context(), middleware.UserID(c), req)
	encryptionResult(c, nil, err)
}

// AddEncryptionPackages пополняет запас одноразовых пакетов ключей MLS устройства.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *Handler) AddEncryptionPackages(c *gin.Context) {
	deviceID, ok := uuidParameter(c, "deviceId")
	var req personal.PackageBatch
	if !ok || !httpresponse.BindJSONLimit(c, &req, false, 384<<10) {
		return
	}
	err := h.Repo.AddEncryptionPackages(c.Request.Context(), middleware.UserID(c), deviceID, req)
	encryptionResult(c, nil, err)
}

// RevokeEncryptionDevice отзывает устройство по подписанному запросу владельца аккаунта.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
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

// EncryptionDirectory возвращает состав чата и сведения об устройствах для установки сеанса MLS.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
func (h *Handler) EncryptionDirectory(c *gin.Context) {
	id, ok := uuidParameter(c, "id")
	if !ok {
		return
	}
	directory, err := h.Repo.EncryptionDirectory(c.Request.Context(), middleware.UserID(c), id)
	encryptionResult(c, directory, err)
}

// CreateEncryptionSession создаёт сеанс MLS для проверенного состава участников чата.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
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

// EncryptionSession возвращает сведения о сеансе MLS для данного устройства.
//
// @Parameters:
//   - c: контекст HTTP-запроса и ответа Gin.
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
