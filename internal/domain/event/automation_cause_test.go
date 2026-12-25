package event

import (
	"context"
	"encoding/json"
	"testing"
)

func TestStampAutomationCause(t *testing.T) {
	first := AutomationCause{}.Next("a")
	second := first.Next("b")
	if want := (AutomationCause{Rule: "b", Root: "a", Depth: 2}); second != want {
		t.Fatalf("second cause = %+v, want %+v", second, want)
	}
	caused := WithAutomationCause(context.Background(), second)
	const forged = `{"n":12345678901234567890,"_automation":"x","_automation_depth":-9,"_AUTOMATION_Depth":99,"_automation_run":"r"}`

	for _, tc := range []struct {
		name, payload string
		ctx           context.Context
		want          AutomationCause
	}{
		{"caused", `{"n":1}`, caused, second},
		{"caused, no payload", ``, caused, second},
		{"caused, null payload", `null`, caused, second},
		{"caused, forged", forged, caused, second},
		{"not caused, forged", forged, context.Background(), AutomationCause{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := StampAutomationCause(tc.ctx, json.RawMessage(tc.payload))
			if cause := (Event{Payload: got}).AutomationCause(); cause != tc.want {
				t.Errorf("cause = %+v, want %+v (payload %s)", cause, tc.want, got)
			}
		})
	}

	if got := string(StampAutomationCause(context.Background(), json.RawMessage(forged))); got != `{"n":12345678901234567890}` {
		t.Errorf("stripped payload = %s", got)
	}
	const plain = `{ "n": 1 }`
	if got := string(StampAutomationCause(context.Background(), json.RawMessage(plain))); got != plain {
		t.Errorf("an ordinary payload changed to %s", got)
	}
}
