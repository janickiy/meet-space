// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package profile

import (
	"context"
	"io"
	"time"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/avatar"
	"github.com/janickiy/meet-space/internal/domain/chat"
	"github.com/janickiy/meet-space/internal/domain/users"
)

type AvatarRepository interface {
	// GetByID находит аккаунт пользователя по идентификатору.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор пользовательского аккаунта.
	GetByID(context.Context, string) (users.User, error)
	// SaveAvatar заменяет фотографию и её версию под блокировкой аккаунта. Значение nil удаляет
	// снимок.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор пользователя, инициировавшего операцию.
	//   - arg3: миниатюра в формате JPEG или nil для удаления.
	//   - arg4: версия данных доступа на момент первоначальной проверки аккаунта.
	SaveAvatar(context.Context, string, []byte, int64) (users.User, error)
	// ReadAvatar возвращает только миниатюру, если оба аккаунта зарегистрированы и не удалены.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор пользователя, инициировавшего операцию.
	//   - arg3: идентификатор владельца запрашиваемого профиля.
	ReadAvatar(context.Context, string, string) ([]byte, error)
}

type AvatarService struct {
	repo    AvatarRepository
	uploads chan struct{}
}

// NewAvatarService создаёт службу аватаров с общим ограничением в два параллельных декодирования.
//
// @Parameters:
//   - repo: хранилище миниатюр с проверкой доступа к аккаунтам.
func NewAvatarService(repo AvatarRepository) *AvatarService {
	return &AvatarService{repo: repo, uploads: make(chan struct{}, 2)}
}

// Put заменяет фотографию текущего пользователя нормализованным изображением. Гостям и удалённым
// аккаунтам загрузка запрещена.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - actor: идентификатор пользователя, инициировавшего операцию.
//   - contentType: заявленный MIME-тип фотографии.
//   - body: поток байтов загруженного изображения.
func (s *AvatarService) Put(ctx context.Context, actor, contentType string, body io.Reader) (users.View, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	current, err := s.account(ctx, actor)
	if err != nil {
		return users.View{}, err
	}
	if err := ctx.Err(); err != nil {
		return users.View{}, err
	}
	select {
	case s.uploads <- struct{}{}:
		defer func() { <-s.uploads }()
	default:
		return users.View{}, apperrors.ErrRateLimited
	}
	data, err := avatar.Normalize(body, contentType)
	if err != nil {
		return users.View{}, err
	}
	user, err := s.repo.SaveAvatar(ctx, actor, data, current.AuthVersion)
	return user.View(), err
}

// Delete удаляет только фотографию текущего пользователя.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - actor: идентификатор пользователя, инициировавшего операцию.
func (s *AvatarService) Delete(ctx context.Context, actor string) (users.View, error) {
	current, err := s.account(ctx, actor)
	if err != nil {
		return users.View{}, err
	}
	user, err := s.repo.SaveAvatar(ctx, actor, nil, current.AuthVersion)
	return user.View(), err
}

// Get возвращает фотографию из каталога авторизованному зарегистрированному пользователю без
// публичной ссылки.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - actor: идентификатор пользователя, инициировавшего операцию.
//   - target: идентификатор владельца запрашиваемого профиля.
func (s *AvatarService) Get(ctx context.Context, actor, target string) ([]byte, error) {
	if _, err := chat.UUID(target); err != nil {
		return nil, err
	}
	if _, err := s.account(ctx, actor); err != nil {
		return nil, err
	}
	return s.repo.ReadAvatar(ctx, actor, target)
}

// account проверяет аккаунт до декодирования изображения или изменения данных.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - actor: идентификатор пользователя, инициировавшего операцию.
func (s *AvatarService) account(ctx context.Context, actor string) (users.User, error) {
	if _, err := chat.UUID(actor); err != nil {
		return users.User{}, err
	}
	user, err := s.repo.GetByID(ctx, actor)
	if err != nil {
		return users.User{}, err
	}
	if user.GuestConferenceID != nil || user.DeletedAt != nil {
		return users.User{}, apperrors.ErrForbidden
	}
	if user.AccessBlocked() {
		return users.User{}, apperrors.ErrAccountBlocked
	}
	return user, nil
}
