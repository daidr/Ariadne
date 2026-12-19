package trace

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/eventstore"
	"github.com/daidr/Ariadne/internal/transcript"
	"github.com/daidr/Ariadne/sdk"
)

func TestRecordedMessagesPreserveHistoricalImagePolicy(t *testing.T) {
	var entries []transcript.Entry
	for i := range 21 {
		entries = append(entries, transcript.Entry{"kind": "message", "seq": i + 1, "message": map[string]any{
			"attachments": []any{map[string]any{"name": "img.png", "mime": "image/png", "size": 20}},
		}})
	}
	for _, test := range []struct {
		call RecordedCall
		want int
	}{
		{RecordedCall{}, 20},
		{RecordedCall{NativeHistory: true}, 21},
		{RecordedCall{ImageLimits: &transcript.ImageLimits{}}, 21},
		{RecordedCall{ImageLimits: &transcript.ImageLimits{Count: 20}}, 15},
	} {
		opts, title := ModelInput(t.Context(), nil, "", &test.call, true)
		messages := recordedMessages(entries, title, opts, &test.call)
		count := 0
		for _, msg := range messages {
			count += len(msg.Images)
		}
		if count != test.want || strings.Contains(messages[0].Content, "was shown earlier") != (test.want == 20) {
			t.Errorf("got %d images, want %d, first message %q", count, test.want, messages[0].Content)
		}
	}
}

func TestModelInputKeepReasoningUsesCapabilitiesReasoningScope(t *testing.T) {
	repo, err := core.Open(t.Context(), core.Options{Path: filepath.Join(t.TempDir(), "trace.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	name := "project"
	project, err := repo.CreateProject(t.Context(), &name, core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}

	record := func(hash string, call RecordedCall) eventstore.NewEvent {
		data, err := json.Marshal(call)
		if err != nil {
			t.Fatal(err)
		}
		payload, _ := json.Marshal(map[string]any{"hash": hash, "content": string(data)})
		return eventstore.NewEvent{Type: "prompt.recorded", ProjectID: project.ID, Data: payload}
	}

	if _, err := repo.Store.Append(t.Context(), []eventstore.NewEvent{
		record("h-custom-a", RecordedCall{Provider: "custom-http", Model: "model-a", Settings: map[string]any{"baseUrl": "https://api.example.com"}}),
		record("h-custom-b", RecordedCall{Provider: "custom-http", Model: "model-b", Settings: map[string]any{"baseUrl": "https://api.example.com"}}),
		record("h-custom-diff-settings", RecordedCall{Provider: "custom-http", Model: "model-a", Settings: map[string]any{"baseUrl": "https://other.example.com"}}),
	}); err != nil {
		t.Fatal(err)
	}

	// ReasoningScopeProvider allows replaying reasoning across different models of the same provider and settings.
	providerScopeCall := &RecordedCall{
		Provider:       "custom-http",
		Model:          "model-b",
		Settings:       map[string]any{"baseUrl": "https://api.example.com"},
		ReasoningScope: sdk.ReasoningScopeProvider,
	}
	optsProvider, _ := ModelInput(t.Context(), repo, project.ID, providerScopeCall, false)
	if !optsProvider.KeepReasoning("h-custom-a") {
		t.Fatal("expected provider-scoped reasoning to keep reasoning across models of same provider")
	}
	if optsProvider.KeepReasoning("h-custom-diff-settings") {
		t.Fatal("expected provider-scoped reasoning to reject different settings")
	}

	// ReasoningScopeModel (and empty default) restricts reasoning replay to the exact same model.
	modelScopeCall := &RecordedCall{
		Provider:       "custom-http",
		Model:          "model-b",
		Settings:       map[string]any{"baseUrl": "https://api.example.com"},
		ReasoningScope: sdk.ReasoningScopeModel,
	}
	optsModel, _ := ModelInput(t.Context(), repo, project.ID, modelScopeCall, false)
	if optsModel.KeepReasoning("h-custom-a") {
		t.Fatal("expected model-scoped reasoning to reject a different model")
	}
	if !optsModel.KeepReasoning("h-custom-b") {
		t.Fatal("expected model-scoped reasoning to keep reasoning for the same model")
	}
}

func TestRebuildRequestWarmAndLegacyCompaction(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	project, err := repo.CreateProject(ctx, new("Trace Compaction"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := repo.CreateThread(ctx, project.ID, core.NewThread{Title: "Warm Cache Trace"})
	if err != nil {
		t.Fatal(err)
	}
	turnID, err := repo.StartTurn(ctx, thread.ID, "claude-test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.PostMessage(ctx, project.ID, core.MessageInput{ConversationID: thread.ID, Author: "user", Content: "first request"}); err != nil {
		t.Fatal(err)
	}

	toolsJSON := `[{"name":"read_file","description":"read a file","parameters":{"type":"object","properties":{"path":{"type":"string"}}}}]`
	callJSON := `{"provider":"anthropic","model":"claude-test","effort":"high","settings":{"baseUrl":"https://api.anthropic.com"},"maxTokens":4096}`
	stepInput := core.StepInput{System: "fixed system prompt", Tools: toolsJSON, Call: callJSON, Images: true}

	saw1, err := repo.Store.LastSeq(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.RecordStep(ctx, thread.ID, turnID, core.Step{
		Text:      "reading file",
		ToolCalls: []sdk.ToolCall{{ID: "c1", Name: "read_file", Arguments: `{"path":"a.go"}`}},
		SawSeq:    saw1,
		Input:     stepInput,
		Timing:    core.CallTiming{StartedAt: 100},
	}); err != nil {
		t.Fatal(err)
	}
	if err := repo.RecordToolResult(ctx, thread.ID, turnID, core.ToolResult{
		ToolCallID: "c1", Name: "read_file", Content: "package main",
	}); err != nil {
		t.Fatal(err)
	}

	sawWarm, err := repo.Store.LastSeq(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.CompactConversation(ctx, thread.ID, turnID, core.Compaction{
		Summary:    "warm compacted notes",
		UpTo:       float64(saw1) + 0.5,
		SawSeq:     sawWarm,
		Call:       callJSON,
		Input:      &stepInput,
		Timing:     core.CallTiming{StartedAt: 200},
		UserTokens: 2000,
	}); err != nil {
		t.Fatal(err)
	}
	warmSeq, err := repo.Store.LastSeq(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// Rebuild warm compaction request and verify prefix reuse + cache enabled.
	warmDetail, warmReq, err := RebuildRequest(ctx, repo, thread.ID, warmSeq)
	if err != nil {
		t.Fatalf("RebuildRequest warm compaction failed: %v", err)
	}
	if warmDetail.SystemChanged {
		t.Fatal("expected warm compaction SystemChanged=false against preceding turn.step")
	}
	if warmDetail.NewFrom != 2 {
		t.Fatalf("expected warm compaction NewFrom=2 (matching system + user msg), got %d", warmDetail.NewFrom)
	}
	if len(warmDetail.Tools) != 1 || warmDetail.Tools[0].Name != "read_file" {
		t.Fatalf("expected warm compaction tools preserved, got %+v", warmDetail.Tools)
	}
	if warmReq == nil || warmReq.Cache != nil {
		t.Fatalf("expected warm compaction sdk.Request Cache=nil (enabled), got %+v", warmReq)
	}
	if warmReq.Effort != "high" {
		t.Fatalf("expected warm compaction effort=high, got %q", warmReq.Effort)
	}
	lastWarm := warmDetail.Messages[len(warmDetail.Messages)-1]
	if lastWarm.Role != "user" || len(warmDetail.Messages) < 4 {
		t.Fatalf("expected trailing user compaction instruction, got %+v", warmDetail.Messages)
	}
	if warmDetail.Messages[0].Content != "fixed system prompt" {
		t.Fatalf("expected warm compaction system prompt reused, got %q", warmDetail.Messages[0].Content)
	}

	// Verify TraceSnapshot.Prompts includes warm compaction system/tools/call hashes.
	exportedPrompts := map[string]string{}
	if err := repo.ReadTraceSnapshot(ctx, thread.ID, func(snap core.TraceSnapshot) error {
		return snap.Prompts(func(hash, content string) error {
			exportedPrompts[hash] = content
			return nil
		})
	}); err != nil {
		t.Fatalf("ReadTraceSnapshot failed: %v", err)
	}
	foundSystem, foundTools := false, false
	for _, content := range exportedPrompts {
		if content == "fixed system prompt" {
			foundSystem = true
		}
		if content == toolsJSON {
			foundTools = true
		}
	}
	if !foundSystem || !foundTools {
		t.Fatalf("expected trace export prompts to contain system and tools, foundSystem=%v foundTools=%v", foundSystem, foundTools)
	}

	// Legacy / cold compaction without Input must continue rebuilding the uncached tool-free SummaryRequest.
	coldCallJSON := `{"provider":"anthropic","model":"claude-test","settings":{"baseUrl":"https://api.anthropic.com"},"maxTokens":4096}`
	if err := repo.CompactConversation(ctx, thread.ID, turnID, core.Compaction{
		Summary:    "cold compacted notes",
		UpTo:       float64(saw1) + 0.5,
		SawSeq:     sawWarm,
		Call:       coldCallJSON,
		Timing:     core.CallTiming{StartedAt: 300},
		UserTokens: 2000,
	}); err != nil {
		t.Fatal(err)
	}
	coldSeq, err := repo.Store.LastSeq(ctx)
	if err != nil {
		t.Fatal(err)
	}
	coldDetail, coldReq, err := RebuildRequest(ctx, repo, thread.ID, coldSeq)
	if err != nil {
		t.Fatalf("RebuildRequest cold compaction failed: %v", err)
	}
	if !coldDetail.SystemChanged {
		t.Fatal("expected cold compaction SystemChanged=true")
	}
	if len(coldDetail.Tools) != 0 {
		t.Fatalf("expected cold compaction tools empty, got %+v", coldDetail.Tools)
	}
	if coldReq == nil || coldReq.Cache == nil || *coldReq.Cache {
		t.Fatalf("expected cold compaction sdk.Request Cache=false, got %+v", coldReq)
	}
}
