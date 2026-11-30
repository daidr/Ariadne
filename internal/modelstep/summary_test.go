package modelstep

import (
	"context"
	"iter"
	"testing"

	"github.com/daidr/Ariadne/sdk"
)

func TestSummaryCannotReplaceHistoryWithIncompleteOrFailedOutput(t *testing.T) {
	for _, parts := range [][]sdk.Part{
		{{Type: "text", Text: "partial"}, {Type: "finish", Reason: "length"}},
		{{Type: "text", Text: "partial"}, {Type: "finish", Reason: "error", Error: "busy", Retryable: true, Busy: true}},
		{{Type: "text", Text: "   "}},
	} {
		calls := 0
		provider := sdk.ModelProvider{Stream: func(_ context.Context, _ map[string]any, request sdk.Request) iter.Seq[sdk.Part] {
			calls++
			if request.Cache == nil || *request.Cache || len(request.Tools) != 0 || request.Conversation != "" || request.Model != "fixture" {
				t.Fatal("summary request carries turn/session context", request)
			}
			return func(yield func(sdk.Part) bool) {
				for _, part := range parts {
					if !yield(part) {
						return
					}
				}
			}
		}}
		summary, err := Summarise(t.Context(), provider, nil, sdk.Request{Model: "fixture", Conversation: "coo_a", Tools: []sdk.Tool{{Name: "should-not-run"}}}, Options{})
		if err != nil || summary.OK || summary.Detail == "" || calls != 1 {
			t.Fatal("incomplete summary accepted or retried", summary, err, calls)
		}
	}
	summary, err := Summarise(t.Context(), scripted([]sdk.Part{{Type: "text", Text: " \ufeff notes \n"}}), nil, sdk.Request{}, Options{})
	if err != nil || !summary.OK || summary.Text != "notes" {
		t.Fatal("complete summary rejected", summary, err)
	}
}

func TestSummaryPreservePrefixKeepsToolsAndCacheAndRejectsToolCalls(t *testing.T) {
	tools := []sdk.Tool{{Name: "read_file", Description: "read"}}
	var captured sdk.Request
	cached := int64(9000)
	input := int64(9500)
	output := int64(120)

	okProvider := sdk.ModelProvider{Stream: func(_ context.Context, _ map[string]any, request sdk.Request) iter.Seq[sdk.Part] {
		captured = request
		return func(yield func(sdk.Part) bool) {
			if yield(sdk.Part{Type: "text", Text: "warm notes"}) {
				if yield(sdk.Part{Type: "usage", Input: &input, Output: &output, Cached: &cached}) {
					yield(sdk.Part{Type: "finish", Reason: "stop"})
				}
			}
		}
	}}
	summary, err := Summarise(t.Context(), okProvider, nil, sdk.Request{
		Model:        "claude-test",
		Effort:       "high",
		Conversation: "thr_should_clear",
		Tools:        tools,
	}, Options{PreservePrefix: true})
	if err != nil || !summary.OK || summary.Text != "warm notes" {
		t.Fatalf("warm summary failed: summary=%+v err=%v", summary, err)
	}
	if captured.Conversation != "" {
		t.Fatalf("expected Conversation cleared on warm summary, got %q", captured.Conversation)
	}
	if captured.Cache != nil {
		t.Fatalf("expected Cache left unset (default enabled) on warm summary, got %v", *captured.Cache)
	}
	if len(captured.Tools) != 1 || captured.Tools[0].Name != "read_file" {
		t.Fatalf("expected tools preserved on warm summary, got %+v", captured.Tools)
	}
	if captured.Effort != "high" {
		t.Fatalf("expected Effort preserved on warm summary, got %q", captured.Effort)
	}
	if summary.Usage == nil || summary.Usage.Cached == nil || *summary.Usage.Cached != 9000 {
		t.Fatalf("expected cached usage preserved, got %+v", summary.Usage)
	}

	// Tool calls emitted during warm compaction must be rejected even if text is also present.
	toolCallSummary, err := Summarise(t.Context(), scripted([]sdk.Part{
		{Type: "text", Text: "let me check first"},
		{Type: "tool-call", ID: "c1", Name: "read_file", Arguments: `{}`},
		{Type: "finish", Reason: "tool-calls"},
	}), nil, sdk.Request{Model: "claude-test", Tools: tools}, Options{PreservePrefix: true})
	if err != nil || toolCallSummary.OK || toolCallSummary.Busy || toolCallSummary.Detail == "" {
		t.Fatalf("expected tool-calling summary to be rejected as non-busy failure, got summary=%+v err=%v", toolCallSummary, err)
	}

	// Busy provider errors must set Busy=true so callers can avoid hammering with an uncached fallback.
	busySummary, err := Summarise(t.Context(), scripted([]sdk.Part{
		{Type: "finish", Reason: "error", Error: "HTTP 429: rate limited", Retryable: true, Busy: true},
	}), nil, sdk.Request{Model: "claude-test", Tools: tools}, Options{PreservePrefix: true})
	if err != nil || busySummary.OK || !busySummary.Busy {
		t.Fatalf("expected busy failure to set Busy=true, got summary=%+v err=%v", busySummary, err)
	}
}
