package sdk

import (
	"encoding/json"
	"testing"
)

func TestPartMarshalJSONTimingAndStepOutput(t *testing.T) {
	cases := []struct {
		name string
		part Part
	}{
		{
			name: "request-start",
			part: Part{Type: "request-start", StartedAt: 1500},
		},
		{
			name: "output-start",
			part: Part{Type: "output-start", StartedAt: 1800, Reason: "tool"},
		},
		{
			name: "text with startedAt",
			part: Part{Type: "text", Text: "hi", StartedAt: 1850},
		},
		{
			name: "tool-input with startedAt",
			part: Part{Type: "tool-input", Call: new(0), Name: "lookup", Arguments: `{"q":"1"}`, StartedAt: 1900},
		},
		{
			name: "tool-call with startedAt",
			part: Part{Type: "tool-call", ID: "c1", Name: "lookup", Arguments: `{"q":"1"}`, StartedAt: 1900},
		},
		{
			name: "usage with stepOutput zero",
			part: Part{Type: "usage", Input: new(int64(100)), Output: new(int64(80)), StepOutput: new(int64(0))},
		},
		{
			name: "finish with finishedAt",
			part: Part{Type: "finish", Reason: "stop", FinishedAt: 2400},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.part)
			if err != nil {
				t.Fatalf("marshal failed: %v", err)
			}
			var got Part
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatalf("unmarshal failed: %v", err)
			}
			if got.Type != tc.part.Type || got.StartedAt != tc.part.StartedAt || got.FinishedAt != tc.part.FinishedAt || got.Reason != tc.part.Reason {
				t.Fatalf("round-trip mismatch: got %+v, want %+v (raw=%s)", got, tc.part, raw)
			}
			if tc.part.StepOutput != nil {
				if got.StepOutput == nil || *got.StepOutput != *tc.part.StepOutput {
					t.Fatalf("StepOutput mismatch: got %+v, want %d (raw=%s)", got.StepOutput, *tc.part.StepOutput, raw)
				}
			}
		})
	}
}
