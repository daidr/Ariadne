package runner

import (
	"context"
	"encoding/json"
	"iter"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/eventstore"
	"github.com/daidr/Ariadne/internal/models"
	"github.com/daidr/Ariadne/internal/requestvars"
	"github.com/daidr/Ariadne/internal/settings"
	"github.com/daidr/Ariadne/internal/trace"
	"github.com/daidr/Ariadne/sdk"
)

func TestRunnerExpandsRequestVariablesAcrossCallPaths(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	store, err := settings.Open(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}

	var seenStream []sdk.Request
	var seenSearch []sdk.SearchRequest
	streamStep := 0

	modelRegistry := models.New()
	if _, err := modelRegistry.Register(sdk.ModelProvider{
		Info: sdk.ModelProviderInfo{
			Kind:  "openai-compatible",
			Title: sdk.LocalizedText{"zh-CN": "OpenAI", "en": "OpenAI"},
			Settings: sdk.SettingsSchema{
				Type: "object",
				Properties: map[string]sdk.SettingField{
					"baseUrl": {Type: "string", Default: "https://example.test/v1"},
					"apiKey":  {Type: "string", Secret: true},
				},
			},
		},
		Stream: func(_ context.Context, _ map[string]any, req sdk.Request) iter.Seq[sdk.Part] {
			seenStream = append(seenStream, req)
			streamStep++
			// Step 1 (main thread): invoke research + web_search tools so we verify all derived roles.
			if streamStep == 1 {
				return func(yield func(sdk.Part) bool) {
					yield(sdk.Part{Type: "tool-call", ID: "call_res/1", Name: "research", Arguments: `{"question":"what?"}`})
					yield(sdk.Part{Type: "tool-call", ID: "call_search_1", Name: "web_search", Arguments: `{"query":"ariadne"}`})
					yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
				}
			}
			// Step 2 (research sub-loop) or Step 3+ (final answer): return plain text.
			return func(yield func(sdk.Part) bool) {
				yield(sdk.Part{Type: "text", Text: "done"})
				yield(sdk.Part{Type: "finish", Reason: "stop"})
			}
		},
		Search: func(_ context.Context, _ map[string]any, req sdk.SearchRequest) (sdk.SearchAnswer, error) {
			seenSearch = append(seenSearch, req)
			return sdk.SearchAnswer{Text: "search hit"}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := store.UpdateModels(settings.Object{
		"providers": []any{
			settings.Object{
				"id":       "p1",
				"kind":     "openai-compatible",
				"name":     "Gateway",
				"settings": settings.Object{"baseUrl": "https://example.test/v1", "apiKey": "k"},
				"headers": []any{
					settings.Object{"name": "x-session-id", "value": "{{session_id}}"},
					settings.Object{"name": "x-role", "value": "{{role}}"},
					settings.Object{"name": "x-trace", "value": "{{project_id}}/{{conversation_id}}/{{turn_id}}/{{model}}"},
					settings.Object{"name": "x-static", "value": "fixed"},
				},
				"extraBody": settings.Object{
					"prompt_cache_key": "ariadne-{{session_id}}",
					"metadata": settings.Object{
						"role":            "{{role}}",
						"conversation_id": "{{conversation_id}}",
						"project_id":      "{{project_id}}",
						"turn_id":         "{{turn_id}}",
						"model":           "{{model}}",
					},
				},
			},
		},
		"models": []any{
			settings.Object{"id": "m-main", "provider": "p1", "model": "gpt-main"},
			settings.Object{"id": "m-research", "provider": "p1", "model": "gpt-research"},
		},
		"roles": settings.Object{
			"thread":      settings.Object{"model": "m-main"},
			"coordinator": settings.Object{"model": "m-main"},
			"research":    settings.Object{"model": "m-research"},
		},
	}, modelRegistry.Kinds()); err != nil {
		t.Fatal(err)
	}

	project, err := repo.CreateProject(ctx, new("Var Project"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := repo.CreateThread(ctx, project.ID, core.NewThread{Title: "Main Thread"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.PostMessage(ctx, project.ID, core.MessageInput{ConversationID: thread.ID, Author: "user", Content: "check vars"}); err != nil {
		t.Fatal(err)
	}
	threadConv, err := repo.GetConversation(ctx, thread.ID)
	if err != nil {
		t.Fatal(err)
	}

	r := &Runner{Repository: repo, Settings: store, Models: modelRegistry}
	if err := r.Run(ctx, threadConv); err != nil {
		t.Fatalf("Runner.Run(thread): %v", err)
	}

	if len(seenStream) < 3 {
		t.Fatalf("expected at least 3 stream requests (step 1, research, step 2), got %d", len(seenStream))
	}
	mainReq := seenStream[0]
	researchReq := seenStream[1]
	turnID := mainReq.ExtraBody["metadata"].(map[string]any)["turn_id"].(string)
	if !strings.HasPrefix(turnID, "trn_") {
		t.Fatalf("unexpected turn_id = %q", turnID)
	}

	// 1. Verify main thread request headers and extraBody.
	wantMainHeaders := map[string]string{
		"x-session-id": thread.ID,
		"x-role":       "thread",
		"x-trace":      project.ID + "/" + thread.ID + "/" + turnID + "/gpt-main",
		"x-static":     "fixed",
	}
	if !reflect.DeepEqual(mainReq.Headers, wantMainHeaders) {
		t.Fatalf("main headers = %#v, want %#v", mainReq.Headers, wantMainHeaders)
	}
	wantMainExtra := map[string]any{
		"prompt_cache_key": "ariadne-" + thread.ID,
		"metadata": map[string]any{
			"role":            "thread",
			"conversation_id": thread.ID,
			"project_id":      project.ID,
			"turn_id":         turnID,
			"model":           "gpt-main",
		},
	}
	if !reflect.DeepEqual(mainReq.ExtraBody, wantMainExtra) {
		t.Fatalf("main extraBody = %#v, want %#v", mainReq.ExtraBody, wantMainExtra)
	}

	// 2. Verify research request uses derived session_id, role="research", and research model.
	wantResearchSession := requestvars.ResearchSessionID(thread.ID, "call_res/1")
	wantResearchHeaders := map[string]string{
		"x-session-id": wantResearchSession,
		"x-role":       "research",
		"x-trace":      project.ID + "/" + thread.ID + "/" + turnID + "/gpt-research",
		"x-static":     "fixed",
	}
	if !reflect.DeepEqual(researchReq.Headers, wantResearchHeaders) {
		t.Fatalf("research headers = %#v, want %#v", researchReq.Headers, wantResearchHeaders)
	}
	if got := researchReq.ExtraBody["prompt_cache_key"]; got != "ariadne-"+wantResearchSession {
		t.Fatalf("research prompt_cache_key = %v, want %q", got, "ariadne-"+wantResearchSession)
	}

	// 3. Verify built-in model web_search uses derived session_id and role="search".
	if len(seenSearch) != 1 {
		t.Fatalf("expected 1 model search call, got %d", len(seenSearch))
	}
	wantSearchSession := requestvars.SearchSessionID(thread.ID, turnID)
	wantSearchHeaders := map[string]string{
		"x-session-id": wantSearchSession,
		"x-role":       "search",
		"x-trace":      project.ID + "/" + thread.ID + "/" + turnID + "/gpt-main",
		"x-static":     "fixed",
	}
	if !reflect.DeepEqual(seenSearch[0].Headers, wantSearchHeaders) {
		t.Fatalf("search headers = %#v, want %#v", seenSearch[0].Headers, wantSearchHeaders)
	}

	// 4. Verify recorded trace step stores expanded ExtraBody (no raw {{...}} templates).
	events, err := repo.Store.Read(ctx, eventstore.ReadOptions{Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	var stepSeq int64
	for _, ev := range events {
		if ev.Type != "turn.step" {
			continue
		}
		var body map[string]any
		if json.Unmarshal(ev.Data, &body) == nil && body["conversationId"] == thread.ID {
			stepSeq = ev.Seq
			break
		}
	}
	if stepSeq == 0 {
		t.Fatal("expected a recorded turn.step")
	}
	_, recorded, err := trace.RebuildRequest(ctx, repo, thread.ID, stepSeq)
	if err != nil {
		t.Fatalf("trace.RebuildRequest: %v", err)
	}
	if !reflect.DeepEqual(recorded.ExtraBody, wantMainExtra) {
		t.Fatalf("recorded.ExtraBody = %#v, want %#v", recorded.ExtraBody, wantMainExtra)
	}

	// 5. Verify reviewer thread reports role="reviewer".
	reviewerID := createReviewerThread(t, repo, thread.ID, "Review Thread")
	if _, err := repo.PostMessage(ctx, project.ID, core.MessageInput{ConversationID: reviewerID, Author: "user", Content: "review"}); err != nil {
		t.Fatal(err)
	}
	reviewerConv, err := repo.GetConversation(ctx, reviewerID)
	if err != nil {
		t.Fatal(err)
	}
	beforeReviewer := len(seenStream)
	if err := r.Run(ctx, reviewerConv); err != nil {
		t.Fatalf("Runner.Run(reviewer): %v", err)
	}
	if len(seenStream) <= beforeReviewer {
		t.Fatal("expected reviewer stream request")
	}
	reviewerReq := seenStream[beforeReviewer]
	if reviewerReq.Headers["x-role"] != "reviewer" || reviewerReq.Headers["x-session-id"] != reviewerID {
		t.Fatalf("reviewer headers = %#v", reviewerReq.Headers)
	}

	// 6. Verify coordinator turn reports role="coordinator".
	if _, err := repo.PostMessage(ctx, project.ID, core.MessageInput{ConversationID: project.CoordinatorID, Author: "user", Content: "coord"}); err != nil {
		t.Fatal(err)
	}
	coordConv, err := repo.GetConversation(ctx, project.CoordinatorID)
	if err != nil {
		t.Fatal(err)
	}
	beforeCoord := len(seenStream)
	if err := r.Run(ctx, coordConv); err != nil {
		t.Fatalf("Runner.Run(coordinator): %v", err)
	}
	if len(seenStream) <= beforeCoord {
		t.Fatal("expected coordinator stream request")
	}
	coordReq := seenStream[beforeCoord]
	if coordReq.Headers["x-role"] != "coordinator" || coordReq.Headers["x-session-id"] != project.CoordinatorID {
		t.Fatalf("coordinator headers = %#v", coordReq.Headers)
	}
}

func TestRunnerExpandsSummaryRequestVariablesOnCompaction(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	store, err := settings.Open(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}

	var warmSummaryReq *sdk.Request
	var coldSummaryReq *sdk.Request
	modelRegistry := models.New()
	if _, err := modelRegistry.Register(sdk.ModelProvider{
		Info: sdk.ModelProviderInfo{
			Kind:  "anthropic",
			Title: sdk.LocalizedText{"zh-CN": "Anthropic", "en": "Anthropic"},
		},
		Stream: func(_ context.Context, _ map[string]any, req sdk.Request) iter.Seq[sdk.Part] {
			if req.Conversation == "" {
				copied := req
				if req.Cache == nil || *req.Cache {
					warmSummaryReq = &copied
					// Force fallback to the isolated summary request by returning a tool call.
					return func(yield func(sdk.Part) bool) {
						yield(sdk.Part{Type: "tool-call", ID: "bad-call", Name: "update_todo", Arguments: `{"items":[]}`})
						yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
					}
				}
				coldSummaryReq = &copied
				return func(yield func(sdk.Part) bool) {
					yield(sdk.Part{Type: "text", Text: "compacted summary"})
					yield(sdk.Part{Type: "finish", Reason: "stop"})
				}
			}
			return func(yield func(sdk.Part) bool) {
				yield(sdk.Part{Type: "text", Text: "final reply"})
				yield(sdk.Part{Type: "finish", Reason: "stop"})
			}
		},
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := store.UpdateModels(settings.Object{
		"providers": []any{
			settings.Object{
				"id":       "p1",
				"kind":     "anthropic",
				"name":     "Claude",
				"settings": settings.Object{},
				"headers": []any{
					settings.Object{"name": "x-session-id", "value": "{{session_id}}"},
					settings.Object{"name": "x-role", "value": "{{role}}"},
					settings.Object{"name": "x-conv", "value": "{{conversation_id}}"},
				},
				"extraBody": settings.Object{
					"metadata": settings.Object{
						"session": "{{session_id}}",
						"role":    "{{role}}",
					},
				},
			},
		},
		"models": []any{
			// Small contextTokens (4096) triggers compaction easily.
			settings.Object{"id": "m1", "provider": "p1", "model": "claude-test", "contextTokens": float64(4096)},
		},
		"roles": settings.Object{
			"thread": settings.Object{"model": "m1"},
		},
	}, modelRegistry.Kinds()); err != nil {
		t.Fatal(err)
	}

	project, err := repo.CreateProject(ctx, new("Compact Project"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := repo.CreateThread(ctx, project.ID, core.NewThread{Title: "Long Thread"})
	if err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("word ", 1200)
	for range 4 {
		if _, err := repo.PostMessage(ctx, project.ID, core.MessageInput{ConversationID: thread.ID, Author: "user", Content: big}); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.PostMessage(ctx, project.ID, core.MessageInput{ConversationID: thread.ID, Author: "thread", Content: big}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := repo.PostMessage(ctx, project.ID, core.MessageInput{ConversationID: thread.ID, Author: "user", Content: "latest"}); err != nil {
		t.Fatal(err)
	}
	conv, err := repo.GetConversation(ctx, thread.ID)
	if err != nil {
		t.Fatal(err)
	}

	r := &Runner{Repository: repo, Settings: store, Models: modelRegistry}
	if err := r.Run(ctx, conv); err != nil {
		t.Fatalf("Runner.Run: %v", err)
	}

	if warmSummaryReq == nil {
		t.Fatal("expected warm compaction summary request to run first")
	}
	if warmSummaryReq.Headers["x-role"] != "summary" {
		t.Fatalf("warm summary x-role = %q, want summary", warmSummaryReq.Headers["x-role"])
	}
	if warmSummaryReq.Headers["x-conv"] != thread.ID {
		t.Fatalf("warm summary x-conv = %q, want %q", warmSummaryReq.Headers["x-conv"], thread.ID)
	}
	if warmSummaryReq.Headers["x-session-id"] != thread.ID {
		t.Fatalf("warm summary x-session-id = %q, want %q to reuse session cache affinity", warmSummaryReq.Headers["x-session-id"], thread.ID)
	}
	if len(warmSummaryReq.Tools) == 0 {
		t.Fatal("expected warm summary request to preserve tool definitions")
	}
	warmMeta, _ := json.Marshal(warmSummaryReq.ExtraBody)
	if !strings.Contains(string(warmMeta), `"session":"`+thread.ID+`"`) {
		t.Fatalf("warm summary extraBody missing conversation session_id: %s", string(warmMeta))
	}

	if coldSummaryReq == nil {
		t.Fatal("expected isolated fallback compaction summary request to run after warm tool-call rejection")
	}
	if coldSummaryReq.Headers["x-role"] != "summary" {
		t.Fatalf("cold summary x-role = %q, want summary", coldSummaryReq.Headers["x-role"])
	}
	if coldSummaryReq.Headers["x-conv"] != thread.ID {
		t.Fatalf("cold summary x-conv = %q, want %q", coldSummaryReq.Headers["x-conv"], thread.ID)
	}
	if !strings.HasPrefix(coldSummaryReq.Headers["x-session-id"], thread.ID+"-summary-trn_") {
		t.Fatalf("cold summary x-session-id = %q", coldSummaryReq.Headers["x-session-id"])
	}
	if len(coldSummaryReq.Tools) != 0 {
		t.Fatalf("expected cold fallback summary to clear tools, got %d", len(coldSummaryReq.Tools))
	}
	coldMeta, _ := json.Marshal(coldSummaryReq.ExtraBody)
	if !strings.Contains(string(coldMeta), coldSummaryReq.Headers["x-session-id"]) {
		t.Fatalf("cold summary extraBody missing derived session_id: %s", string(coldMeta))
	}
}
