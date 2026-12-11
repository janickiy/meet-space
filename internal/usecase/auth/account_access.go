package auth

import (
	"context"
	"errors"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
)

// AuthorizeLegacyToken повторно проверяет гостя или учётную запись с JWT без SID.
// Хеш связывает запрос или открытый поток с конкретным отозванным токеном.
func (s *Service) AuthorizeLegacyToken(ctx context.Context, userID, tokenHash string) error {
	user, err := s.repository.GetByID(ctx, userID)
	if errors.Is(err, apperrors.ErrNotFound) {
		return apperrors.ErrUnauthorized
	}
	if err != nil {
		return err
	}
	if user.AccessBlocked() {
		return apperrors.ErrAccountBlocked
	}
	if user.AuthInvalidBefore != nil || user.IsLDAP() {
		return apperrors.ErrUnauthorized
	}
	if tokenHash == "" {
		return apperrors.ErrUnauthorized
	}
	if err := s.requireAccountMode(ctx, user); err != nil {
		return err
	}
	if err := s.enforceEmailVerification(ctx, user); err != nil {
		return err
	}
	if s.sessions != nil {
		return s.sessions.AuthorizeLegacy(ctx, tokenHash, userID)
	}
	return nil
}
