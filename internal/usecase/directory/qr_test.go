package directory

import (
	"context"
	"errors"
	"testing"

	"github.com/janickiy/meet-space/internal/domain/apperrors"
	domain "github.com/janickiy/meet-space/internal/domain/directory"
)

type qrLookupStub struct {
	clientStub
	entry domain.Entry
}

func (s *qrLookupStub) LookupAllowed(_ context.Context, _ domain.Config, _ string) (domain.Entry, error) {
	return s.entry, s.err
}

func TestRecheckQRAccount(t *testing.T) {
	for _, test := range []struct {
		name          string
		disabled      bool
		entry         domain.Entry
		failure, want error
	}{
		{"member", false, domain.Entry{ExternalID: "immutable", Email: "Employee@example.invalid"}, nil, nil},
		{"different external ID", false, domain.Entry{ExternalID: "replacement", Email: "employee@example.invalid"}, nil, apperrors.ErrForbidden},
		{"different email", false, domain.Entry{ExternalID: "immutable", Email: "other@example.invalid"}, nil, apperrors.ErrForbidden},
		{"disabled user", false, domain.Entry{ExternalID: "immutable", Email: "employee@example.invalid", Disabled: true}, nil, apperrors.ErrForbidden},
		{"LDAP disabled", true, domain.Entry{}, nil, apperrors.ErrForbidden},
		{"no longer in group", false, domain.Entry{}, domain.ErrNotAllowed, apperrors.ErrForbidden},
		{"unavailable", false, domain.Entry{}, domain.ErrUnavailable, apperrors.ErrUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			probe := &qrLookupStub{entry: test.entry, clientStub: clientStub{err: test.failure}}
			s := New(settingsStub{config: domain.Config{Enabled: !test.disabled, Revision: 7, TimeoutSeconds: 3}}, probe, nil, nil)
			revision, err := s.RecheckQRAccount(context.Background(), "employee@example.invalid", "immutable")
			if !errors.Is(err, test.want) || err == nil && revision != 7 || err != nil && revision != 0 || probe.called {
				t.Fatalf("unexpected directory outcome revision=%d err=%v", revision, err)
			}
		})
	}
}
