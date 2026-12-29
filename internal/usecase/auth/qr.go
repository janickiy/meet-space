package auth

import (
	"context"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/users"
)

type qrRepository interface {
	StartQR(context.Context, string, users.QRRequest) error
	LoadQR(context.Context, string, string) (users.QRState, error)
	ApproveQR(context.Context, string, users.QRState) error
	CheckQRSource(context.Context, string, users.QRState) (string, error)
	CreateQRSession(context.Context, string, users.QRState, string, users.AuthSession) error
}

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

// A nil result means pending. Only the recipient can poll, obtain the sealed
// approval or redeem it. The preview signature is not sufficient for login.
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
