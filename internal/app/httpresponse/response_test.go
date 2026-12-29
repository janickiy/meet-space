package httpresponse

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
)

func TestFailClientCancellation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		canceled bool
		err      error
		want     int
	}{
		{"disconnected", true, context.Canceled, 499},
		{"canceled attempts", true, errors.Join(context.Canceled, fmt.Errorf("dial: %w", context.Canceled)), 499},
		{"driver wrapper", true, fmt.Errorf("private detail: %w", fmt.Errorf("operation: %w", context.Canceled)), 499},
		{"server canceled child", false, context.Canceled, 500},
		{"independent failure", true, errors.New("private detail"), 500},
		{"mixed causes", true, fmt.Errorf("private detail: %w", errors.Join(context.Canceled, sql.ErrTxDone)), 500},
		{"transaction already closed", true, sql.ErrTxDone, 500},
		{"internal error", true, apperrors.Wrap(apperrors.ErrInternal, context.Canceled, "private detail"), 500},
		{"timeout", true, apperrors.Wrap(apperrors.ErrTimeout, context.DeadlineExceeded, "operation timed out"), 504},
		{"validation", true, apperrors.ErrInvalidInput, 422},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.canceled {
				cancel()
			}
			c.Request = httptest.NewRequestWithContext(ctx, http.MethodGet, "/test", nil)
			Fail(c, tc.err)
			if !c.IsAborted() || w.Code != tc.want || (tc.want == 499) != (w.Body.Len() == 0) || strings.Contains(w.Body.String(), "private detail") {
				t.Errorf("aborted=%v status=%d body=%q", c.IsAborted(), w.Code, w.Body.String())
			}
		})
	}
}

func TestClientCancellationPreservesStartedResponse(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	ctx, cancel := context.WithCancel(context.Background())
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodGet, "/test", nil)
	c.String(http.StatusPartialContent, "partial")
	cancel()
	Fail(c, context.Canceled)
	if !c.IsAborted() || w.Code != 206 || w.Body.String() != "partial" {
		t.Fatalf("started response changed: %d %q", w.Code, w.Body.String())
	}
}
