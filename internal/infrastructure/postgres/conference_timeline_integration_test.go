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
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/janickiy/meet-space/internal/domain/conferences"
	"github.com/janickiy/meet-space/internal/domain/users"
)

// TestAuditTimelineSorting проверяет сортировку, равные значения, фильтр дат и права при выдаче
// страниц конференций из PostgreSQL.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditTimelineSorting(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	actor, outsider := uuid.NewString(), uuid.NewString()
	for _, id := range []string{actor, outsider} {
		if err := db.Create(&users.User{ID: id, Email: id + "@example.invalid", PasswordHash: "synthetic"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := NewConferenceRepository(db)
	base := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	for viewIndex, view := range []string{"upcoming", "active", "past"} {
		meetings := make([]conferences.Conference, 9)
		for i := range meetings {
			at := base.Add(time.Duration(i/2) * time.Hour)
			meeting := conferences.Conference{ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", viewIndex*100+i+1), OwnerID: actor, Kind: "meeting", Title: view, InviteCode: strings.ReplaceAll(uuid.NewString(), "-", ""), Status: conferences.Created, CreatedAt: at, UpdatedAt: at}
			switch view {
			case "upcoming":
				// Alternate undated and scheduled rows while keeping a shared effective date.
				if i%2 == 0 {
					meeting.Status, meeting.ScheduledAt = conferences.Scheduled, &at
					meeting.CreatedAt = base.Add(-24 * time.Hour)
				}
			case "active":
				started := at.Add(24 * time.Hour)
				meeting.Status, meeting.StartedAt = conferences.Active, &started
			case "past":
				started := at.Add(-time.Hour)
				meeting.Status, meeting.StartedAt, meeting.FinishedAt = conferences.Finished, &started, &at
				meeting.CreatedAt = base.Add(-48 * time.Hour)
			}
			if err := db.Create(&meeting).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Exec("INSERT INTO conference_participants(id,conference_id,user_id,display_name,role,status,admission_state,joined_at) VALUES(?,?,?,'Synthetic user','owner','joined','admitted',?)", uuid.NewString(), meeting.ID, actor, at).Error; err != nil {
				t.Fatal(err)
			}
			meetings[i] = meeting
		}
		for _, order := range []string{"", "newest", "oldest"} {
			t.Run(view+"/"+order, func(t *testing.T) {
				expected := slices.Clone(meetings)
				sort.Slice(expected, func(i, j int) bool {
					a, _ := conferences.DecodeTimelineCursor(conferences.EncodeTimelineCursor(expected[i], order))
					b, _ := conferences.DecodeTimelineCursor(conferences.EncodeTimelineCursor(expected[j], order))
					less := a.At.Before(b.At) || (a.At.Equal(b.At) && a.ID < b.ID)
					if order == "oldest" {
						return less
					}
					return a.At.After(b.At) || (a.At.Equal(b.At) && a.ID > b.ID)
				})
				query := conferences.TimelineQuery{View: view, Scope: "all", Sort: order, Limit: 3}
				var got []string
				for page := 0; page < 5; page++ {
					rows, _, err := repo.Timeline(ctx, actor, query)
					if err != nil {
						t.Fatal(err)
					}
					hasMore := len(rows) > query.Limit
					if hasMore {
						rows = rows[:query.Limit]
					}
					for _, row := range rows {
						got = append(got, row.ID)
					}
					if !hasMore {
						break
					}
					query.Cursor = conferences.EncodeTimelineCursor(rows[len(rows)-1], order)
				}
				want := make([]string, len(expected))
				for i, meeting := range expected {
					want[i] = meeting.ID
				}
				if !slices.Equal(got, want) {
					t.Fatalf("paginated IDs=%v want=%v", got, want)
				}
				from, to := base.Add(time.Hour), base.Add(2*time.Hour)
				query.Cursor, query.From, query.To, query.Limit = "", &from, &to, 100
				rows, _, err := repo.Timeline(ctx, actor, query)
				if err != nil || len(rows) != 4 {
					t.Fatalf("bounded date results=%d error=%v", len(rows), err)
				}
				for _, row := range rows {
					cursor, _ := conferences.DecodeTimelineCursor(conferences.EncodeTimelineCursor(row, order))
					if cursor.At.Before(from) || cursor.At.After(to) {
						t.Fatal("date filter did not apply before pagination")
					}
				}
				rows, _, err = repo.Timeline(ctx, outsider, query)
				if err != nil || len(rows) != 0 {
					t.Fatalf("outsider results=%d error=%v", len(rows), err)
				}
			})
		}
	}
}

// TestAuditTimelineOffset проверяет выдачу конференций со смещением и подсчёт доступных элементов.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestAuditTimelineOffset(t *testing.T) {
	db := auditDatabase(t)
	ctx := context.Background()
	actor, other := uuid.NewString(), uuid.NewString()
	for _, id := range []string{actor, other} {
		if err := db.Create(&users.User{ID: id, Email: id + "@example.invalid", PasswordHash: "synthetic"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	base := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	yesterday := base.Add(-24 * time.Hour)
	fixtures := []struct {
		title, owner string
		scheduled    *time.Time
		member, left bool
	}{
		{title: "СИНХРОН %_!", owner: actor, scheduled: &base, member: true},
		{title: "синхрон %_! команды", owner: actor, scheduled: &base, member: true},
		{title: "Синхрон UX!", owner: actor, scheduled: &base, member: true},
		{title: "Синхрон %_! чужой", owner: other, scheduled: &base, member: true},
		{title: "Синхрон %_! без доступа", owner: other, scheduled: &base},
		{title: "Синхрон %_! вчера", owner: actor, scheduled: &yesterday, member: true},
		{title: "Синхрон %_! без даты", owner: actor, member: true},
		{title: "Синхрон %_! после выхода", owner: other, scheduled: &base, member: true, left: true},
	}
	ids := make([]string, len(fixtures))
	for i, fixture := range fixtures {
		ids[i] = fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1)
		meeting := conferences.Conference{ID: ids[i], OwnerID: fixture.owner, Kind: "meeting", Title: fixture.title, InviteCode: strings.ReplaceAll(uuid.NewString(), "-", ""), Status: conferences.Created, CreatedAt: base, UpdatedAt: base}
		if fixture.scheduled != nil {
			meeting.Status, meeting.ScheduledAt = conferences.Scheduled, fixture.scheduled
		}
		if err := db.Create(&meeting).Error; err != nil {
			t.Fatal(err)
		}
		if fixture.member {
			role := "participant"
			if fixture.owner == actor {
				role = "owner"
			}
			if err := db.Exec("INSERT INTO conference_participants(id,conference_id,user_id,display_name,role,status,admission_state,joined_at) VALUES(?,?,?,'Synthetic user',?,'joined','admitted',?)", uuid.NewString(), meeting.ID, actor, role, base).Error; err != nil {
				t.Fatal(err)
			}
		}
		if fixture.left {
			if err := db.Exec("INSERT INTO conference_chat_preferences(conference_id,user_id,left_at) VALUES(?,?,?)", meeting.ID, actor, base).Error; err != nil {
				t.Fatal(err)
			}
		}
	}

	repo := NewConferenceRepository(db)
	for _, tc := range []struct {
		name, sort, scope string
		offset, limit     int
		want              []string
		total             int64
	}{
		{name: "first oldest", sort: "oldest", scope: "all", limit: 1, want: []string{ids[0]}, total: 3},
		{name: "skip newest", sort: "newest", scope: "all", offset: 1, limit: 2, want: []string{ids[1], ids[0]}, total: 3},
		{name: "owned", sort: "oldest", scope: "owned", limit: 3, want: []string{ids[0], ids[1]}, total: 2},
		{name: "participating", sort: "oldest", scope: "participating", limit: 3, want: []string{ids[3]}, total: 1},
		{name: "out of range", sort: "newest", scope: "all", offset: 100, limit: 2, total: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, total, err := repo.Timeline(ctx, actor, conferences.TimelineQuery{
				View: "upcoming", Scope: tc.scope, Sort: tc.sort, Status: conferences.Scheduled,
				From: &base, To: &base, Search: "  СинХрОн %_!  ", Offset: &tc.offset, Limit: tc.limit,
			})
			got := make([]string, 0, len(rows))
			for _, row := range rows {
				got = append(got, row.ID)
			}
			if err != nil || total != tc.total || !slices.Equal(got, tc.want) {
				t.Fatalf("ids=%v want=%v total=%d want=%d error=%v", got, tc.want, total, tc.total, err)
			}
		})
	}
}
