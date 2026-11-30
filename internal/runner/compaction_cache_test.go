package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/internal/eventstore"
	"github.com/daidr/Ariadne/internal/models"
	"github.com/daidr/Ariadne/internal/providers/anthropic"
	"github.com/daidr/Ariadne/internal/providers/openai"
	"github.com/daidr/Ariadne/internal/settings"
	"github.com/daidr/Ariadne/internal/trace"
	"github.com/daidr/Ariadne/sdk"
)

func marshalJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	return data
}

func TestWarmCompactionReusesAnthropicPrefixCacheAndTrace(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	store, err := settings.Open(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}

	var stepBeforeCompact *sdk.Request
	var warmSummaryReq *sdk.Request
	var stepAfterCompact *sdk.Request
	stepCount, summaryCount := 0, 0

	registry := models.New()
	if _, err := registry.Register(sdk.ModelProvider{
		Info: sdk.ModelProviderInfo{
			Kind:  "anthropic",
			Title: sdk.LocalizedText{"zh-CN": "Anthropic", "en": "Anthropic"},
			Settings: sdk.SettingsSchema{
				Type: "object",
				Properties: map[string]sdk.SettingField{
					"baseUrl": {Type: "string", Default: "https://api.anthropic.com"},
					"apiKey":  {Type: "string", Secret: true},
				},
			},
			Capabilities: sdk.ModelProviderCapabilities{ReasoningScope: sdk.ReasoningScopeProvider},
		},
		Stream: func(_ context.Context, _ map[string]any, req sdk.Request) iter.Seq[sdk.Part] {
			copied := req
			if req.Conversation == "" {
				summaryCount++
				warmSummaryReq = &copied
				return func(yield func(sdk.Part) bool) {
					if yield(sdk.Part{Type: "reasoning", Text: "organising notes", Signature: "sig-summary"}) &&
						yield(sdk.Part{Type: "text", Text: "- Earlier steps recorded todo items.\n- Ready to finish."}) {
						if yield(sdk.Part{
							Type:       "usage",
							Input:      new(int64(16500)),
							Output:     new(int64(120)),
							Cached:     new(int64(15000)),
							CacheWrite: new(int64(1200)),
						}) {
							yield(sdk.Part{Type: "finish", Reason: "stop"})
						}
					}
				}
			}
			stepCount++
			switch stepCount {
			case 1:
				return func(yield func(sdk.Part) bool) {
					if yield(sdk.Part{Type: "reasoning", Text: "plan step 1", Signature: "sig-step-1"}) &&
						yield(sdk.Part{
							Type:      "tool-call",
							ID:        "todo-1",
							Name:      "update_todo",
							Arguments: fmt.Sprintf(`{"items":[{"label":"Step 1","detail":%q,"status":"doing"}]}`, strings.Repeat("a", 16000)),
						}) {
						yield(sdk.Part{Type: "usage", Input: new(int64(6000)), Output: new(int64(80))})
						yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
					}
				}
			case 2:
				stepBeforeCompact = &copied
				return func(yield func(sdk.Part) bool) {
					if yield(sdk.Part{Type: "reasoning", Text: "plan step 2", Signature: "sig-step-2"}) &&
						yield(sdk.Part{
							Type:      "tool-call",
							ID:        "todo-2",
							Name:      "update_todo",
							Arguments: fmt.Sprintf(`{"items":[{"label":"Step 2","detail":%q,"status":"doing"}]}`, strings.Repeat("b", 16000)),
						}) {
						yield(sdk.Part{
							Type:         "usage",
							Input:        new(int64(16000)),
							Output:       new(int64(80)),
							ContextInput: new(int64(16000)),
						})
						yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
					}
				}
			case 3:
				stepAfterCompact = &copied
				return func(yield func(sdk.Part) bool) {
					if yield(sdk.Part{
						Type:      "tool-call",
						ID:        "report-done",
						Name:      "report",
						Arguments: `{"kind":"done","headline":"Done","summary":"Compaction reused warm cache."}`,
					}) {
						yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
					}
				}
			default:
				return func(yield func(sdk.Part) bool) {
					yield(sdk.Part{Type: "finish", Reason: "stop"})
				}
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
				"settings": settings.Object{"baseUrl": "https://api.anthropic.com", "apiKey": "secret"},
				"headers": []any{
					settings.Object{"name": "x-session-id", "value": "{{session_id}}"},
					settings.Object{"name": "x-role", "value": "{{role}}"},
				},
			},
		},
		"models": []any{
			settings.Object{
				"id":            "m1",
				"provider":      "p1",
				"model":         "claude-sonnet-test",
				"contextTokens": float64(20_000),
				"efforts":       []any{"low", "medium", "high"},
			},
		},
		"roles": settings.Object{
			"thread": settings.Object{"model": "m1", "effort": "high"},
		},
	}, registry.Kinds()); err != nil {
		t.Fatal(err)
	}

	project, err := repo.CreateProject(ctx, new("Warm Anthropic"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := repo.CreateThread(ctx, project.ID, core.NewThread{Title: "Anthropic Prefix Cache"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.PostMessage(ctx, project.ID, core.MessageInput{ConversationID: thread.ID, Author: "user", Content: "Please run both steps and finish."}); err != nil {
		t.Fatal(err)
	}
	conv, err := repo.GetConversation(ctx, thread.ID)
	if err != nil {
		t.Fatal(err)
	}

	runner := &Runner{Repository: repo, Settings: store, Models: registry}
	if err := runner.Run(ctx, conv); err != nil {
		t.Fatalf("Runner.Run failed: %v", err)
	}

	if summaryCount != 1 || stepBeforeCompact == nil || warmSummaryReq == nil || stepAfterCompact == nil {
		t.Fatalf("expected 1 warm compaction between steps, got summaryCount=%d before=%v warm=%v after=%v",
			summaryCount, stepBeforeCompact != nil, warmSummaryReq != nil, stepAfterCompact != nil)
	}

	// Verify request-level fields preserve prefix cache identity.
	if warmSummaryReq.Cache != nil {
		t.Fatalf("expected warm summary Cache=nil (enabled), got %v", *warmSummaryReq.Cache)
	}
	if warmSummaryReq.Effort != stepBeforeCompact.Effort || warmSummaryReq.Effort != "high" {
		t.Fatalf("expected warm summary Effort=%q matching step (%q)", warmSummaryReq.Effort, stepBeforeCompact.Effort)
	}
	if warmSummaryReq.Headers["x-session-id"] != thread.ID {
		t.Fatalf("expected warm summary x-session-id=%q to share session affinity, got %q", thread.ID, warmSummaryReq.Headers["x-session-id"])
	}
	if warmSummaryReq.Headers["x-role"] != "summary" {
		t.Fatalf("expected warm summary x-role=summary, got %q", warmSummaryReq.Headers["x-role"])
	}

	// Verify actual Anthropic wire bodies share byte-identical tools, system, thinking/output_config,
	// and message prefix through the preceding step's final cache breakpoint.
	prevBody := anthropic.RequestBody(anthropic.Settings{}, *stepBeforeCompact)
	warmBody := anthropic.RequestBody(anthropic.Settings{}, *warmSummaryReq)
	for _, field := range []string{"model", "system", "tools", "thinking", "output_config"} {
		if prevBody[field] == nil {
			t.Fatalf("expected non-nil Anthropic wire field %q on preceding step", field)
		}
		left, right := marshalJSON(t, prevBody[field]), marshalJSON(t, warmBody[field])
		if !bytes.Equal(left, right) {
			t.Fatalf("Anthropic wire field %q diverged between step and warm summary:\nprev=%s\nwarm=%s", field, left, right)
		}
	}
	prevWire := prevBody["messages"].([]anthropic.WireMessage)
	warmWire := warmBody["messages"].([]anthropic.WireMessage)
	if len(warmWire) <= len(prevWire) {
		t.Fatalf("expected warm wire messages (%d) to extend previous step (%d)", len(warmWire), len(prevWire))
	}
	// The previous step's last user message (with its cache_control breakpoint!) must match
	// byte-for-byte with the warm summary's penultimate user message breakpoint.
	lastPrevIdx := len(prevWire) - 1
	if !bytes.Equal(marshalJSON(t, prevWire[lastPrevIdx]), marshalJSON(t, warmWire[lastPrevIdx])) {
		t.Fatalf("warm summary did not preserve cache breakpoint on previous step's final message:\nprev=%s\nwarm=%s",
			marshalJSON(t, prevWire[lastPrevIdx]), marshalJSON(t, warmWire[lastPrevIdx]))
	}
	// Earlier prefix messages up to lastPrevIdx-1 must match content (ignoring the moved penultimate breakpoint).
	for i := 0; i < lastPrevIdx; i++ {
		if prevWire[i].Role != warmWire[i].Role || len(prevWire[i].Content) != len(warmWire[i].Content) {
			t.Fatalf("warm summary prefix diverged at wire message %d", i)
		}
	}

	// Verify cache hit metrics persisted on conversation and trace timeline.
	updatedConv, err := repo.GetConversation(ctx, thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	if asNumber(updatedConv.Usage["cached"]) != 15000 || asNumber(updatedConv.Usage["cacheWrite"]) != 1200 {
		t.Fatalf("expected conversation cached usage from warm compaction (15000/1200), got %+v", updatedConv.Usage)
	}

	timeline, err := trace.Build(ctx, repo, thread.ID, trace.Options{})
	if err != nil {
		t.Fatalf("trace.Build failed: %v", err)
	}
	var compactedSeq int64
	foundCachedSummary := false
	for _, tr := range timeline.Turns {
		for _, item := range tr["items"].([]map[string]any) {
			if item["kind"] == "request" && item["purpose"] == "summary" {
				compactedSeq = item["seq"].(int64)
				usage, _ := item["usage"].(map[string]any)
				if usage != nil && usage["cached"] == float64(15000) && usage["cacheWrite"] == float64(1200) {
					foundCachedSummary = true
				}
			}
		}
	}
	if compactedSeq == 0 || !foundCachedSummary {
		t.Fatalf("expected trace timeline to record warm compaction cached usage, seq=%d found=%v", compactedSeq, foundCachedSummary)
	}

	// Verify trace.RebuildRequest accurately reconstructs the warm compaction request and Anthropic wire body.
	detail, rebuiltReq, err := trace.RebuildRequest(ctx, repo, thread.ID, compactedSeq)
	if err != nil {
		t.Fatalf("trace.RebuildRequest failed: %v", err)
	}
	if detail.SystemChanged {
		t.Fatal("expected trace RebuildRequest SystemChanged=false for warm compaction")
	}
	if detail.NewFrom != len(stepBeforeCompact.Messages) {
		t.Fatalf("expected trace RebuildRequest NewFrom=%d (matching preceding step), got %d", len(stepBeforeCompact.Messages), detail.NewFrom)
	}
	if rebuiltReq == nil || rebuiltReq.Cache != nil {
		t.Fatalf("expected trace RebuildRequest Cache=nil for warm compaction, got %+v", rebuiltReq)
	}
	rebuiltWire := anthropic.RequestBody(anthropic.Settings{}, *rebuiltReq)
	if !bytes.Equal(marshalJSON(t, warmBody), marshalJSON(t, rebuiltWire)) {
		t.Fatalf("rebuilt Anthropic wire body differed from sent warm summary request:\nsent=%s\nrebuilt=%s",
			marshalJSON(t, warmBody), marshalJSON(t, rebuiltWire))
	}
}

func TestWarmCompactionReusesOpenAIPrefixCache(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	store, err := settings.Open(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}

	var stepBeforeCompact *sdk.Request
	var warmSummaryReq *sdk.Request
	stepCount := 0

	registry := models.New()
	if _, err := registry.Register(sdk.ModelProvider{
		Info: sdk.ModelProviderInfo{
			Kind:  "openai-compatible",
			Title: sdk.LocalizedText{"zh-CN": "OpenAI", "en": "OpenAI"},
			Settings: sdk.SettingsSchema{
				Type: "object",
				Properties: map[string]sdk.SettingField{
					"baseUrl": {Type: "string", Default: "https://api.openai.com/v1"},
					"apiKey":  {Type: "string", Secret: true},
				},
			},
		},
		Stream: func(_ context.Context, _ map[string]any, req sdk.Request) iter.Seq[sdk.Part] {
			copied := req
			if req.Conversation == "" {
				warmSummaryReq = &copied
				return func(yield func(sdk.Part) bool) {
					if yield(sdk.Part{Type: "text", Text: "OpenAI warm summary."}) {
						if yield(sdk.Part{Type: "usage", Input: new(int64(16500)), Output: new(int64(90)), Cached: new(int64(15200))}) {
							yield(sdk.Part{Type: "finish", Reason: "stop"})
						}
					}
				}
			}
			stepCount++
			switch stepCount {
			case 1:
				return func(yield func(sdk.Part) bool) {
					if yield(sdk.Part{
						Type:      "tool-call",
						ID:        "todo-1",
						Name:      "update_todo",
						Arguments: fmt.Sprintf(`{"items":[{"label":"Step 1","detail":%q,"status":"doing"}]}`, strings.Repeat("x", 16000)),
					}) {
						yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
					}
				}
			case 2:
				stepBeforeCompact = &copied
				return func(yield func(sdk.Part) bool) {
					if yield(sdk.Part{
						Type:      "tool-call",
						ID:        "todo-2",
						Name:      "update_todo",
						Arguments: fmt.Sprintf(`{"items":[{"label":"Step 2","detail":%q,"status":"doing"}]}`, strings.Repeat("y", 16000)),
					}) {
						yield(sdk.Part{Type: "usage", Input: new(int64(16000)), Output: new(int64(50)), ContextInput: new(int64(16000))})
						yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
					}
				}
			case 3:
				return func(yield func(sdk.Part) bool) {
					if yield(sdk.Part{
						Type:      "tool-call",
						ID:        "rep-done",
						Name:      "report",
						Arguments: `{"kind":"done","headline":"Done","summary":"OpenAI warm cache verified."}`,
					}) {
						yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
					}
				}
			default:
				return func(yield func(sdk.Part) bool) {
					yield(sdk.Part{Type: "finish", Reason: "stop"})
				}
			}
		},
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := store.UpdateModels(settings.Object{
		"providers": []any{
			settings.Object{
				"id":       "p1",
				"kind":     "openai-compatible",
				"name":     "OpenAI",
				"settings": settings.Object{"baseUrl": "https://api.openai.com/v1", "apiKey": "secret"},
				"extraBody": settings.Object{
					"prompt_cache_key": "ariadne-{{session_id}}",
				},
			},
		},
		"models": []any{
			settings.Object{
				"id":            "m1",
				"provider":      "p1",
				"model":         "gpt-5-test",
				"contextTokens": float64(20_000),
				"efforts":       []any{"low", "medium", "high"},
			},
		},
		"roles": settings.Object{
			"thread": settings.Object{"model": "m1", "effort": "medium"},
		},
	}, registry.Kinds()); err != nil {
		t.Fatal(err)
	}

	project, err := repo.CreateProject(ctx, new("Warm OpenAI"), core.ProjectStart{})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := repo.CreateThread(ctx, project.ID, core.NewThread{Title: "OpenAI Prefix Cache"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.PostMessage(ctx, project.ID, core.MessageInput{ConversationID: thread.ID, Author: "user", Content: "Run and finish."}); err != nil {
		t.Fatal(err)
	}
	conv, err := repo.GetConversation(ctx, thread.ID)
	if err != nil {
		t.Fatal(err)
	}

	runner := &Runner{Repository: repo, Settings: store, Models: registry}
	if err := runner.Run(ctx, conv); err != nil {
		t.Fatalf("Runner.Run failed: %v", err)
	}
	if stepBeforeCompact == nil || warmSummaryReq == nil {
		t.Fatalf("expected both step and warm summary requests, got step=%v summary=%v", stepBeforeCompact != nil, warmSummaryReq != nil)
	}

	prevBody := openai.RequestBody(openai.Settings{BaseURL: "https://api.openai.com/v1"}, *stepBeforeCompact)
	warmBody := openai.RequestBody(openai.Settings{BaseURL: "https://api.openai.com/v1"}, *warmSummaryReq)
	for _, field := range []string{"model", "tools", "reasoning_effort", "prompt_cache_key"} {
		if prevBody[field] == nil {
			t.Fatalf("expected non-nil OpenAI wire field %q on preceding step", field)
		}
		left, right := marshalJSON(t, prevBody[field]), marshalJSON(t, warmBody[field])
		if !bytes.Equal(left, right) {
			t.Fatalf("OpenAI wire field %q diverged:\nprev=%s\nwarm=%s", field, left, right)
		}
	}
	if got := warmBody["reasoning_effort"]; got != "medium" {
		t.Fatalf("reasoning_effort = %v, want medium", got)
	}
	if got := warmBody["prompt_cache_key"]; got != "ariadne-"+thread.ID {
		t.Fatalf("prompt_cache_key = %v, want %q", got, "ariadne-"+thread.ID)
	}
	prevMsgs := prevBody["messages"].([]map[string]any)
	warmMsgs := warmBody["messages"].([]map[string]any)
	if len(warmMsgs) <= len(prevMsgs) {
		t.Fatalf("expected warm messages (%d) to extend prev (%d)", len(warmMsgs), len(prevMsgs))
	}
	for i := range prevMsgs {
		if !bytes.Equal(marshalJSON(t, prevMsgs[i]), marshalJSON(t, warmMsgs[i])) {
			t.Fatalf("OpenAI wire message prefix diverged at index %d:\nprev=%s\nwarm=%s",
				i, marshalJSON(t, prevMsgs[i]), marshalJSON(t, warmMsgs[i]))
		}
	}
}

func TestWarmCompactionFallbacksAndStatefulIsolation(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T, providerInfo sdk.ModelProviderInfo, summaryHandler func(req sdk.Request, summaryAttempt int) []sdk.Part) (*core.Repository, string, []sdk.Request) {
		t.Helper()
		ctx := t.Context()
		repo, err := core.Open(ctx, core.Options{Path: ":memory:"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = repo.Close() })
		store, err := settings.Open(filepath.Join(t.TempDir(), "config.json"))
		if err != nil {
			t.Fatal(err)
		}

		var summaryReqs []sdk.Request
		stepCount := 0
		registry := models.New()
		if _, err := registry.Register(sdk.ModelProvider{
			Info: providerInfo,
			Stream: func(_ context.Context, _ map[string]any, req sdk.Request) iter.Seq[sdk.Part] {
				if req.Conversation == "" {
					summaryReqs = append(summaryReqs, req)
					parts := summaryHandler(req, len(summaryReqs))
					return func(yield func(sdk.Part) bool) {
						for _, part := range parts {
							if !yield(part) {
								return
							}
						}
					}
				}
				stepCount++
				switch stepCount {
				case 1:
					return func(yield func(sdk.Part) bool) {
						if yield(sdk.Part{
							Type:      "tool-call",
							ID:        "todo-1",
							Name:      "update_todo",
							Arguments: fmt.Sprintf(`{"items":[{"label":"Step 1","detail":%q,"status":"doing"}]}`, strings.Repeat("a", 16000)),
						}) {
							yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
						}
					}
				case 2:
					return func(yield func(sdk.Part) bool) {
						if yield(sdk.Part{
							Type:      "tool-call",
							ID:        "todo-2",
							Name:      "update_todo",
							Arguments: fmt.Sprintf(`{"items":[{"label":"Step 2","detail":%q,"status":"doing"}]}`, strings.Repeat("b", 16000)),
						}) {
							yield(sdk.Part{Type: "usage", Input: new(int64(16000)), Output: new(int64(50)), ContextInput: new(int64(16000))})
							yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
						}
					}
				case 3:
					return func(yield func(sdk.Part) bool) {
						if yield(sdk.Part{
							Type:      "tool-call",
							ID:        "rep-done",
							Name:      "report",
							Arguments: `{"kind":"done","headline":"Done","summary":"Completed."}`,
						}) {
							yield(sdk.Part{Type: "finish", Reason: "tool-calls"})
						}
					}
				default:
					return func(yield func(sdk.Part) bool) {
						yield(sdk.Part{Type: "finish", Reason: "stop"})
					}
				}
			},
		}); err != nil {
			t.Fatal(err)
		}

		if _, err := store.UpdateModels(settings.Object{
			"providers": []any{
				settings.Object{
					"id":       "p1",
					"kind":     providerInfo.Kind,
					"name":     "Provider",
					"settings": settings.Object{},
					"headers": []any{
						settings.Object{"name": "x-session-id", "value": "{{session_id}}"},
					},
				},
			},
			"models": []any{
				settings.Object{
					"id":            "m1",
					"provider":      "p1",
					"model":         "test-model",
					"contextTokens": float64(20_000),
					"efforts":       []any{"low", "medium", "high"},
				},
			},
			"roles": settings.Object{
				"thread": settings.Object{"model": "m1", "effort": "high"},
			},
		}, registry.Kinds()); err != nil {
			t.Fatal(err)
		}

		project, err := repo.CreateProject(ctx, new("Compaction Fallback"), core.ProjectStart{})
		if err != nil {
			t.Fatal(err)
		}
		thread, err := repo.CreateThread(ctx, project.ID, core.NewThread{Title: "Fallback Thread"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := repo.PostMessage(ctx, project.ID, core.MessageInput{ConversationID: thread.ID, Author: "user", Content: "Execute."}); err != nil {
			t.Fatal(err)
		}
		conv, err := repo.GetConversation(ctx, thread.ID)
		if err != nil {
			t.Fatal(err)
		}
		runner := &Runner{Repository: repo, Settings: store, Models: registry}
		if err := runner.Run(ctx, conv); err != nil {
			t.Fatalf("Runner.Run failed: %v", err)
		}
		return repo, thread.ID, summaryReqs
	}

	t.Run("tool call on warm attempt falls back to cold isolated summary without executing tool", func(t *testing.T) {
		t.Parallel()
		repo, threadID, summaryReqs := setup(t, sdk.ModelProviderInfo{Kind: "anthropic"}, func(_ sdk.Request, attempt int) []sdk.Part {
			if attempt == 1 {
				return []sdk.Part{
					{Type: "text", Text: "let me send a message first"},
					{Type: "tool-call", ID: "should-not-run", Name: "send_message", Arguments: `{"text":"leaked message"}`},
					{Type: "finish", Reason: "tool-calls"},
				}
			}
			return []sdk.Part{
				{Type: "text", Text: "cold fallback notes"},
				{Type: "finish", Reason: "stop"},
			}
		})
		if len(summaryReqs) != 2 {
			t.Fatalf("expected 2 summary attempts (warm + cold fallback), got %d", len(summaryReqs))
		}
		warm, cold := summaryReqs[0], summaryReqs[1]
		if len(warm.Tools) == 0 || warm.Cache != nil || warm.Effort != "high" || warm.Headers["x-session-id"] != threadID {
			t.Fatalf("unexpected warm attempt: tools=%d cache=%v effort=%q session=%q", len(warm.Tools), warm.Cache, warm.Effort, warm.Headers["x-session-id"])
		}
		if len(cold.Tools) != 0 || cold.Cache == nil || *cold.Cache || cold.Effort != "" || !strings.HasPrefix(cold.Headers["x-session-id"], threadID+"-summary-trn_") {
			t.Fatalf("unexpected cold fallback attempt: tools=%d cache=%v effort=%q session=%q", len(cold.Tools), cold.Cache, cold.Effort, cold.Headers["x-session-id"])
		}

		// Verify send_message from rejected warm attempt was NEVER executed, and conversation.compacted recorded cold mode.
		events, err := repo.Store.Read(t.Context(), eventstore.ReadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		var compactedSeq int64
		for _, ev := range events {
			if ev.Type == "message.posted" && strings.Contains(string(ev.Data), "leaked message") {
				t.Fatal("tool call from rejected warm compaction was executed")
			}
			if ev.Type == "conversation.compacted" {
				compactedSeq = ev.Seq
			}
		}
		if compactedSeq == 0 {
			t.Fatal("expected conversation.compacted event after cold fallback")
		}
		detail, rebuilt, err := trace.RebuildRequest(t.Context(), repo, threadID, compactedSeq)
		if err != nil {
			t.Fatalf("RebuildRequest failed: %v", err)
		}
		if len(detail.Tools) != 0 || rebuilt == nil || rebuilt.Cache == nil || *rebuilt.Cache {
			t.Fatalf("expected cold fallback trace rebuild with Cache=false and no tools, got tools=%d req=%+v", len(detail.Tools), rebuilt)
		}
	})

	t.Run("context limit on warm attempt falls back to cold isolated summary", func(t *testing.T) {
		t.Parallel()
		repo, _, summaryReqs := setup(t, sdk.ModelProviderInfo{Kind: "anthropic"}, func(_ sdk.Request, attempt int) []sdk.Part {
			if attempt == 1 {
				return []sdk.Part{
					{Type: "finish", Reason: "error", Error: "HTTP 400: prompt is too long: 205000 tokens > 200000 maximum"},
				}
			}
			return []sdk.Part{
				{Type: "text", Text: "cold fallback after context limit"},
				{Type: "finish", Reason: "stop"},
			}
		})
		if len(summaryReqs) != 2 {
			t.Fatalf("expected 2 summary attempts (warm + cold fallback), got %d", len(summaryReqs))
		}
		if len(summaryReqs[1].Tools) != 0 || summaryReqs[1].Cache == nil || *summaryReqs[1].Cache {
			t.Fatalf("expected cold fallback after context limit, got tools=%d cache=%v", len(summaryReqs[1].Tools), summaryReqs[1].Cache)
		}
		events, err := repo.Store.Read(t.Context(), eventstore.ReadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		compacted := false
		for _, ev := range events {
			if ev.Type == "conversation.compacted" {
				compacted = true
			}
		}
		if !compacted {
			t.Fatal("expected conversation.compacted after context-limit fallback")
		}
	})

	t.Run("busy error on warm attempt skips uncached cold fallback", func(t *testing.T) {
		t.Parallel()
		repo, _, summaryReqs := setup(t, sdk.ModelProviderInfo{Kind: "anthropic"}, func(_ sdk.Request, _ int) []sdk.Part {
			return []sdk.Part{
				{Type: "finish", Reason: "error", Error: "HTTP 429: rate limit exceeded", Retryable: true, Busy: true},
			}
		})
		if len(summaryReqs) != 1 {
			t.Fatalf("expected busy warm summary to skip uncached fallback (1 call), got %d", len(summaryReqs))
		}
		events, err := repo.Store.Read(t.Context(), eventstore.ReadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		sawFailed := false
		for _, ev := range events {
			if ev.Type == "conversation.compaction_failed" {
				sawFailed = true
			}
		}
		if !sawFailed {
			t.Fatal("expected conversation.compaction_failed event when warm summary hit busy provider")
		}
	})

	t.Run("stateful program provider skips warm prefix and stays isolated", func(t *testing.T) {
		t.Parallel()
		_, _, summaryReqs := setup(t, sdk.ModelProviderInfo{Kind: "stateful-cli", Program: true}, func(_ sdk.Request, _ int) []sdk.Part {
			return []sdk.Part{
				{Type: "text", Text: "stateful cold summary"},
				{Type: "finish", Reason: "stop"},
			}
		})
		if len(summaryReqs) != 1 {
			t.Fatalf("expected 1 isolated summary request for stateful program provider, got %d", len(summaryReqs))
		}
		cold := summaryReqs[0]
		if len(cold.Tools) != 0 || cold.Cache == nil || *cold.Cache || cold.Effort != "" {
			t.Fatalf("expected isolated cold summary for stateful program provider, got tools=%d cache=%v effort=%q", len(cold.Tools), cold.Cache, cold.Effort)
		}
	})

	t.Run("stateful capability provider skips warm prefix and isolates session id", func(t *testing.T) {
		t.Parallel()
		_, threadID, summaryReqs := setup(t, sdk.ModelProviderInfo{
			Kind:         "stateful-http",
			Capabilities: sdk.ModelProviderCapabilities{StatefulSessions: true},
		}, func(_ sdk.Request, _ int) []sdk.Part {
			return []sdk.Part{
				{Type: "text", Text: "stateful capability summary"},
				{Type: "finish", Reason: "stop"},
			}
		})
		if len(summaryReqs) != 1 {
			t.Fatalf("expected 1 isolated summary request for stateful capability provider, got %d", len(summaryReqs))
		}
		cold := summaryReqs[0]
		if len(cold.Tools) != 0 || cold.Cache == nil || *cold.Cache || cold.Effort != "" {
			t.Fatalf("expected isolated cold summary for stateful capability provider, got tools=%d cache=%v effort=%q", len(cold.Tools), cold.Cache, cold.Effort)
		}
		if !strings.HasPrefix(cold.Headers["x-session-id"], threadID+"-summary-trn_") {
			t.Fatalf("expected stateful capability provider summary to use isolated SummarySessionID, got %q", cold.Headers["x-session-id"])
		}
	})
}
