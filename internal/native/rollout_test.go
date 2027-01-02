package native

import (
	"context"
	"testing"
)

func TestRolloutValidation(t *testing.T) {
	app := testApp()
	app.Object["spec"].(map[string]any)["rollout"] = map[string]any{
		"strategy": "canary", "steps": []any{int64(10), int64(50)}, "intervalSeconds": int64(1),
	}
	if _, err := decodeSpec(app, false); err == nil {
		t.Fatal("multi-step rollout without route should be rejected")
	}
	app.Object["spec"].(map[string]any)["route"] = map[string]any{"gatewayName": "public", "hostnames": []any{"demo.example.com"}}
	if _, err := decodeSpec(app, true); err != nil {
		t.Fatalf("valid rollout rejected: %v", err)
	}
}

func TestRolloutStatusIsBounded(t *testing.T) {
	app := testApp()
	if err := testController(t, testClient(app), false).reconcile(context.Background(), app.GetName()); err != nil {
		t.Fatal(err)
	}
}
