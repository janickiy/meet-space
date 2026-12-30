// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package app

import (
	"context"
	"time"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/errorlogs"
)

type adminErrorLogRepository interface {
	// List возвращает страницу сгруппированных ошибок по фильтрам журнала.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: фильтры и границы страницы журнала ошибок.
	List(context.Context, errorlogs.Query) (errorlogs.Page, error)
	// Get находит запись журнала ошибок по идентификатору.
	//
	// @Parameters:
	//   - arg1: контекст отмены и предельного времени операции.
	//   - arg2: идентификатор события в журнале ошибок.
	Get(context.Context, string) (errorlogs.Event, error)
}

// ListErrors возвращает администратору страницу журнала ошибок.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - query: фильтры журнала ошибок и параметры страницы.
func (r *adminResources) ListErrors(ctx context.Context, query errorlogs.Query) (errorlogs.Page, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if r.errorLogs == nil {
		return errorlogs.Page{}, apperrors.ErrUnavailable
	}
	return r.errorLogs.List(ctx, query)
}

// ErrorDetail возвращает подробности одной ошибки для панели администратора.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - id: идентификатор события в журнале ошибок.
func (r *adminResources) ErrorDetail(ctx context.Context, id string) (errorlogs.Event, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if r.errorLogs == nil {
		return errorlogs.Event{}, apperrors.ErrUnavailable
	}
	return r.errorLogs.Get(ctx, id)
}
