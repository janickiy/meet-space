// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package auth

import (
	"context"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/users"
)

type qrRepository interface {
	// StartQR сохраняет ограниченный по времени запрос на вход по QR-коду.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: адрес сервера, к которому привязан запрос входа.
	//   - arg3: подписанный запрос нового устройства.
	StartQR(context.Context, string, users.QRRequest) error
	// LoadQR загружает состояние запроса на вход для указанного адреса сервера.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: адрес сервера, к которому привязан запрос входа.
	//   - arg3: идентификатор запроса на вход по QR-коду.
	LoadQR(context.Context, string, string) (users.QRState, error)
	// ApproveQR фиксирует одобрение запроса на вход доверенным устройством.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: адрес сервера, к которому привязан запрос входа.
	//   - arg3: состояние запроса на вход по QR-коду.
	ApproveQR(context.Context, string, users.QRState) error
	// CheckQRSource повторно проверяет полномочия устройства и аккаунта, одобривших вход по
	// QR-коду.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: адрес сервера, к которому привязан запрос входа.
	//   - arg3: состояние запроса на вход по QR-коду.
	CheckQRSource(context.Context, string, users.QRState) (string, error)
	// CreateQRSession атомарно создаёт сеанс и погашает одноразовое подтверждение входа. При сбое
	// откатывает обе операции.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: адрес сервера, к которому привязан запрос входа.
	//   - arg3: состояние запроса на вход по QR-коду.
	//   - arg4: неизменяемый идентификатор пользователя в корпоративном каталоге.
	//   - arg5: создаваемый сеанс входа пользователя.
	CreateQRSession(context.Context, string, users.QRState, string, users.AuthSession) error
}

// StartQR создаёт запрос на вход нового устройства по QR-коду.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - origin: адрес сервера, к которому привязан запрос входа.
//   - start: подписанные данные запроса нового устройства.
func (s *Service) StartQR(ctx context.Context, origin string, start users.QRStart) (string, error) {
	if err := start.Verify(origin); err != nil {
		return "", err
	}
	repo, ok := s.sessions.(qrRepository)
	if !ok {
		return "", apperrors.ErrUnavailable
	}
	q := users.QRRequest{QRStart: start, Nonce: uuid.NewString()}
	return q.Nonce, repo.StartQR(ctx, origin, q)
}

// loadQR загружает запрос на вход по QR-коду и проверяет его доступность.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - origin: адрес сервера, к которому привязан запрос входа.
//   - id: идентификатор запроса на вход по QR-коду.
func (s *Service) loadQR(ctx context.Context, origin, id string) (qrRepository, users.QRState, error) {
	if !users.ValidQRID(id) {
		return nil, users.QRState{}, apperrors.ErrInvalidInput
	}
	repo, ok := s.sessions.(qrRepository)
	if !ok {
		return nil, users.QRState{}, apperrors.ErrUnavailable
	}
	q, err := repo.LoadQR(ctx, origin, id)
	return repo, q, err
}

// RequestQR возвращает доверенному устройству запрос для сверки перед подтверждением.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - origin: адрес сервера, к которому привязан запрос входа.
//   - id: идентификатор запроса на вход по QR-коду.
//   - sessionID: идентификатор авторизованного сеанса входа.
func (s *Service) RequestQR(ctx context.Context, origin, id, sessionID string) (users.QRRequest, error) {
	if !users.ValidQRID(sessionID) {
		return users.QRRequest{}, apperrors.ErrForbidden
	}
	_, q, err := s.loadQR(ctx, origin, id)
	if err != nil {
		return users.QRRequest{}, err
	}
	if q.UserID != "" {
		return users.QRRequest{}, apperrors.ErrNotFound
	}
	return q.QRRequest, nil
}

// ApproveQR сохраняет подтверждение входа с доверенного устройства.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - origin: адрес сервера, к которому привязан запрос входа.
//   - userID: идентификатор аккаунта, от имени которого выполняется запрос.
//   - sessionID: идентификатор авторизованного сеанса входа.
//   - approval: подписанное одобрение запроса доверенным устройством.
func (s *Service) ApproveQR(ctx context.Context, origin, userID, sessionID string, approval users.QRApproval) error {
	if !users.ValidQRID(sessionID) || !users.ValidQRID(userID) {
		return apperrors.ErrForbidden
	}
	if !users.ValidQRID(approval.DeviceID) {
		return apperrors.ErrInvalidInput
	}
	repo, q, err := s.loadQR(ctx, origin, approval.ID)
	if err != nil {
		return err
	}
	if q.UserID != "" {
		return apperrors.ErrConflict
	}
	q.SessionID = sessionID
	q.QRPreview = users.QRPreview{UserID: userID, Pair: approval.QRPair}
	return repo.ApproveQR(ctx, origin, q)
}

// ProveQR проверяет подпись получателя для просмотра подтверждения или входа. Пока подтверждения
// нет, возвращает nil. Подпись просмотра не даёт права войти.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - origin: адрес сервера, к которому привязан запрос входа.
//   - proof: подписанное доказательство владения ключом нового устройства.
//   - finish: true для завершения входа, false для предварительного просмотра.
func (s *Service) ProveQR(ctx context.Context, origin string, proof users.QRProof, finish bool) (*users.QRPreview, *users.QRLoginResponse, error) {
	repo, q, err := s.loadQR(ctx, origin, proof.ID)
	if err != nil {
		return nil, nil, err
	}
	if err := q.VerifyProof(origin, proof, finish); err != nil {
		return nil, nil, err
	}
	if q.UserID == "" {
		return nil, nil, nil
	}
	externalID, err := repo.CheckQRSource(ctx, origin, q)
	if err != nil {
		return nil, nil, err
	}
	user, err := s.repository.GetByID(ctx, q.UserID)
	if err != nil {
		return nil, nil, err
	}
	if user.ID != q.UserID || user.GuestConferenceID != nil || user.AccessBlocked() {
		return nil, nil, apperrors.ErrForbidden
	}
	if user.IsLDAP() {
		provider, ok := s.ldap.(interface {
			RecheckQRAccount(context.Context, string, string) (int64, error)
		})
		if !ok {
			return nil, nil, apperrors.ErrUnavailable
		}
		user.LDAPRevision, err = provider.RecheckQRAccount(ctx, user.Email, externalID)
		if err != nil {
			return nil, nil, err
		}
		// Directory I/O happens outside DB locks. A slow lookup must not
		// release an approval after expiry, redemption or source revocation.
		// The finish transaction does these checks under lock instead.
		if !finish {
			current, err := repo.LoadQR(ctx, origin, proof.ID)
			if err != nil {
				return nil, nil, err
			}
			if current.Nonce != q.Nonce || current.SessionID != q.SessionID || current.UserID != q.UserID {
				return nil, nil, apperrors.ErrNotFound
			}
			currentID, err := repo.CheckQRSource(ctx, origin, current)
			if err != nil {
				return nil, nil, err
			}
			if currentID != externalID {
				return nil, nil, apperrors.ErrForbidden
			}
		}
	}
	if !finish {
		return &q.QRPreview, nil, nil
	}
	login, err := s.issueLogin(ctx, user, func(ctx context.Context, session users.AuthSession) error {
		return repo.CreateQRSession(ctx, origin, q, externalID, session)
	})
	if err != nil {
		return nil, nil, err
	}
	return nil, &users.QRLoginResponse{LoginResponse: login, Pair: q.Pair}, nil
}
