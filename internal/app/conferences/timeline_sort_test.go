// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package conferencesapp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/janickiy/meet-space/internal/domain/conferences"
)

type timelineCapture struct {
	Service
	called bool
	query  conferences.TimelineQuery
}

// Timeline сохраняет проверенные фильтры и возвращает пустую страницу конференций без
// вызова других методов сервиса.
//
// @Parameters:
//   - arg1: Контекст вызова тестовой реализации.
//   - arg2: Идентификатор пользователя.
//   - query: Фильтры, порядок и границы страницы.
func (s *timelineCapture) Timeline(_ context.Context, _ string, query conferences.TimelineQuery) (conferences.TimelinePage, error) {
	s.called, s.query = true, query
	page := conferences.TimelinePage{Items: []conferences.View{}}
	if query.Offset != nil {
		total := int64(0)
		page.Total = &total
	}
	return page, nil
}

// TestTimelineSortQuery проверяет стандартную и явную сортировку конференций, а также
// отклонение неверных курсоров.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestTimelineSortQuery(t *testing.T) {
	meeting := conferences.Conference{ID: "00000000-0000-4000-8000-000000000001", CreatedAt: time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)}
	oldestCursor := conferences.EncodeTimelineCursor(meeting, "oldest")
	for _, tc := range []struct {
		name  string
		query string
		want  string
		code  int
	}{
		{name: "default", want: "newest", code: http.StatusOK},
		{name: "newest", query: "sort=newest", want: "newest", code: http.StatusOK},
		{name: "oldest", query: "sort=oldest", want: "oldest", code: http.StatusOK},
		{name: "oldest_next_page", query: "sort=oldest&cursor=" + url.QueryEscape(oldestCursor), want: "oldest", code: http.StatusOK},
		{name: "unsupported", query: "sort=descending", code: http.StatusUnprocessableEntity},
		{name: "wrong_cursor_order", query: "sort=newest&cursor=" + url.QueryEscape(oldestCursor), code: http.StatusUnprocessableEntity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(response)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me/conferences?"+tc.query, nil)
			service := &timelineCapture{}
			NewHandler(service).Timeline(c)
			if response.Code != tc.code {
				t.Fatalf("status=%d want=%d body=%s", response.Code, tc.code, response.Body.String())
			}
			if tc.code == http.StatusOK {
				if !service.called || service.query.Sort != tc.want {
					t.Fatalf("service called=%v sort=%q want=%q", service.called, service.query.Sort, tc.want)
				}
			} else if service.called {
				t.Fatal("invalid query reached the service")
			}
		})
	}
}

// TestTimelineOffsetQuery проверяет разбор смещения страницы конференций из параметров запроса.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestTimelineOffsetQuery(t *testing.T) {
	meeting := conferences.Conference{ID: "00000000-0000-4000-8000-000000000001", CreatedAt: time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)}
	cursor := conferences.EncodeTimelineCursor(meeting, "newest")
	for _, tc := range []struct {
		name, query string
		wantOffset  bool
		code        int
	}{
		{name: "legacy cursor", query: "cursor=" + url.QueryEscape(cursor), code: http.StatusOK},
		{name: "offset zero", query: "offset=0&limit=5&q=" + url.QueryEscape("%_!"), wantOffset: true, code: http.StatusOK},
		{name: "negative offset", query: "offset=-1", code: http.StatusUnprocessableEntity},
		{name: "fractional offset", query: "offset=1.5", code: http.StatusUnprocessableEntity},
		{name: "empty offset", query: "offset=", code: http.StatusUnprocessableEntity},
		{name: "conflicting paging", query: "offset=0&cursor=" + url.QueryEscape(cursor), code: http.StatusUnprocessableEntity},
		{name: "invalid search", query: "offset=0&q=%00", code: http.StatusUnprocessableEntity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(response)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/me/conferences?"+tc.query, nil)
			service := &timelineCapture{}
			NewHandler(service).Timeline(c)
			if response.Code != tc.code || service.called != (tc.code == http.StatusOK) {
				t.Fatalf("status=%d want=%d service called=%v body=%s", response.Code, tc.code, service.called, response.Body.String())
			}
			if !service.called {
				return
			}
			var body map[string]json.RawMessage
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if tc.wantOffset {
				if service.query.Offset == nil || *service.query.Offset != 0 || service.query.Search != "%_!" || string(body["total"]) != "0" || string(body["offset"]) != "0" || string(body["limit"]) != "5" || string(body["nextCursor"]) != "null" {
					t.Fatalf("query=%+v body=%s", service.query, response.Body.String())
				}
			} else if service.query.Offset != nil || len(body) != 3 || string(body["nextCursor"]) != "null" {
				t.Fatalf("legacy query=%+v body=%s", service.query, response.Body.String())
			}
		})
	}
}
