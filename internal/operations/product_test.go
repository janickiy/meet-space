// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package operations

import (
	"testing"
	"time"

	"github.com/janickiy/meet-space/internal/config"
	"github.com/janickiy/meet-space/internal/domain/directory"
)

// TestDirectorySyncProductMetrics проверяет формирование метрик заданий синхронизации каталога.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestDirectorySyncProductMetrics(t *testing.T) {
	r := New("product-worker", "fixture", config.OperationsConfig{}, nil)
	ProductQueue(directory.SyncJobKind, "queued", 2)
	Product(directory.SyncJobKind, "failed", time.Second)
	ProductQueue("unknown", "queued", 9)
	Product("unknown", "failed", time.Second)
	families, err := r.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, family := range families {
		switch name := family.GetName(); name {
		case "recorder_product_jobs_total", "recorder_product_queue", "recorder_product_job_duration_seconds":
			if len(family.Metric) != 1 {
				t.Fatalf("unexpected series count for %s: %d", name, len(family.Metric))
			}
			for _, label := range family.Metric[0].Label {
				if label.GetName() == "kind" && label.GetValue() == directory.SyncJobKind {
					found[name] = true
				}
			}
		}
	}
	if len(found) != 3 {
		t.Fatalf("missing directory.sync job metrics: %v", found)
	}
}
