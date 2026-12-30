// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package postgres

import (
	"context"

	"github.com/janickiy/meet-space/internal/domain/admin"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"gorm.io/gorm"
)

// SafetyReports возвращает страницу жалоб на сообщения и пользователей.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - q: параметры отбора, сортировки и пагинации.
func (r *AdminRepository) SafetyReports(ctx context.Context, q admin.Query) (admin.Page[admin.SafetyReport], error) {
	out := admin.NewPage[admin.SafetyReport](q)
	query := r.db.WithContext(ctx).Table("safety_reports s")
	switch q.Status {
	case "", "pending":
		query = query.Where("s.reviewed_at IS NULL")
	case "reviewed":
		query = query.Where("s.reviewed_at IS NOT NULL")
	default:
		return out, apperrors.ErrInvalidInput
	}
	if err := query.Count(&out.Total).Error; err != nil {
		return out, err
	}
	err := query.Select(`s.id,s.reporter_user_id,s.target_user_id,s.conversation_id,s.conference_id,
 COALESCE(s.message_id,s.conference_message_id) AS message_id,s.reason,
		s.created_at,s.reviewed_at,reporter.display_name as reporter_name,target.display_name as target_name,
		NULLIF(LEFT(COALESCE(m.text,cm.text),1000),'') AS message_preview`).
		Joins("JOIN users reporter ON reporter.id=s.reporter_user_id").
		Joins("JOIN users target ON target.id=s.target_user_id").
		Joins("LEFT JOIN conversation_messages m ON m.id=s.message_id AND m.deleted_at IS NULL").
		Joins("LEFT JOIN chat_messages cm ON cm.id=s.conference_message_id AND cm.deleted_at IS NULL").
		Order("s.created_at DESC,s.id DESC").Offset(q.Offset()).Limit(out.PageSize).Scan(&out.Items).Error
	return out, err
}

// ReviewSafetyReport отмечает жалобу рассмотренной и фиксирует действие в журнале аудита.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - id: идентификатор рассматриваемой жалобы.
//   - audit: сведения об инициаторе и запросе для журнала аудита.
func (r *AdminRepository) ReviewSafetyReport(ctx context.Context, id string, audit admin.AuditInput) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := adminMutationGuard(tx); err != nil {
			return err
		}
		result := tx.Table("safety_reports").Where("id=? AND reviewed_at IS NULL", id).Update("reviewed_at", gorm.Expr("clock_timestamp()"))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			var exists bool
			if err := tx.Raw("SELECT EXISTS(SELECT 1 FROM safety_reports WHERE id=?)", id).Scan(&exists).Error; err != nil {
				return err
			}
			if !exists {
				return apperrors.ErrNotFound
			}
			return nil
		}
		audit.Action = "safety_report.review"
		audit.ObjectType = "safety_report"
		audit.ObjectID = id
		audit.Metadata = nil
		return auditInsert(tx, audit)
	})
}
