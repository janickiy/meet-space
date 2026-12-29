package platform

import (
	"context"
	"encoding/json"
	"testing"
)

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
