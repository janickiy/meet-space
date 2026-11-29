package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	chatapp "github.com/janickiy/meet-space/internal/app/chat"
	personalapp "github.com/janickiy/meet-space/internal/app/personal"
	"github.com/janickiy/meet-space/internal/domain/apperrors"
	"github.com/janickiy/meet-space/internal/domain/chat"
	"github.com/janickiy/meet-space/internal/domain/ratelimit"
	"github.com/janickiy/meet-space/internal/domain/realtime"
	httpmiddleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
	chatusecase "github.com/janickiy/meet-space/internal/usecase/chat"
)

type reactionRouteTokens struct{ userID string }

func (v reactionRouteTokens) Verify(string) (string, error) { return v.userID, nil }

type reactionRouteAccounts struct{ personalapp.Repository }

func (reactionRouteAccounts) Account(context.Context, string) error { return nil }

type reactionRouteStorage struct{ chatusecase.Storage }

func (reactionRouteStorage) CheckAttachmentPrivacy(context.Context) error { return nil }

type reactionRouteRepo struct {
	chatusecase.Repository
	args  [4]string
	calls int
	err   error
}

func (r *reactionRouteRepo) SetReaction(_ context.Context, userID, scopeID, messageID, emoji string) ([]chat.MessageReaction, error) {
	r.calls++
	r.args = [4]string{userID, scopeID, messageID, emoji}
	if r.err != nil || emoji == "" {
		return nil, r.err
	}
	return []chat.MessageReaction{{Emoji: emoji, Count: 2, Selected: true}}, nil
}

type reactionRouteEvents struct {
	chatusecase.Events
	args  [2]string
	calls int
}

func (e *reactionRouteEvents) BroadcastMessageReactionsUpdated(_ context.Context, scopeID, messageID string) error {
	e.calls++
	e.args = [2]string{scopeID, messageID}
	return nil
}

type reactionRouteLimiter struct{ deny bool }

func (l *reactionRouteLimiter) Allow(context.Context, string, int, time.Duration) (ratelimit.Result, error) {
	return ratelimit.Result{Allowed: !l.deny}, nil
}

func TestChatReactionRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &reactionRouteRepo{}
	events := &reactionRouteEvents{}
	limiter := &reactionRouteLimiter{}
	service, err := chatusecase.NewService(context.Background(), repo, reactionRouteStorage{}, events)
	if err != nil {
		t.Fatal(err)
	}
	userID, scopeID, messageID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	router := gin.New()
	auth := httpmiddleware.Authenticate(reactionRouteTokens{userID: userID})
	RegisterChatRoutes(router, chatapp.NewHandler(service), auth, limiter)
	RegisterPersonalRoutes(router, &personalapp.Handler{Repo: reactionRouteAccounts{}}, chatapp.NewHandler(service).ForConversations(), auth, limiter)
	for _, namespace := range []string{"conferences", "conversations"} {
		t.Run(namespace, func(t *testing.T) {
			request := func(authenticated bool, body string) *httptest.ResponseRecorder {
				path := APIV1Prefix + "/" + namespace + "/" + scopeID + "/messages/" + messageID + "/reaction"
				req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
				if authenticated {
					req.Header.Set("Authorization", "Bearer synthetic")
				}
				res := httptest.NewRecorder()
				router.ServeHTTP(res, req)
				return res
			}
			checkSuccess := func(body, emoji string, want []chat.MessageReaction) {
				t.Helper()
				res := request(true, body)
				var payload struct {
					Status string
					Items  []chat.MessageReaction
				}
				if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil || res.Code != http.StatusOK || payload.Status != "ok" || !reflect.DeepEqual(payload.Items, want) {
					t.Fatalf("reaction response %d %s, decode error %v", res.Code, res.Body, err)
				}
				if repo.args != ([4]string{userID, scopeID, messageID, emoji}) || events.args != ([2]string{scopeID, messageID}) {
					t.Fatalf("wrong persistence or event scope %v %v", repo.args, events.args)
				}
			}
			beforeRepo, beforeEvents := repo.calls, events.calls
			for _, tt := range []struct {
				name, body  string
				auth, limit bool
				repoErr     error
				status      int
			}{
				{name: "unauthenticated", body: `{"emoji":"👍"}`, status: http.StatusUnauthorized},
				{name: "rate limited", body: `{"emoji":"👍"}`, auth: true, limit: true, status: http.StatusTooManyRequests},
				{name: "omitted", body: `{}`, auth: true, status: http.StatusUnprocessableEntity},
				{name: "empty", body: `{"emoji":""}`, auth: true, status: http.StatusUnprocessableEntity},
				{name: "wrong type", body: `{"emoji":false}`, auth: true, status: http.StatusUnprocessableEntity},
				{name: "unsupported", body: `{"emoji":"👏"}`, auth: true, status: http.StatusUnprocessableEntity},
				{name: "not visible", body: `{"emoji":"👍"}`, auth: true, repoErr: apperrors.ErrNotFound, status: http.StatusNotFound},
			} {
				t.Run(tt.name, func(t *testing.T) {
					limiter.deny, repo.err = tt.limit, tt.repoErr
					res := request(tt.auth, tt.body)
					if res.Code != tt.status || res.Header().Get("Cache-Control") != "private, no-store" {
						t.Fatalf("status %d, want %d, headers %v", res.Code, tt.status, res.Header())
					}
				})
			}
			if repo.calls != beforeRepo+1 || events.calls != beforeEvents {
				t.Fatalf("rejected requests reached persistence or emitted invalidation: %d, %d", repo.calls-beforeRepo, events.calls-beforeEvents)
			}
			repo.err = nil
			checkSuccess(`{"emoji":"❤️"}`, "❤️", []chat.MessageReaction{{Emoji: "❤️", Count: 2, Selected: true}})
			checkSuccess(`{"emoji":null}`, "", []chat.MessageReaction{})
			if !realtime.LowPriorityEvent(realtime.MessageReactionsUpdated) || events.calls != beforeEvents+2 {
				t.Fatal("successful requests failed to trigger a chat invalidation")
			}
		})
	}
}
