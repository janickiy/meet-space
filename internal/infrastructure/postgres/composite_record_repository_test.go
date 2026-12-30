// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package postgres

import (
	"bytes"
	"context"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/janickiy/meet-space/internal/domain/records"
	postgresdriver "gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestRecordingRecoveryOnlySelectsSFURecords проверяет сформированные SQL-запросы без
// подключения к базе. Несовместимые записи не должны занимать место в очереди восстановления или
// получать аренду на обработку.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestRecordingRecoveryOnlySelectsSFURecords(t *testing.T) {
	var sql bytes.Buffer
	db, err := gorm.Open(postgresdriver.Open("host=127.0.0.1 port=1 user=unused dbname=unused sslmode=disable"), &gorm.Config{
		DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
		Logger: logger.New(log.New(&sql, "", 0), logger.Config{LogLevel: logger.Info}),
	})
	if err != nil {
		t.Fatal(err)
	}
	repository := NewRecordRepository(db)
	for name, query := range map[string]func() error{
		"recovery batch": func() error {
			_, err := repository.ListActiveComposite(context.Background())
			return err
		},
		"lease claim": func() error {
			_, err := repository.ClaimComposite(context.Background(), records.Record{UUID: "a2401653-24bc-447e-a663-8b525d799088", Status: records.StatusStarting}, "test-token", "record-worker-test", time.Minute)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			sql.Reset()
			if err := query(); err != nil {
				t.Fatal(err)
			}
			for _, required := range []string{"source_type = 'conference'", "transport_type = 'sfu'", "platform_conference_id = conference_id", "mode IN ('composite','audio_only','individual_tracks','screen_focus')"} {
				if !strings.Contains(sql.String(), required) {
					t.Fatalf("missing SFU predicate %q in %s", required, sql.String())
				}
			}
		})
	}
}
