// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package httptransport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	recordingsapp "github.com/janickiy/meet-space/internal/app/recordings"
	"github.com/janickiy/meet-space/internal/domain/records"
	httpmiddleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
)

type recordingLibraryService struct {
	recordingsapp.Service
	actor string
	query records.LibraryQuery
	calls int
}

// Library запоминает пользователя и фильтры запроса библиотеки и возвращает пустую страницу.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - actor: Идентификатор пользователя.
//   - q: Фильтры и параметры страницы записей.
func (s *recordingLibraryService) Library(_ context.Context, actor string, q records.LibraryQuery) (records.LibraryPage, error) {
	s.actor, s.query = actor, q
	s.calls++
	return records.LibraryPage{Items: []records.LibraryItem{}}, nil
}

type recordingLibraryTokens struct{}

// Verify принимает только действующий тестовый токен библиотеки записей.
//
// @Parameters:
//   - token: Строка токена доступа.
func (recordingLibraryTokens) Verify(token string) (string, error) {
	if token == "synthetic-valid" {
		return "account", nil
	}
	return "", errors.New("invalid")
}

// VerifySession имитирует пользовательскую или гостевую сессию при запросе записей.
//
// @Parameters:
//   - token: Токен проверяемой сессии.
func (recordingLibraryTokens) VerifySession(token string) (string, string, time.Time, error) {
	if token == "synthetic-valid" {
		return "account", "", time.Now().Add(time.Hour), nil
	}
	if token == "synthetic-guest" {
		return "guest", "guest-meeting", time.Now().Add(time.Hour), nil
	}
	return "", "", time.Time{}, errors.New("invalid")
}

// TestRecordingLibraryRouteIsAuthenticatedAndHasExplicitEndCursor проверяет авторизацию библиотеки
// записей и явный признак конца списка.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRecordingLibraryRouteIsAuthenticatedAndHasExplicitEndCursor(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := &recordingLibraryService{}
	r := gin.New()
	RegisterConferenceRecordingRoutes(r, recordingsapp.NewHandler(s), httpmiddleware.Authenticate(recordingLibraryTokens{}))

	// request выполняет GET-запрос к библиотеке записей.
	//
	// @Parameters:
	//   - path: Путь запроса.
	//   - authorized: Нужно ли добавить заголовок Authorization.
	request := func(path string, authorized bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if authorized {
			req.Header.Set("Authorization", "Bearer synthetic-valid")
		}
		res := httptest.NewRecorder()
		r.ServeHTTP(res, req)
		return res
	}
	if got := request("/api/v1/recordings", false); got.Code != http.StatusUnauthorized || s.calls != 0 {
		t.Fatalf("unauthorized: %d %s", got.Code, got.Body.String())
	}
	got := request("/api/v1/recordings", true)
	if got.Header().Get("Cache-Control") != "private, no-store" || got.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("recording catalogue must not be publicly cached")
	}
	if got.Code != http.StatusOK || s.actor != "account" || s.query.Limit != 30 {
		t.Fatalf("default page: %d %s %+v", got.Code, got.Body.String(), s)
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(got.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if string(body["nextCursor"]) != "null" || string(body["items"]) != "[]" {
		t.Fatalf("empty/end contract: %s", got.Body.String())
	}
	for _, suffix := range []string{"?cursor=bad!", "?limit=0", "?limit=101", "?limit=", "?limit=x", "?limit=30&limit=20", "?cursor=&cursor=other"} {
		if got := request("/api/v1/recordings"+suffix, true); got.Code != http.StatusUnprocessableEntity {
			t.Fatalf("invalid query %q returned %d %s", suffix, got.Code, got.Body.String())
		}
	}
	if s.calls != 1 {
		t.Fatalf("invalid requests reached service: %d", s.calls)
	}
	guest := httptest.NewRequest(http.MethodGet, "/api/v1/recordings", nil)
	guest.Header.Set("Authorization", "Bearer synthetic-guest")
	response := httptest.NewRecorder()
	r.ServeHTTP(response, guest)
	if response.Code != http.StatusForbidden || s.calls != 1 {
		t.Fatalf("guest escaped meeting scope: %d %s", response.Code, response.Body.String())
	}
}

type playableConferenceRecordingsService struct {
	recordingsapp.Service
	actor, conference string
	legacyCalls       int
	playableCalls     int
	query             records.PlayablePageQuery
}

// List моделирует прежний список записей с одной незавершённой записью.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор пользователя.
//   - arg3: Идентификатор конференции.
//   - arg4: Лимит записей.
//   - arg5: Смещение страницы.
func (s *playableConferenceRecordingsService) List(_ context.Context, _, _ string, _, _ int) ([]records.RecordCard, error) {
	s.legacyCalls++
	return []records.RecordCard{{Record: records.Record{Status: records.StatusRecording}}}, nil
}

// ListPlayable фиксирует параметры запроса воспроизводимых записей и возвращает пустую
// страницу с общим числом записей.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - actor: Идентификатор пользователя.
//   - conference: Идентификатор конференции.
//   - query: Параметры страницы записей.
func (s *playableConferenceRecordingsService) ListPlayable(_ context.Context, actor, conference string, query records.PlayablePageQuery) ([]records.RecordCard, int64, error) {
	s.actor, s.conference, s.query = actor, conference, query
	s.playableCalls++
	return []records.RecordCard{}, 11, nil
}

// TestPlayableConferenceRecordingsRouteUsesOptInAndReturnsPageTotal проверяет явный выбор режима
// воспроизводимых записей и выдачу общего числа элементов.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestPlayableConferenceRecordingsRouteUsesOptInAndReturnsPageTotal(t *testing.T) {
	gin.SetMode(gin.TestMode)
	s := &playableConferenceRecordingsService{}
	r := gin.New()
	RegisterConferenceRecordingRoutes(r, recordingsapp.NewHandler(s), httpmiddleware.Authenticate(recordingLibraryTokens{}))
	conferenceID := uuid.NewString()

	// request запрашивает записи тестовой конференции от имени авторизованного пользователя.
	//
	// @Parameters:
	//   - suffix: Часть адреса после /recordings, включая параметры запроса.
	request := func(suffix string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/conferences/"+conferenceID+"/recordings"+suffix, nil)
		req.Header.Set("Authorization", "Bearer synthetic-valid")
		res := httptest.NewRecorder()
		r.ServeHTTP(res, req)
		return res
	}

	legacy := request("")
	var legacyPage map[string]json.RawMessage
	if err := json.Unmarshal(legacy.Body.Bytes(), &legacyPage); err != nil {
		t.Fatal(err)
	}
	if legacy.Code != http.StatusOK || s.legacyCalls != 1 || s.playableCalls != 0 || legacyPage["total"] != nil {
		t.Fatalf("legacy page: %d %s", legacy.Code, legacy.Body.String())
	}

	from := "2026-08-01T12:30:15.123+03:00"
	response := request("?playable=true&sort=oldest&from=" + url.QueryEscape(from) + "&limit=5&offset=15")
	expectedTime := time.Date(2026, 8, 1, 9, 30, 15, 123000000, time.UTC)
	if response.Code != http.StatusOK || s.actor != "account" || s.conference != conferenceID ||
		s.query.From == nil || !s.query.From.Equal(expectedTime) || !s.query.OldestFirst ||
		s.query.Limit != 5 || s.query.Offset != 15 {
		t.Fatalf("playable query: %d %+v", response.Code, s.query)
	}
	var body struct {
		Items  []records.RecordCard
		Total  int
		Limit  int
		Offset int
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Items == nil || len(body.Items) != 0 || body.Total != 11 || body.Limit != 5 || body.Offset != 15 {
		t.Fatalf("empty page past the last result: %s", response.Body.String())
	}

	defaults := request("?playable=true")
	if defaults.Code != http.StatusOK || s.query.Limit != 20 || s.query.Offset != 0 || s.query.OldestFirst || s.query.From != nil {
		t.Fatalf("playable defaults: %d %+v", defaults.Code, s.query)
	}
	for _, since := range []string{
		"?playable=maybe",
		"?playable=true&sort=ascending",
		"?playable=true&from=2026-08-01",
		"?playable=true&offset=-1",
		"?playable=true&limit=101",
	} {
		if invalid := request(since); invalid.Code != http.StatusUnprocessableEntity {
			t.Fatalf("invalid request %s: %d %s", since, invalid.Code, invalid.Body.String())
		}
	}
	if s.playableCalls != 2 {
		t.Fatalf("invalid requests reached playable listing: %d calls", s.playableCalls)
	}
}
