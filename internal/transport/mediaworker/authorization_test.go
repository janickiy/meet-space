package mediaworker

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/janickiy/meet-space/internal/config"
)

func TestMediaWorkerServiceAuthorization(t *testing.T) {
	const secret = "synthetic-service-credential"
	for _, tc := range []struct {
		name, authorization string
		status              int
	}{
		{"authorized service", "Bearer " + secret, http.StatusOK},
		{"missing service credential", "", http.StatusUnauthorized},
		{"different service credential", "Bearer other-service", http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			worker := NewHandler(config.MediaConfig{InternalSecret: secret}, nil, nil, nil, nil, func() any {
				called = true
				return struct{}{}
			}, nil)
			r := httptest.NewRequest(http.MethodGet, "/internal/media/metrics", nil)
			r.Header.Set("Authorization", tc.authorization)
			w := httptest.NewRecorder()
			worker.Routes().ServeHTTP(w, r)
			if w.Code != tc.status || called != (tc.status == http.StatusOK) {
				t.Fatalf("status %d, handler called %v", w.Code, called)
			}
		})
	}
}
