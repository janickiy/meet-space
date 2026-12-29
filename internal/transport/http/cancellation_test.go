package httptransport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	authapp "github.com/janickiy/meet-space/internal/app/auth"
	chatapp "github.com/janickiy/meet-space/internal/app/chat"
	personalapp "github.com/janickiy/meet-space/internal/app/personal"
	"github.com/janickiy/meet-space/internal/config"
	"github.com/janickiy/meet-space/internal/domain/personal"
	"github.com/janickiy/meet-space/internal/domain/ratelimit"
	"github.com/janickiy/meet-space/internal/operations"
	httpmiddleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

type blockedList struct {
	personalapp.Repository
	started chan struct{}
}

func (r *blockedList) Account(context.Context, string) error { return nil }

func (r *blockedList) ListFiltered(ctx context.Context, _, _ string, _ int, _ personal.ListFilter) (personal.Page, error) {
	close(r.started)
	select {
	case <-ctx.Done():
		return personal.Page{}, fmt.Errorf("query conversations: %w", ctx.Err())
	case <-time.After(5 * time.Second):
		return personal.Page{}, errors.New("query did not receive cancellation")
	}
}

type blockedProviders struct {
	started chan struct{}
}

func (p *blockedProviders) Enabled(ctx context.Context) (bool, error) {
	close(p.started)
	<-ctx.Done()
	return false, fmt.Errorf("load provider settings: %w", ctx.Err())
}

func TestAuthProvidersClientDisconnect(t *testing.T) {
	reader := &blockedProviders{started: make(chan struct{})}
	assertClientDisconnect(t, "/auth/providers", reader.started, func(router *gin.Engine) {
		router.GET(APIV1Prefix+"/auth/providers", authapp.NewHandler(nil).WithLDAPProviders(reader).Providers)
	})
}

func TestConversationListClientDisconnect(t *testing.T) {
	repo := &blockedList{started: make(chan struct{})}
	assertClientDisconnect(t, "/conversations", repo.started, func(router *gin.Engine) {
		auth := httpmiddleware.Authenticate(reactionRouteTokens{userID: uuid.NewString()})
		RegisterPersonalRoutes(router, &personalapp.Handler{Repo: repo}, chatapp.NewHandler(nil).ForConversations(), auth, nil)
	})
}

// Use a real HTTP connection so net/http cancels the request, just as on a tab reload.
func assertClientDisconnect(t *testing.T, path string, started <-chan struct{}, register func(*gin.Engine)) {
	t.Helper()
	original := slog.Default()
	defer slog.SetDefault(original)
	ops := operations.New("test", "local", config.OperationsConfig{MetricsSecret: strings.Repeat("x", 32)}, nil)
	var logs bytes.Buffer
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	router := NewRouter(ops.Middleware())
	register(router)
	server := httptest.NewServer(router)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+APIV1Prefix+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer synthetic")
	go func() {
		select {
		case <-started:
			cancel()
		case <-ctx.Done():
		}
	}()
	res, err := server.Client().Do(req)
	if res != nil {
		res.Body.Close()
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected client cancellation, got %v", err)
	}
	server.Close() // Wait for the handler and both logging middlewares.
	if strings.Contains(logs.String(), "http.5xx") || !strings.Contains(logs.String(), `"status":499`) {
		t.Fatalf("unexpected server log: %s", logs.String())
	}
	metrics := httptest.NewRecorder()
	probe := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	probe.Header.Set("Authorization", "Bearer "+ops.Config.MetricsSecret)
	ops.Metrics(metrics, probe)
	if !strings.Contains(metrics.Body.String(), `recorder_http_requests_total{method="GET",route="`+APIV1Prefix+path+`",status="499"} 1`) {
		t.Fatal("client disconnect missing from request metrics")
	}
}

type interruptedLimiter struct{ err error }

func (l interruptedLimiter) Allow(context.Context, string, int, time.Duration) (ratelimit.Result, error) {
	return ratelimit.Result{}, fmt.Errorf("check redis rate limit: %w", l.err)
}

func TestRateLimitCancellation(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"canceled", context.Canceled, 499},
		{"redis failure", errors.New("redis unavailable"), 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := gin.New()
			r.Use(httpmiddleware.RateLimit(interruptedLimiter{tc.err}, httpmiddleware.RateLimitConfig{Enabled: true, Rules: []httpmiddleware.Rule{{Method: "GET", Path: "/list", Limit: 1, Key: func(*gin.Context) string { return "user" }}}}))
			r.GET("/list", func(*gin.Context) { t.Error("limiter failure reached handler") })
			req := httptest.NewRequest(http.MethodGet, "/list", nil)
			ctx, cancel := context.WithCancel(req.Context())
			cancel()
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req.WithContext(ctx))
			if rec.Code != tc.want || (tc.want == 499 && rec.Body.Len() != 0) {
				t.Fatalf("response: %d %q", rec.Code, rec.Body.String())
			}
		})
	}
}
