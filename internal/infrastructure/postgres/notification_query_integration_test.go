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
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	notificationsapp "github.com/janickiy/meet-space/internal/app/notifications"
	domain "github.com/janickiy/meet-space/internal/domain/notifications"
	"github.com/janickiy/meet-space/internal/domain/personal"
	"github.com/janickiy/meet-space/internal/infrastructure/security"
	httptransport "github.com/janickiy/meet-space/internal/transport/http"
	httpmiddleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
	usecase "github.com/janickiy/meet-space/internal/usecase/notifications"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestAuditNotificationHistoryUsesMessageIndex проверяет применение индекса сообщений для списка
// уведомлений и счётчика. Длительность запроса выводится для наблюдения без порога успешности.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditNotificationHistoryUsesMessageIndex(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()

	// exec выполняет SQL-команду в тестовой базе и останавливает тест при ошибке.
	//
	// @Parameters:
	//   - q: Текст SQL-команды.
	//   - args: Значения параметров команды.
	exec := func(q string, args ...any) {
		t.Helper()
		if err := db.Exec(q, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	actor, peer := uuid.NewString(), uuid.NewString()
	for _, id := range []string{actor, peer} {
		exec("INSERT INTO users(id,email,password_hash) VALUES(?,?,'synthetic')", id, id+"@example.invalid")
	}
	conversation, _, err := NewPersonalRepository(db).GetOrCreate(ctx, actor, peer)
	if err != nil {
		t.Fatal(err)
	}
	legacyChatFixture(t, db, conversation.ID)
	exec(`INSERT INTO conversation_messages(id,conversation_id,sender_user_id,client_request_id,request_fingerprint,text)
 SELECT md5('audit-message-'||g)::uuid,?,?,md5('audit-request-'||g)::uuid,repeat('0',64),'Message '||g FROM generate_series(1,30000) g`, conversation.ID, peer)
	exec(`INSERT INTO notifications(id,user_id,type,payload,dedup_key)
 SELECT gen_random_uuid(),?,'chat.message',jsonb_build_object('conversationId',conversation_id,'messageId',id),id::text
 FROM conversation_messages ORDER BY sequence DESC LIMIT 100`, actor)
	for _, table := range []string{"conversation_messages", "conversation_members", "conversations", "notifications"} {
		exec("ANALYZE " + table)
	}
	trace := &adminQueryTrace{Interface: logger.Discard}
	page, err := NewNotificationRepository(db.Session(&gorm.Session{Logger: trace})).List(ctx, actor, domain.ListQuery{Limit: 50})
	if err != nil || len(page.Items) != 50 || page.UnreadCount != 100 {
		t.Fatalf("list items=%d unread=%d err=%v", len(page.Items), page.UnreadCount, err)
	}
	if len(trace.statements) != 2 {
		t.Fatalf("expected page + count, got %d", len(trace.statements))
	}
	for i, statement := range trace.statements {
		var last string
		for run := 0; run < 5; run++ {
			if err := db.Raw("EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) " + statement).Scan(&last).Error; err != nil {
				t.Fatal(err)
			}
			var plan []map[string]any
			if err := json.Unmarshal([]byte(last), &plan); err != nil {
				t.Fatal(err)
			}
			t.Logf("query=%d run=%d execution_ms=%v", i, run, plan[0]["Execution Time"])
		}
		// ID lookup must not walk all messages once for each visible notification.
		var plans []struct{ Plan map[string]any }
		if err := json.Unmarshal([]byte(last), &plans); err != nil {
			t.Fatal(err)
		}
		found := 0
		idCondition := regexp.MustCompile(`(^|[ (])([a-z_]+\.)?id\s*=`)
		var inspect func(map[string]any)
		// inspect обходит план запроса и проверяет поиск сообщений по идентификатору в условии
		// индекса.
		//
		// @Parameters:
		//   - node: Текущий узел плана выполнения PostgreSQL.
		inspect = func(node map[string]any) {
			if node["Relation Name"] == "conversation_messages" {
				found++
				t.Logf("query=%d node=%v loops=%v rows_removed=%v shared_hits=%v index=%v", i, node["Node Type"], node["Actual Loops"], node["Rows Removed by Filter"], node["Shared Hit Blocks"], node["Index Name"])
				cond, _ := node["Index Cond"].(string)
				if !idCondition.MatchString(cond) {
					t.Errorf("message lookup must use its ID in index condition; plan=%s", last)
				}
			}
			if children, ok := node["Plans"].([]any); ok {
				for _, child := range children {
					inspect(child.(map[string]any))
				}
			}
		}
		inspect(plans[0].Plan)
		if found == 0 {
			t.Fatal("message plan node missing")
		}
	}
}

// TestAuditNotificationNumberedPages проверяет выдачу уведомлений по номерам страниц.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditNotificationNumberedPages(t *testing.T) {
	db := auditDatabase(t)

	// exec выполняет SQL-команду в тестовой базе и останавливает тест при ошибке.
	//
	// @Parameters:
	//   - query: Текст SQL-команды.
	//   - args: Значения параметров команды.
	exec := func(query string, args ...any) {
		t.Helper()
		if err := db.Exec(query, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	actor, other, empty := uuid.NewString(), uuid.NewString(), uuid.NewString()
	for _, id := range []string{actor, other, empty} {
		exec("INSERT INTO users(id,email,password_hash) VALUES(?,?,'synthetic')", id, id+"@example.invalid")
	}
	conference := uuid.NewString()
	exec("INSERT INTO conferences(id,owner_id,title,invite_code) VALUES(?,?,'Audit',?)", conference, other, strings.ReplaceAll(uuid.NewString(), "-", ""))
	oldest := "00000000-0000-0000-0000-000000000001"
	middle := "00000000-0000-0000-0000-000000000002"
	latest := "00000000-0000-0000-0000-000000000003"
	for _, item := range []struct {
		id, userID, kind string
		read             bool
	}{
		{oldest, actor, "conference.soon", false},
		{middle, actor, "conference.soon", true},
		{latest, actor, "conference.soon", false},
		{"00000000-0000-0000-0000-000000000004", actor, "chat.message", false}, // Hidden because its source is missing.
		{"00000000-0000-0000-0000-000000000005", other, "conference.soon", false},
	} {
		exec(`INSERT INTO notifications(id,user_id,type,payload,dedup_key,created_at,read_at)
			VALUES(?,?,?,jsonb_build_object('conferenceId',?::text),?,TIMESTAMPTZ '2026-01-01 00:00:00Z',CASE WHEN ? THEN now() END)`,
			item.id, item.userID, item.kind, conference, item.id, item.read)
	}
	tokens, err := security.NewTokenService("synthetic-notification-audit-secret")
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	handler := notificationsapp.NewHandler(usecase.NewService(NewNotificationRepository(db), nil), nil, tokens, nil, "audit")
	httptransport.RegisterNotificationRoutes(router, handler, httpmiddleware.Authenticate(tokens))

	// request запрашивает уведомления от имени выбранного пользователя.
	//
	// @Parameters:
	//   - userID: Идентификатор пользователя.
	//   - query: Строка параметров запроса без знака вопроса.
	request := func(userID, query string) *httptest.ResponseRecorder {
		t.Helper()
		token, err := tokens.Issue(userID)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/notifications?"+query, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		return response
	}

	// checkPage проверяет состав и порядок уведомлений, счётчики и курсор следующей страницы.
	//
	// @Parameters:
	//   - userID: Идентификатор пользователя.
	//   - query: Строка параметров запроса без знака вопроса.
	//   - wantTotal: Ожидаемое общее число уведомлений или nil, если поле total должно отсутствовать.
	//   - wantUnread: Ожидаемое число непрочитанных уведомлений.
	//   - wantNext: Должен ли ответ содержать курсор следующей страницы.
	//   - wantIDs: Идентификаторы уведомлений в ожидаемом порядке.
	checkPage := func(userID, query string, wantTotal *int64, wantUnread int64, wantNext bool, wantIDs ...string) domain.Page {
		t.Helper()
		response := request(userID, query)
		if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: unexpected response %d %s", query, response.Code, response.Body.String())
		}
		var page domain.Page
		if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		if page.Items == nil || page.UnreadCount != wantUnread || (page.NextCursor != nil) != wantNext {
			t.Fatalf("%s: unexpected page %s", query, response.Body.String())
		}
		if wantTotal == nil {
			if strings.Contains(response.Body.String(), `"total"`) {
				t.Fatalf("%s: cursor response contains total %s", query, response.Body.String())
			}
		} else if page.Total == nil || *page.Total != *wantTotal {
			t.Fatalf("%s: expected total %d in %s", query, *wantTotal, response.Body.String())
		}
		ids := make([]string, 0, len(page.Items))
		for _, item := range page.Items {
			ids = append(ids, item.ID)
		}
		if !slices.Equal(ids, wantIDs) {
			t.Fatalf("%s: items %v, want %v", query, ids, wantIDs)
		}
		return page
	}
	total, zero := int64(3), int64(0)
	checkPage(actor, "limit=2&offset=0", &total, 2, true, latest, middle)
	checkPage(actor, "limit=2&offset=2", &total, 2, false, oldest)
	checkPage(actor, "limit=2&offset="+strconv.Itoa(math.MaxInt), &total, 2, false)
	checkPage(empty, "offset=0", &zero, 0, false)
	first := checkPage(actor, "limit=2", nil, 2, true, latest, middle)
	checkPage(actor, "limit=2&cursor="+url.QueryEscape(*first.NextCursor), nil, 2, false, oldest)
	for _, query := range []string{"offset=-1", "offset=", "offset=1.5", "offset=9223372036854775808", "offset=0&cursor=" + url.QueryEscape(*first.NextCursor), "offset=0&limit=101"} {
		if response := request(actor, query); response.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: expected invalid input, got %d %s", query, response.Code, response.Body.String())
		}
	}
}

// legacyNotificationVisibility возвращает исходное SQL-условие видимости уведомления для сравнения
// прав при повреждённых идентификаторах JSON.
//
// @Parameters:
//   - alias: Псевдоним таблицы уведомлений.
func legacyNotificationVisibility(alias string) string {
	return `NOT EXISTS (SELECT 1 FROM conference_chat_preferences cp
		WHERE cp.user_id=` + alias + `.user_id AND cp.conference_id::text=` + alias + `.payload->>'conferenceId'
		AND (cp.left_at IS NOT NULL OR NOT cp.notifications_enabled))
		AND (` + alias + `.type<>'chat.message' OR (
		 EXISTS(SELECT 1 FROM conversations c
		 JOIN conversation_members member ON member.conversation_id=c.id AND member.user_id=` + alias + `.user_id
		 JOIN conversation_messages m ON m.conversation_id=c.id AND m.id::text=` + alias + `.payload->>'messageId'
		 WHERE c.id::text=` + alias + `.payload->>'conversationId' AND c.deleted_at IS NULL
		 AND member.left_at IS NULL AND member.hidden_at IS NULL AND member.notifications_enabled
		 AND m.deleted_at IS NULL AND m.sender_user_id<>member.user_id AND m.sequence>member.history_cleared_through)
		 OR (COALESCE(` + alias + `.payload->>'conversationId','')='' AND
		 EXISTS(SELECT 1 FROM chat_messages m JOIN conference_participants p ON p.conference_id=m.conference_id
		 WHERE m.id::text=` + alias + `.payload->>'messageId' AND m.conference_id::text=` + alias + `.payload->>'conferenceId'
		 AND p.user_id=` + alias + `.user_id AND p.admission_state='admitted' AND p.status IN ('joined','left')
		 AND m.deleted_at IS NULL AND m.sender_user_id<>p.user_id))))`
}

// TestAuditNotificationVisibilityPreservesCanonicalIDsAndACL проверяет сохранение прав и
// канонического формата идентификаторов при отборе видимых уведомлений.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditNotificationVisibilityPreservesCanonicalIDsAndACL(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()

	// exec выполняет SQL-команду в тестовой базе и останавливает тест при ошибке.
	//
	// @Parameters:
	//   - q: Текст SQL-команды.
	//   - args: Значения параметров команды.
	exec := func(q string, args ...any) {
		t.Helper()
		if err := db.Exec(q, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	actor, peer := uuid.NewString(), uuid.NewString()
	for _, id := range []string{actor, peer} {
		exec("INSERT INTO users(id,email,password_hash) VALUES(?,?,'synthetic')", id, id+"@example.invalid")
	}
	conversation, _, err := NewPersonalRepository(db).GetOrCreate(ctx, actor, peer)
	if err != nil {
		t.Fatal(err)
	}
	legacyChatFixture(t, db, conversation.ID)
	message := "abcdefab-cdef-4abc-8def-abcdefabcdef"
	exec("INSERT INTO conversation_messages(id,conversation_id,sender_user_id,client_request_id,request_fingerprint,text) VALUES(?,?,?,gen_random_uuid(),repeat('0',64),'Hi')", message, conversation.ID, peer)
	nid := uuid.NewString()
	exec("INSERT INTO notifications(id,user_id,type,payload,dedup_key) VALUES(?,?,'chat.message','{}','audit')", nid, actor)

	// compare сверяет видимость уведомления по текущему и прежнему условиям SQL.
	//
	// @Parameters:
	//   - want: Должно ли уведомление быть видимым.
	compare := func(want bool) {
		t.Helper()
		var current, legacy bool
		for _, target := range []struct {
			sql  string
			dest *bool
		}{{notificationVisibilitySQL("n"), &current}, {legacyNotificationVisibility("n"), &legacy}} {
			if err := db.Raw("SELECT ("+target.sql+") FROM notifications n WHERE id=?", nid).Scan(target.dest).Error; err != nil {
				t.Fatal(err)
			}
		}
		if current != legacy || current != want {
			t.Fatalf("visibility current=%v legacy=%v want=%v", current, legacy, want)
		}
	}

	// set заменяет данные тестового уведомления в базе.
	//
	// @Parameters:
	//   - payload: Новые данные для поля payload в формате JSON.
	set := func(payload map[string]any) {
		t.Helper()
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		exec("UPDATE notifications SET payload=?::jsonb WHERE id=?", string(raw), nid)
	}
	for _, field := range []string{"messageId", "conversationId"} {
		for _, value := range []any{nil, "", "not-a-uuid", "{}", 123, map[string]any{"id": message}, strings.ToUpper(message), strings.ReplaceAll(message, "-", ""), "{" + message + "}", message + "\n"} {
			payload := map[string]any{"messageId": message, "conversationId": conversation.ID}
			payload[field] = value
			set(payload)
			compare(false)
		}
	}
	set(map[string]any{"messageId": message, "conversationId": conversation.ID})
	compare(true)
	for _, change := range []struct{ set, reset string }{
		{"UPDATE conversation_messages SET deleted_at=now()", "UPDATE conversation_messages SET deleted_at=NULL"},
		{"UPDATE conversation_members SET notifications_enabled=false", "UPDATE conversation_members SET notifications_enabled=true"},
		{"UPDATE conversation_members SET hidden_at=now()", "UPDATE conversation_members SET hidden_at=NULL"},
		{"UPDATE conversation_members SET history_cleared_through=100000", "UPDATE conversation_members SET history_cleared_through=0"},
	} {
		exec(change.set)
		compare(false)
		exec(change.reset)
		compare(true)
	}
	// Самому автору сообщения уведомление недоступно.
	exec("UPDATE notifications SET user_id=?", peer)
	compare(false)
	exec("UPDATE notifications SET user_id=?", actor)
	group, _, err := NewPersonalRepository(db).CreateGroup(ctx, peer, personal.CreateGroupRequest{ClientRequestID: uuid.NewString(), Name: "Audit", MemberIDs: []string{actor}})
	if err != nil {
		t.Fatal(err)
	}
	legacyChatFixture(t, db, group.ID)
	gm := uuid.NewString()
	exec("INSERT INTO conversation_messages(id,conversation_id,sender_user_id,client_request_id,request_fingerprint) VALUES(?,?,?,gen_random_uuid(),repeat('0',64))", gm, group.ID, peer)
	set(map[string]any{"conversationId": group.ID, "messageId": gm})
	compare(true)
	exec("UPDATE conversation_members SET left_at=now() WHERE conversation_id=? AND user_id=?", group.ID, actor)
	compare(false)
	exec("UPDATE conversation_members SET left_at=NULL WHERE conversation_id=? AND user_id=?", group.ID, actor)
	compare(true)
	if _, err := NewPersonalRepository(db).DeleteGroup(ctx, peer, group.ID); err != nil {
		t.Fatal(err)
	}
	compare(false)

	conference := uuid.NewString()
	exec("INSERT INTO conferences(id,owner_id,title,invite_code) VALUES(?,?,'Audit',?)", conference, peer, strings.ReplaceAll(uuid.NewString(), "-", ""))
	exec("INSERT INTO conference_participants(id,conference_id,user_id,display_name,role,status,joined_at) VALUES(gen_random_uuid(),?,?,'Actor','participant','joined',now())", conference, actor)
	cm := uuid.NewString()
	exec("INSERT INTO chat_messages(id,conference_id,sender_user_id,client_request_id,request_fingerprint) VALUES(?,?,?,gen_random_uuid(),repeat('0',64))", cm, conference, peer)
	for _, field := range []string{"messageId", "conferenceId"} {
		for _, value := range []any{nil, "bad", 123, strings.ToUpper(conference), conference + "\n"} {
			payload := map[string]any{"conferenceId": conference, "messageId": cm}
			payload[field] = value
			set(payload)
			compare(false)
		}
	}
	set(map[string]any{"conferenceId": conference, "messageId": cm})
	compare(true)
	for _, status := range []string{"left", "kicked", "rejected", "joined"} {
		admission := status
		if status == "joined" || status == "left" {
			admission = "admitted"
		}
		exec("UPDATE conference_participants SET status=?,admission_state=?", status, admission)
		compare(status == "left" || status == "joined")
	}
	exec("UPDATE conference_participants SET admission_state='waiting',status='waiting'")
	compare(false)
	exec("UPDATE conference_participants SET admission_state='admitted',status='joined'")
	compare(true)
	exec("INSERT INTO conference_chat_preferences(conference_id,user_id,notifications_enabled) VALUES(?,?,false)", conference, actor)
	compare(false)
	exec("UPDATE conference_chat_preferences SET notifications_enabled=true")
	compare(true)
	exec("UPDATE conference_chat_preferences SET left_at=now()")
	compare(false)
	exec("UPDATE conference_chat_preferences SET left_at=NULL")
	compare(true)
	exec("UPDATE chat_messages SET deleted_at=now()")
	compare(false)
}
