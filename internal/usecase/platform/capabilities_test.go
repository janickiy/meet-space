// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package platform

import (
	"context"
	"encoding/json"
	"testing"
)

// TestDirectCallMediaPolicyAdvertisedBeforeDialing проверяет публикацию политики защиты
// медиа до начала личного звонка.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestDirectCallMediaPolicyAdvertisedBeforeDialing(t *testing.T) {
	payload, err := json.Marshal((&Service{}).Capabilities(context.Background()))
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := json.Unmarshal(payload, &result); err != nil {
		t.Fatal(err)
	}
	if result["directCallMediaE2ee"] != true || result["recordingModes"] == nil {
		t.Fatalf("unexpected capabilities %s", payload)
	}
}
